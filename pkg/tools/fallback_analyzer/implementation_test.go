package fallbackanalyzer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestFallbackAnalyzerManagedMetadata(t *testing.T) {
	tool := New(nil)
	meta := tool.ManagedMetadata()
	if meta.SpecPath == "" || len(meta.UnitTestPackages) == 0 {
		t.Fatalf("unexpected metadata: %#v", meta)
	}
}

func TestFallbackAnalyzerExecuteInvalidInput(t *testing.T) {
	tool := New(func(ctx context.Context, input *Input) (domain.ToolOutput, error) {
		return domain.NewTextToolOutput("ok"), nil
	})
	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      ToolName,
		Arguments: json.RawMessage(`{"limit":"bad"}`),
	})
	if !result.Output.IsError {
		t.Fatalf("expected error result: %#v", result)
	}
	if len(result.Output.Values) == 0 || result.Output.Values[0].Text == nil || !strings.Contains(*result.Output.Values[0].Text, "invalid input") {
		t.Fatalf("unexpected output: %#v", result.Output)
	}
}
