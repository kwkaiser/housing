package apify

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
)

type charges []cost.Charge

func (c *charges) Record(ch cost.Charge) { *c = append(*c, ch) }

func TestRunRecordsCharge(t *testing.T) {
	for _, tc := range []struct {
		status  string
		wantErr bool
	}{
		{"SUCCEEDED", false},
		{"FAILED", true},
	} {
		t.Run(tc.status, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/runs"):
					w.Write([]byte(`{"data":{"id":"r","status":"RUNNING","defaultDatasetId":"d","usageTotalUsd":0.01}}`))
				case strings.HasSuffix(r.URL.Path, "/actor-runs/r"):
					w.Write([]byte(`{"data":{"id":"r","status":"` + tc.status + `","defaultDatasetId":"d","usageTotalUsd":0.125}}`))
				case strings.Contains(r.URL.Path, "/datasets/d/items"):
					w.Write([]byte(`[]`))
				}
			}))
			defer srv.Close()

			c := NewClient("tok")
			c.BaseURL = srv.URL
			var got charges
			_, err := c.Run(cost.With(t.Context(), &got), "a/b", nil)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if !slices.Equal(got, charges{{Provider: cost.Apify, Item: "a/b", Ref: "r", CostUSD: 0.125}}) {
				t.Errorf("charges = %+v", got)
			}
		})
	}
}

func TestRunsStopsAtSince(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/actor-runs":
			if r.URL.Query().Get("desc") != "1" {
				t.Errorf("runs should be listed newest first: %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"data":{"items":[
				{"id":"b","actId":"x","startedAt":"2026-10-02T00:00:00Z","usageTotalUsd":0.5},
				{"id":"a","actId":"x","startedAt":"2026-09-30T00:00:00Z","usageTotalUsd":0.25}]}}`))
		case r.URL.Path == "/acts/x":
			w.Write([]byte(`{"data":{"username":"maxcopell","name":"zillow-scraper"}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c := NewClient("tok")
	c.BaseURL = srv.URL
	runs, err := c.Runs(t.Context(), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(runs) != 1 || runs[0].ID != "b" || runs[0].UsageTotalUSD != 0.5 {
		t.Errorf("runs = %+v %v", runs, err)
	}
	if name, err := c.ActorName(t.Context(), "x"); err != nil || name != "maxcopell/zillow-scraper" {
		t.Errorf("name = %q %v", name, err)
	}
}
