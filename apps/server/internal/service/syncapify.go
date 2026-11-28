package service

import (
	"cmp"
	"context"
	"log/slog"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/apify"
	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

type ApifyRuns interface {
	Runs(ctx context.Context, since time.Time) ([]apify.RunSummary, error)
	ActorName(ctx context.Context, actID string) (string, error)
}

type SyncChargesResult struct {
	Runs      int
	Added     int
	Updated   int
	Unmatched int
	AddedUSD  float64
}

func (s *Service) SyncApifyCharges(ctx context.Context, since time.Time, log *slog.Logger) (SyncChargesResult, error) {
	log = s.logger(log)
	var res SyncChargesResult
	token, err := s.cfg.Keys.Apify()
	if err != nil {
		return res, err
	}
	client := s.cfg.Clients.ApifyRuns(token)
	runs, err := client.Runs(ctx, since)
	if err != nil {
		return res, err
	}
	names := map[string]string{}
	for _, r := range runs {
		if r.UsageTotalUSD <= 0 {
			continue
		}
		res.Runs++
		name, ok := names[r.ActID]
		if !ok {
			if name, err = client.ActorName(ctx, r.ActID); err != nil {
				log.WarnContext(ctx, "could not name actor; keeping its id", "actor", r.ActID, "err", err)
				name = r.ActID
			}
			names[r.ActID] = name
		}
		c := store.Charge{At: cmp.Or(r.FinishedAt, r.StartedAt), Charge: cost.Charge{Provider: cost.Apify, Item: name, Ref: r.ID, CostUSD: r.UsageTotalUSD}}
		j, ok, err := s.db.JobAt(ctx, r.StartedAt)
		if err != nil {
			return res, err
		}
		if ok {
			c.JobID, c.CollectionID = j.ID, j.CollectionID
		} else {
			res.Unmatched++
		}
		outcome, err := s.db.SyncCharge(ctx, c)
		if err != nil {
			return res, err
		}
		if outcome != store.ChargeUnchanged && c.JobID != 0 {
			if err := s.db.RecomputeJobCost(ctx, c.JobID); err != nil {
				return res, err
			}
		}
		switch outcome {
		case store.ChargeAdded:
			res.Added++
			res.AddedUSD += c.CostUSD
		case store.ChargeUpdated:
			res.Updated++
		}
	}
	return res, nil
}
