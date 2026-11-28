package service

import (
	"errors"
	"slices"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
)

func TestCosts(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 10, 3, 9, 0, 0, 0, time.Local)
	svc := openService(t, Config{DataDir: t.TempDir(), Now: func() time.Time { return now }})
	charge := func(day int, collection string, c cost.Charge) {
		t.Helper()
		now = time.Date(2026, 10, day, 9, 0, 0, 0, time.Local)
		if err := svc.ChargeSink(ctx, collection)(c); err != nil {
			t.Fatal(err)
		}
	}
	charge(1, "a", cost.Charge{Provider: cost.Apify, Item: "x/zillow", CostUSD: 4})
	charge(2, "a", cost.Charge{Provider: cost.Apify, Item: "x/zillow", CostUSD: 0.5})
	charge(2, "a", cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 0.25})
	charge(2, "b", cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 1})
	charge(4, "", cost.Charge{Provider: cost.OpenRouter, Item: "m", CostUSD: 0.125})
	now = time.Date(2026, 10, 4, 9, 0, 0, 0, time.Local)

	s, err := svc.Costs(ctx, "2026-10-02", "")
	if err != nil {
		t.Fatal(err)
	}
	if s.From != "2026-10-02" || s.To != "2026-10-04" || s.PriorUSD != 4 || s.Total.TotalUSD != 1.875 || s.Total.ByProvider[cost.OpenRouter] != 1.375 {
		t.Errorf("summary = %+v", s)
	}
	var days []string
	var totals []float64
	for _, d := range s.Days {
		days, totals = append(days, d.Day), append(totals, d.TotalUSD)
	}
	if !slices.Equal(days, []string{"2026-10-02", "2026-10-03", "2026-10-04"}) || !slices.Equal(totals, []float64{1.75, 0, 0.125}) {
		t.Errorf("days = %v %v", days, totals)
	}
	var collections []string
	for _, c := range s.Collections {
		collections = append(collections, c.CollectionID)
	}
	if !slices.Equal(collections, []string{"b", "a", ""}) || s.Collections[1].ByProvider[cost.Apify] != 0.5 {
		t.Errorf("collections = %+v", s.Collections)
	}
	if !slices.Equal(s.Items, []CostItem{{Provider: cost.OpenRouter, Item: "m", Charges: 3, CostUSD: 1.375}, {Provider: cost.Apify, Item: "x/zillow", Charges: 1, CostUSD: 0.5}}) {
		t.Errorf("items = %+v", s.Items)
	}

	if d, err := svc.Costs(ctx, "", ""); err != nil || len(d.Days) != DefaultCostDays || d.To != "2026-10-04" {
		t.Errorf("default range = %s..%s (%d days) %v", d.From, d.To, len(d.Days), err)
	}
	for _, r := range [][2]string{{"2026-10-05", "2026-10-04"}, {"nope", ""}, {"2000-01-01", "2026-10-04"}} {
		if _, err := svc.Costs(ctx, r[0], r[1]); !errors.Is(err, ErrCostRange) {
			t.Errorf("range %v: err = %v", r, err)
		}
	}
}
