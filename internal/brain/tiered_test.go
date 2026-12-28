package brain

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func brainResponse(content string) Response { return Response{Content: content} }

func TestTieredProviderRoutesByTier(t *testing.T) {
	tp := NewTieredProvider(
		NewMockProvider(
			brainResponse("default-answer"), brainResponse("default-answer"),
			brainResponse("default-answer"),
		),

		map[string]Provider{
			TierStrong: NewMockProvider(brainResponse("strong-answer"), brainResponse("strong-answer")),
			TierFast:   NewMockProvider(brainResponse("fast-answer")),
		},
	)
	cases := []struct {
		tier string
		want string
	}{
		{TierStrong, "strong-answer"},
		{TierFast, "fast-answer"},
		{"", "default-answer"},
		{TierLocal, "default-answer"}, // not configured -> default
		{"STRONG", "strong-answer"},   // normalized
		{"unknown-tier", "default-answer"},
	}
	for _, c := range cases {
		resp, err := tp.Complete(context.Background(), Request{Tier: c.tier})
		if err != nil {
			t.Fatalf("tier %q: %v", c.tier, err)
		}
		if resp.Content != c.want {
			t.Errorf("tier %q -> %q, want %q", c.tier, resp.Content, c.want)
		}
	}
}

func TestTieredProviderFallbackToDefault(t *testing.T) {
	errBoom := errors.New("boom")
	tp := &TieredProvider{
		Tiers:             map[string]Provider{TierFast: FailingProvider{Err: errBoom}},
		Default:           NewMockEcho("fallback-answer"),
		FallbackToDefault: true,
	}
	resp, err := tp.Complete(context.Background(), Request{Tier: TierFast})
	if err != nil || resp.Content != "fallback-answer" {
		t.Fatalf("fallback resp=%q err=%v, want fallback-answer", resp.Content, err)
	}

	tp.FallbackToDefault = false
	if _, err := tp.Complete(context.Background(), Request{Tier: TierFast}); err == nil {
		t.Fatal("expected error with FallbackToDefault=false")
	}
}

func TestTieredProviderNoProviderConfigured(t *testing.T) {
	tp := &TieredProvider{}
	if _, err := tp.Complete(context.Background(), Request{Tier: TierStrong}); err == nil {
		t.Fatal("expected error when no provider is configured")
	}
}

func TestTieredProviderNameIsDeterministicAndListsTiers(t *testing.T) {
	tp := NewTieredProvider(NewMockEcho("d"), map[string]Provider{
		TierStrong: NewMockEcho("s"),
		TierFast:   NewMockEcho("f"),
	})
	name := tp.Name()
	if name != tp.Name() {
		t.Fatalf("Name not deterministic: %q vs %q", name, tp.Name())
	}
	for _, want := range []string{"tiered[", "default=", "fast=", "strong="} {
		if !strings.Contains(name, want) {
			t.Errorf("Name %q missing %q", name, want)
		}
	}
	if strings.Index(name, "fast=") > strings.Index(name, "strong=") {
		t.Errorf("tier keys should be sorted in Name: %q", name)
	}
}
