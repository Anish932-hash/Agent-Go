package brain

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Phase 6 live-mode plumbing coverage: the OpenAI-compatible provider
// against a local stub server (httptest). These tests prove the wire
// format, auth header, usage parsing, and error handling — they say
// nothing about any real model's quality, and must not be cited as
// live-model results.
func TestOpenAIProviderRoundTrip(t *testing.T) {
	var mu sync.Mutex
	var gotPath, gotAuth string
	var gotReq oaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.Unmarshal(body, &gotReq)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"stub-model-1","choices":[{"message":{"content":"hi","tool_calls":[{"id":"c1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"a.txt\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":7}}`)
	}))
	defer srv.Close()

	p := NewOpenAICompatibleProvider(srv.URL+"/v1", "test-key-123", "configured-model")
	resp, err := p.Complete(context.Background(), Request{
		System:      "sys",
		Messages:    []Message{{Role: RoleUser, Content: "do it"}},
		Tools:       []ToolSpec{{Name: "write_file", Description: "write", Parameters: json.RawMessage(`{"type":"object"}`)}},
		Temperature: 0.2,
		Tier:        TierStrong, // tier is routing metadata; must not leak into the wire request
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path = %q, want /v1/chat/completions", gotPath)
	}
	if gotAuth != "Bearer test-key-123" {
		t.Errorf("authorization = %q, want Bearer test-key-123", gotAuth)
	}
	if gotReq.Model != "configured-model" {
		t.Errorf("request model = %q, want configured-model", gotReq.Model)
	}
	if len(gotReq.Messages) != 2 || gotReq.Messages[0].Role != RoleSystem || gotReq.Messages[1].Content != "do it" {
		t.Errorf("request messages = %+v, want [system sys, user do it]", gotReq.Messages)
	}
	if len(gotReq.Tools) != 1 || gotReq.Tools[0].Function.Name != "write_file" {
		t.Errorf("request tools = %+v, want one write_file tool", gotReq.Tools)
	}
	if resp.Content != "hi" || resp.Model != "stub-model-1" {
		t.Errorf("resp content/model = %q/%q, want hi/stub-model-1", resp.Content, resp.Model)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "write_file" || resp.ToolCalls[0].ID != "c1" {
		t.Errorf("resp tool calls = %+v, want the write_file call", resp.ToolCalls)
	}
	// The stub sent arguments as a JSON string (the OpenAI wire format);
	// the provider must hand the loop the arguments OBJECT.
	if got := string(resp.ToolCalls[0].Arguments); got != `{"path":"a.txt"}` {
		t.Errorf("resp arguments = %q, want %q (unquoted object)", got, `{"path":"a.txt"}`)
	}
	if resp.InputTokens != 11 || resp.OutputTokens != 7 {
		t.Errorf("resp usage = %d/%d, want 11/7 (copied from provider, never estimated)", resp.InputTokens, resp.OutputTokens)
	}
}

func TestOpenAIProviderArgumentsAsObjectPassThrough(t *testing.T) {
	// Some compatible servers (non-standardly) send arguments as a raw
	// JSON object instead of a string; that form must survive intact.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"","tool_calls":[{"id":"c9","type":"function","function":{"name":"read_file","arguments":{"path":"x.txt"}}}]},"finish_reason":"tool_calls"}]}`)
	}))
	defer srv.Close()

	p := NewOpenAICompatibleProvider(srv.URL+"/v1", "k", "m")
	resp, err := p.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || string(resp.ToolCalls[0].Arguments) != `{"path":"x.txt"}` {
		t.Fatalf("tool calls = %+v, want raw object arguments preserved", resp.ToolCalls)
	}
}

func TestOpenAIProviderHTTPErrorRedactsSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"bad token=hunter2 rejected"}`)
	}))
	defer srv.Close()

	p := NewOpenAICompatibleProvider(srv.URL+"/v1", "k", "m")
	_, err := p.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}})
	if err == nil {
		t.Fatal("expected error on HTTP 500")
	}
	if !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("error = %q, want HTTP 500 mentioned", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error leaked a secret: %q", err)
	}
}

func TestOpenAIProviderErrorObjectAndEmptyChoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"error":{"message":"overloaded","type":"server_error"},"choices":[]}`)
	}))
	defer srv.Close()
	p := NewOpenAICompatibleProvider(srv.URL+"/v1", "k", "m")
	if _, err := p.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}}); err == nil || !strings.Contains(err.Error(), "overloaded") {
		t.Fatalf("want overloaded provider error, got %v", err)
	}

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[]}`)
	}))
	defer srv2.Close()
	p2 := NewOpenAICompatibleProvider(srv2.URL+"/v1", "k", "m")
	if _, err := p2.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}}); err == nil || !strings.Contains(err.Error(), "no choices") {
		t.Fatalf("want no-choices error, got %v", err)
	}
}

func TestOpenAIProviderRequiresModelWithoutCalling(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	p := NewOpenAICompatibleProvider(srv.URL+"/v1", "k", "")
	if _, err := p.Complete(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "x"}}}); err == nil {
		t.Fatal("expected error when no model is configured anywhere")
	}
	if hits.Load() != 0 {
		t.Fatalf("server hit %d times; missing-model must fail before any HTTP call", hits.Load())
	}
}

func TestOpenAIProviderContextTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"late"}}]}`)
	}))
	defer srv.Close()

	p := NewOpenAICompatibleProvider(srv.URL+"/v1", "k", "m")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := p.Complete(ctx, Request{Messages: []Message{{Role: RoleUser, Content: "x"}}}); err == nil {
		t.Fatal("expected context timeout error")
	}
}
