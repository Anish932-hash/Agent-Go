package main

import (
	"strings"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/config"
)

func openAICfg() config.Config {
	cfg := config.Defaults()
	cfg.Provider = "openai"
	cfg.Model = "main-model"
	cfg.BaseURL = "https://api.openai.com/v1"
	return cfg
}

// tierModel extracts the model from a Gateway(OpenAICompatibleProvider).
func tierModel(t *testing.T, p brain.Provider) (model, baseURL string) {
	t.Helper()
	gw, ok := p.(*brain.Gateway)
	if !ok {
		t.Fatalf("tier provider = %T, want *brain.Gateway", p)
	}
	if len(gw.Providers) != 1 {
		t.Fatalf("gateway providers = %d, want 1", len(gw.Providers))
	}
	oa, ok := gw.Providers[0].(*brain.OpenAICompatibleProvider)
	if !ok {
		t.Fatalf("inner provider = %T, want *brain.OpenAICompatibleProvider", gw.Providers[0])
	}
	return oa.Model, oa.BaseURL
}

func TestBuildOpenAIBrainSingle(t *testing.T) {
	p, err := buildOpenAIBrain(openAICfg())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.(*brain.Gateway); !ok {
		t.Fatalf("single mode provider = %T, want *brain.Gateway", p)
	}
	if model, _ := tierModel(t, p); model != "main-model" {
		t.Fatalf("single model = %q", model)
	}
}

func TestBuildOpenAIBrainPhased(t *testing.T) {
	cfg := openAICfg()
	cfg.RoutingMode = "phased"
	cfg.FastModel = "fast-m"
	cfg.StrongModel = "strong-m"
	p, err := buildOpenAIBrain(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tp, ok := p.(*brain.TieredProvider)
	if !ok {
		t.Fatalf("phased provider = %T, want *brain.TieredProvider", p)
	}
	if !tp.FallbackToDefault {
		t.Error("phased tiered provider should fall back to default on tier errors")
	}
	if model, _ := tierModel(t, tp.Tiers[brain.TierStrong]); model != "strong-m" {
		t.Fatalf("strong tier model = %q, want strong-m", model)
	}
	if model, _ := tierModel(t, tp.Tiers[brain.TierFast]); model != "fast-m" {
		t.Fatalf("fast tier model = %q, want fast-m", model)
	}
	if !strings.Contains(tp.Name(), "strong=") || !strings.Contains(tp.Name(), "fast=") {
		t.Fatalf("tiered name %q should list tiers", tp.Name())
	}
}

func TestBuildOpenAIBrainPhasedMissingModelsErrors(t *testing.T) {
	cfg := openAICfg()
	cfg.RoutingMode = "phased"
	cfg.Model = ""
	cfg.FastModel = ""
	cfg.StrongModel = ""
	if _, err := buildOpenAIBrain(cfg); err == nil {
		t.Fatal("phased build without any model succeeded, want error")
	}
}

func TestBuildOpenAIBrainLocal(t *testing.T) {
	cfg := openAICfg()
	cfg.RoutingMode = "local"
	cfg.LocalModel = "llama-x"
	cfg.LocalBaseURL = "http://localhost:11434/v1"
	p, err := buildOpenAIBrain(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tp, ok := p.(*brain.TieredProvider)
	if !ok {
		t.Fatalf("local provider = %T, want *brain.TieredProvider", p)
	}
	model, base := tierModel(t, tp.Tiers[brain.TierLocal])
	if model != "llama-x" || base != "http://localhost:11434/v1" {
		t.Fatalf("local tier = model %q base %q, want llama-x @ ollama", model, base)
	}
	if tp.Default == nil {
		t.Fatal("local mode must keep a hosted default for fallback")
	}
}

func TestCmdEvalRoutingPhasedMockPasses(t *testing.T) {
	resetEvalEnv(t)
	for _, k := range []string{"AGENT_GO_ROUTING_MODE", "AGENT_GO_FAST_MODEL", "AGENT_GO_STRONG_MODEL", "AGENT_GO_LOCAL_MODEL", "AGENT_GO_LOCAL_BASE_URL"} {
		t.Setenv(k, "")
	}
	if code := run([]string{"eval", "--provider", "mock", "--routing", "phased", "--filter", "create-text-file"}); code != 0 {
		t.Fatalf("eval phased mock exit = %d, want 0", code)
	}
}
