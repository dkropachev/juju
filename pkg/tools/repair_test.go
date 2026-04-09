package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

type repairManagedTool struct {
	name domain.ToolName
	meta ManagedToolMetadata
}

func (t *repairManagedTool) Name() domain.ToolName { return t.name }
func (t *repairManagedTool) Description() string   { return "repair test tool" }
func (t *repairManagedTool) Schema() *json.RawMessage {
	return nil
}
func (t *repairManagedTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{Name: t.name}
}
func (t *repairManagedTool) Execute(ctx context.Context, call domain.ToolCallFull) domain.ToolResult {
	return domain.NewToolResult(call.Name, call.CallID, domain.NewTextToolOutput("ok"))
}
func (t *repairManagedTool) ManagedMetadata() ManagedToolMetadata { return t.meta }

func TestExecuteRepairValidatedWorktree(t *testing.T) {
	repo := initRepairRepo(t)
	meta := ManagedToolMetadata{
		Name:              "sample_tool",
		Package:           "pkg/tools/sample",
		SpecPath:          "pkg/tools/sample/spec.md",
		SupportsDiagnosis: true,
		UnitTestPackages:  []string{"./pkg/tools/sample"},
		RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:        []string{"pkg/tools/sample/*.go", "pkg/tools/sample/*.md"},
	}
	reg := NewRegistry()
	if err := reg.RegisterTool(&repairManagedTool{name: "sample_tool", meta: meta}); err != nil {
		t.Fatalf("RegisterTool: %v", err)
	}
	store, err := NewRepairStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteRepair(context.Background(), reg, RepairRequest{
		ToolName:    "sample_tool",
		RepoRoot:    repo,
		RepairStore: store,
		Generator: func(ctx context.Context, prompt string) (*RepairProposal, error) {
			if !strings.Contains(prompt, "allowed repair globs") {
				t.Fatalf("expected repair prompt to include repair globs:\n%s", prompt)
			}
			return &RepairProposal{
				Summary: "fix failing value",
				Files: []RepairFile{{
					Path: "pkg/tools/sample/implementation.go",
					Content: `package sample

func Value() int { return 2 }
`,
				}},
			}, nil
		},
		Policy: RepairPolicy{
			RequireStructurePass: true,
			RequireChanges:       true,
		},
	})
	if err != nil {
		t.Fatalf("ExecuteRepair: %v", err)
	}
	if result.Attempt.Outcome != RepairOutcomeValidated {
		t.Fatalf("unexpected outcome: %#v", result.Attempt)
	}
	if result.Attempt.WorktreePath == "" {
		t.Fatalf("expected worktree path: %#v", result.Attempt)
	}
	if len(result.Attempt.ChangedFiles) != 1 || result.Attempt.ChangedFiles[0] != "pkg/tools/sample/implementation.go" {
		t.Fatalf("unexpected changed files: %#v", result.Attempt.ChangedFiles)
	}
	items, err := store.List(RepairFilter{ToolName: "sample_tool"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Outcome != RepairOutcomeValidated {
		t.Fatalf("unexpected repair store contents: %#v", items)
	}
	if len(items[0].TestRuns) == 0 {
		t.Fatalf("expected test runs to be persisted: %#v", items[0])
	}
}

func TestExecuteRepairRejectsOutOfBoundsPath(t *testing.T) {
	repo := initRepairRepo(t)
	meta := ManagedToolMetadata{
		Name:              "sample_tool",
		Package:           "pkg/tools/sample",
		SpecPath:          "pkg/tools/sample/spec.md",
		SupportsDiagnosis: true,
		UnitTestPackages:  []string{"./pkg/tools/sample"},
		RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:        []string{"pkg/tools/sample/*.go", "pkg/tools/sample/*.md"},
	}
	reg := NewRegistry()
	if err := reg.RegisterTool(&repairManagedTool{name: "sample_tool", meta: meta}); err != nil {
		t.Fatalf("RegisterTool: %v", err)
	}
	result, err := ExecuteRepair(context.Background(), reg, RepairRequest{
		ToolName: "sample_tool",
		RepoRoot: repo,
		Generator: func(ctx context.Context, prompt string) (*RepairProposal, error) {
			return &RepairProposal{
				Summary: "bad patch",
				Files: []RepairFile{{
					Path:    "pkg/cli/app.go",
					Content: "package cli\n",
				}},
			}, nil
		},
		Policy: RepairPolicy{RequireStructurePass: true},
	})
	if err == nil {
		t.Fatal("expected out-of-bounds repair to fail")
	}
	if result == nil || result.Attempt.Outcome != RepairOutcomeFailedApply {
		t.Fatalf("unexpected repair result: %#v", result)
	}
}

func TestExecuteRepairFailsWhenStructureBrokenAfterEdit(t *testing.T) {
	repo := initRepairRepo(t)
	meta := ManagedToolMetadata{
		Name:              "sample_tool",
		Package:           "pkg/tools/sample",
		SpecPath:          "pkg/tools/sample/spec.md",
		SupportsDiagnosis: true,
		UnitTestPackages:  []string{"./pkg/tools/sample"},
		RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:        []string{"pkg/tools/sample/*.go", "pkg/tools/sample/*.md"},
	}
	reg := NewRegistry()
	if err := reg.RegisterTool(&repairManagedTool{name: "sample_tool", meta: meta}); err != nil {
		t.Fatalf("RegisterTool: %v", err)
	}
	result, err := ExecuteRepair(context.Background(), reg, RepairRequest{
		ToolName: "sample_tool",
		RepoRoot: repo,
		Generator: func(ctx context.Context, prompt string) (*RepairProposal, error) {
			return &RepairProposal{
				Summary: "delete required spec",
				Files: []RepairFile{
					{Path: "pkg/tools/sample/implementation.go", Content: "package sample\n\nfunc Value() int { return 2 }\n"},
					{Path: "pkg/tools/sample/spec.md", Content: ""},
				},
			}, nil
		},
		Policy: RepairPolicy{RequireStructurePass: true},
	})
	if err == nil {
		t.Fatal("expected structure-broken repair to fail")
	}
	if result == nil || result.Attempt.Outcome != RepairOutcomeFailedStructure {
		t.Fatalf("unexpected repair result: %#v", result)
	}
}

func TestExecuteRepairFailsWhenTestsStillFail(t *testing.T) {
	repo := initRepairRepo(t)
	meta := ManagedToolMetadata{
		Name:              "sample_tool",
		Package:           "pkg/tools/sample",
		SpecPath:          "pkg/tools/sample/spec.md",
		SupportsDiagnosis: true,
		UnitTestPackages:  []string{"./pkg/tools/sample"},
		RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:        []string{"pkg/tools/sample/*.go", "pkg/tools/sample/*.md"},
	}
	reg := NewRegistry()
	if err := reg.RegisterTool(&repairManagedTool{name: "sample_tool", meta: meta}); err != nil {
		t.Fatalf("RegisterTool: %v", err)
	}
	result, err := ExecuteRepair(context.Background(), reg, RepairRequest{
		ToolName: "sample_tool",
		RepoRoot: repo,
		Generator: func(ctx context.Context, prompt string) (*RepairProposal, error) {
			return &RepairProposal{
				Summary: "keep wrong value",
				Files: []RepairFile{
					{Path: "pkg/tools/sample/implementation.go", Content: "package sample\n\nfunc Value() int { return 1 }\n"},
				},
			}, nil
		},
		Policy: RepairPolicy{RequireStructurePass: true},
	})
	if err == nil {
		t.Fatal("expected failing-tests repair to fail")
	}
	if result == nil || result.Attempt.Outcome != RepairOutcomeFailedTests {
		t.Fatalf("unexpected repair result: %#v", result)
	}
	if len(result.Attempt.TestRuns) == 0 {
		t.Fatalf("expected persisted test runs on failure: %#v", result.Attempt)
	}
}

func TestRepairStoreFiltersByFailureIDAndOutcome(t *testing.T) {
	store, err := NewRepairStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Record(RepairAttempt{ID: "repair-1", ToolName: "sample_tool", FailureIDs: []string{"failure-1"}, Outcome: RepairOutcomeValidated}); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(RepairAttempt{ID: "repair-2", ToolName: "sample_tool", FailureIDs: []string{"failure-2"}, Outcome: RepairOutcomeFailedTests}); err != nil {
		t.Fatal(err)
	}
	items, err := store.List(RepairFilter{ToolName: "sample_tool", FailureID: "failure-1", Outcome: RepairOutcomeValidated})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "repair-1" {
		t.Fatalf("unexpected filtered repairs: %#v", items)
	}
}

func TestDiagnoseManagedToolIncludesProgramAttemptsForToolProxy(t *testing.T) {
	root := t.TempDir()
	pkgDir := filepath.Join(root, "pkg", "tools", "tool_proxy")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"implementation.go":      "package tool_proxy\n",
		"implementation_test.go": "package tool_proxy\nimport \"testing\"\nfunc TestSmoke(t *testing.T) {}\n",
		"managed.go":             "package tool_proxy\n",
		"spec.md":                "# tool proxy\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(pkgDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	reg := NewRegistry()
	meta := ManagedToolMetadata{
		Name:              "tool_proxy",
		Package:           "pkg/tools/tool_proxy",
		SpecPath:          "pkg/tools/tool_proxy/spec.md",
		SupportsDiagnosis: true,
		UnitTestPackages:  []string{"./pkg/tools/tool_proxy"},
		RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:        []string{"pkg/tools/tool_proxy/*.go", "pkg/tools/tool_proxy/*.md"},
	}
	if err := reg.RegisterTool(&repairManagedTool{name: "tool_proxy", meta: meta}); err != nil {
		t.Fatalf("RegisterTool: %v", err)
	}

	progStore, err := NewProgramAttemptStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := progStore.Record(ProgramAttempt{
		ID:       "prog-1",
		ToolName: "tool_proxy",
		Outcome:  ProgramAttemptValidated,
		Summary:  "resolved by synthesized program",
	}); err != nil {
		t.Fatal(err)
	}

	diag, err := DiagnoseManagedTool(context.Background(), reg, "tool_proxy", nil, DiagnoseOptions{
		RepoRoot:     root,
		FailureLimit: 1,
		ProgramStore: progStore,
	})
	if err != nil {
		t.Fatalf("DiagnoseManagedTool: %v", err)
	}
	if len(diag.Programs) != 1 || diag.Programs[0].ID != "prog-1" {
		t.Fatalf("expected program history in diagnosis: %#v", diag.Programs)
	}
	if !strings.Contains(diag.FixPrompt, "Recent synthesized programs") {
		t.Fatalf("expected fix prompt to mention program history:\n%s", diag.FixPrompt)
	}
}

func initRepairRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	for _, args := range [][]string{
		{"git", "init"},
		{"git", "config", "user.email", "test@example.com"},
		{"git", "config", "user.name", "Test User"},
	} {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/repair\n\ngo 1.25.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Join(repo, "pkg", "tools", "sample")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"implementation.go": `package sample

func Value() int { return 1 }
`,
		"implementation_test.go": `package sample

import "testing"

func TestValue(t *testing.T) {
	if Value() != 2 {
		t.Fatalf("Value() = %d, want 2", Value())
	}
}
`,
		"managed.go": "package sample\n",
		"spec.md":    "# sample\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(pkgDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"git", "add", "-A"}, {"git", "commit", "-m", "initial"}} {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return repo
}
