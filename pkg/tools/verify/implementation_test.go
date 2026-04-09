package verify

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestVerifyManagedMetadata(t *testing.T) {
	tool := New(nil)
	meta := tool.ManagedMetadata()
	if meta.SpecPath == "" || meta.Package == "" {
		t.Fatalf("unexpected metadata: %#v", meta)
	}
}

func TestVerifyExecuteInvalidInput(t *testing.T) {
	tool := New(func(ctx context.Context, input *Input) (*domain.CompositeResult, error) {
		return &domain.CompositeResult{}, nil
	})
	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      ToolName,
		Arguments: json.RawMessage(`{"target_file":1}`),
	})
	if !result.Output.IsError {
		t.Fatalf("expected error result: %#v", result)
	}
	if len(result.Output.Values) == 0 || result.Output.Values[0].Text == nil || !strings.Contains(*result.Output.Values[0].Text, "invalid input") {
		t.Fatalf("unexpected output: %#v", result.Output)
	}
}
