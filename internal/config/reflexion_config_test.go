package config

import "testing"

func TestReflexionParallelDefaults(t *testing.T) {
	cfg := Defaults()
	if cfg.ReflexionEnabled {
		t.Error("reflexion must be opt-in (disabled by default)")
	}
	if cfg.ReflexionMax != 1 {
		t.Fatalf("ReflexionMax default = %d, want 1", cfg.ReflexionMax)
	}
	if cfg.ParallelTools != 4 {
		t.Fatalf("ParallelTools default = %d, want 4", cfg.ParallelTools)
	}
}

func TestReflexionParallelEnvOverrides(t *testing.T) {
	t.Setenv("AGENT_GO_REFLEXION_ENABLED", "true")
	t.Setenv("AGENT_GO_REFLEXION_MAX", "3")
	t.Setenv("AGENT_GO_REFLEXION_REPAIR_ITERATIONS", "5")
	t.Setenv("AGENT_GO_PARALLEL_TOOLS", "2")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ReflexionEnabled || cfg.ReflexionMax != 3 || cfg.ReflexionRepairIterations != 5 || cfg.ParallelTools != 2 {
		t.Fatalf("env overrides not applied: %+v", cfg)
	}
}

func TestReflexionParallelValidation(t *testing.T) {
	cfg := Defaults()
	cfg.ReflexionMax = 6
	if err := cfg.Validate(); err == nil {
		t.Error("reflexion_max=6 accepted, want error")
	}
	cfg = Defaults()
	cfg.ReflexionMax = -1
	if err := cfg.Validate(); err == nil {
		t.Error("reflexion_max=-1 accepted, want error")
	}
	cfg = Defaults()
	cfg.ReflexionRepairIterations = 65
	if err := cfg.Validate(); err == nil {
		t.Error("reflexion_repair_iterations=65 accepted, want error")
	}
	cfg = Defaults()
	cfg.ParallelTools = 17
	if err := cfg.Validate(); err == nil {
		t.Error("parallel_tools=17 accepted, want error")
	}
	cfg = Defaults()
	cfg.ParallelTools = 0 // sequential is a legitimate choice
	if err := cfg.Validate(); err != nil {
		t.Errorf("parallel_tools=0 rejected: %v", err)
	}
}
