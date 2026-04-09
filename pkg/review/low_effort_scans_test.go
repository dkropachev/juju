package review

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestValidateWorkspaceFlagsLowEffortArchitectureSecurityRules(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	content := `package service

import (
	"fmt"
	"os"
)

func buildQuery(userID string) string {
	region := os.Getenv("REGION")
	_ = region
	return fmt.Sprintf("SELECT * FROM users WHERE id = %s", userID)
}
`
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(content), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertFindingRule(t, result, "arch_env_config_access")
	assertFindingRule(t, result, "security_raw_query_construction")
}

func TestValidateWorkspaceFlagsLowEffortPerformanceReliabilityRules(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	content := `package service

import "net/http"

func fetchAll(urls []string) error {
	for _, url := range urls {
		if _, err := http.Get(url); err != nil {
			return err
		}
	}
	return nil
}
`
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(content), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertFindingRule(t, result, "performance_io_in_loops")
	assertFindingRule(t, result, "reliability_missing_timeouts")
}

func TestValidateWorkspaceAllowsConfigPathEnvAccess(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	content := `package config

import "os"

func Region() string {
	return os.Getenv("REGION")
}
`
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "config", "config.go"), []byte(content), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertNoFindingRule(t, result, "arch_env_config_access")
}

func TestValidateWorkspaceFlagsQALowEffortRules(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()

	if err := os.MkdirAll(filepath.Join(repo, "pkg", "notested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "notested", "service.go"), []byte("package notested\n\nfunc Work() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(repo, "pkg", "tested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "tested", "service.go"), []byte("package tested\n\nfunc Work() error { return nil }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testContent := `package tested

import (
	"testing"
	"time"
)

func TestHappyPath(t *testing.T) {
	time.Sleep(1 * time.Millisecond)
	t.Skip("pending")
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "tested", "service_test.go"), []byte(testContent), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertFindingRule(t, result, "qa_missing_tests")
	assertFindingRule(t, result, "qa_no_negative_tests")
	assertFindingRule(t, result, "qa_sleep_based_tests")
	assertFindingRule(t, result, "qa_skipped_tests")
	assertFindingRule(t, result, "qa_weak_assertions")
}

func TestValidateWorkspaceFlagsMixedLowEffortRules(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := `package service

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
)

var cache = map[string]string{}
var x = 1

func bad() {
	go func() {
		http.Get("https://example.com")
	}()
	logThing("token", "value")
	req, _ := http.NewRequest("GET", "https://example.com", nil)
	_ = req
	exec.Command("echo", "x")
	for {
		http.Get("https://example.com")
	}
}

func logThing(secret string, value string) {
	fmt.Printf("token=%s", secret)
}

func handleRequest() {
	fmt.Println("hot path log")
}

func f_one() {
	if true {
		if true {
			if true {
				if true {
					if true {
						fmt.Println("nested")
					}
				}
			}
		}
	}
}

func deadHelper() {}

func duplicateA() {
	fmt.Println("same")
	fmt.Println("same2")
	fmt.Println("same3")
	fmt.Println("same4")
}

func duplicateB() {
	fmt.Println("same")
	fmt.Println("same2")
	fmt.Println("same3")
	fmt.Println("same4")
}

func usesContext() {
	_ = context.Background()
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(content), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertFindingRule(t, result, "arch_direct_infra_usage")
	assertFindingRule(t, result, "arch_global_mutable_state")
	assertFindingRule(t, result, "performance_blocking_async")
	assertFindingRule(t, result, "performance_logging_hot_paths")
	assertFindingRule(t, result, "reliability_missing_timeouts")
	assertFindingRule(t, result, "reliability_unbounded_retries")
	assertFindingRule(t, result, "reliability_missing_cancellation")
	assertFindingRule(t, result, "reliability_background_shutdown")
	assertFindingRule(t, result, "observability_structured_logging")
	assertFindingRule(t, result, "observability_tracing_external_calls")
	assertFindingRule(t, result, "observability_missing_metrics")
	assertFindingRule(t, result, "maintainability_duplicate_code")
	assertFindingRule(t, result, "maintainability_dead_code")
	assertFindingRule(t, result, "maintainability_naming")
	assertFindingRule(t, result, "maintainability_deep_nesting")
}

func TestValidateWorkspaceFlagsPackageCycles(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "b"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "a", "a.go"), []byte("package a\n\nimport \"example.com/test/pkg/b\"\n\nfunc A() { b.B() }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "b", "b.go"), []byte("package b\n\nimport \"example.com/test/pkg/a\"\n\nfunc B() { a.A() }\n"), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertFindingRule(t, result, "arch_cycle_detection")
}

func TestValidateWorkspaceParsesCQLAndFlagsCQLPatterns(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "schema"), 0o700); err != nil {
		t.Fatal(err)
	}
	cql := `SELECT * FROM users WHERE email = 'a@example.com' ALLOW FILTERING;`
	if err := os.WriteFile(filepath.Join(repo, "schema", "users.cql"), []byte(cql), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertNoFindingRule(t, result, "quality_cql_parseable")
	assertFindingRule(t, result, "performance_cql_allow_filtering")
	assertFindingRule(t, result, "performance_cql_select_star")
}

func TestValidateWorkspaceFlagsInvalidCQL(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "schema"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "schema", "broken.cql"), []byte("SELECT FROM ;"), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertFindingRule(t, result, "quality_cql_parseable")
}

func TestValidateWorkspaceFlagsSQLDialectBackedFindings(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n\nrequire github.com/jackc/pgx/v5 v5.7.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	sql := `SELECT * FROM users;
DELETE FROM users;
CREATE TABLE users (id INT PRIMARY KEY);`
	if err := os.WriteFile(filepath.Join(repo, "db", "postgres", "unsafe.sql"), []byte(sql), 0o600); err != nil {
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

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertFindingRule(t, result, "performance_sql_select_star")
	assertFindingRule(t, result, "reliability_sql_mutation_without_where")
	assertFindingRule(t, result, "reliability_sql_ddl_without_guards")
	assertFindingRule(t, result, "qa_sql_change_testing")
}

func assertFindingRule(t *testing.T, result *RunResult, ruleID string) {
	t.Helper()
	for _, finding := range result.Findings {
		if finding.RuleID == ruleID {
			return
		}
	}
	t.Fatalf("expected finding for rule %s, got %#v", ruleID, result.Findings)
}

func assertNoFindingRule(t *testing.T, result *RunResult, ruleID string) {
	t.Helper()
	for _, finding := range result.Findings {
		if finding.RuleID == ruleID {
			t.Fatalf("unexpected finding for rule %s: %#v", ruleID, finding)
		}
	}
}
