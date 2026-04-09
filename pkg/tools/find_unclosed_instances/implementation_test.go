package find_unclosed_instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestFindUnclosedManagedMetadata(t *testing.T) {
	tool := New(nil)
	meta := tool.ManagedMetadata()
	if meta.SpecPath == "" || meta.Package == "" {
		t.Fatalf("unexpected metadata: %#v", meta)
	}
}

func TestFindUnclosedRequiresClassName(t *testing.T) {
	tool := New(func(ctx context.Context, className string) (*domain.CompositeResult, error) {
		return &domain.CompositeResult{}, nil
	})
	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      ToolName,
		Arguments: json.RawMessage(`{}`),
	})
	if !result.Output.IsError {
		t.Fatalf("expected error result: %#v", result)
	}
	if len(result.Output.Values) == 0 || result.Output.Values[0].Text == nil || !strings.Contains(*result.Output.Values[0].Text, "class_name is required") {
		t.Fatalf("unexpected output: %#v", result.Output)
	}
}
