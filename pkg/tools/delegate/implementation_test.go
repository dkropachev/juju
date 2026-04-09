package delegate

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestDelegateManagedMetadata(t *testing.T) {
	tool := NewInvestigateTool(nil)
	meta := tool.ManagedMetadata()
	if meta.SpecPath == "" || meta.Package == "" {
		t.Fatalf("unexpected metadata: %#v", meta)
	}
}

func TestDelegateExecuteMissingPrompt(t *testing.T) {
	tool := NewInvestigateTool(func(ctx context.Context, toolName domain.ToolName, prompt string) (*RunResult, error) {
		return &RunResult{}, nil
	})
	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      InvestigateToolName,
		Arguments: json.RawMessage(`{}`),
	})
	if !result.Output.IsError {
		t.Fatalf("expected error result: %#v", result)
	}
	if len(result.Output.Values) == 0 || result.Output.Values[0].Text == nil || !strings.Contains(*result.Output.Values[0].Text, "prompt is required") {
		t.Fatalf("unexpected output: %#v", result.Output)
	}
}
