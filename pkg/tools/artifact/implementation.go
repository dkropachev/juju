package artifact

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/dkropachev/juju/pkg/domain"
	basetools "github.com/dkropachev/juju/pkg/tools"
)

const ToolName domain.ToolName = "artifact"

type Input struct {
	Handle    string `json:"handle"`
	Mode      string `json:"mode,omitempty"`
	HeadLines *int   `json:"head_lines,omitempty"`
	TailLines *int   `json:"tail_lines,omitempty"`
}

type Reader func(ctx context.Context, input *Input) (domain.ToolOutput, error)

type Tool struct {
	reader Reader
	stats  basetools.ToolStats
}

func New(reader Reader) *Tool {
	return &Tool{reader: reader}
}

func (t *Tool) Name() domain.ToolName { return ToolName }

func (t *Tool) Description() string {
	return "Reads artifact handles produced by composite tools and returns compact summaries, metadata, or bounded slices without replaying raw large outputs."
}

func (t *Tool) Schema() *json.RawMessage {
	s := json.RawMessage(`{
  "type": "object",
  "properties": {
    "handle": {"type": "string"},
    "mode": {"type": "string", "enum": ["summary", "slice", "metadata"]},
    "head_lines": {"type": "integer", "nullable": true},
    "tail_lines": {"type": "integer", "nullable": true}
  },
  "required": ["handle"],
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
	out, err := t.reader(ctx, &input)
	if err != nil {
		t.stats.Record(0, true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(err.Error()))
	}
	t.stats.Record(0, out.IsError, "")
	return domain.NewToolResult(call.Name, call.CallID, out)
}

func (t *Tool) Stats() string {
	return "Artifact Tool Status\n" + t.stats.String()
}
