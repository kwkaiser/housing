package store

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
)

func TestCharges(t *testing.T) {
	ctx := t.Context()
	s := open(t)
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.Local)
	id, _, err := s.EnqueueJob(ctx, Job{Kind: "run_collection", Trigger: "manual", CollectionID: "somerville", CreatedAt: at}, EnqueueRule{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Charge{
		{JobID: id, CollectionID: "somerville", At: at, Charge: cost.Charge{Provider: cost.Apify, Item: "a/zillow", Ref: "r1", CostUSD: 0.5}},
		{JobID: id, CollectionID: "somerville", At: at, Charge: cost.Charge{Provider: cost.Apify, Item: "a/zillow", Ref: "r2", CostUSD: 0.25}},
		{JobID: id, CollectionID: "somerville", At: at, Charge: cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 0.125}},
		{At: at.AddDate(0, 0, 1), Charge: cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 1}},
		{At: at.AddDate(0, 0, -3), Charge: cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 2}},
	} {
		if err := s.RecordCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.JobCharges(ctx, id)
	if err != nil || !slices.Equal(got, []ChargeTotal{
		{CollectionID: "somerville", Provider: cost.Apify, Item: "a/zillow", Charges: 2, CostUSD: 0.75},
		{CollectionID: "somerville", Provider: cost.OpenRouter, Item: "m", Charges: 1, CostUSD: 0.125},
	}) {
		t.Errorf("job charges = %+v %v", got, err)
	}

	got, err = s.ChargeTotals(ctx, ChargeFilter{From: "2026-10-01", To: "2026-10-02"})
	if err != nil || !slices.Equal(got, []ChargeTotal{
		{Day: "2026-10-01", CollectionID: "somerville", Provider: cost.Apify, Item: "a/zillow", Charges: 2, CostUSD: 0.75},
		{Day: "2026-10-01", CollectionID: "somerville", Provider: cost.OpenRouter, Item: "m", Charges: 1, CostUSD: 0.125},
		{Day: "2026-10-02", Provider: cost.OpenRouter, Item: "m", Charges: 1, CostUSD: 1},
	}) {
		t.Errorf("totals = %+v %v", got, err)
	}

	if prior, err := s.ChargedBefore(ctx, "2026-10-01"); err != nil || prior != 2 {
		t.Errorf("prior = %v %v", prior, err)
	}
}

func TestMigrateChargesFromJobCosts(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), FileName)
	db, err := sql.Open("sqlite3", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms[:17] {
		if err := apply(ctx, db, m); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO jobs (kind, trigger, collection_id, params, status, created_at, finished_at, cost_usd) VALUES ('run_collection', 'manual', 'somerville', '{}', 'succeeded', '2026-10-01T12:00:00Z', '2026-10-01T12:05:00Z', 0.5)`,
		`INSERT INTO jobs (kind, trigger, params, status, created_at, cost_usd) VALUES ('prune_media', 'schedule', '{}', 'succeeded', '2026-10-01T12:00:00Z', 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.JobCharges(ctx, 1)
	if err != nil || !slices.Equal(got, []ChargeTotal{{CollectionID: "somerville", Provider: cost.OpenRouter, Charges: 1, CostUSD: 0.5}}) {
		t.Errorf("backfilled charges = %+v %v", got, err)
	}
	if n := count(t, s, "SELECT count(*) FROM charges"); n != 1 {
		t.Errorf("charges = %d, want only the job that cost something", n)
	}
}
