package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anish932-hash/agent-go/internal/brain"
	"github.com/anish932-hash/agent-go/internal/memory"
	"github.com/anish932-hash/agent-go/internal/security"
	"github.com/anish932-hash/agent-go/internal/tools"
	"github.com/anish932-hash/agent-go/internal/verify"
)

func TestRunIncludesRepoMapInTask(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "widget.go"),
		[]byte("package widget\n\ntype Widget struct{}\n\nfunc Spin() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	jail, err := security.NewJail(dir)
	if err != nil {
		t.Fatal(err)
	}
	mock := brain.NewMockProvider(brain.Response{Content: "done"})
	a := &Agent{
		Brain:           brain.NewGateway(mock),
		Tools:           tools.DefaultRegistry(),
		Jail:            jail,
		Memory:          memory.NewMemStore(),
		Verifier:        verify.NoopVerifier{},
		MaxIterations:   2,
		RepoMapMaxRunes: 2000,
	}
	res, err := a.Run(context.Background(), "spin the widget")
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalAnswer != "done" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if len(mock.Requests) != 1 || len(mock.Requests[0].Messages) == 0 {
		t.Fatalf("mock requests = %+v", mock.Requests)
	}
	content := mock.Requests[0].Messages[0].Content
	for _, want := range []string{"spin the widget", "Repository map", "widget.go", "func Spin"} {
		if !strings.Contains(content, want) {
			t.Errorf("task message missing %q:\n%s", want, content)
		}
	}
}

func TestRunWithoutRepoMapOmitsSection(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "widget.go"),
		[]byte("package widget\n\nfunc Spin() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	jail, err := security.NewJail(dir)
	if err != nil {
		t.Fatal(err)
	}
	mock := brain.NewMockProvider(brain.Response{Content: "done"})
	a := &Agent{
		Brain:         brain.NewGateway(mock),
		Tools:         tools.DefaultRegistry(),
		Jail:          jail,
		Memory:        memory.NewMemStore(),
		Verifier:      verify.NoopVerifier{},
		MaxIterations: 2,
		// RepoMapMaxRunes left 0 = disabled.
	}
	if _, err := a.Run(context.Background(), "spin"); err != nil {
		t.Fatal(err)
	}
	content := mock.Requests[0].Messages[0].Content
	if strings.Contains(content, "Repository map") {
		t.Errorf("repo map present despite disabled budget:\n%s", content)
	}
}
