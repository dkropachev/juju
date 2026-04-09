package composite

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/runtime/artifacts"
)

func TestBuildPlanDetectsUnclosedInstancesAnalyzer(t *testing.T) {
	root := t.TempDir()
	plan := BuildPlan("investigate", root, "find where instance of FileInputStream is not closed properly")
	if plan.Analyzer.Kind != AnalyzerKindUnclosedInstances {
		t.Fatalf("expected unclosed-instances analyzer, got %#v", plan.Analyzer)
	}
	if got := plan.Analyzer.Parameters["class_name"]; got != "FileInputStream" {
		t.Fatalf("expected class name FileInputStream, got %q", got)
	}
}

func TestBuildPlanDetectsIssueSliceAnalyzer(t *testing.T) {
	root := t.TempDir()
	plan := BuildPlan("implement", root, "Implement issue slice only in src/main/java/com/example/Foo.java and add focused tests. Do not commit.")
	if plan.Analyzer.Kind != AnalyzerKindIssueSlice {
		t.Fatalf("expected issue-slice analyzer, got %#v", plan.Analyzer)
	}
}

func TestCacheRoundTrip(t *testing.T) {
	cache, err := NewCache(t.TempDir())
	if err != nil {
		t.Fatalf("new cache: %v", err)
	}
	plan := BuildPlan("investigate", t.TempDir(), "find where instance of Socket is not closed properly")
	if err := cache.Put(plan); err != nil {
		t.Fatalf("cache put: %v", err)
	}
	got, ok, err := cache.Get(plan.Tool, plan.NormalizedPrompt, plan.RepoFingerprint)
	if err != nil {
		t.Fatalf("cache get: %v", err)
	}
	if !ok || got == nil || got.Analyzer.Kind != AnalyzerKindUnclosedInstances {
		t.Fatalf("unexpected cached plan: ok=%v plan=%#v", ok, got)
	}
}

func TestExecutorRunsGeneratedAnalyzer(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src", "Leak.java")
	if err := os.MkdirAll(filepath.Dir(src), 0755); err != nil {
		t.Fatal(err)
	}
	content := `class Leak {
  void run() {
    FileInputStream in = new FileInputStream("x");
  }
}`
	if err := os.WriteFile(src, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	artifactStore, err := artifacts.NewStore(filepath.Join(t.TempDir(), "artifacts"))
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	executor := NewExecutor(artifactStore)
	plan := BuildPlan("investigate", root, "find where instance of FileInputStream is not closed properly")
	result, handled, err := executor.Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("execute analyzer: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("expected handled analyzer result, got handled=%v result=%#v", handled, result)
	}
	if !strings.Contains(result.Summary, "FileInputStream") {
		t.Fatalf("unexpected summary: %#v", result)
	}
	if len(result.Findings) == 0 {
		t.Fatalf("expected findings, got %#v", result)
	}
	if len(result.Artifacts) != 1 || result.Artifacts[0].Handle == "" {
		t.Fatalf("expected analyzer artifact, got %#v", result.Artifacts)
	}
}

func TestExecutorIssueSliceReturnsTargetFile(t *testing.T) {
	root := t.TempDir()
	mainFile := filepath.Join(root, "src", "main", "java", "com", "example", "Foo.java")
	if err := os.MkdirAll(filepath.Dir(mainFile), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainFile, []byte("class Foo {}"), 0600); err != nil {
		t.Fatal(err)
	}
	artifactStore, err := artifacts.NewStore(filepath.Join(t.TempDir(), "artifacts"))
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	executor := NewExecutor(artifactStore)
	plan := BuildPlan("implement", root, "Implement issue slice only in src/main/java/com/example/Foo.java and add focused tests. Do not commit.")
	result, handled, err := executor.Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("execute issue slice: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("expected handled issue-slice result, got handled=%v result=%#v", handled, result)
	}
	if result.TargetFile != mainFile {
		t.Fatalf("expected target file %q, got %#v", mainFile, result)
	}
	if len(result.CandidateFiles) == 0 || len(result.Artifacts) == 0 {
		t.Fatalf("expected candidate files and artifact, got %#v", result)
	}
}

func TestExecutorIssueSliceUsesCachedTargetResolution(t *testing.T) {
	root := t.TempDir()
	mainFile := filepath.Join(root, "pkg", "service.go")
	testFile := filepath.Join(root, "pkg", "service_test.go")
	for _, path := range []string{mainFile, testFile} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("package pkg"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	artifactStore, err := artifacts.NewStore(filepath.Join(t.TempDir(), "artifacts"))
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	executor := NewExecutor(artifactStore)
	plan := BuildPlan("implement", root, "Implement issue slice only in pkg/service.go and add focused tests.")
	plan.Analyzer = AnalyzerSpec{Kind: AnalyzerKindIssueSlice}
	plan.CandidateFiles = []string{mainFile}
	plan.TargetFile = mainFile
	plan.VerificationTargets = []string{testFile}

	result, handled, err := executor.Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("execute cached issue slice: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("expected handled issue slice result, got handled=%v result=%#v", handled, result)
	}
	if result.TargetFile != mainFile {
		t.Fatalf("expected cached target file %q, got %#v", mainFile, result)
	}
	if len(result.VerificationTargets) != 1 || result.VerificationTargets[0] != testFile {
		t.Fatalf("expected cached verification target %q, got %#v", testFile, result.VerificationTargets)
	}
}

func TestExecutorVerifyChecksExpectedStringsSymbolsAndCommandArtifact(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "foo.go")
	testFile := filepath.Join(root, "foo_test.go")
	if err := os.WriteFile(target, []byte("package demo\n\nfunc Foo() string { return \"ok\" }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(testFile, []byte("package demo\n"), 0600); err != nil {
		t.Fatal(err)
	}

	artifactStore, err := artifacts.NewStore(filepath.Join(t.TempDir(), "artifacts"))
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	ref, err := artifactStore.PutText(domain.NewConversationID(), "seed", map[string]string{"tool": "verify"}, "seed artifact")
	if err != nil {
		t.Fatalf("put artifact: %v", err)
	}

	var ranCommand string
	executor := NewExecutor(
		artifactStore,
		WithSymbolVerifier(func(ctx context.Context, symbol, targetFile string) (bool, string, error) {
			if symbol != "Foo" {
				return false, "unexpected symbol", nil
			}
			return true, "resolved Foo", nil
		}),
		WithCommandRunner(func(ctx context.Context, cwd, command string) (string, error) {
			ranCommand = command
			return "ok", nil
		}),
	)

	plan := BuildPlan("verify", root, "verify target")
	plan.Tool = "verify"
	plan.Analyzer = AnalyzerSpec{
		Kind: AnalyzerKindVerifyTargets,
		Parameters: map[string]string{
			"target_file":          target,
			"verification_targets": testFile,
			"expected_strings":     "func Foo() string",
			"expected_symbols":     "Foo",
			"artifact_handles":     ref.Handle,
		},
	}

	result, handled, err := executor.Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("execute verify: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("expected handled verify result, got handled=%v result=%#v", handled, result)
	}
	if ranCommand != "go test ." {
		t.Fatalf("expected focused go test command, got %q", ranCommand)
	}
	checks := make(map[string][]string, len(result.Checks))
	for _, check := range result.Checks {
		checks[check.Name] = append(checks[check.Name], check.Status)
	}
	expectedPassChecks := map[string]int{
		"target_file":                       1,
		"verification_target:foo_test.go":   1,
		"expected_string:func Foo() string": 1,
		"expected_symbol:Foo":               1,
		"artifact:" + ref.Handle:            1,
		"verification_command":              1,
	}
	for name, wantCount := range expectedPassChecks {
		if len(checks[name]) != wantCount {
			t.Fatalf("expected %d checks named %q, got %#v", wantCount, name, result.Checks)
		}
		for _, status := range checks[name] {
			if status != "pass" {
				t.Fatalf("expected check %q to pass, got %#v", name, result.Checks)
			}
		}
	}
	if len(result.Artifacts) < 2 {
		t.Fatalf("expected loaded and command artifacts, got %#v", result.Artifacts)
	}
}

func TestRepoFingerprintStable(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	first := RepoFingerprint(root)
	second := RepoFingerprint(root)
	if first == "" || second == "" || first != second {
		t.Fatalf("expected stable fingerprint, got %q and %q", first, second)
	}
}

func TestRepoFingerprintChangesWhenContentChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	first := RepoFingerprint(root)
	if err := os.WriteFile(path, []byte("y"), 0600); err != nil {
		t.Fatal(err)
	}
	second := RepoFingerprint(root)
	if first == second {
		t.Fatalf("expected fingerprint to change after content mutation, got %q", first)
	}
}

var _ = domain.CompositeResult{}
