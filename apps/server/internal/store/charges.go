package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
)

type Charge struct {
	JobID        int64
	CollectionID string
	At           time.Time
	cost.Charge
}

type ChargeTotal struct {
	Day          string
	CollectionID string
	Provider     cost.Provider
	Item         string
	Charges      int
	CostUSD      float64
}

type ChargeFilter struct {
	From string
	To   string
}

func (s *Store) RecordCharge(ctx context.Context, c Charge) error {
	var job any
	if c.JobID != 0 {
		job = c.JobID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO charges (job_id, collection_id, provider, item, ref, at, day, cost_usd)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (provider, ref) WHERE ref != '' DO UPDATE SET cost_usd = excluded.cost_usd`,
		job, nullString(c.CollectionID), c.Provider, c.Item, c.Ref, jobTime(c.At), Day(c.At), c.CostUSD)
	return err
}

type SyncOutcome int

const (
	ChargeUnchanged SyncOutcome = iota
	ChargeAdded
	ChargeUpdated
)

func (s *Store) SyncCharge(ctx context.Context, c Charge) (SyncOutcome, error) {
	if c.Ref == "" {
		return ChargeUnchanged, fmt.Errorf("sync %s charge: a ref is required", c.Provider)
	}
	var current float64
	err := s.db.QueryRowContext(ctx, `SELECT cost_usd FROM charges WHERE provider = ? AND ref = ?`, c.Provider, c.Ref).Scan(&current)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ChargeAdded, s.RecordCharge(ctx, c)
	case err != nil:
		return ChargeUnchanged, err
	case current == c.CostUSD:
		return ChargeUnchanged, nil
	}
	_, err = s.db.ExecContext(ctx, `UPDATE charges SET cost_usd = ? WHERE provider = ? AND ref = ?`, c.CostUSD, c.Provider, c.Ref)
	return ChargeUpdated, err
}

func (s *Store) JobAt(ctx context.Context, t time.Time) (Job, bool, error) {
	at := jobTime(t)
	return s.oneJob(ctx, `WHERE started_at <= ? AND coalesce(finished_at, '9999') >= ? ORDER BY id DESC LIMIT 1`, at, at)
}

func (s *Store) ChargeSink(ctx context.Context, jobID int64, collectionID string, now func() time.Time) func(cost.Charge) error {
	return func(c cost.Charge) error {
		return s.RecordCharge(ctx, Charge{JobID: jobID, CollectionID: collectionID, At: now(), Charge: c})
	}
}

func (s *Store) ChargeTotals(ctx context.Context, f ChargeFilter) ([]ChargeTotal, error) {
	return s.chargeTotals(ctx, `
		SELECT day, coalesce(collection_id, ''), provider, item, count(*), sum(cost_usd) FROM charges
		WHERE (?1 = '' OR day >= ?1) AND (?2 = '' OR day <= ?2)
		GROUP BY day, collection_id, provider, item ORDER BY day, collection_id, provider, item`, f.From, f.To)
}

func (s *Store) JobCharges(ctx context.Context, jobID int64) ([]ChargeTotal, error) {
	return s.chargeTotals(ctx, `
		SELECT '', coalesce(collection_id, ''), provider, item, count(*), sum(cost_usd) FROM charges
		WHERE job_id = ? GROUP BY provider, item ORDER BY sum(cost_usd) DESC`, jobID)
}

func (s *Store) ChargedBefore(ctx context.Context, day string) (float64, error) {
	var total float64
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(sum(cost_usd), 0) FROM charges WHERE day < ?`, day).Scan(&total)
	return total, err
}

func (s *Store) chargeTotals(ctx context.Context, query string, args ...any) ([]ChargeTotal, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChargeTotal
	for rows.Next() {
		var t ChargeTotal
		if err := rows.Scan(&t.Day, &t.CollectionID, &t.Provider, &t.Item, &t.Charges, &t.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) RecomputeJobCost(ctx context.Context, jobID int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET cost_usd = (SELECT coalesce(sum(cost_usd), 0) FROM charges WHERE job_id = ?1) WHERE id = ?1`, jobID)
	return err
}
