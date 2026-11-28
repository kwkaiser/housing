package openrouter

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	sdk "github.com/OpenRouterTeam/go-sdk"
	"github.com/OpenRouterTeam/go-sdk/models/components"
	"github.com/OpenRouterTeam/go-sdk/models/operations"
	"github.com/OpenRouterTeam/go-sdk/optionalnullable"
	"github.com/OpenRouterTeam/go-sdk/retry"
	"github.com/hashicorp/go-retryablehttp"
	"golang.org/x/time/rate"

	"git.kwkaiser.io/kwkaiser/housing/internal/telemetry"
)

type Completer interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

type Request struct {
	Model           string
	System          string
	User            []Part
	Schema          *Schema
	Temperature     *float64
	ReasoningEffort string
	MaxTokens       int64
}

type Part struct {
	Text      string
	MediaType string
	Data      []byte
}

type Schema struct {
	Name   string
	Schema map[string]any
}

type Response struct {
	ID           string
	Model        string
	Content      string
	CostUSD      float64
	FinishReason string
	Usage        Usage
}

type Usage struct {
	PromptTokens     int64
	CompletionTokens int64
	ReasoningTokens  int64
	CachedTokens     int64
}

const DefaultMaxConcurrency = 8

var ErrEmptyResponse = errors.New("openrouter returned no content")

func (r Response) Text() (string, error) {
	if r.Content == "" {
		if r.FinishReason != "" {
			return "", fmt.Errorf("%w (finish reason %q)", ErrEmptyResponse, r.FinishReason)
		}
		return "", ErrEmptyResponse
	}
	return r.Content, nil
}

func TextPart(text string) Part {
	return Part{Text: text}
}

func ImagePart(mediaType string, data []byte) Part {
	return Part{MediaType: mediaType, Data: data}
}

type Client struct {
	sdk     *sdk.OpenRouter
	limiter *rate.Limiter
}

var _ Completer = (*Client)(nil)

type settings struct {
	serverURL      string
	retryMax       int
	retryWaitMin   time.Duration
	retryWaitMax   time.Duration
	perSecond      float64
	burst          int
	maxConcurrency int
}

type Option func(*settings)

func WithServerURL(url string) Option {
	return func(s *settings) { s.serverURL = url }
}

func WithRetries(max int, waitMin, waitMax time.Duration) Option {
	return func(s *settings) { s.retryMax, s.retryWaitMin, s.retryWaitMax = max, waitMin, waitMax }
}

func WithRateLimit(perSecond float64, burst int) Option {
	return func(s *settings) { s.perSecond, s.burst = perSecond, burst }
}

func WithMaxConcurrency(n int) Option {
	return func(s *settings) { s.maxConcurrency = n }
}

func NewClient(apiKey string, opts ...Option) *Client {
	s := settings{
		retryMax:       4,
		retryWaitMin:   time.Second,
		retryWaitMax:   30 * time.Second,
		perSecond:      4,
		burst:          4,
		maxConcurrency: DefaultMaxConcurrency,
	}
	for _, o := range opts {
		o(&s)
	}

	httpClient := retryablehttp.NewClient()
	httpClient.RetryMax = s.retryMax
	httpClient.RetryWaitMin = s.retryWaitMin
	httpClient.RetryWaitMax = s.retryWaitMax
	httpClient.HTTPClient.Timeout = 5 * time.Minute
	httpClient.HTTPClient.Transport = newAdaptiveTransport(bufferedTransport{next: telemetry.Transport(httpClient.HTTPClient.Transport)}, s.maxConcurrency)
	httpClient.CheckRetry = retryPolicy
	httpClient.Backoff = backoff
	httpClient.Logger = nil
	httpClient.ErrorHandler = retryablehttp.PassthroughErrorHandler

	sdkOpts := []sdk.SDKOption{
		sdk.WithSecurity(apiKey),
		sdk.WithXTitle("housing"),
		sdk.WithClient(httpClient.StandardClient()),
		sdk.WithRetryConfig(retry.Config{Strategy: "none"}),
	}
	if s.serverURL != "" {
		sdkOpts = append(sdkOpts, sdk.WithServerURL(s.serverURL))
	}

	limit := rate.Inf
	if s.perSecond > 0 {
		limit = rate.Limit(s.perSecond)
	}
	return &Client{
		sdk:     sdk.New(sdkOpts...),
		limiter: rate.NewLimiter(limit, max(s.burst, 1)),
	}
}

type bufferedTransport struct {
	next http.RoundTripper
}

func (t bufferedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

func (c *Client) Complete(ctx context.Context, req Request) (Response, error) {
	chat := components.ChatRequest{
		Model:    &req.Model,
		Messages: messages(req),
	}
	if req.Temperature != nil {
		chat.Temperature = optionalnullable.From(req.Temperature)
	}
	if req.ReasoningEffort != "" {
		effort := components.ChatRequestEffort(req.ReasoningEffort)
		chat.Reasoning = &components.ChatRequestReasoning{Effort: optionalnullable.From(&effort)}
	}
	if req.MaxTokens > 0 {
		chat.MaxTokens = optionalnullable.From(&req.MaxTokens)
	}
	if req.Schema != nil {
		strict := true
		format := components.CreateResponseFormatJSONSchema(components.ChatFormatJSONSchemaConfig{
			Type: components.ChatFormatJSONSchemaConfigTypeJSONSchema,
			JSONSchema: components.ChatJSONSchemaConfig{
				Name:   req.Schema.Name,
				Schema: req.Schema.Schema,
				Strict: optionalnullable.From(&strict),
			},
		})
		chat.ResponseFormat = &format
	}

	if err := c.limiter.Wait(ctx); err != nil {
		return Response{}, err
	}
	res, err := c.sdk.Chat.Send(ctx, chat, nil)
	if err != nil {
		return Response{}, fmt.Errorf("openrouter: %w", err)
	}
	return response(res)
}

func response(res *operations.SendChatCompletionRequestResponse) (Response, error) {
	if res == nil || res.ChatResult == nil {
		return Response{}, ErrEmptyResponse
	}
	return toResponse(*res.ChatResult), nil
}

func messages(req Request) []components.ChatMessages {
	var out []components.ChatMessages
	if req.System != "" {
		out = append(out, components.CreateChatMessagesSystem(components.ChatSystemMessage{
			Role:    components.ChatSystemMessageRoleSystem,
			Content: components.CreateChatSystemMessageContentStr(req.System),
		}))
	}
	items := make([]components.ChatContentItems, 0, len(req.User))
	for _, p := range req.User {
		if p.Data != nil {
			items = append(items, components.CreateChatContentItemsImageURL(components.ChatContentImage{
				Type: components.ChatContentImageTypeImageURL,
				ImageURL: components.ChatContentImageImageURL{
					URL: "data:" + p.MediaType + ";base64," + base64.StdEncoding.EncodeToString(p.Data),
				},
			}))
			continue
		}
		items = append(items, components.CreateChatContentItemsText(components.ChatContentText{
			Type: components.ChatContentTextTypeText,
			Text: p.Text,
		}))
	}
	return append(out, components.CreateChatMessagesUser(components.ChatUserMessage{
		Role:    components.ChatUserMessageRoleUser,
		Content: components.CreateChatUserMessageContentArrayOfChatContentItems(items),
	}))
}

func toResponse(r components.ChatResult) Response {
	out := Response{ID: r.ID, Model: r.Model}
	if u := r.Usage; u != nil {
		if cost, ok := u.Cost.GetOrZero(); ok {
			out.CostUSD = cost
		}
		out.Usage = Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens}
		if d, ok := u.PromptTokensDetails.GetOrZero(); ok && d.CachedTokens != nil {
			out.Usage.CachedTokens = *d.CachedTokens
		}
		if d, ok := u.CompletionTokensDetails.GetOrZero(); ok {
			if n, ok := d.ReasoningTokens.GetOrZero(); ok {
				out.Usage.ReasoningTokens = n
			}
		}
	}
	if len(r.Choices) == 0 {
		return out
	}
	if fr := r.Choices[0].FinishReason; fr != nil {
		out.FinishReason = string(*fr)
	}
	content, ok := r.Choices[0].Message.Content.GetOrZero()
	if !ok {
		return out
	}
	if content.Str != nil {
		out.Content = *content.Str
		return out
	}
	for _, item := range content.ArrayOfChatContentItems {
		if item.ChatContentText != nil {
			out.Content += item.ChatContentText.Text
		}
	}
	return out
}
