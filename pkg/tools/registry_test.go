package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

type managedTestTool struct {
	name domain.ToolName
	meta ManagedToolMetadata
}

func (t *managedTestTool) Name() domain.ToolName { return t.name }
func (t *managedTestTool) Description() string   { return "test" }
func (t *managedTestTool) Schema() *json.RawMessage {
	return nil
}
func (t *managedTestTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{Name: t.name}
}
func (t *managedTestTool) Execute(ctx context.Context, call domain.ToolCallFull) domain.ToolResult {
	return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput("boom"))
}
func (t *managedTestTool) ManagedMetadata() ManagedToolMetadata { return t.meta }

func TestRegistryRegistersManagedMetadata(t *testing.T) {
	reg := NewRegistry()
	tool := &managedTestTool{
		name: "managed_test",
		meta: ManagedToolMetadata{
			Name:              "managed_test",
			Package:           "pkg/tools/managed_test",
			SpecPath:          "pkg/tools/managed_test/spec.md",
			SupportsDiagnosis: true,
			UnitTestPackages:  []string{"./pkg/tools/managed_test"},
			RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
			OwnedGlobs:        []string{"pkg/tools/managed_test/*.go", "pkg/tools/managed_test/*.md"},
		},
	}
	if err := reg.RegisterTool(tool); err != nil {
		t.Fatalf("RegisterTool: %v", err)
	}
	meta, ok := reg.GetManaged(tool.name)
	if !ok {
		t.Fatal("expected managed metadata")
	}
	if meta.SpecPath != tool.meta.SpecPath {
		t.Fatalf("unexpected metadata: %#v", meta)
	}
}

func TestRegistryRecordsManagedFailures(t *testing.T) {
	reg := NewRegistry()
	dir := t.TempDir()
	store, err := NewFailureStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg.SetFailureStore(store)

	tool := &managedTestTool{
		name: "managed_test",
		meta: ManagedToolMetadata{
			Name:              "managed_test",
			Package:           "pkg/tools/managed_test",
			SpecPath:          "pkg/tools/managed_test/spec.md",
			SupportsDiagnosis: true,
			UnitTestPackages:  []string{"./pkg/tools/managed_test"},
			RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
			OwnedGlobs:        []string{"pkg/tools/managed_test/*.go", "pkg/tools/managed_test/*.md"},
		},
	}
	if err := reg.RegisterTool(tool); err != nil {
		t.Fatalf("RegisterTool: %v", err)
	}

	args := json.RawMessage(`{"value":"x"}`)
	ctx := WithFailureContext(context.Background(), FailureContext{
		ConversationID: "conv-1",
		CWD:            "/tmp/repo",
		RepoRoot:       "/tmp/repo",
	})
	reg.Execute(ctx, domain.ToolCallFull{Name: tool.name, Arguments: args})

	records, err := store.List(FailureFilter{ToolNames: []domain.ToolName{tool.name}})
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	if records[0].ConversationID != "conv-1" || records[0].CWD != "/tmp/repo" {
		t.Fatalf("unexpected record: %#v", records[0])
	}
}

func TestManagedMetadataResolvedSpecPath(t *testing.T) {
	meta := ManagedToolMetadata{SpecPath: "pkg/tools/artifact/spec.md"}
	got := meta.ResolvedSpecPath("/repo")
	want := filepath.Join("/repo", "pkg", "tools", "artifact", "spec.md")
	if got != want {
		t.Fatalf("ResolvedSpecPath = %q, want %q", got, want)
	}
}
