package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/provider"
	"github.com/dkropachev/juju/pkg/tools"
)

func (a *App) resolveFallback(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error) {
	if a == nil || !a.config.Fallback.Enabled || a.prov == nil {
		return nil, nil
	}
	convCtx := &domain.Context{}
	convCtx.AppendSystemMessage(fallbackSystemPrompt(req))
	convCtx.AppendUserMessage(fallbackUserPrompt(req))
	convCtx.ResponseFormat = fallbackDecisionResponseFormat()

	content, err := collectFallbackCompletion(ctx, a.prov, convCtx)
	if err != nil {
		if !isFallbackResponseFormatUnsupported(err) {
			return nil, err
		}
		convCtx.ResponseFormat = nil
		content, err = collectFallbackCompletion(ctx, a.prov, convCtx)
		if err != nil {
			return nil, err
		}
	}
	var decision domain.FallbackDecision
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &decision); err != nil {
		return nil, &fallbackDecodeError{Raw: content, Err: err}
	}
	if decision.Outcome == "" {
		decision.Outcome = domain.FallbackOutcomeNoop
	}
	return &decision, nil
}

func collectFallbackCompletion(ctx context.Context, prov interface {
	ChatStream(ctx context.Context, domainCtx *domain.Context) (<-chan provider.ChatCompletionMessage, <-chan error)
}, convCtx *domain.Context) (string, error) {
	msgCh, errCh := prov.ChatStream(ctx, convCtx)
	var b strings.Builder
	for msg := range msgCh {
		if msg.Content != "" {
			b.WriteString(msg.Content)
		}
	}
	if err := <-errCh; err != nil {
		return "", err
	}
	return b.String(), nil
}

func fallbackSystemPrompt(req domain.FallbackRequest) string {
	var b strings.Builder
	b.WriteString("You are Juju's explicit fallback engine.\n")
	b.WriteString("Return JSON only. Do not include markdown fences.\n")
	b.WriteString("Stay within the caller's permissions. Never escalate write privileges.\n")
	switch req.Layer {
	case domain.FallbackLayerRouter, domain.FallbackLayerAdapter:
		b.WriteString("Allowed outcomes: retry_same_layer, reroute, declare_missing_capability, stop, noop.\n")
		b.WriteString("If you choose retry_same_layer or reroute, include tool_name=\"tool_proxy\" and arguments as a JSON object suitable for tool_proxy.\n")
	case domain.FallbackLayerTool:
		b.WriteString("Allowed outcomes: retry_same_layer, decompose, stop, noop.\n")
		b.WriteString("If you choose retry_same_layer or decompose, include prompt with the revised delegated prompt.\n")
	default:
		b.WriteString("Allowed outcomes: retry_same_layer, decompose, switch_tool, stop, noop.\n")
		b.WriteString("If you choose retry_same_layer or decompose, include guidance with concise next-step instructions for the agent.\n")
	}
	b.WriteString(`Use this JSON shape:
{"outcome":"...","summary":"short summary","guidance":"optional","tool_name":"optional","arguments":{...},"prompt":"optional","stop_reason":"optional"}`)
	return b.String()
}

func fallbackUserPrompt(req domain.FallbackRequest) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("layer=%s\n", req.Layer))
	b.WriteString(fmt.Sprintf("trigger=%s\n", req.Trigger))
	b.WriteString(fmt.Sprintf("attempt=%d\n", req.Attempt))
	if req.ToolName != "" {
		b.WriteString(fmt.Sprintf("tool_name=%s\n", req.ToolName))
	}
	b.WriteString(fmt.Sprintf("allow_write=%t\n", req.AllowWrite))
	if req.Prompt != "" {
		b.WriteString("prompt:\n")
		b.WriteString(req.Prompt)
		b.WriteString("\n")
	}
	if req.Context != "" {
		b.WriteString("context:\n")
		b.WriteString(req.Context)
		b.WriteString("\n")
	}
	return b.String()
}

func fallbackDecisionResponseFormat() *domain.ResponseFormat {
	schema := json.RawMessage(`{
  "type": "object",
  "properties": {
    "outcome": {"type": "string", "enum": ["retry_same_layer", "reroute", "decompose", "switch_tool", "declare_missing_capability", "stop", "noop", "error"]},
    "summary": {"type": "string"},
    "guidance": {"type": "string"},
    "tool_name": {"type": "string"},
    "arguments": {"type": "object"},
    "prompt": {"type": "string"},
    "stop_reason": {"type": "string"}
  },
  "required": ["outcome"],
  "additionalProperties": false
}`)
	return &domain.ResponseFormat{
		Type:   "json_schema",
		Schema: &schema,
	}
}

type fallbackDecodeError struct {
	Raw string
	Err error
}

func (e *fallbackDecodeError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("decode fallback decision: %v; raw=%q", e.Err, strings.TrimSpace(e.Raw))
}

func (a *App) emitFallbackAttempt(recorder *domain.SessionRecorder, attempt domain.FallbackAttempt, visible bool) {
	if recorder != nil {
		recorder.RecordFallbackAttempt(attempt)
	}
	if visible {
		a.handleResponse(domain.ChatResponse{
			FallbackAttempt: &domain.FallbackAttemptResponse{Attempt: attempt},
		})
	}
}

func (a *App) recordToolFallbackAttempts(recorder *domain.SessionRecorder, result domain.ToolResult, visible bool) {
	if a == nil || a.toolRegistry == nil {
		return
	}
	tool, ok := a.toolRegistry.Get(result.Name)
	if !ok {
		return
	}
	withFallback, ok := tool.(tools.FallbackAwareTool)
	if !ok {
		return
	}
	for _, attempt := range withFallback.FallbackAttempts(result) {
		a.emitFallbackAttempt(recorder, attempt, visible)
	}
}

func summarizeToolRecordsForFallback(records []domain.ToolCallRecord) string {
	var b strings.Builder
	for _, record := range records {
		text, _ := firstToolOutputText(record.Result.Output)
		b.WriteString(fmt.Sprintf("tool=%s\n", record.Call.Name))
		if text != "" {
			b.WriteString(text)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func firstToolOutputText(output domain.ToolOutput) (string, bool) {
	for _, value := range output.Values {
		if value.Text != nil {
			return *value.Text, true
		}
	}
	return "", false
}

func isFallbackResponseFormatUnsupported(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "response_format") ||
		strings.Contains(lower, "json_schema") ||
		strings.Contains(lower, "unsupported") ||
		strings.Contains(lower, "invalid schema")
}
