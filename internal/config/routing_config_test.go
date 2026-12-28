package config

import "testing"

func TestRoutingDefaultsSingle(t *testing.T) {
	cfg := Defaults()
	if cfg.NormalizedRouting() != "single" {
		t.Fatalf("default routing = %q, want single", cfg.NormalizedRouting())
	}
}

func TestRoutingEnvOverrides(t *testing.T) {
	t.Setenv("AGENT_GO_ROUTING_MODE", "phased")
	t.Setenv("AGENT_GO_FAST_MODEL", "fast-1")
	t.Setenv("AGENT_GO_STRONG_MODEL", "strong-1")
	t.Setenv("AGENT_GO_LOCAL_MODEL", "llama-x")
	t.Setenv("AGENT_GO_LOCAL_BASE_URL", "http://localhost:11434/v1")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NormalizedRouting() != "phased" || cfg.FastModel != "fast-1" ||
		cfg.StrongModel != "strong-1" || cfg.LocalModel != "llama-x" ||
		cfg.LocalBaseURL != "http://localhost:11434/v1" {
		t.Fatalf("routing env not applied: %+v", cfg)
	}
}

func TestRoutingValidation(t *testing.T) {
	cfg := Defaults()
	cfg.RoutingMode = "turbo"
	if err := cfg.Validate(); err == nil {
		t.Error("unknown routing_mode accepted")
	}

	// Phased + openai with no models anywhere: cannot build tier providers.
	cfg = Defaults()
	cfg.Provider = "openai"
	cfg.RoutingMode = "phased"
	cfg.Model = ""
	if err := cfg.Validate(); err == nil {
		t.Error("phased routing without any model accepted")
	}
	cfg.StrongModel = "s1" // fast still missing (Model empty)
	if err := cfg.Validate(); err == nil {
		t.Error("phased routing with strong but no fast/model accepted")
	}
	cfg.FastModel = "f1"
	if err := cfg.Validate(); err != nil {
		t.Errorf("phased routing with strong+fast models rejected: %v", err)
	}

	// Local + openai with no local/default model.
	cfg = Defaults()
	cfg.Provider = "openai"
	cfg.RoutingMode = "local"
	cfg.Model = ""
	if err := cfg.Validate(); err == nil {
		t.Error("local routing without local_model/model accepted")
	}
	cfg.LocalModel = "llama-x"
	if err := cfg.Validate(); err != nil {
		t.Errorf("local routing with local_model rejected: %v", err)
	}

	// Mock provider: routing modes are accepted (tiers are ignored by the
	// mock builder; tier selection is still exercised via eval scripts).
	cfg = Defaults()
	cfg.Provider = "mock"
	cfg.RoutingMode = "phased"
	cfg.Model = ""
	if err := cfg.Validate(); err != nil {
		t.Errorf("mock + phased rejected: %v", err)
	}
}
