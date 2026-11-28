package openrouter

import (
	"context"
	"errors"
	"slices"
	"testing"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
)

type charges []cost.Charge

func (c *charges) Record(ch cost.Charge) { *c = append(*c, ch) }

type stubCompleter struct {
	resp Response
	err  error
}

func (s stubCompleter) Complete(context.Context, Request) (Response, error) { return s.resp, s.err }

func TestMetered(t *testing.T) {
	var got charges
	ctx := cost.With(t.Context(), &got)
	Metered(stubCompleter{resp: Response{ID: "gen-1", Model: "a/m", CostUSD: 0.5}}).Complete(ctx, Request{Model: "a/m"})
	Metered(stubCompleter{resp: Response{CostUSD: 0.25}, err: errUnusableForTest}).Complete(ctx, Request{Model: "b/m"})
	Metered(stubCompleter{err: errUnusableForTest}).Complete(ctx, Request{Model: "c/m"})
	if !slices.Equal(got, charges{
		{Provider: cost.OpenRouter, Item: "a/m", Ref: "gen-1", CostUSD: 0.5},
		{Provider: cost.OpenRouter, Item: "b/m", CostUSD: 0.25},
	}) {
		t.Errorf("charges = %+v", got)
	}
}

var errUnusableForTest = errors.New("unusable")
