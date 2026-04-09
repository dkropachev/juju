package verify

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/dkropachev/juju/pkg/domain"
	basetools "github.com/dkropachev/juju/pkg/tools"
)

const ToolName domain.ToolName = "verify"

type Input struct {
	TargetFile          string   `json:"target_file,omitempty"`
	VerificationTargets []string `json:"verification_targets,omitempty"`
	ArtifactHandles     []string `json:"artifact_handles,omitempty"`
	ExpectedStrings     []string `json:"expected_strings,omitempty"`
	ExpectedSymbols     []string `json:"expected_symbols,omitempty"`
}

type Runner func(ctx context.Context, input *Input) (*domain.CompositeResult, error)

type Tool struct {
	runner Runner
	stats  basetools.ToolStats
}

func New(runner Runner) *Tool { return &Tool{runner: runner} }

func (t *Tool) Name() domain.ToolName { return ToolName }

func (t *Tool) Description() string {
	return "Runs focused verification on target files, expected strings, expected symbols, verification targets, and artifact handles, returning structured pass/fail checks plus evidence."
}

func (t *Tool) Schema() *json.RawMessage {
	s := json.RawMessage(`{
  "type": "object",
  "properties": {
    "target_file": {"type": "string"},
    "verification_targets": {"type": "array", "items": {"type": "string"}},
    "artifact_handles": {"type": "array", "items": {"type": "string"}},
    "expected_strings": {"type": "array", "items": {"type": "string"}},
    "expected_symbols": {"type": "array", "items": {"type": "string"}}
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
	result, err := t.runner(ctx, &input)
	if err != nil {
		t.stats.Record(0, true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(err.Error()))
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		t.stats.Record(0, true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(err.Error()))
	}
	t.stats.Record(0, false, "")
	return domain.NewToolResult(call.Name, call.CallID, domain.NewTextToolOutput(string(data)))
}

func (t *Tool) Stats() string {
	return "Verify Tool Status\n" + t.stats.String()
}
