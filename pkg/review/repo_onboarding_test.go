package review

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRepoOnboardingClassifiesDeterministicRoles(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	for _, dir := range []string{
		filepath.Join(repo, ".github", "workflows"),
		filepath.Join(repo, "scripts"),
		filepath.Join(repo, "src", "test", "resources", "testdata"),
		filepath.Join(repo, "cmd", "app"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, ".github", "workflows", "ci.yml"), []byte("name: ci\non:\n  pull_request:\n  push:\njobs:\n  lint:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make lint\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make compile\n      - run: make test-unit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "scripts", "setup-env.sh"), []byte("#!/usr/bin/env bash\ndocker compose up -d\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "test", "resources", "testdata", "seed.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "cmd", "app", "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: fakeReviewer{},
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}
	onboarding, err := rt.repoOnboarding(nil)
	if err != nil {
		t.Fatal(err)
	}

	assertRole := func(path, want string) {
		t.Helper()
		got := onboarding.Files[filepath.ToSlash(path)].Role
		if got != want {
			t.Fatalf("role(%s) = %q, want %q", path, got, want)
		}
	}
	assertRole(".github/workflows/ci.yml", "ci_cd")
	assertRole("scripts/setup-env.sh", "env_setup_script")
	assertRole("src/test/resources/testdata/seed.json", "test_data")
	assertRole("cmd/app/main.go", "entrypoint")
	if len(onboarding.ValidationCommands) == 0 {
		t.Fatalf("expected validation commands to be discovered")
	}
	var foundLint, foundCompile, foundUnit bool
	for _, cmd := range onboarding.ValidationCommands {
		switch {
		case cmd.Event == "pull_request" && cmd.Kind == "lint" && cmd.Command == "make lint":
			foundLint = true
			if !cmd.LocalSafe {
				t.Fatalf("expected make lint to be local-safe: %#v", cmd)
			}
			if cmd.Category != "fast" {
				t.Fatalf("expected lint category fast: %#v", cmd)
			}
		case cmd.Event == "pull_request" && cmd.Kind == "compile" && cmd.Command == "make compile":
			foundCompile = true
			if !cmd.LocalSafe {
				t.Fatalf("expected make compile to be local-safe: %#v", cmd)
			}
			if cmd.Category != "moderate" {
				t.Fatalf("expected compile category moderate: %#v", cmd)
			}
		case cmd.Event == "pull_request" && cmd.Kind == "unit" && cmd.Command == "make test-unit":
			foundUnit = true
			if !cmd.LocalSafe {
				t.Fatalf("expected make test-unit to be local-safe: %#v", cmd)
			}
			if cmd.Category != "moderate" {
				t.Fatalf("expected unit category moderate: %#v", cmd)
			}
		case cmd.Event == "pull_request" && cmd.Kind == "integration" && cmd.Command == "make test-all":
			if cmd.LocalSafe {
				t.Fatalf("expected make test-all to be marked expensive: %#v", cmd)
			}
			if cmd.Category != "expensive" {
				t.Fatalf("expected integration category expensive: %#v", cmd)
			}
		}
	}
	if !foundLint || !foundCompile || !foundUnit {
		t.Fatalf("missing expected validation commands: %#v", onboarding.ValidationCommands)
	}
}

func TestAnalyzeFileUsesRepoOnboardingRole(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "scripts", "setup-env.sh"), []byte("#!/usr/bin/env bash\nkind create cluster\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: fakeReviewer{},
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := rt.AnalyzeFile("scripts/setup-env.sh", nil)
	if resp.Role != "env_setup_script" {
		t.Fatalf("expected onboarding role, got %#v", resp)
	}
	if !containsString(resp.StaticFacts, "repo_role=env_setup_script") {
		t.Fatalf("expected onboarding static fact, got %#v", resp)
	}
}

func TestGeneratedOutputSkipsLowEffortGoFileScans(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "generated"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package generated

import (
	"crypto/md5"
	"os"
)

func Use() {
	_, _ = md5.New()
	_, _ = os.Getenv("SECRET")
}
`
	if err := os.WriteFile(filepath.Join(repo, "generated", "client.go"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: fakeReviewer{},
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := rt.ValidatePaths(context.Background(), []string{"generated/client.go"})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatal("expected review result")
	}
	for _, finding := range result.Findings {
		if finding.Subject == "generated/client.go" {
			t.Fatalf("expected generated output file to skip low-effort findings, got %#v", result.Findings)
		}
	}
	resp := rt.AnalyzeFile("generated/client.go", result)
	if resp.Role != "generated_output" {
		t.Fatalf("expected generated_output role, got %#v", resp)
	}
}

func TestJavaTestRoleSkipsProductCodeLowEffortExpectations(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "src", "test", "java", "example"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package example

import java.net.http.HttpClient;

class FooTest {
  void test() {
    System.getenv("SECRET");
  }
}
`
	if err := os.WriteFile(filepath.Join(repo, "src", "test", "java", "example", "FooTest.java"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: fakeReviewer{},
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := rt.AnalyzeFile("src/test/java/example/FooTest.java", nil)
	if resp.Role != "test" {
		t.Fatalf("expected test role, got %#v", resp)
	}
	result, err := rt.ValidatePaths(context.Background(), []string{"src/test/java/example/FooTest.java"})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatal("expected review result")
	}
	assertNoFindingRule(t, result, "arch_env_config_access")
	assertNoFindingRule(t, result, "observability_missing_metrics")
	assertNoFindingRule(t, result, "observability_tracing_external_calls")
}

func TestDemoPackageSkipsPackageMediumObligations(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "demo", "sample"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package sample

func Run() error { return nil }
`
	if err := os.WriteFile(filepath.Join(repo, "demo", "sample", "demo.go"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: fakeReviewer{},
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}
	onboarding, err := rt.repoOnboarding(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := onboarding.Files["demo/sample/demo.go"].Role; got != "demo" {
		t.Fatalf("expected demo onboarding role, got %q", got)
	}
	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatal("expected review result")
	}
	for _, finding := range result.Findings {
		if finding.Subject == "demo/sample" && (finding.RuleID == "qa_regression_obligations" || finding.RuleID == "observability_business_metrics") {
			t.Fatalf("expected demo package to skip package medium obligations, got %#v", finding)
		}
	}
}
