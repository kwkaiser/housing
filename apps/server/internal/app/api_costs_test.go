package app

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

func TestAPICosts(t *testing.T) {
	a, h, key := apiApp(t)
	ctx := t.Context()

	res, b := apiDo(t, h, http.MethodPost, "/api/v1/collections/somerville/runs", key)
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("run = %d\n%s", res.StatusCode, b)
	}
	j := apiGet[[]APIJob](t, h, key, "/api/v1/jobs?collection=somerville")[0]
	now := time.Now()
	for _, c := range []store.Charge{
		{JobID: j.ID, CollectionID: "somerville", At: now, Charge: cost.Charge{Provider: cost.Apify, Item: "x/zillow", CostUSD: 0.5}},
		{JobID: j.ID, CollectionID: "somerville", At: now, Charge: cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 0.25}},
		{At: now.AddDate(0, 0, -40), Charge: cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 2}},
	} {
		if err := a.svc.Store().RecordCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
	}

	got := apiGet[APICosts](t, h, key, "/api/v1/costs")
	if len(got.Days) != 30 || got.To != store.Day(now) || got.PriorUSD != 2 || got.Total != (APICostBreakdown{TotalUSD: 0.75, ApifyUSD: 0.5, OpenRouterUSD: 0.25}) {
		t.Errorf("costs = %+v", got)
	}
	if len(got.Collections) != 1 || got.Collections[0].CollectionID != "somerville" || len(got.Items) != 2 || got.Days[29].TotalUSD != 0.75 {
		t.Errorf("collections = %+v items = %+v last day = %+v", got.Collections, got.Items, got.Days[29])
	}
	if res, b := apiDo(t, h, http.MethodGet, "/api/v1/costs?from=2026-10-05&to=2026-10-01", key); res.StatusCode != http.StatusBadRequest {
		t.Errorf("reversed range = %d\n%s", res.StatusCode, b)
	}

	detail := apiGet[APIJob](t, h, key, "/api/v1/jobs/"+strconv.FormatInt(j.ID, 10))
	if len(detail.Costs) != 2 || detail.Costs[0] != (APICostItem{Provider: cost.Apify, Item: "x/zillow", Charges: 1, CostUSD: 0.5}) {
		t.Errorf("job costs = %+v", detail.Costs)
	}
	if list := apiGet[[]APIJob](t, h, key, "/api/v1/jobs"); len(list[0].Costs) != 0 {
		t.Errorf("listed jobs should leave out the breakdown: %+v", list[0].Costs)
	}
}
