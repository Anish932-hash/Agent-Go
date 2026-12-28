package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/anish932-hash/agent-go/internal/security"
)

// OpenAICompatibleProvider speaks the Chat Completions wire format used by
// OpenAI and by compatible servers (Ollama, LM Studio, vLLM, OpenRouter,
// ...), configured purely by BaseURL + APIKey + Model. That keeps Agent-Go
// model-independent without an SDK dependency.
type OpenAICompatibleProvider struct {
	BaseURL string // e.g. https://api.openai.com/v1 (no trailing slash needed)
	APIKey  string
	Model   string // default model when Request.Model is empty
	Client  *http.Client
}

// NewOpenAICompatibleProvider builds a provider with sane defaults.
func NewOpenAICompatibleProvider(baseURL, apiKey, model string) *OpenAICompatibleProvider {
	return &OpenAICompatibleProvider{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   model,
		Client:  &http.Client{Timeout: 10 * time.Minute},
	}
}

// Name implements Provider.
func (p *OpenAICompatibleProvider) Name() string { return "openai-compatible" }

type oaMessage struct {
	Role       string   `json:"role"`
	Content    string   `json:"content"`
	ToolCalls  []oaTool `json:"tool_calls,omitempty"`
	ToolCallID string   `json:"tool_call_id,omitempty"`
	Name       string   `json:"name,omitempty"`
}

type oaTool struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type oaRequest struct {
	Model       string       `json:"model"`
	Messages    []oaMessage  `json:"messages"`
	Tools       []oaWireTool `json:"tools,omitempty"`
	Temperature float64      `json:"temperature,omitempty"`
	MaxTokens   int          `json:"max_tokens,omitempty"`
}

type oaWireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type oaResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content   string   `json:"content"`
			ToolCalls []oaTool `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// Complete implements Provider.
func (p *OpenAICompatibleProvider) Complete(ctx context.Context, req Request) (Response, error) {
	model := req.Model
	if model == "" {
		model = p.Model
	}
	if model == "" {
		return Response{}, fmt.Errorf("brain: openai-compatible provider requires a model (set AGENT_GO_MODEL or config model)")
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}

	wire := oaRequest{Model: model, Temperature: req.Temperature, MaxTokens: req.MaxTokens}
	if req.System != "" {
		wire.Messages = append(wire.Messages, oaMessage{Role: RoleSystem, Content: req.System})
	}
	for _, m := range req.Messages {
		wire.Messages = append(wire.Messages, oaMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID})
	}
	for _, t := range req.Tools {
		var wt oaWireTool
		wt.Type = "function"
		wt.Function.Name = t.Name
		wt.Function.Description = t.Description
		wt.Function.Parameters = t.Parameters
		wire.Tools = append(wire.Tools, wt)
	}

	body, err := json.Marshal(wire)
	if err != nil {
		return Response{}, fmt.Errorf("brain: marshal request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Response{}, fmt.Errorf("brain: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.APIKey)
	}

	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return Response{}, fmt.Errorf("brain: openai-compatible call: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Response{}, fmt.Errorf("brain: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Response{}, fmt.Errorf("brain: openai-compatible HTTP %d: %s", resp.StatusCode, security.RedactSecrets(strings.TrimSpace(string(raw))))
	}
	var parsed oaResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Response{}, fmt.Errorf("brain: decode response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return Response{}, fmt.Errorf("brain: provider error (%s): %s", parsed.Error.Type, security.RedactSecrets(parsed.Error.Message))
	}
	if len(parsed.Choices) == 0 {
		return Response{}, fmt.Errorf("brain: openai-compatible response had no choices")
	}
	choice := parsed.Choices[0]
	out := Response{
		Content:      choice.Message.Content,
		FinishReason: choice.FinishReason,
		Model:        parsed.Model,
		InputTokens:  parsed.Usage.PromptTokens,
		OutputTokens: parsed.Usage.CompletionTokens,
	}
	for _, tc := range choice.Message.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: oaArguments(tc.Function.Arguments),
		})
	}
	return out, nil
}

// oaArguments normalizes the wire arguments field: OpenAI-compatible
// APIs send it as a JSON string containing the arguments object (e.g.
// "{\"path\":\"a.txt\"}"), while the agent loop expects the object
// itself. Servers that (non-standardly) send a raw object are passed
// through unchanged.
func oaArguments(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return raw // raw object form: pass through
	}
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return json.RawMessage(s)
}
