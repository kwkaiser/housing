package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/cost"
	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

const (
	DefaultCostDays = 30
	MaxCostDays     = 3660
)

var ErrCostRange = errors.New("invalid cost range")

type CostBreakdown struct {
	TotalUSD   float64
	ByProvider map[cost.Provider]float64
}

func (b *CostBreakdown) add(p cost.Provider, usd float64) {
	if b.ByProvider == nil {
		b.ByProvider = map[cost.Provider]float64{}
	}
	b.TotalUSD += usd
	b.ByProvider[p] += usd
}

type CostDay struct {
	Day string
	CostBreakdown
}

type CostCollection struct {
	CollectionID string
	CostBreakdown
}

type CostItem struct {
	Provider cost.Provider
	Item     string
	Charges  int
	CostUSD  float64
}

type CostSummary struct {
	From        string
	To          string
	PriorUSD    float64
	Total       CostBreakdown
	Days        []CostDay
	Collections []CostCollection
	Items       []CostItem
}

func (s *Service) ChargeSink(ctx context.Context, collectionID string) func(cost.Charge) error {
	return s.db.ChargeSink(ctx, 0, collectionID, s.cfg.Now)
}

func (s *Service) Costs(ctx context.Context, from, to string) (CostSummary, error) {
	start, end, err := costRange(s.cfg.Now(), from, to)
	if err != nil {
		return CostSummary{}, err
	}
	out := CostSummary{From: start.Format(store.DayLayout), To: end.Format(store.DayLayout)}
	if out.PriorUSD, err = s.db.ChargedBefore(ctx, out.From); err != nil {
		return out, err
	}
	totals, err := s.db.ChargeTotals(ctx, store.ChargeFilter{From: out.From, To: out.To})
	if err != nil {
		return out, err
	}
	days := map[string]int{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		day := d.Format(store.DayLayout)
		days[day] = len(out.Days)
		out.Days = append(out.Days, CostDay{Day: day})
	}
	collections := map[string]int{}
	items := map[[2]string]int{}
	for _, t := range totals {
		out.Total.add(t.Provider, t.CostUSD)
		if i, ok := days[t.Day]; ok {
			out.Days[i].add(t.Provider, t.CostUSD)
		}
		i, ok := collections[t.CollectionID]
		if !ok {
			i = len(out.Collections)
			collections[t.CollectionID] = i
			out.Collections = append(out.Collections, CostCollection{CollectionID: t.CollectionID})
		}
		out.Collections[i].add(t.Provider, t.CostUSD)
		k := [2]string{string(t.Provider), t.Item}
		j, ok := items[k]
		if !ok {
			j = len(out.Items)
			items[k] = j
			out.Items = append(out.Items, CostItem{Provider: t.Provider, Item: t.Item})
		}
		out.Items[j].Charges += t.Charges
		out.Items[j].CostUSD += t.CostUSD
	}
	slices.SortStableFunc(out.Collections, func(a, b CostCollection) int { return cmp.Compare(b.TotalUSD, a.TotalUSD) })
	slices.SortStableFunc(out.Items, func(a, b CostItem) int { return cmp.Compare(b.CostUSD, a.CostUSD) })
	return out, nil
}

func costRange(now time.Time, from, to string) (time.Time, time.Time, error) {
	now = now.Local()
	y, m, d := now.Date()
	end := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	var err error
	if to != "" {
		if end, err = time.ParseInLocation(store.DayLayout, to, time.Local); err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("%w: to: %w", ErrCostRange, err)
		}
	}
	start := end.AddDate(0, 0, 1-DefaultCostDays)
	if from != "" {
		if start, err = time.ParseInLocation(store.DayLayout, from, time.Local); err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("%w: from: %w", ErrCostRange, err)
		}
	}
	if start.After(end) {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: from %s is after to %s", ErrCostRange, start.Format(store.DayLayout), end.Format(store.DayLayout))
	}
	if end.Sub(start) > MaxCostDays*24*time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: it may span at most %d days", ErrCostRange, MaxCostDays)
	}
	return start, end, nil
}
