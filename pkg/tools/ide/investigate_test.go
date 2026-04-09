package ide

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func strPtr(s string) *string { return &s }

func projectRoot(t *testing.T) string {
	t.Helper()
	// Walk up from test dir to find go.mod
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find project root (go.mod)")
		}
		dir = parent
	}
}

// --- GoInvestigator tests ---

func TestGoInvestigatorReferences(t *testing.T) {
	root := projectRoot(t)
	gi, err := NewGoInvestigator(root)
	if err != nil {
		t.Fatalf("failed to create investigator: %v", err)
	}

	refs, err := gi.References("domain.SecretStore", false)
	if err != nil {
		t.Fatalf("failed to find references: %v", err)
	}

	if len(refs) == 0 {
		t.Fatal("expected at least one reference to domain.SecretStore")
	}

	// Should find it used in session_recording.go and app.go at minimum
	var foundFiles []string
	for _, r := range refs {
		foundFiles = append(foundFiles, r.File)
	}
	t.Logf("Found %d references to domain.SecretStore in: %v", len(refs), foundFiles)

	// At least one reference should have an enclosing function
	hasEnclosing := false
	for _, r := range refs {
		if r.EnclosingFunc != "" {
			hasEnclosing = true
			break
		}
	}
	if !hasEnclosing {
		t.Error("expected at least one reference to have an enclosing function")
	}
}

func TestGoInvestigatorReferencesMethod(t *testing.T) {
	root := projectRoot(t)
	gi, err := NewGoInvestigator(root)
	if err != nil {
		t.Fatalf("failed to create investigator: %v", err)
	}

	refs, err := gi.References("domain.SecretStore.Mask", false)
	if err != nil {
		t.Fatalf("failed to find references: %v", err)
	}

	if len(refs) == 0 {
		t.Fatal("expected at least one reference to SecretStore.Mask")
	}

	t.Logf("Found %d references to Mask", len(refs))
	for _, r := range refs {
		t.Logf("  %s:%d %s [%s]", r.File, r.Line, r.Snippet, r.EnclosingFunc)
	}
}

func TestGoInvestigatorSummaryFunc(t *testing.T) {
	root := projectRoot(t)
	gi, err := NewGoInvestigator(root)
	if err != nil {
		t.Fatalf("failed to create investigator: %v", err)
	}

	info, err := gi.Summary("domain.NewSecretStore")
	if err != nil {
		t.Fatalf("failed to get summary: %v", err)
	}

	if info.Name != "NewSecretStore" {
		t.Errorf("name: got %q, want %q", info.Name, "NewSecretStore")
	}
	if info.Kind != "func" {
		t.Errorf("kind: got %q, want %q", info.Kind, "func")
	}
	if info.Signature == "" {
		t.Error("expected non-empty signature")
	}
	t.Logf("Summary: %+v", info)
}

func TestGoInvestigatorSummaryStruct(t *testing.T) {
	root := projectRoot(t)
	gi, err := NewGoInvestigator(root)
	if err != nil {
		t.Fatalf("failed to create investigator: %v", err)
	}

	info, err := gi.Summary("domain.GitInfo")
	if err != nil {
		t.Fatalf("failed to get summary: %v", err)
	}

	if info.Kind != "type" {
		t.Errorf("kind: got %q, want %q", info.Kind, "type")
	}
	if len(info.Fields) == 0 {
		t.Error("expected struct fields for GitInfo")
	}

	// GitInfo should have Branch, CommitHash, CommitMsg, Dirty, RemoteURL
	fieldNames := strings.Join(info.Fields, ", ")
	for _, expected := range []string{"Branch", "CommitHash", "Dirty"} {
		if !strings.Contains(fieldNames, expected) {
			t.Errorf("expected field %q in %s", expected, fieldNames)
		}
	}
	t.Logf("Fields: %v", info.Fields)
}

func TestGoInvestigatorSummaryInterface(t *testing.T) {
	root := projectRoot(t)
	gi, err := NewGoInvestigator(root)
	if err != nil {
		t.Fatalf("failed to create investigator: %v", err)
	}

	info, err := gi.Summary("tools.Tool")
	if err != nil {
		t.Fatalf("failed to get summary: %v", err)
	}

	if info.Kind != "interface" {
		t.Errorf("kind: got %q, want %q", info.Kind, "interface")
	}
	if len(info.Methods) == 0 {
		t.Error("expected interface methods for Tool")
	}

	t.Logf("Interface methods: %v", info.Methods)
}

func TestGoInvestigatorDependencies(t *testing.T) {
	root := projectRoot(t)
	gi, err := NewGoInvestigator(root)
	if err != nil {
		t.Fatalf("failed to create investigator: %v", err)
	}

	deps, err := gi.Dependencies("pkg/domain")
	if err != nil {
		t.Fatalf("failed to get deps: %v", err)
	}

	if deps.Package == "" {
		t.Error("expected non-empty package name")
	}
	if len(deps.Imports) == 0 {
		t.Error("expected some imports for pkg/domain")
	}
	if len(deps.ImportedBy) == 0 {
		t.Error("expected pkg/domain to be imported by other packages")
	}

	t.Logf("Package: %s", deps.Package)
	t.Logf("Imports: %v", deps.Imports)
	t.Logf("Imported by: %v", deps.ImportedBy)
}

func TestGoInvestigatorReverseChain(t *testing.T) {
	root := projectRoot(t)
	gi, err := NewGoInvestigator(root)
	if err != nil {
		t.Fatalf("failed to create investigator: %v", err)
	}

	depth := 2
	entries, err := gi.ReverseChain("domain.NewSecretStore", depth, false)
	if err != nil {
		t.Fatalf("failed to build reverse chain: %v", err)
	}

	t.Logf("Found %d callers of NewSecretStore (depth %d)", len(entries), depth)
	for _, e := range entries {
		t.Logf("  %s:%d %s [%s]", e.File, e.Line, e.Snippet, e.EnclosingFunc)
	}
}

func TestGoInvestigatorExcludesTests(t *testing.T) {
	root := projectRoot(t)
	gi, err := NewGoInvestigator(root)
	if err != nil {
		t.Fatalf("failed to create investigator: %v", err)
	}

	refsNoTests, err := gi.References("domain.SecretStore", false)
	if err != nil {
		t.Fatal(err)
	}

	refsWithTests, err := gi.References("domain.SecretStore", true)
	if err != nil {
		t.Fatal(err)
	}

	if len(refsWithTests) <= len(refsNoTests) {
		t.Logf("with tests: %d, without: %d", len(refsWithTests), len(refsNoTests))
		// This might be ok if the symbol isn't used in tests
	} else {
		t.Logf("Test exclusion working: %d without tests, %d with tests",
			len(refsNoTests), len(refsWithTests))
	}

	// Check that no test files appear in non-test results
	for _, r := range refsNoTests {
		if r.IsTest {
			t.Errorf("found test file in non-test results: %s", r.File)
		}
	}
}

// --- IDETool integration tests ---

func TestIDEToolExecuteSummary(t *testing.T) {
	root := projectRoot(t)
	tool := NewIDETool(root)

	input := Input{
		Mode:   ModeSummary,
		Symbol: "domain.SecretStore",
	}
	args, _ := json.Marshal(input)

	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      "investigate",
		CallID:    strPtr("test-1"),
		Arguments: args,
	})

	if result.Output.IsError {
		t.Fatalf("expected success, got error: %v", result.Output)
	}

	if result.Output.Values == nil || len(result.Output.Values) == 0 {
		t.Fatal("expected output values")
	}

	text := *result.Output.Values[0].Text
	if !strings.Contains(text, "SecretStore") {
		t.Errorf("expected 'SecretStore' in output, got: %s", text[:min(200, len(text))])
	}
	t.Logf("Summary output length: %d bytes", len(text))
}

func TestIDEToolExecuteReferences(t *testing.T) {
	root := projectRoot(t)
	tool := NewIDETool(root)

	input := Input{
		Mode:   ModeReferences,
		Symbol: "domain.DetectGitInfo",
	}
	args, _ := json.Marshal(input)

	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      "investigate",
		CallID:    strPtr("test-2"),
		Arguments: args,
	})

	if result.Output.IsError {
		t.Fatalf("expected success, got error: %v", result.Output)
	}

	text := *result.Output.Values[0].Text
	var res Result
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		t.Fatalf("failed to parse result: %v", err)
	}

	if res.Total == 0 {
		t.Error("expected at least one reference")
	}
	t.Logf("Found %d references to DetectGitInfo", res.Total)
}

func TestIDEToolExecuteInvalidMode(t *testing.T) {
	root := projectRoot(t)
	tool := NewIDETool(root)

	input := Input{Mode: ""}
	args, _ := json.Marshal(input)

	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      "investigate",
		CallID:    strPtr("test-3"),
		Arguments: args,
	})

	if !result.Output.IsError {
		t.Error("expected error for empty mode")
	}
}

func TestIDEToolExecuteMissingSymbol(t *testing.T) {
	root := projectRoot(t)
	tool := NewIDETool(root)

	input := Input{Mode: ModeReferences}
	args, _ := json.Marshal(input)

	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      "investigate",
		CallID:    strPtr("test-4"),
		Arguments: args,
	})

	if !result.Output.IsError {
		t.Error("expected error for missing symbol")
	}
}

func TestIDEToolSizeBudget(t *testing.T) {
	root := projectRoot(t)
	tool := NewIDETool(root)

	// Request something with include_body that might be large
	input := Input{
		Mode:        ModeReferences,
		Symbol:      "domain.ToolResult",
		IncludeBody: true,
	}
	args, _ := json.Marshal(input)

	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      "investigate",
		CallID:    strPtr("test-5"),
		Arguments: args,
	})

	text := ""
	if result.Output.Values != nil && len(result.Output.Values) > 0 && result.Output.Values[0].Text != nil {
		text = *result.Output.Values[0].Text
	}

	// If it's an error (too large), verify it has fallback suggestions
	if result.Output.IsError && strings.Contains(text, "too large") {
		t.Log("Result was too large - checking fallback suggestions")
		if !strings.Contains(text, "lighter alternatives") {
			t.Error("expected fallback suggestions in too-large error")
		}
	} else {
		t.Logf("Result fit in budget: %d bytes", len(text))
	}
}

// --- AI Fallback tests ---

func TestAIFallbackDetectLanguage(t *testing.T) {
	root := projectRoot(t)
	lang := detectLanguage(root)
	if lang != "go" {
		t.Errorf("expected 'go', got %q", lang)
	}
}

func TestAIFallbackNonGoProject(t *testing.T) {
	// Create a fake Python project
	tmpDir := t.TempDir()
	os.WriteFile(filepath.Join(tmpDir, "requirements.txt"), []byte("flask\n"), 0644)
	os.WriteFile(filepath.Join(tmpDir, "app.py"), []byte("def hello():\n    return 'world'\n"), 0644)

	fb := NewAIFallbackInvestigator(tmpDir)
	result := fb.Investigate(&Input{
		Mode:   ModeReferences,
		Symbol: "hello",
	})

	if result.Total == 0 {
		t.Error("expected at least one text match for 'hello'")
	}
}

func TestAIFallbackChainModeFails(t *testing.T) {
	tmpDir := t.TempDir()
	os.WriteFile(filepath.Join(tmpDir, "requirements.txt"), []byte(""), 0644)

	fb := NewAIFallbackInvestigator(tmpDir)
	result := fb.Investigate(&Input{
		Mode:   ModeChain,
		Symbol: "hello",
	})

	if result.TooLarge == nil {
		t.Error("expected too_large error for chain mode in non-Go project")
	}

	if len(result.TooLarge.Suggestions) == 0 {
		t.Error("expected fallback suggestions")
	}

	// Verify suggestions include actionable alternatives
	hasSage := false
	hasFS := false
	for _, s := range result.TooLarge.Suggestions {
		if s.Tool == "sage" {
			hasSage = true
		}
		if s.Tool == "fs_search" {
			hasFS = true
		}
	}
	if !hasSage {
		t.Error("expected sage suggestion for chain mode fallback")
	}
	if !hasFS {
		t.Error("expected fs_search suggestion for chain mode fallback")
	}
}

// --- Tool interface compliance ---

func TestIDEToolDefinition(t *testing.T) {
	tool := NewIDETool("/tmp")

	if tool.Name() != "ide" {
		t.Errorf("name: got %q, want %q", tool.Name(), "ide")
	}

	def := tool.Definition()
	if def.Name != "ide" {
		t.Errorf("def name: got %q", def.Name)
	}
	if def.InputSchema == nil {
		t.Fatal("expected non-nil schema")
	}

	// Verify schema is valid JSON
	var schema map[string]interface{}
	if err := json.Unmarshal(*def.InputSchema, &schema); err != nil {
		t.Fatalf("invalid schema JSON: %v", err)
	}

	// Verify required fields
	props, ok := schema["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("expected properties in schema")
	}

	expectedProps := []string{"mode", "symbol", "path", "depth", "include_tests", "include_body"}
	for _, p := range expectedProps {
		if _, ok := props[p]; !ok {
			t.Errorf("missing property %q in schema", p)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
