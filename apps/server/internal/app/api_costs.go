package app

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
	"git.kwkaiser.io/kwkaiser/housing/internal/service"
)

type costsInput struct {
	From string `query:"from" format:"date" doc:"First day to include; defaults to 29 days before to"`
	To   string `query:"to" format:"date" doc:"Last day to include; defaults to today"`
}

type APICostBreakdown struct {
	TotalUSD      float64 `json:"total_usd"`
	ApifyUSD      float64 `json:"apify_usd" doc:"Scraping charges reported by Apify for its actor runs"`
	OpenRouterUSD float64 `json:"openrouter_usd" doc:"Model charges reported by OpenRouter"`
}

type APICostDay struct {
	Day string `json:"day" format:"date"`
	APICostBreakdown
}

type APICostCollection struct {
	CollectionID string `json:"collection_id" doc:"Empty for charges outside a collection run, such as drafting profiles"`
	APICostBreakdown
}

type APICostItem struct {
	Provider cost.Provider `json:"provider" enum:"apify,openrouter"`
	Item     string        `json:"item" doc:"The Apify actor or OpenRouter model charged; empty for charges recorded before items were tracked"`
	Charges  int           `json:"charges" doc:"Actor runs or model calls"`
	CostUSD  float64       `json:"cost_usd"`
}

type APICosts struct {
	From        string              `json:"from" format:"date"`
	To          string              `json:"to" format:"date"`
	PriorUSD    float64             `json:"prior_usd" doc:"Everything charged before from, to start a running total"`
	Total       APICostBreakdown    `json:"total"`
	Days        []APICostDay        `json:"days" doc:"Every day in range, including days with no charges"`
	Collections []APICostCollection `json:"collections" doc:"Most expensive first"`
	Items       []APICostItem       `json:"items" doc:"Most expensive first"`
}

func apiCostBreakdown(b service.CostBreakdown) APICostBreakdown {
	return APICostBreakdown{TotalUSD: b.TotalUSD, ApifyUSD: b.ByProvider[cost.Apify], OpenRouterUSD: b.ByProvider[cost.OpenRouter]}
}

func (a *App) apiCosts(ctx context.Context, in *costsInput) (*struct{ Body APICosts }, error) {
	s, err := a.svc.Costs(ctx, in.From, in.To)
	if errors.Is(err, service.ErrCostRange) {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if err != nil {
		return nil, a.apiError(ctx, err)
	}
	out := APICosts{
		From: s.From, To: s.To, PriorUSD: s.PriorUSD, Total: apiCostBreakdown(s.Total),
		Days: make([]APICostDay, len(s.Days)), Collections: make([]APICostCollection, len(s.Collections)), Items: make([]APICostItem, len(s.Items)),
	}
	for i, d := range s.Days {
		out.Days[i] = APICostDay{Day: d.Day, APICostBreakdown: apiCostBreakdown(d.CostBreakdown)}
	}
	for i, c := range s.Collections {
		out.Collections[i] = APICostCollection{CollectionID: c.CollectionID, APICostBreakdown: apiCostBreakdown(c.CostBreakdown)}
	}
	for i, it := range s.Items {
		out.Items[i] = APICostItem{Provider: it.Provider, Item: it.Item, Charges: it.Charges, CostUSD: it.CostUSD}
	}
	return &struct{ Body APICosts }{out}, nil
}
