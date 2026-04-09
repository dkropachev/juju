package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateManagedToolStructureOK(t *testing.T) {
	root := t.TempDir()
	pkgDir := filepath.Join(root, "pkg", "tools", "sample")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"implementation.go", "managed.go", "spec.md", "implementation_test.go"} {
		if err := os.WriteFile(filepath.Join(pkgDir, item), []byte("package sample\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report := ValidateManagedToolStructure(root, ManagedToolMetadata{
		Name:              "sample",
		Package:           "pkg/tools/sample",
		SpecPath:          "pkg/tools/sample/spec.md",
		SupportsDiagnosis: true,
		UnitTestPackages:  []string{"./pkg/tools/sample"},
		RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:        []string{"pkg/tools/sample/*.go", "pkg/tools/sample/*.md"},
	})
	if !report.Valid {
		t.Fatalf("expected valid report, got %#v", report)
	}
}

func TestValidateManagedToolStructureUnexpectedFile(t *testing.T) {
	root := t.TempDir()
	pkgDir := filepath.Join(root, "pkg", "tools", "sample")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"implementation.go", "managed.go", "spec.md", "implementation_test.go", "rogue.txt"} {
		if err := os.WriteFile(filepath.Join(pkgDir, item), []byte("package sample\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report := ValidateManagedToolStructure(root, ManagedToolMetadata{
		Name:              "sample",
		Package:           "pkg/tools/sample",
		SpecPath:          "pkg/tools/sample/spec.md",
		SupportsDiagnosis: true,
		UnitTestPackages:  []string{"./pkg/tools/sample"},
		RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:        []string{"pkg/tools/sample/*.go", "pkg/tools/sample/*.md"},
	})
	if report.Valid || len(report.UnexpectedFiles) == 0 {
		t.Fatalf("expected invalid report with unexpected files, got %#v", report)
	}
}

func TestValidateRepairPaths(t *testing.T) {
	meta := ManagedToolMetadata{
		Name:            "tool_proxy",
		Package:         "pkg/tools/tool_proxy",
		SpecPath:        "pkg/tools/tool_proxy/spec.md",
		RequiredFiles:   []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:      []string{"pkg/tools/tool_proxy/*.go", "pkg/tools/tool_proxy/*.md"},
		DependencyGlobs: []string{"pkg/runtime/toolproxy/*.go"},
	}
	if err := ValidateRepairPaths([]string{"pkg/tools/tool_proxy/implementation.go", "pkg/runtime/toolproxy/service.go"}, meta); err != nil {
		t.Fatalf("expected write set to pass: %v", err)
	}
	if err := ValidateRepairPaths([]string{"pkg/cli/app.go"}, meta); err == nil {
		t.Fatal("expected out-of-bound write path to fail")
	}
}
