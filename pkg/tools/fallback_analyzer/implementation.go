package fallbackanalyzer

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/dkropachev/juju/pkg/domain"
	basetools "github.com/dkropachev/juju/pkg/tools"
)

const ToolName domain.ToolName = "analyze_tool_proxy_failures"

type Input struct {
	Scope      string  `json:"scope,omitempty"`
	ScopeValue *string `json:"scope_value,omitempty"`
	Limit      *int    `json:"limit,omitempty"`
	Status     *string `json:"status,omitempty"`
	Area       *string `json:"area,omitempty"`
	Layer      *string `json:"layer,omitempty"`
	Trigger    *string `json:"trigger,omitempty"`
	Outcome    *string `json:"outcome,omitempty"`
}

type Runner func(ctx context.Context, input *Input) (domain.ToolOutput, error)

type Tool struct {
	runner Runner
	stats  basetools.ToolStats
}

func New(runner Runner) *Tool {
	return &Tool{runner: runner}
}

func (t *Tool) Name() domain.ToolName { return ToolName }

func (t *Tool) Description() string {
	return "Analyzes persisted tool_proxy failures and fallback attempts, groups recurring issues, and recommends fixes for capability definitions, routing, adapters, prompts, or missing tools."
}

func (t *Tool) Schema() *json.RawMessage {
	s := json.RawMessage(`{
  "type": "object",
  "properties": {
    "scope": {"type": "string", "enum": ["session", "repo", "global"]},
    "scope_value": {"type": "string"},
    "limit": {"type": "integer", "minimum": 1},
    "status": {"type": "string"},
    "area": {"type": "string"},
    "layer": {"type": "string"},
    "trigger": {"type": "string"},
    "outcome": {"type": "string"}
  },
  "additionalProperties": false
}`)
	return &s
}

func (t *Tool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{Name: t.Name(), Description: t.Description(), InputSchema: t.Schema()}
}

func (t *Tool) Execute(ctx context.Context, call domain.ToolCallFull) domain.ToolResult {
	var input Input
	if err := json.Unmarshal(call.Arguments, &input); err != nil {
		t.stats.Record(0, true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(fmt.Sprintf("invalid input: %v", err)))
	}
	out, err := t.runner(ctx, &input)
	if err != nil {
		t.stats.Record(0, true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(err.Error()))
	}
	t.stats.Record(0, out.IsError, "")
	return domain.NewToolResult(call.Name, call.CallID, out)
}

func (t *Tool) Stats() string {
	return "Fallback Analyzer Tool Status\n" + t.stats.String()
}
