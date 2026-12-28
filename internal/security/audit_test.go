package security

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditLoggerAppendsRedactedJSONL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "audit.jsonl")
	l := NewAuditLogger(path)
	if err := l.Log(AuditEntry{Tool: "run_command", Argv: []string{"go", "test", "-token=supersecretvalue"}, Allowed: true, ExitCode: 0}); err != nil {
		t.Fatal(err)
	}
	if err := l.Log(AuditEntry{Tool: "run_command", Argv: []string{"sh", "-c", "id"}, Allowed: false, DeniedReason: "not allowlisted"}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "supersecretvalue") {
		t.Errorf("secret leaked into audit log:\n%s", data)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 audit lines, got %d:\n%s", len(lines), data)
	}
	var first AuditEntry
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if !first.Allowed || first.Tool != "run_command" || first.Timestamp.IsZero() {
		t.Fatalf("first entry = %+v", first)
	}
	var second AuditEntry
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatal(err)
	}
	if second.Allowed || second.DeniedReason == "" {
		t.Fatalf("second entry = %+v", second)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("audit file perm = %v, want 0600", perm)
	}
}

func TestAuditLoggerUnconfiguredErrors(t *testing.T) {
	if err := NewAuditLogger("").Log(AuditEntry{}); err == nil {
		t.Error("empty-path logger succeeded")
	}
	var nilLogger *AuditLogger
	if err := nilLogger.Log(AuditEntry{}); err == nil {
		t.Error("nil logger succeeded")
	}
}

func TestRedactSecretsFlagForms(t *testing.T) {
	in := "run --token=supersecretvalue --password hunter2 -api-key abc123def"
	out := RedactSecrets(in)
	for _, secret := range []string{"supersecretvalue", "hunter2", "abc123def"} {
		if strings.Contains(out, secret) {
			t.Errorf("secret %q leaked in %q", secret, out)
		}
	}
}
