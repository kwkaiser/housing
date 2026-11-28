package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/apify"
	"git.kwkaiser.io/kwkaiser/housing/internal/config"
	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

type fakeApifyRuns struct {
	runs  []apify.RunSummary
	since time.Time
}

func (f *fakeApifyRuns) Runs(_ context.Context, since time.Time) ([]apify.RunSummary, error) {
	f.since = since
	return f.runs, nil
}

func (f *fakeApifyRuns) ActorName(_ context.Context, actID string) (string, error) {
	if actID == "unknown" {
		return "", errors.New("not found")
	}
	return "someone/" + actID, nil
}

func TestSyncApifyCharges(t *testing.T) {
	ctx := t.Context()
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	fake := &fakeApifyRuns{}
	svc := openService(t, Config{DataDir: t.TempDir(), Keys: config.Config{ApifyToken: "tok"},
		Clients: Clients{ApifyRuns: func(string) ApifyRuns { return fake }}})
	db := svc.Store()

	id, _, err := db.EnqueueJob(ctx, store.Job{Kind: "run_collection", Trigger: "manual", CollectionID: "somerville", CreatedAt: base}, store.EnqueueRule{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ClaimJob(ctx, base); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishJob(ctx, store.Job{ID: id, Status: store.JobSucceeded, FinishedAt: base.Add(10 * time.Minute), CostUSD: 0.25}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordCharge(ctx, store.Charge{JobID: id, CollectionID: "somerville", At: base, Charge: cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 0.25}}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordCharge(ctx, store.Charge{JobID: id, CollectionID: "somerville", At: base, Charge: cost.Charge{Provider: cost.Apify, Item: "someone/zillow", Ref: "live", CostUSD: 0.1}}); err != nil {
		t.Fatal(err)
	}

	fake.runs = []apify.RunSummary{
		{ID: "live", ActID: "zillow", StartedAt: base.Add(time.Minute), FinishedAt: base.Add(2 * time.Minute), UsageTotalUSD: 0.125},
		{ID: "missed", ActID: "zillow", StartedAt: base.Add(3 * time.Minute), FinishedAt: base.Add(4 * time.Minute), UsageTotalUSD: 0.5},
		{ID: "manual", ActID: "unknown", StartedAt: base.Add(time.Hour), UsageTotalUSD: 1},
		{ID: "free", ActID: "zillow", StartedAt: base.Add(time.Hour), UsageTotalUSD: 0},
	}
	since := base.AddDate(0, 0, -1)
	res, err := svc.SyncApifyCharges(ctx, since, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !fake.since.Equal(since) || res != (SyncChargesResult{Runs: 3, Added: 2, Updated: 1, Unmatched: 1, AddedUSD: 1.5}) {
		t.Errorf("result = %+v since %v", res, fake.since)
	}
	j, err := db.Job(ctx, id)
	if err != nil || j.CostUSD != 0.875 {
		t.Errorf("job cost = %v %v, want the openrouter charge plus both of its apify runs", j.CostUSD, err)
	}
	charges, err := db.JobCharges(ctx, id)
	if err != nil || len(charges) != 2 || charges[0] != (store.ChargeTotal{CollectionID: "somerville", Provider: cost.Apify, Item: "someone/zillow", Charges: 2, CostUSD: 0.625}) {
		t.Errorf("job charges = %+v %v", charges, err)
	}
	s, err := svc.Costs(ctx, "2026-09-30", "2026-10-02")
	if err != nil || s.Total.TotalUSD != 1.875 || s.Collections[0].CollectionID != "" || s.Collections[0].TotalUSD != 1 {
		t.Errorf("costs = %+v %v", s, err)
	}

	again, err := svc.SyncApifyCharges(ctx, since, nil)
	if err != nil || again != (SyncChargesResult{Runs: 3, Unmatched: 1}) {
		t.Errorf("a repeat sync should change nothing: %+v %v", again, err)
	}
}
