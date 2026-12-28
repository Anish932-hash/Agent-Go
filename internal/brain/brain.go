// Package brain is the model gateway: the single seam between Agent-Go's
// cognition loop and any LLM provider.
//
// Everything above this package depends only on the Provider interface and
// the wire-neutral types below, so providers (hosted APIs, local servers,
// test mocks) can be swapped, chained with fallbacks, or added without
// touching the agent loop.
package brain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Role constants for Message.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Message is one turn in a conversation. ToolCallID links a tool result
// message back to the call that produced it.
type Message struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// ToolSpec describes a callable tool to the model. Parameters is a JSON
// Schema document (as raw JSON) describing the tool's arguments object.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolCall is a model-requested tool invocation. Arguments is raw JSON.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Request is a provider-neutral completion request.
type Request struct {
	System      string     `json:"system,omitempty"`
	Messages    []Message  `json:"messages"`
	Tools       []ToolSpec `json:"tools,omitempty"`
	Model       string     `json:"model,omitempty"`
	Temperature float64    `json:"temperature,omitempty"`
	MaxTokens   int        `json:"max_tokens,omitempty"`
	// Tier optionally tags this request for tier-aware providers
	// (see TieredProvider); empty means the provider's default route.
	Tier string `json:"tier,omitempty"`
}

// Response is a provider-neutral completion response. A response is either
// final content (possibly with tool calls alongside) — the agent loop decides
// what to do with ToolCalls.
type Response struct {
	Content      string     `json:"content"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
	Model        string     `json:"model,omitempty"`
	FinishReason string     `json:"finish_reason,omitempty"`
	InputTokens  int        `json:"input_tokens,omitempty"`
	OutputTokens int        `json:"output_tokens,omitempty"`
}

// Provider is implemented by every model backend.
type Provider interface {
	Name() string
	Complete(ctx context.Context, req Request) (Response, error)
}

// ErrNoProvider is returned when a Gateway has no providers configured.
var ErrNoProvider = errors.New("brain: no providers configured")

// Gateway fans a request out to a primary provider with optional fallbacks,
// per-attempt timeouts, and bounded retries with backoff. It is the only
// retry/fallback logic in the system: providers themselves stay dumb.
type Gateway struct {
	Providers []Provider
	Timeout   time.Duration                    // per attempt; 0 = no extra timeout beyond ctx
	Retries   int                              // retries per provider on transient failure
	Backoff   time.Duration                    // base backoff, doubled per retry; 0 = 100ms
	OnAttempt func(provider string, err error) // optional observation hook
}

// NewGateway builds a Gateway with a single provider.
func NewGateway(p Provider) *Gateway {
	return &Gateway{Providers: []Provider{p}}
}

// Name implements Provider, so a Gateway can itself be used anywhere a
// Provider is expected (including nested gateways in tests).
func (g *Gateway) Name() string {
	if len(g.Providers) == 0 {
		return "gateway(empty)"
	}
	names := make([]string, len(g.Providers))
	for i, p := range g.Providers {
		names[i] = p.Name()
	}
	return "gateway(" + strings.Join(names, "+") + ")"
}

// Complete tries providers in order. A provider "succeeds" when it returns a
// response without error; tool calls are data, not errors, so they never
// trigger fallback.
func (g *Gateway) Complete(ctx context.Context, req Request) (Response, error) {
	if len(g.Providers) == 0 {
		return Response{}, ErrNoProvider
	}
	retries := g.Retries
	if retries < 0 {
		retries = 0
	}
	backoff := g.Backoff
	if backoff <= 0 {
		backoff = 100 * time.Millisecond
	}

	var lastErr error
	for _, p := range g.Providers {
		var resp Response
		var err error
		for attempt := 0; attempt <= retries; attempt++ {
			attemptCtx := ctx
			cancel := context.CancelFunc(func() {})
			if g.Timeout > 0 {
				attemptCtx, cancel = context.WithTimeout(ctx, g.Timeout)
			}
			resp, err = p.Complete(attemptCtx, req)
			cancel()
			if g.OnAttempt != nil {
				g.OnAttempt(p.Name(), err)
			}
			if err == nil {
				return resp, nil
			}
			lastErr = err
			if ctx.Err() != nil {
				return Response{}, ctx.Err()
			}
			if attempt < retries {
				select {
				case <-ctx.Done():
					return Response{}, ctx.Err()
				case <-time.After(backoff << attempt):
				}
			}
		}
	}
	return Response{}, fmt.Errorf("brain: all providers failed (%d): %w", len(g.Providers), lastErr)
}
