package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsAndMissingFile(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "does-not-exist.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxIterations != 8 || cfg.Provider != "mock" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("AGENT_GO_PROVIDER", "openai")
	t.Setenv("AGENT_GO_MODEL", "gpt-test")
	t.Setenv("AGENT_GO_MAX_ITERATIONS", "3")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "openai" || cfg.Model != "gpt-test" || cfg.MaxIterations != 3 {
		t.Fatalf("env overrides not applied: %+v", cfg)
	}
}

func TestLoadMalformedJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(p, []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Error("expected parse error")
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	cfg := Defaults()
	cfg.Provider = "carrier-pigeon"
	if err := cfg.Validate(); err == nil {
		t.Error("unknown provider accepted")
	}
	cfg = Defaults()
	cfg.MaxIterations = 0
	if err := cfg.Validate(); err == nil {
		t.Error("max_iterations=0 accepted")
	}
}
