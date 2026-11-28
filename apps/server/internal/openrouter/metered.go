package openrouter

import (
	"cmp"
	"context"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
)

type metered struct {
	next Completer
}

func Metered(c Completer) Completer {
	return metered{next: c}
}

func (m metered) Complete(ctx context.Context, req Request) (Response, error) {
	resp, err := m.next.Complete(ctx, req)
	cost.Record(ctx, cost.Charge{Provider: cost.OpenRouter, Item: cmp.Or(resp.Model, req.Model), Ref: resp.ID, CostUSD: resp.CostUSD})
	return resp, err
}
