package brain

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrScriptExhausted is returned by MockProvider once its script runs out.
var ErrScriptExhausted = errors.New("brain: mock script exhausted")

// MockProvider is a deterministic, scripted Provider for tests and demos.
// It never touches the network and never invents capabilities: it returns
// exactly the responses it was given, in order.
type MockProvider struct {
	mu     sync.Mutex
	script []Response
	idx    int
	// Requests records every request for assertions/demos.
	Requests []Request
}

// NewMockProvider builds a MockProvider from a scripted response sequence.
func NewMockProvider(script ...Response) *MockProvider {
	return &MockProvider{script: script}
}

// NewMockEcho returns a MockProvider that answers once with a fixed final
// message (the zero-effort demo brain).
func NewMockEcho(answer string) *MockProvider {
	if answer == "" {
		answer = "mock provider: no task-specific script configured"
	}
	return NewMockProvider(Response{Content: answer, FinishReason: "stop"})
}

// Name implements Provider.
func (m *MockProvider) Name() string { return "mock" }

// Complete implements Provider.
func (m *MockProvider) Complete(_ context.Context, req Request) (Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Requests = append(m.Requests, req)
	if m.idx >= len(m.script) {
		return Response{}, fmt.Errorf("%w after %d calls", ErrScriptExhausted, m.idx)
	}
	resp := m.script[m.idx]
	m.idx++
	if resp.Model == "" {
		resp.Model = "mock"
	}
	return resp, nil
}

// FailingProvider always errors; used to exercise gateway fallback/retry.
type FailingProvider struct{ Err error }

// Name implements Provider.
func (f FailingProvider) Name() string { return "failing" }

// Complete implements Provider.
func (f FailingProvider) Complete(_ context.Context, _ Request) (Response, error) {
	if f.Err != nil {
		return Response{}, f.Err
	}
	return Response{}, errors.New("brain: failing provider")
}
