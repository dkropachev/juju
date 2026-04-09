package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

// Config holds the provider configuration.
type Config struct {
	// APIKey is the authentication key.
	APIKey string
	// BaseURL is the API base URL (e.g., "https://api.openai.com/v1").
	BaseURL string
	// ModelID is the model to use.
	ModelID string
	// Headers are additional HTTP headers to include.
	Headers map[string]string
}

// ChatCompletionProvider handles communication with an OpenAI-compatible API.
type ChatCompletionProvider struct {
	config Config
	client *http.Client
}

// NewChatCompletionProvider creates a new chat completion provider.
func NewChatCompletionProvider(config Config) *ChatCompletionProvider {
	// Use a transport tuned for streaming SSE:
	// - Persistent connections (keep-alive) to avoid TCP+TLS handshake per request
	// - Larger read buffer to reduce syscalls on streaming data
	// - Disable response-body buffering compression so we get raw SSE bytes immediately
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        10,
		MaxIdleConnsPerHost: 5,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		// WriteBufferSize/ReadBufferSize default to 4KB; leave as-is.
		// DisableCompression ensures the server sends raw SSE text
		// rather than gzip-compressed chunks that must be fully received
		// before the decompressor can emit partial lines.
		DisableCompression: true,
	}

	return &ChatCompletionProvider{
		config: config,
		client: &http.Client{
			Transport: transport,
			// No overall timeout — streaming responses can last minutes.
			// Per-request cancellation is handled via context.
		},
	}
}

// SetModel updates the model ID at runtime.
func (p *ChatCompletionProvider) SetModel(modelID string) {
	p.config.ModelID = modelID
}

func (p *ChatCompletionProvider) CloneWithModel(modelID string) *ChatCompletionProvider {
	if p == nil {
		return nil
	}
	cfg := p.config
	cfg.ModelID = modelID
	return NewChatCompletionProvider(cfg)
}

func (p *ChatCompletionProvider) Config() Config {
	if p == nil {
		return Config{}
	}
	return p.config
}

// ChatCompletionMessage represents a parsed streaming/non-streaming response message.
type ChatCompletionMessage struct {
	Content          string
	ToolCalls        []domain.ToolCallFull
	ToolCallParts    []domain.ToolCallPart
	FinishReason     *domain.FinishReason
	Usage            *domain.Usage
	ReasoningDetails []domain.ReasoningDetail
}

// openAIRequest is the request format for OpenAI-compatible APIs.
type openAIRequest struct {
	Model               string                `json:"model"`
	Messages            []openAIMessage       `json:"messages"`
	Tools               []openAITool          `json:"tools,omitempty"`
	ToolChoice          interface{}           `json:"tool_choice,omitempty"`
	ParallelToolCalls   *bool                 `json:"parallel_tool_calls,omitempty"`
	Stream              bool                  `json:"stream"`
	StreamOptions       *streamOptions        `json:"stream_options,omitempty"`
	Temperature         *float32              `json:"temperature,omitempty"`
	MaxCompletionTokens *int                  `json:"max_completion_tokens,omitempty"`
	ResponseFormat      *openAIResponseFormat `json:"response_format,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIResponseFormat struct {
	Type       string                `json:"type"`
	JSONSchema *openAIJSONSchemaSpec `json:"json_schema,omitempty"`
}

type openAIJSONSchemaSpec struct {
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict,omitempty"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    interface{}      `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	Name       string           `json:"name,omitempty"`
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Parameters  *json.RawMessage `json:"parameters,omitempty"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIFunctionCall `json:"function"`
}

type openAIFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// SSE streaming response types
type openAIStreamResponse struct {
	ID      string               `json:"id"`
	Choices []openAIStreamChoice `json:"choices"`
	Usage   *openAIUsage         `json:"usage,omitempty"`
}

type openAIStreamChoice struct {
	Delta        openAIDelta `json:"delta"`
	FinishReason *string     `json:"finish_reason,omitempty"`
}

type openAIDelta struct {
	Role      string                `json:"role,omitempty"`
	Content   *string               `json:"content,omitempty"`
	ToolCalls []openAIDeltaToolCall `json:"tool_calls,omitempty"`
}

type openAIDeltaToolCall struct {
	Index    int                 `json:"index"`
	ID       string              `json:"id,omitempty"`
	Type     string              `json:"type,omitempty"`
	Function openAIDeltaFunction `json:"function"`
}

type openAIDeltaFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatStream sends a chat completion request and returns a channel of streaming messages.
func (p *ChatCompletionProvider) ChatStream(ctx context.Context, domainCtx *domain.Context) (<-chan ChatCompletionMessage, <-chan error) {
	msgCh := make(chan ChatCompletionMessage, 64)
	errCh := make(chan error, 1)

	go func() {
		defer close(msgCh)
		defer close(errCh)

		if err := p.doStreamChat(ctx, domainCtx, msgCh); err != nil {
			errCh <- err
		}
	}()

	return msgCh, errCh
}

func (p *ChatCompletionProvider) doStreamChat(ctx context.Context, domainCtx *domain.Context, msgCh chan<- ChatCompletionMessage) error {
	defer func() {
		if ctx.Err() != nil {
			p.client.CloseIdleConnections()
		}
	}()

	req := p.buildRequest(domainCtx)
	req.Stream = true
	req.StreamOptions = &streamOptions{IncludeUsage: true}

	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", p.config.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("User-Agent", "Juju")
	httpReq.Header.Set("X-Title", "juju")
	httpReq.Header.Set("HTTP-Referer", "https://jujucode.dev")
	httpReq.Header.Set("Connection", "keep-alive")

	if p.config.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.config.APIKey)
	}
	for k, v := range p.config.Headers {
		httpReq.Header.Set(k, v)
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(bodyBytes))
	}

	return p.parseSSEStream(resp.Body, msgCh)
}

func (p *ChatCompletionProvider) parseSSEStream(reader io.Reader, msgCh chan<- ChatCompletionMessage) error {
	// Use bufio.Reader (not Scanner) for immediate byte-level access.
	// Scanner waits for a full \n-terminated line before returning, which adds
	// latency when the server sends partial SSE frames or when multiple events
	// arrive in one TCP segment. bufio.Reader.ReadLine/ReadBytes returns as
	// soon as a delimiter is found in the already-buffered data.
	br := bufio.NewReaderSize(reader, 32*1024) // 32KB buffer for large SSE events

	// Track tool call parts being assembled
	toolCallBuilders := make(map[int]*toolCallBuilder)

	for {
		// ReadBytes('\n') returns immediately when \n is found in buffer,
		// unlike Scanner which may over-buffer.
		lineBytes, err := br.ReadBytes('\n')
		if len(lineBytes) > 0 {
			line := strings.TrimRight(string(lineBytes), "\r\n")

			if !strings.HasPrefix(line, "data: ") {
				continue
			}

			data := strings.TrimPrefix(line, "data: ")
			if data == "[DONE]" {
				// Flush any pending tool calls in index order
				if len(toolCallBuilders) > 0 {
					msg := ChatCompletionMessage{}
					indices := make([]int, 0, len(toolCallBuilders))
					for idx := range toolCallBuilders {
						indices = append(indices, idx)
					}
					sort.Ints(indices)
					for _, idx := range indices {
						msg.ToolCalls = append(msg.ToolCalls, toolCallBuilders[idx].build())
					}
					msgCh <- msg
				}
				break
			}

			var streamResp openAIStreamResponse
			if err := json.Unmarshal([]byte(data), &streamResp); err != nil {
				continue // Skip malformed SSE events
			}

			if streamResp.Usage != nil {
				msgCh <- ChatCompletionMessage{
					Usage: &domain.Usage{
						PromptTokens:     domain.NewActualTokenCount(streamResp.Usage.PromptTokens),
						CompletionTokens: domain.NewActualTokenCount(streamResp.Usage.CompletionTokens),
						TotalTokens:      domain.NewActualTokenCount(streamResp.Usage.TotalTokens),
					},
				}
			}

			for _, choice := range streamResp.Choices {
				msg := ChatCompletionMessage{}

				// Content delta
				if choice.Delta.Content != nil {
					msg.Content = *choice.Delta.Content
				}

				// Tool call deltas
				for _, tc := range choice.Delta.ToolCalls {
					builder, exists := toolCallBuilders[tc.Index]
					if !exists {
						builder = &toolCallBuilder{}
						toolCallBuilders[tc.Index] = builder
					}
					if tc.ID != "" {
						builder.id = tc.ID
					}
					if tc.Function.Name != "" {
						builder.name = tc.Function.Name
					}
					builder.args.WriteString(tc.Function.Arguments)
				}

				// Finish reason
				if choice.FinishReason != nil {
					fr := domain.FinishReason(*choice.FinishReason)
					msg.FinishReason = &fr

					// If finish reason is tool_calls, flush tool builders in index order
					if fr == domain.FinishReasonToolCalls && len(toolCallBuilders) > 0 {
						// Sort by index to preserve the order the LLM specified
						indices := make([]int, 0, len(toolCallBuilders))
						for idx := range toolCallBuilders {
							indices = append(indices, idx)
						}
						sort.Ints(indices)
						for _, idx := range indices {
							msg.ToolCalls = append(msg.ToolCalls, toolCallBuilders[idx].build())
						}
						toolCallBuilders = make(map[int]*toolCallBuilder)
					}
				}

				if msg.Content != "" || msg.FinishReason != nil || len(msg.ToolCalls) > 0 {
					msgCh <- msg
				}
			}
		}

		if err != nil {
			if err == io.EOF {
				// Flush any remaining tool calls on EOF in index order
				if len(toolCallBuilders) > 0 {
					msg := ChatCompletionMessage{}
					indices := make([]int, 0, len(toolCallBuilders))
					for idx := range toolCallBuilders {
						indices = append(indices, idx)
					}
					sort.Ints(indices)
					for _, idx := range indices {
						msg.ToolCalls = append(msg.ToolCalls, toolCallBuilders[idx].build())
					}
					msgCh <- msg
				}
				return nil
			}
			return err
		}
	}

	return nil
}

type toolCallBuilder struct {
	id   string
	name string
	args strings.Builder
}

func (b *toolCallBuilder) build() domain.ToolCallFull {
	args := json.RawMessage(b.args.String())
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	return domain.ToolCallFull{
		Name:      domain.ToolName(b.name),
		CallID:    &b.id,
		Arguments: args,
	}
}

func (p *ChatCompletionProvider) buildRequest(domainCtx *domain.Context) openAIRequest {
	parallelToolCalls := true
	req := openAIRequest{
		Model:               p.config.ModelID,
		Temperature:         domainCtx.Temperature,
		MaxCompletionTokens: domainCtx.MaxTokens,
		ParallelToolCalls:   &parallelToolCalls,
	}

	// Convert messages
	for _, entry := range domainCtx.Messages {
		if entry.Text != nil {
			oaiMsg := openAIMessage{
				Role:    strings.ToLower(string(entry.Text.Role)),
				Content: entry.Text.Content,
			}
			// Include tool calls in assistant messages
			if entry.Text.Role == domain.RoleAssistant && len(entry.Text.ToolCalls) > 0 {
				for _, tc := range entry.Text.ToolCalls {
					callID := ""
					if tc.CallID != nil {
						callID = *tc.CallID
					}
					oaiMsg.ToolCalls = append(oaiMsg.ToolCalls, openAIToolCall{
						ID:   callID,
						Type: "function",
						Function: openAIFunctionCall{
							Name:      string(tc.Name),
							Arguments: string(tc.Arguments),
						},
					})
				}
			}
			req.Messages = append(req.Messages, oaiMsg)
		} else if entry.Tool != nil {
			toolMsg := openAIMessage{
				Role:       "tool",
				ToolCallID: "",
				Name:       string(entry.Tool.Name),
			}
			if entry.Tool.CallID != nil {
				toolMsg.ToolCallID = *entry.Tool.CallID
			}
			// Serialize tool output as content
			var contentParts []string
			for _, v := range entry.Tool.Output.Values {
				if v.Text != nil {
					contentParts = append(contentParts, *v.Text)
				}
			}
			toolMsg.Content = strings.Join(contentParts, "\n")
			req.Messages = append(req.Messages, toolMsg)
		}
	}

	// Convert tools
	for _, tool := range domainCtx.Tools {
		req.Tools = append(req.Tools, openAITool{
			Type: "function",
			Function: openAIFunction{
				Name:        string(tool.Name),
				Description: tool.Description,
				Parameters:  tool.InputSchema,
			},
		})
	}

	// Drop parallel_tool_calls if no tools (matching jujucode's MakeOpenAiCompat)
	if len(req.Tools) == 0 {
		req.ParallelToolCalls = nil
	}

	// Tool choice
	if domainCtx.ToolChoice != nil {
		switch *domainCtx.ToolChoice {
		case domain.ToolChoiceNone:
			req.ToolChoice = "none"
		case domain.ToolChoiceAuto:
			req.ToolChoice = "auto"
		case domain.ToolChoiceRequired:
			req.ToolChoice = "required"
		default:
			req.ToolChoice = map[string]interface{}{
				"type":     "function",
				"function": map[string]string{"name": string(*domainCtx.ToolChoice)},
			}
		}
	}

	if domainCtx.ResponseFormat != nil {
		switch strings.TrimSpace(strings.ToLower(domainCtx.ResponseFormat.Type)) {
		case "", "text":
		case "json_schema":
			if domainCtx.ResponseFormat.Schema != nil {
				req.ResponseFormat = &openAIResponseFormat{
					Type: "json_schema",
					JSONSchema: &openAIJSONSchemaSpec{
						Name:   "juju_response",
						Schema: json.RawMessage(append([]byte(nil), (*domainCtx.ResponseFormat.Schema)...)),
						Strict: true,
					},
				}
			}
		default:
			req.ResponseFormat = &openAIResponseFormat{Type: domainCtx.ResponseFormat.Type}
		}
	}

	return req
}
