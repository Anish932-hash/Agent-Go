package main

import (
	"path/filepath"
	"testing"

	"github.com/anish932-hash/agent-go/internal/config"
	"github.com/anish932-hash/agent-go/internal/security"
)

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestBuildRegistryShellGating(t *testing.T) {
	cfg := config.Defaults()
	reg, err := buildRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if contains(reg.Names(), "run_command") {
		t.Fatalf("run_command registered while shell disabled: %v", reg.Names())
	}
	if !contains(reg.Names(), "write_file") {
		t.Fatalf("file tools missing from registry: %v", reg.Names())
	}

	cfg.ShellEnabled = true
	reg, err = buildRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(reg.Names(), "run_command") {
		t.Fatalf("run_command missing while shell enabled: %v", reg.Names())
	}
}

func TestOpenAuditLoggerPaths(t *testing.T) {
	jail, err := security.NewJail(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	if got := openAuditLogger(cfg, jail); got != nil {
		t.Fatalf("disabled shell must yield nil audit logger, got %+v", got)
	}

	cfg.ShellEnabled = true
	cfg.ShellAuditPath = ".agent-data/audit.jsonl"
	got := openAuditLogger(cfg, jail)
	if got == nil {
		t.Fatal("enabled shell must yield an audit logger")
	}
	if want := filepath.Join(jail.Root(), ".agent-data", "audit.jsonl"); got.Path != want {
		t.Fatalf("relative audit path = %q, want %q", got.Path, want)
	}

	cfg.ShellAuditPath = "/tmp/abs/audit.jsonl"
	if got := openAuditLogger(cfg, jail); got == nil || got.Path != "/tmp/abs/audit.jsonl" {
		t.Fatalf("absolute audit path = %+v", got)
	}
}

func TestLoadConfigShellEnv(t *testing.T) {
	t.Setenv("AGENT_GO_SHELL_ENABLED", "true")
	cfg, err := loadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ShellEnabled {
		t.Fatalf("AGENT_GO_SHELL_ENABLED not applied: %+v", cfg)
	}
	if cfg.ShellAuditPath == "" {
		t.Fatal("shell audit path default must be non-empty (mandatory audit)")
	}
}
