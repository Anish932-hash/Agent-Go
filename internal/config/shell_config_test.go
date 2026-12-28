package config

import "testing"

func TestShellDefaultsOff(t *testing.T) {
	cfg := Defaults()
	if cfg.ShellEnabled {
		t.Error("shell must be off by default")
	}
	if cfg.ShellTimeoutSeconds != 60 || cfg.ShellAuditPath == "" {
		t.Fatalf("unexpected shell defaults: %+v", cfg)
	}
	if cfg.RepoMapMaxRunes != 4000 {
		t.Fatalf("repo map default = %d, want 4000", cfg.RepoMapMaxRunes)
	}
}

func TestShellEnvOverrides(t *testing.T) {
	t.Setenv("AGENT_GO_SHELL_ENABLED", "true")
	t.Setenv("AGENT_GO_SHELL_ALLOWLIST", "make, echo")
	t.Setenv("AGENT_GO_SHELL_TIMEOUT_SECONDS", "30")
	t.Setenv("AGENT_GO_SHELL_AUDIT_PATH", "/tmp/audit.jsonl")
	t.Setenv("AGENT_GO_REPO_MAP_MAX_RUNES", "0")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ShellEnabled || cfg.ShellTimeoutSeconds != 30 || cfg.ShellAuditPath != "/tmp/audit.jsonl" {
		t.Fatalf("shell env not applied: %+v", cfg)
	}
	if len(cfg.ShellAllowlist) != 2 || cfg.ShellAllowlist[0] != "make" || cfg.ShellAllowlist[1] != "echo" {
		t.Fatalf("allowlist = %v", cfg.ShellAllowlist)
	}
	if cfg.RepoMapMaxRunes != 0 {
		t.Fatalf("repo map env = %d, want 0 (disabled)", cfg.RepoMapMaxRunes)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestShellBadBoolEnvErrors(t *testing.T) {
	t.Setenv("AGENT_GO_SHELL_ENABLED", "maybe")
	if _, err := Load(""); err == nil {
		t.Error("invalid AGENT_GO_SHELL_ENABLED accepted")
	}
}

func TestValidateShellRules(t *testing.T) {
	cfg := Defaults()
	cfg.ShellEnabled = true
	cfg.ShellAuditPath = ""
	if err := cfg.Validate(); err == nil {
		t.Error("shell enabled without audit path accepted (audit is mandatory)")
	}

	cfg = Defaults()
	cfg.ShellAllowlist = []string{"/bin/sh"}
	if err := cfg.Validate(); err == nil {
		t.Error("allowlist entry with path accepted")
	}

	cfg = Defaults()
	cfg.ShellAllowlist = []string{"two words"}
	if err := cfg.Validate(); err == nil {
		t.Error("allowlist entry with whitespace accepted")
	}

	cfg = Defaults()
	cfg.ShellTimeoutSeconds = 601
	if err := cfg.Validate(); err == nil {
		t.Error("shell timeout over hard cap accepted")
	}

	cfg = Defaults()
	cfg.RepoMapMaxRunes = -1
	if err := cfg.Validate(); err == nil {
		t.Error("negative repo_map_max_runes accepted")
	}
}
