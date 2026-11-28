package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
	"git.kwkaiser.io/kwkaiser/housing/internal/profile"
	"git.kwkaiser.io/kwkaiser/housing/internal/service"
	"git.kwkaiser.io/kwkaiser/housing/internal/telemetry"
)

const DefaultPoll = 5 * time.Second

type Runner struct {
	Queue *Queue
	Exec  Executor
	Log   *slog.Logger
	Poll  time.Duration
}

func (r *Runner) Run(ctx context.Context) error {
	log := r.logger()
	n, err := r.Queue.db.FailRunningJobs(ctx, Interrupted, r.Queue.now())
	if err != nil {
		return fmt.Errorf("recover interrupted jobs: %w", err)
	}
	if n > 0 {
		log.Warn("marked interrupted jobs failed", "jobs", n)
	}
	poll := r.Poll
	if poll <= 0 {
		poll = DefaultPoll
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		for ctx.Err() == nil {
			ran, err := r.next(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Error("job runner", "err", err)
				}
				break
			}
			if !ran {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-r.Queue.wake:
		case <-ticker.C:
		}
	}
}

func (r *Runner) next(ctx context.Context) (bool, error) {
	q := r.Queue
	j, ok, err := q.db.ClaimJob(ctx, q.now())
	if err != nil || !ok {
		return false, err
	}
	ctx, span := telemetry.Start(ctx, "job "+j.Kind, attribute.Int64("job.id", j.ID), attribute.String("job.kind", j.Kind))
	defer span.End()
	log := telemetry.WithSpan(r.logger().With("job", j.ID, "kind", j.Kind), ctx)
	log.Info("job started")
	persist := context.WithoutCancel(ctx)
	events := slog.NewJSONHandler(&eventWriter{ctx: persist, db: q.db, job: j.ID, now: q.now, fallback: log}, nil)
	jobLog := slog.New(slog.NewMultiHandler(log.Handler(), events))

	tally := cost.NewTally(q.db.ChargeSink(persist, j.ID, j.CollectionID, q.now), func(c cost.Charge, err error) {
		log.Error("record charge", "provider", c.Provider, "item", c.Item, "cost_usd", c.CostUSD, "err", err)
	})
	result, runErr := r.execute(cost.With(ctx, tally), j, jobLog)
	j.FinishedAt, j.CostUSD = q.now(), tally.Total()
	switch {
	case ctx.Err() != nil:
		j.Status, j.Error = StatusCancelled, cmp.Or(runErr, ctx.Err()).Error()
	case runErr != nil:
		j.Status, j.Error = StatusFailed, runErr.Error()
	default:
		j.Status = StatusSucceeded
		if res, ok := result.(RunResult); ok {
			if reason := res.Degraded(); reason != "" {
				j.Status, j.Error = StatusDegraded, reason
			}
		}
	}
	span.SetAttributes(attribute.String("job.status", string(j.Status)), attribute.Float64("job.cost_usd", j.CostUSD))
	telemetry.Record(span, runErr)
	if result != nil {
		if b, err := json.Marshal(result); err == nil {
			j.Result = b
		} else {
			log.Error("encode job result", "err", err)
		}
	}
	if err := q.db.FinishJob(persist, j); err != nil {
		return true, err
	}
	log.Info("job finished", "status", j.Status, "cost_usd", j.CostUSD, "err", j.Error)
	return true, nil
}

func (r *Runner) execute(ctx context.Context, j Job, log *slog.Logger) (any, error) {
	switch Kind(j.Kind) {
	case KindRunCollection:
		var p RunCollectionParams
		if err := decode(j, &p); err != nil {
			return nil, err
		}
		res, err := r.Exec.RunCollection(ctx, p.CollectionID, log)
		if err != nil && res.Day == "" {
			return nil, err
		}
		return runResult(res), err
	case KindCreateProfile:
		var p CreateProfileParams
		if err := decode(j, &p); err != nil {
			return nil, err
		}
		prof, err := r.Exec.CreateProfileFromURL(ctx, p.options(), log)
		return profileResult(prof), err
	case KindDraftProfile:
		var p DraftProfileParams
		if err := decode(j, &p); err != nil {
			return nil, err
		}
		prof, err := r.Exec.DraftProfile(ctx, p.ProfileID, service.DraftOptions{Model: p.Model, Notes: p.Notes}, log)
		return profileResult(prof), err
	case KindPruneMedia:
		var p PruneMediaParams
		if err := decode(j, &p); err != nil {
			return nil, err
		}
		res, err := r.Exec.PruneMedia(ctx, p.options(), log)
		if err != nil {
			return nil, err
		}
		return pruneResult(res), nil
	default:
		return nil, fmt.Errorf("unsupported job kind %q", j.Kind)
	}
}

func decode(j Job, v any) error {
	if err := json.Unmarshal(j.Params, v); err != nil {
		return fmt.Errorf("job %d params: %w", j.ID, err)
	}
	return nil
}

func profileResult(p profile.Profile) any {
	if p.ID == "" {
		return nil
	}
	return ProfileResult{ProfileID: p.ID, Name: p.Name, Want: len(p.Want), Avoid: len(p.Avoid)}
}

func (r *Runner) logger() *slog.Logger {
	if r.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Log
}
