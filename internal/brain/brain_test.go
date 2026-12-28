package brain

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayFallbackToSecondProvider(t *testing.T) {
	gw := &Gateway{Providers: []Provider{
		FailingProvider{Err: errors.New("boom")},
		NewMockEcho("second provider answered"),
	}}
	resp, err := gw.Complete(context.Background(), Request{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "second provider answered" {
		t.Fatalf("content = %q", resp.Content)
	}
}

func TestGatewayNoProviders(t *testing.T) {
	gw := &Gateway{}
	if _, err := gw.Complete(context.Background(), Request{}); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("err = %v, want ErrNoProvider", err)
	}
}

func TestOpenAICompatibleParsesToolCall(t *testing.T) {
	var sawAuth, sawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		sawBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{
		  "model": "test-model",
		  "choices": [{
		    "finish_reason": "tool_calls",
		    "message": {
		      "content": "",
		      "tool_calls": [{
		        "id": "call_1", "type": "function",
		        "function": {"name": "write_file", "arguments": "{\"path\":\"a.txt\",\"content\":\"hi\"}"}
		      }]
		    }
		  }],
		  "usage": {"prompt_tokens": 11, "completion_tokens": 7}
		}`)
	}))
	defer srv.Close()

	p := NewOpenAICompatibleProvider(srv.URL, "test-key", "test-model")
	resp, err := p.Complete(context.Background(), Request{
		System: "sys",
		Messages: []Message{
			{Role: RoleUser, Content: "write a file"},
		},
		Tools: []ToolSpec{{
			Name:        "write_file",
			Description: "writes",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sawAuth != "Bearer test-key" {
		t.Errorf("authorization header = %q", sawAuth)
	}
	if !strings.Contains(sawBody, `"write_file"`) {
		t.Errorf("tool spec not sent: %s", sawBody)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "write_file" || resp.ToolCalls[0].ID != "call_1" {
		t.Fatalf("tool calls = %+v", resp.ToolCalls)
	}
	if resp.InputTokens != 11 || resp.OutputTokens != 7 || resp.Model != "test-model" {
		t.Fatalf("usage/model wrong: %+v", resp)
	}
}

func TestOpenAICompatibleHTTPErrorRedacts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"message":"bad key sk-secretsecretsecret"}}`)
	}))
	defer srv.Close()

	p := NewOpenAICompatibleProvider(srv.URL, "sk-secretsecretsecret", "m")
	_, err := p.Complete(context.Background(), Request{})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "sk-secretsecretsecret") {
		t.Errorf("secret leaked in error: %v", err)
	}
}
