package brain

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Routing tier names. Callers (the agent loop) tag each Request with a tier;
// providers that do not implement tiering simply ignore the field.
const (
	// TierStrong is the high-quality tier (planning, error recovery).
	TierStrong = "strong"
	// TierFast is the cheap/quick tier (routine continuations).
	TierFast = "fast"
	// TierLocal is the local-model profile tier (e.g. Ollama-style
	// OpenAI-compatible endpoint on the user's machine).
	TierLocal = "local"
)

// NormalizeTier canonicalizes a tier name (trim + lowercase; "" stays "").
func NormalizeTier(t string) string { return strings.ToLower(strings.TrimSpace(t)) }

// TieredProvider routes each request to the provider configured for
// Request.Tier, falling back to Default when the tier is empty or has no
// provider. With FallbackToDefault, a tier provider error is retried once
// against Default (each tier provider is usually itself a Gateway with its
// own retries, so total attempts stay bounded and visible in configuration).
//
// TieredProvider exists so the agent loop can spend strong models where
// they matter and fast/local models elsewhere without the loop knowing or
// caring which concrete providers sit behind each tier (ADR-013).
type TieredProvider struct {
	// Tiers maps normalized tier names to providers.
	Tiers map[string]Provider
	// Default handles untiered/unknown-tier requests and (optionally)
	// tier-provider failures.
	Default           Provider
	FallbackToDefault bool
}

// NewTieredProvider builds a TieredProvider, normalizing tier keys.
func NewTieredProvider(def Provider, tiers map[string]Provider) *TieredProvider {
	normalized := make(map[string]Provider, len(tiers))
	for k, v := range tiers {
		normalized[NormalizeTier(k)] = v
	}
	return &TieredProvider{Tiers: normalized, Default: def}
}

// Name implements Provider. Tier keys are sorted for determinism.
func (t *TieredProvider) Name() string {
	keys := make([]string, 0, len(t.Tiers))
	for k := range t.Tiers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)+1)
	if t.Default != nil {
		parts = append(parts, "default="+t.Default.Name())
	}
	for _, k := range keys {
		parts = append(parts, k+"="+t.Tiers[k].Name())
	}
	return "tiered[" + strings.Join(parts, ",") + "]"
}

func (t *TieredProvider) pick(tier string) (Provider, bool) {
	tier = NormalizeTier(tier)
	if tier != "" {
		if p, ok := t.Tiers[tier]; ok && p != nil {
			return p, true
		}
	}
	return t.Default, false
}

// Complete implements Provider.
func (t *TieredProvider) Complete(ctx context.Context, req Request) (Response, error) {
	p, fromTier := t.pick(req.Tier)
	if p == nil {
		return Response{}, fmt.Errorf("%w: tier %q has no provider and no default is configured", ErrNoProvider, NormalizeTier(req.Tier))
	}
	resp, err := p.Complete(ctx, req)
	if err == nil {
		return resp, nil
	}
	if fromTier && t.FallbackToDefault && t.Default != nil {
		resp2, err2 := t.Default.Complete(ctx, req)
		if err2 == nil {
			return resp2, nil
		}
		return Response{}, fmt.Errorf("brain: tier %q provider failed: %v; default provider also failed: %w", NormalizeTier(req.Tier), err, err2)
	}
	return resp, err
}
