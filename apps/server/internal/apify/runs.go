package apify

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type RunSummary struct {
	ID            string    `json:"id"`
	ActID         string    `json:"actId"`
	Status        string    `json:"status"`
	StartedAt     time.Time `json:"startedAt"`
	FinishedAt    time.Time `json:"finishedAt"`
	UsageTotalUSD float64   `json:"usageTotalUsd"`
}

const runsPage = 1000

func (c *Client) Runs(ctx context.Context, since time.Time) ([]RunSummary, error) {
	var out []RunSummary
	for offset := 0; ; offset += runsPage {
		var envelope struct {
			Data struct {
				Items []RunSummary `json:"items"`
			} `json:"data"`
		}
		q := url.Values{"desc": {"1"}, "limit": {strconv.Itoa(runsPage)}, "offset": {strconv.Itoa(offset)}}
		if err := c.do(ctx, http.MethodGet, "/actor-runs?"+q.Encode(), nil, &envelope); err != nil {
			return nil, fmt.Errorf("list runs: %w", err)
		}
		for _, r := range envelope.Data.Items {
			if r.StartedAt.Before(since) {
				return out, nil
			}
			out = append(out, r)
		}
		if len(envelope.Data.Items) < runsPage {
			return out, nil
		}
	}
}

func (c *Client) ActorName(ctx context.Context, actID string) (string, error) {
	var envelope struct {
		Data struct {
			Username string `json:"username"`
			Name     string `json:"name"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/acts/"+url.PathEscape(actID), nil, &envelope); err != nil {
		return "", fmt.Errorf("get actor %s: %w", actID, err)
	}
	return envelope.Data.Username + "/" + envelope.Data.Name, nil
}
