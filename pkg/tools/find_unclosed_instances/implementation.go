package find_unclosed_instances

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/dkropachev/juju/pkg/domain"
	basetools "github.com/dkropachev/juju/pkg/tools"
)

const ToolName domain.ToolName = "find_unclosed_instances"

type Input struct {
	ClassName string `json:"class_name"`
}

type Runner func(ctx context.Context, className string) (*domain.CompositeResult, error)

type Tool struct {
	runner Runner
	stats  basetools.ToolStats
}

func New(runner Runner) *Tool {
	return &Tool{runner: runner}
}

func (t *Tool) Name() domain.ToolName { return ToolName }

func (t *Tool) Description() string {
	return "Finds likely locations where instances of a class are not closed properly, returning structured findings and artifact-backed evidence."
}

func (t *Tool) Schema() *json.RawMessage {
	s := json.RawMessage(`{
  "type": "object",
  "properties": {
    "class_name": {"type": "string"}
  },
  "required": ["class_name"],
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
	if input.ClassName == "" {
		err := "class_name is required"
		t.stats.Record(0, true, err)
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(err))
	}
	result, err := t.runner(ctx, input.ClassName)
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
	return "Find Unclosed Instances Tool Status\n" + t.stats.String()
}
