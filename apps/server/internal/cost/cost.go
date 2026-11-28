package cost

import (
	"context"
	"sync"
)

type Provider string

const (
	Apify      Provider = "apify"
	OpenRouter Provider = "openrouter"
)

type Charge struct {
	Provider Provider
	Item     string
	Ref      string
	CostUSD  float64
}

type Recorder interface {
	Record(Charge)
}

type key struct{}

func With(ctx context.Context, r Recorder) context.Context {
	return context.WithValue(ctx, key{}, r)
}

func Record(ctx context.Context, c Charge) {
	if c.CostUSD <= 0 {
		return
	}
	if r, ok := ctx.Value(key{}).(Recorder); ok {
		r.Record(c)
	}
}

type Tally struct {
	sink   func(Charge) error
	failed func(Charge, error)

	mu    sync.Mutex
	total float64
}

func NewTally(sink func(Charge) error, failed func(Charge, error)) *Tally {
	return &Tally{sink: sink, failed: failed}
}

func (t *Tally) Record(c Charge) {
	t.mu.Lock()
	t.total += c.CostUSD
	t.mu.Unlock()
	if t.sink == nil {
		return
	}
	if err := t.sink(c); err != nil && t.failed != nil {
		t.failed(c, err)
	}
}

func (t *Tally) Total() float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total
}
