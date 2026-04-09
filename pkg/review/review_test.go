package review

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestResolveOverrides(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".juju", "review_types"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".juju", "review_types"), 0o700); err != nil {
		t.Fatal(err)
	}

	userOverride := `
id = "security"
disable_rules = ["security_secret_handling"]

[guidance]
code = "user security code guidance"
`
	repoOverride := `
id = "security"
active = true
enable_rules = ["security_secret_handling"]

[guidance]
prepare = "repo prepare guidance"
`
	if err := os.WriteFile(filepath.Join(home, ".juju", "review_types", "security.toml"), []byte(userOverride), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review_types", "security.toml"), []byte(repoOverride), 0o600); err != nil {
		t.Fatal(err)
	}

	active, err := BuiltinCatalog().Resolve(home, repo)
	if err != nil {
		t.Fatal(err)
	}

	var security *EffectiveReviewType
	for i := range active.Types {
		if active.Types[i].ID == "security" {
			security = &active.Types[i]
			break
		}
	}
	if security == nil {
		t.Fatalf("security review type not active")
	}
	if security.PrepareGuidance != "repo prepare guidance" {
		t.Fatalf("unexpected prepare guidance: %q", security.PrepareGuidance)
	}
	if security.CodeGuidance != "user security code guidance" {
		t.Fatalf("unexpected code guidance: %q", security.CodeGuidance)
	}
	if len(security.Rules) != 13 {
		t.Fatalf("expected 13 security rules after merge, got %d", len(security.Rules))
	}
}

func TestNewRuntimeReviewModelOverrideBeatsSettings(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review.toml"), []byte("[model]\nreview_model_id = \"configured-model\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:             home,
		CWD:                 repo,
		ModelID:             "session-model",
		ReviewModelOverride: "cli-model",
		Reviewer:            fakeReviewer{},
		Commands:            fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rt.modelID != "cli-model" {
		t.Fatalf("expected review model override to win, got %q", rt.modelID)
	}
}

func TestValidateTurnUsesCachedDeterministicArtifacts(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	goFile := filepath.Join(repo, "main.go")
	if err := os.WriteFile(goFile, []byte("package main\n\nfunc main(){println(\"x\")}\n"), 0o600); err != nil {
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
	before, err := rt.CaptureSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goFile, []byte("package main\n\nfunc main() { println(\"x\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := rt.ValidateTurn(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	if len(result.ChangedFiles) != 1 || result.ChangedFiles[0] != "main.go" {
		t.Fatalf("unexpected changed files: %#v", result.ChangedFiles)
	}
	if len(result.ReviewTypes) == 0 {
		t.Fatalf("expected review type results")
	}
	if result.Metrics.CacheMisses == 0 {
		t.Fatalf("expected cache misses on first run")
	}
	if result.Metrics.AnalyzedFiles == 0 {
		t.Fatalf("expected analyzed files metric")
	}
}

func TestValidateTurnAIOnlyReReviewsChangedFiles(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package main\n\nfunc a() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.go"), []byte("package main\n\nfunc b() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewer := &countingReviewer{}
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: reviewer,
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}

	before, err := rt.CaptureSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ValidateWorkspace(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reviewer.calls != 1 {
		t.Fatalf("expected initial workspace run to batch AI review once, got %d", reviewer.calls)
	}

	if err := os.WriteFile(filepath.Join(repo, "b.go"), []byte("package main\n\nfunc b() { println(\"x\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ValidateTurn(context.Background(), before); err != nil {
		t.Fatal(err)
	}
	if reviewer.calls != 2 {
		t.Fatalf("expected turn review to re-review only changed files in one additional AI call, got %d", reviewer.calls)
	}
}

func TestSystemPromptBlockIncludesActiveReviewTypes(t *testing.T) {
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  t.TempDir(),
		CWD:      t.TempDir(),
		ModelID:  "test-model",
		Reviewer: fakeReviewer{},
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}
	block := rt.SystemPromptBlock()
	if !strings.Contains(block, "<review_types>") {
		t.Fatalf("expected review block, got %q", block)
	}
	if !strings.Contains(block, "architectural") {
		t.Fatalf("expected built-in review types in prompt block")
	}
}

func TestDetectDirtyPathsParsesGitStatus(t *testing.T) {
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  t.TempDir(),
		CWD:      t.TempDir(),
		ModelID:  "test-model",
		Reviewer: fakeReviewer{},
		Commands: fakeCommands{gitStatus: " M pkg/review/runtime.go\n?? .juju/review_types/security.toml\nR  old.go -> new.go\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	paths, err := rt.DetectDirtyPaths(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{".juju/review_types/security.toml", "new.go", "pkg/review/runtime.go"}
	if strings.Join(paths, ",") != strings.Join(expected, ",") {
		t.Fatalf("unexpected dirty paths: %#v", paths)
	}
}

func TestValidateWorkspaceReanalyzesWhenFolderHashChanges(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package main\n\nfunc a() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.go"), []byte("package main\n\nfunc b() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewer := &countingReviewer{}
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: reviewer,
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}

	first, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first == nil {
		t.Fatalf("expected first workspace result")
	}
	if reviewer.calls != 1 {
		t.Fatalf("expected 1 batched AI review call on first run, got %d", reviewer.calls)
	}

	second, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if second == nil {
		t.Fatalf("expected second workspace result")
	}
	if reviewer.calls != 1 {
		t.Fatalf("expected cached second run to avoid new AI calls, got %d", reviewer.calls)
	}
	if second.Metrics.CacheHits == 0 {
		t.Fatalf("expected cache hits on second run")
	}

	if err := os.WriteFile(filepath.Join(repo, "b.go"), []byte("package main\n\nfunc b() { println(\"x\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	third, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if third == nil {
		t.Fatalf("expected third workspace result")
	}
	if reviewer.calls != 2 {
		t.Fatalf("expected folder hash invalidation to re-review the folder in one new batch, got %d calls", reviewer.calls)
	}
	if third.Metrics.CacheMisses == 0 {
		t.Fatalf("expected cache misses after folder hash change")
	}
}

func TestValidateWorkspaceSkipsAIWhenDeterministicReviewFails(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\nconst apiKey = \"0123456789abcdef\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewer := &countingReviewer{}
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: reviewer,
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
	if reviewer.calls != 0 {
		t.Fatalf("expected deterministic failure to skip AI file review, got %d calls", reviewer.calls)
	}
	assertFindingRule(t, result, "security_secret_handling")
}

func TestValidateWorkspaceRunsAIWhenDeterministicPassProducesNoArtifacts(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "widget.ts"), []byte("export function widget() { return 42; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewer := &countingReviewer{}
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: reviewer,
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
		t.Fatalf("expected AI-only review result")
	}
	if reviewer.calls != 1 {
		t.Fatalf("expected AI review call when deterministic pass has no artifacts, got %d", reviewer.calls)
	}
}

func TestAnalysisSettingsDisableBundling(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".juju", "review.toml"), []byte("[analysis]\nbundle_files = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package main\n\nfunc a() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.go"), []byte("package main\n\nfunc b() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewer := &batchingReviewer{}
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: reviewer,
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.ValidateWorkspace(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(intsToStrings(reviewer.batchSizes), ",") != "1,1" {
		t.Fatalf("expected disabled bundling to yield single-file batches, got %#v", reviewer.batchSizes)
	}
}

func TestAnalysisSettingsPromptLimitSplitsBatches(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review.toml"), []byte("[analysis]\nmax_prompt_tokens = 80\nmax_file_context_chars = 800\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package main\n\nfunc a() { println(\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.go"), []byte("package main\n\nfunc b() { println(\"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewer := &batchingReviewer{}
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: reviewer,
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.ValidateWorkspace(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(reviewer.batchSizes) < 2 {
		t.Fatalf("expected prompt budget to split into multiple batches, got %#v", reviewer.batchSizes)
	}
}

func TestUsageStorePersistsRepoAndCombinedTotals(t *testing.T) {
	base := t.TempDir()
	store, err := NewUsageStore(filepath.Join(base, "repo-cache"))
	if err != nil {
		t.Fatal(err)
	}
	usage := &domain.Usage{
		PromptTokens:     domain.NewActualTokenCount(100),
		CompletionTokens: domain.NewActualTokenCount(50),
		TotalTokens:      domain.NewActualTokenCount(150),
	}
	if err := store.Record("file_ai", "gpt-4o-mini", usage); err != nil {
		t.Fatal(err)
	}

	summary, err := store.Summary(SpendReport{}, "repo:test", "main", "session:test")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Repo.Total.TotalTokens != 150 {
		t.Fatalf("unexpected repo tokens: %#v", summary.Repo.Total)
	}
	if summary.Combined.Total.TotalTokens != 150 {
		t.Fatalf("unexpected combined tokens: %#v", summary.Combined.Total)
	}
	if summary.Repo.ByStage["file_ai"].Runs != 1 {
		t.Fatalf("unexpected stage usage: %#v", summary.Repo.ByStage)
	}
	if err := store.RecordPaths("file_ai", "gpt-4o-mini", map[string]*domain.Usage{
		"pkg/review/runtime.go": {
			PromptTokens:     domain.NewApproxTokenCount(60),
			CompletionTokens: domain.NewApproxTokenCount(10),
			TotalTokens:      domain.NewApproxTokenCount(70),
		},
	}); err != nil {
		t.Fatal(err)
	}
	summary, err = store.Summary(SpendReport{}, "repo:test", "main", "session:test")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Repo.ByPath["file_ai:pkg/review/runtime.go"].TotalTokens != 70 {
		t.Fatalf("unexpected path usage: %#v", summary.Repo.ByPath)
	}
}

func TestValidateWorkspaceRecordsAIRetries(t *testing.T) {
	t.Setenv("GOFORGE_FAST_RETRY", "1")
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewer := &flakyReviewer{failFileCalls: 1}
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: reviewer,
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := rt.ValidateWorkspaceMode(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	if reviewer.fileCalls != 2 {
		t.Fatalf("expected one retry for file AI, got %d calls", reviewer.fileCalls)
	}
	if result.Metrics.StageSpend["file_ai"].Retries != 1 {
		t.Fatalf("expected file_ai retries=1, got %#v", result.Metrics.StageSpend["file_ai"])
	}
	if result.Metrics.ComponentSpend["review.runtime.aiArtifactsForSnapshot"].Retries != 1 {
		t.Fatalf("expected component retries=1, got %#v", result.Metrics.ComponentSpend)
	}
	if result.Metrics.ReasonSpend["rate_limit"].Requests == 0 {
		t.Fatalf("expected rate_limit reason spend to be recorded, got %#v", result.Metrics.ReasonSpend)
	}
}

func TestValidateWorkspaceRecordsDeterministicFailureReason(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: fakeReviewer{},
		Commands: fakeCommands{gofmtErr: fmt.Errorf("gofmt unavailable")},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = rt.ValidateWorkspace(context.Background())
	if err == nil {
		t.Fatalf("expected review to fail")
	}
	summary, err := rt.SpendSummary(nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Repo.ByReason["gofmt_error"].Requests == 0 {
		t.Fatalf("expected gofmt_error reason spend to be recorded, got %#v", summary.Repo.ByReason)
	}
}

func TestUsageStoreComputesLatencyPercentiles(t *testing.T) {
	base := t.TempDir()
	store, err := NewUsageStore(filepath.Join(base, "repo-cache"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ms := range []int{10, 20, 30, 40, 100} {
		err := store.RecordEvent(SpendEvent{
			Stage:     "file_ai",
			Component: "review.runtime.aiArtifactsForSnapshot",
			Logic:     "file_analysis",
			ModelID:   "gpt-4o-mini",
			Usage:     &domain.Usage{TotalTokens: domain.NewApproxTokenCount(1)},
			RepoKey:   "repo:test",
			Branch:    "main",
			Session:   "session:test",
			Latency:   time.Duration(ms) * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	summary, err := store.Summary(SpendReport{}, "repo:test", "main", "session:test")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Repo.Total.P50LatencyMS != 30 {
		t.Fatalf("expected repo p50 latency 30ms, got %#v", summary.Repo.Total)
	}
	if summary.Repo.Total.P95LatencyMS != 40 {
		t.Fatalf("expected repo p95 latency 40ms, got %#v", summary.Repo.Total)
	}
	if summary.Repo.ByStage["file_ai"].P50LatencyMS != 30 {
		t.Fatalf("expected stage p50 latency 30ms, got %#v", summary.Repo.ByStage["file_ai"])
	}
}

func TestShouldAIReviewNarrowsToRelevantSourceFiles(t *testing.T) {
	if !shouldAIReview("pkg/service/service.go", "package service\n\nfunc Run() {}\n") {
		t.Fatalf("expected backend source to remain eligible for AI review")
	}
	if shouldAIReview("schema/users.cql", "SELECT * FROM users;") {
		t.Fatalf("expected .cql files to use the SQL/CQL path instead of general AI review")
	}
	if shouldAIReview("pkg/service/service_test.go", "package service\n\nfunc TestRun(t *testing.T) {}\n") {
		t.Fatalf("expected test files to be excluded from AI review")
	}
	if shouldAIReview("pkg/generated.pb.go", "// Code generated by protoc-gen-go. DO NOT EDIT.\npackage generated\n") {
		t.Fatalf("expected generated files to be excluded from AI review")
	}
}

func TestSQLDialectResolutionUsesRepoCQLReferences(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n\nrequire github.com/gocql/gocql v1.7.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "schema", "cassandra"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "schema", "cassandra", "users.sql"), []byte("SELECT id, name FROM users_by_id WHERE id = 1;"), 0o600); err != nil {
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
	found := false
	for _, finding := range result.Findings {
		if finding.RuleID == "quality_cql_parseable" {
			t.Fatalf("unexpected parse failure: %#v", finding)
		}
	}
	for _, rt := range result.ReviewTypes {
		for _, rr := range rt.RuleResults {
			if rr.RuleID != "quality_cql_parseable" {
				continue
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("expected CQL dialect resolution to feed code-quality validation")
	}
	summary := result.SQLSummaries["schema/cassandra/users.sql"]
	if summary.Dialect != string(SQLDialectCQL) {
		t.Fatalf("expected cql summary, got %#v", summary)
	}
	if len(summary.StatementKinds) == 0 || summary.StatementKinds[0] != "select" {
		t.Fatalf("expected select statement summary, got %#v", summary)
	}
}

func TestSQLDialectResolutionCachesAIFallbackByFileHash(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "queries"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "queries", "users.sql"), []byte("SELECT id, name FROM users;"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewer := &dialectCountingReviewer{}
	rt, err := NewRuntime(RuntimeConfig{
		HomeDir:  home,
		CWD:      repo,
		ModelID:  "test-model",
		Reviewer: reviewer,
		Commands: fakeCommands{},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.ValidateWorkspace(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reviewer.dialectCalls != 1 {
		t.Fatalf("expected first run to resolve dialect once, got %d", reviewer.dialectCalls)
	}
	if _, err := rt.ValidateWorkspace(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reviewer.dialectCalls != 1 {
		t.Fatalf("expected cached second run to avoid new dialect AI calls, got %d", reviewer.dialectCalls)
	}
}

func TestSQLDialectResolutionUsesPostgresRepoHintsAndParsesSQL(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n\nrequire github.com/jackc/pgx/v5 v5.7.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "WITH recent AS (SELECT id, email FROM users) INSERT INTO users(id, email) SELECT id, email FROM recent RETURNING id;"
	if err := os.WriteFile(filepath.Join(repo, "db", "postgres", "users.sql"), []byte(content), 0o600); err != nil {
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
	snap, err := rt.CaptureSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	state := newRunState()
	res, err := rt.resolveSQLDialect(context.Background(), state, snap, "db/postgres/users.sql", content, snap.Files["db/postgres/users.sql"], true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dialect != string(SQLDialectPostgreSQL) {
		t.Fatalf("expected postgresql dialect, got %#v", res)
	}

	result, err := rt.ValidateWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatalf("expected review result")
	}
	assertNoFindingRule(t, result, "quality_sql_parseable")
	summary := result.SQLSummaries["db/postgres/users.sql"]
	if summary.Dialect != string(SQLDialectPostgreSQL) {
		t.Fatalf("expected postgresql summary, got %#v", summary)
	}
	if !containsString(summary.StatementKinds, "insert") {
		t.Fatalf("expected insert statement kind, got %#v", summary)
	}
	if !containsString(summary.Objects, "users") {
		t.Fatalf("expected users object, got %#v", summary)
	}
	if !summary.UsesCTE {
		t.Fatalf("expected cte usage in summary, got %#v", summary)
	}
	if !containsString(summary.SelectedColumns, "id") || !containsString(summary.SelectedColumns, "email") {
		t.Fatalf("expected selected columns in summary, got %#v", summary)
	}
	if !containsString(summary.MutatedColumns, "id") || !containsString(summary.MutatedColumns, "email") {
		t.Fatalf("expected mutated columns in summary, got %#v", summary)
	}
}

func TestPostgresSummaryCapturesUpdateAndReturningColumns(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n\nrequire github.com/jackc/pgx/v5 v5.7.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "UPDATE users SET email = 'x@example.com', name = 'x' WHERE id = 1 RETURNING id, email;"
	if err := os.WriteFile(filepath.Join(repo, "db", "postgres", "update.sql"), []byte(content), 0o600); err != nil {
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
	summary := result.SQLSummaries["db/postgres/update.sql"]
	if !containsString(summary.MutatedColumns, "email") || !containsString(summary.MutatedColumns, "name") {
		t.Fatalf("expected parser-backed update columns, got %#v", summary)
	}
	if !containsString(summary.SelectedColumns, "id") || !containsString(summary.SelectedColumns, "email") {
		t.Fatalf("expected returning columns, got %#v", summary)
	}
	if !summary.HasWhere || !containsString(summary.PredicateColumns, "id") {
		t.Fatalf("expected predicate columns, got %#v", summary)
	}
}

func TestPostgresSummaryCapturesCreateTableColumns(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n\nrequire github.com/jackc/pgx/v5 v5.7.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "CREATE TABLE users (id BIGINT PRIMARY KEY, email TEXT, created_at TIMESTAMPTZ);"
	if err := os.WriteFile(filepath.Join(repo, "db", "postgres", "create.sql"), []byte(content), 0o600); err != nil {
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
	summary := result.SQLSummaries["db/postgres/create.sql"]
	if !containsString(summary.StatementKinds, "create_table") {
		t.Fatalf("expected create_table kind, got %#v", summary)
	}
	if !containsString(summary.MutatedColumns, "id") || !containsString(summary.MutatedColumns, "email") || !containsString(summary.MutatedColumns, "created_at") {
		t.Fatalf("expected parser-backed create table columns, got %#v", summary)
	}
}

func TestMySQLSummaryCapturesColumnsAndPredicates(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "mysql"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "CREATE TABLE `users` (`id` BIGINT AUTO_INCREMENT PRIMARY KEY, `email` VARCHAR(255), `name` VARCHAR(255));\nUPDATE `users` SET `email` = 'x@example.com' WHERE `id` = 1;\nSELECT `id`, `email` FROM `users` WHERE `name` = 'x';"
	if err := os.WriteFile(filepath.Join(repo, "db", "mysql", "users.sql"), []byte(content), 0o600); err != nil {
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
	summary := result.SQLSummaries["db/mysql/users.sql"]
	if summary.Dialect != string(SQLDialectMySQL) {
		t.Fatalf("expected mysql summary, got %#v", summary)
	}
	if !containsString(summary.MutatedColumns, "id") || !containsString(summary.MutatedColumns, "email") || !containsString(summary.MutatedColumns, "name") {
		t.Fatalf("expected mysql parser-backed columns, got %#v", summary)
	}
	if !containsString(summary.SelectedColumns, "id") || !containsString(summary.SelectedColumns, "email") {
		t.Fatalf("expected mysql select columns, got %#v", summary)
	}
	if !summary.HasWhere || !containsString(summary.PredicateColumns, "id") || !containsString(summary.PredicateColumns, "name") {
		t.Fatalf("expected mysql predicate columns, got %#v", summary)
	}
}

func TestTiDBSummaryCapturesColumnsAndPredicates(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n\nrequire github.com/pingcap/tidb v1.1.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "tidb"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "CREATE TABLE users (id BIGINT PRIMARY KEY, email VARCHAR(255), name VARCHAR(255));\nUPDATE users SET email = 'x@example.com' WHERE id = 1;\nSELECT id, email FROM users WHERE name = 'x';"
	if err := os.WriteFile(filepath.Join(repo, "db", "tidb", "users.sql"), []byte(content), 0o600); err != nil {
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
	summary := result.SQLSummaries["db/tidb/users.sql"]
	if summary.Dialect != string(SQLDialectTiDB) {
		t.Fatalf("expected tidb summary, got %#v", summary)
	}
	if !containsString(summary.MutatedColumns, "id") || !containsString(summary.MutatedColumns, "email") || !containsString(summary.MutatedColumns, "name") {
		t.Fatalf("expected tidb parser-backed columns, got %#v", summary)
	}
	if !containsString(summary.SelectedColumns, "id") || !containsString(summary.SelectedColumns, "email") {
		t.Fatalf("expected tidb select columns, got %#v", summary)
	}
	if !summary.HasWhere || !containsString(summary.PredicateColumns, "id") || !containsString(summary.PredicateColumns, "name") {
		t.Fatalf("expected tidb predicate columns, got %#v", summary)
	}
}

func TestRemainingDialectSummariesParse(t *testing.T) {
	cases := []struct {
		dir     string
		content string
		want    string
	}{
		{dir: "mariadb", content: "SELECT id, email FROM users WHERE id = 1;", want: string(SQLDialectMariaDB)},
		{dir: "snowflake", content: "SELECT id, email FROM users QUALIFY ROW_NUMBER() OVER (PARTITION BY id ORDER BY id) = 1;", want: string(SQLDialectSnowflake)},
		{dir: "trino", content: "SELECT id, email FROM users;", want: string(SQLDialectTrino)},
		{dir: "tsql", content: "SELECT TOP 1 id, email FROM users;", want: string(SQLDialectTSQL)},
		{dir: "googlesql", content: "SELECT id, email FROM users;", want: string(SQLDialectGoogleSQL)},
		{dir: "redshift", content: "SELECT id, email FROM users;", want: string(SQLDialectRedshift)},
	}
	for _, tc := range cases {
		t.Run(tc.want, func(t *testing.T) {
			home := t.TempDir()
			repo := t.TempDir()
			if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(repo, "db", tc.dir), 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(repo, "db", tc.dir, "query.sql")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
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
			summary := result.SQLSummaries["db/"+tc.dir+"/query.sql"]
			if summary.Dialect != tc.want {
				t.Fatalf("expected %s summary, got %#v", tc.want, summary)
			}
			if len(summary.StatementKinds) == 0 {
				t.Fatalf("expected statement kinds, got %#v", summary)
			}
		})
	}
}

func TestGoModuleSummariesAndPatterns(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "svc"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package svc

import "os"

func WrapClient() string { return helper() }
func helper() string { return os.Getenv("X") }
func UseA() string { return WrapClient() }
func UseB() string { return WrapClient() }
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "svc", "svc.go"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	testCode := `package svc
import "testing"
func TestUseA(t *testing.T) {}`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "svc", "svc_test.go"), []byte(testCode), 0o600); err != nil {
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
	mod := result.ModuleSummaries["pkg/svc"]
	if mod.PackageName != "svc" || !mod.HasTests || !containsString(mod.ExportedSymbols, "WrapClient") {
		t.Fatalf("unexpected module summary: %#v", mod)
	}
	if len(mod.ApprovedWrappers) == 0 || len(mod.Patterns) == 0 {
		t.Fatalf("expected wrapper/pattern data, got %#v", mod)
	}
	if len(result.RepoPatterns) == 0 {
		t.Fatalf("expected mined repo patterns")
	}
}

func TestStage2GoMediumRules(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

import (
	"context"
	"net/http"
	"os"
	"sync"
)

type Request struct{ Path string }
type TransportDTO struct{}

var mu sync.Mutex

func Leaky(dto transportDTO) transportDTO { return dto }
type transportDTO struct{}

func Danger(req Request) error {
	mu.Lock()
	defer mu.Unlock()
	_, _ = os.ReadFile(req.Path)
	return nil
}

func Sink(req Request) (*http.Request, error) {
	return http.NewRequest("GET", req.Path, nil)
}

func Retry(ctx context.Context) error {
	for {
		if _, err := http.Get("https://example.com"); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertFindingRule(t, result, "performance_lock_plus_io")
	assertFindingRule(t, result, "security_input_to_sink")
	assertFindingRule(t, result, "reliability_retry_cancellation_obligation")
	assertFindingRule(t, result, "qa_precise_test_obligations")
}

func TestStage2GoMediumRuleExpansion(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
architecture:
  utility_packages: [helpers/shared]
security:
  validation_helpers: [ValidateRequest]
  auth_helpers: [Authorize]
performance:
  dependency_fanout_threshold: 2
  layer_span_threshold: 2
  batch_helpers: [BatchDelete]
observability:
  trace_helpers: [StartSpan]
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{
		filepath.Join(repo, "pkg", "service"),
		filepath.Join(repo, "pkg", "helpers", "shared"),
		filepath.Join(repo, "pkg", "domain"),
		filepath.Join(repo, "pkg", "config"),
		filepath.Join(repo, "pkg", "runtime", "store"),
		filepath.Join(repo, "pkg", "runtime", "httpclient"),
		filepath.Join(repo, "pkg", "orchestrator"),
		filepath.Join(repo, "pkg", "worker"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	serviceCode := `package service

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"

	"example.com/test/pkg/config"
	"example.com/test/pkg/domain"
	"example.com/test/pkg/helpers/shared"
	"example.com/test/pkg/orchestrator"
	"example.com/test/pkg/runtime/httpclient"
	"example.com/test/pkg/runtime/store"
)

type Request struct {
	Path    string
	URL     string
	Token   string
	ID      string
	IDs     []string
	Payload []byte
}

type SQLResponse struct{}

var mu sync.Mutex

func HandleUpdate(req Request) error {
	mu.Lock()
	defer mu.Unlock()
	f, _ := os.Open(req.Path)
	_ = f
	_, _ = http.Get(req.URL)
	if req.Path != "" {
		log.Printf("token=%s", req.Token)
	}
	var payload map[string]any
	_ = json.Unmarshal(req.Payload, &payload)
	for range req.IDs {
		bucket := []string{}
		bucket = append(bucket, req.ID)
		_, _ = http.Get(req.URL)
		_, _ = http.Get(req.URL)
		_ = bucket
	}
	_, _ = config.Load, domain.Normalize, orchestrator.Run, httpclient.New, shared.CallAdapter
	if err := store.Delete(req.ID); err != nil {
		return err
	}
	if err := shared.CallAdapter(req.URL); err != nil {
		return err
	}
	return nil
}

func RetryDelete(ctx context.Context, req Request) error {
	for {
		if err := store.Delete(req.ID); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func Traceless(ctx context.Context, req Request) error {
	_, _ = http.NewRequest("GET", req.URL, nil)
	metrics.WithLabelValues(req.ID, req.Path).Inc()
	return nil
}

func AnotherLocked(req Request) error {
	mu.Lock()
	defer mu.Unlock()
	return shared.CallAdapter(req.URL)
}

func SQLResponseForRequest(req Request) string {
	return req.Token
}

func WrapDelete(id string) error {
	return store.Delete(id)
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(serviceCode), 0o600); err != nil {
		t.Fatal(err)
	}
	serviceTest := `package service

import "testing"

func TestHandleUpdateWithMockClient(t *testing.T) {
	mockClient := struct{}{}
	_ = mockClient
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service_test.go"), []byte(serviceTest), 0o600); err != nil {
		t.Fatal(err)
	}
	sharedCode := `package shared

import (
	"net/http"

	"example.com/test/pkg/runtime/store"
)

func CallAdapter(rawURL string) error {
	_, _ = http.Get(rawURL)
	return store.Delete(rawURL)
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "helpers", "shared", "shared.go"), []byte(sharedCode), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "domain", "domain.go"), []byte(`package domain

import "example.com/test/pkg/helpers/shared"

func Normalize(v string) string {
	_ = shared.CallAdapter
	return v
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "config", "config.go"), []byte(`package config

func Load() string { return "" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "runtime", "store", "store.go"), []byte(`package store

func Delete(id string) error { return nil }
func BatchDelete(ids []string) error { return nil }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "runtime", "httpclient", "client.go"), []byte(`package httpclient

func New() struct{} { return struct{}{} }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "orchestrator", "orchestrator.go"), []byte(`package orchestrator

func Run() {}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	workerCode := `package worker

import "net/http"

func Process(message string) error {
	for {
		if _, err := http.Get(message); err == nil {
			return nil
		}
	}
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "worker", "worker.go"), []byte(workerCode), 0o600); err != nil {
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
	for _, ruleID := range []string{
		"arch_context_propagation",
		"arch_resource_lifecycle",
		"arch_cross_layer_utils",
		"security_missing_validation",
		"security_missing_authorization",
		"security_ssrf_patterns",
		"security_unsafe_deserialization",
		"security_secret_propagation",
		"qa_edge_case_obligations",
		"qa_retry_logic_untested",
		"qa_regression_obligations",
		"performance_missing_batching",
		"performance_cache_inefficiency",
		"performance_memory_growth",
		"reliability_retry_non_idempotent",
		"reliability_partial_failure",
		"reliability_failover_poison_gap",
		"reliability_resource_leaks",
		"observability_trace_propagation",
		"observability_business_metrics",
		"observability_high_cardinality_metrics",
		"maintainability_poor_cohesion",
		"maintainability_concept_leakage",
		"maintainability_over_abstraction",
	} {
		assertFindingRule(t, result, ruleID)
	}
}

func TestParseUnifiedDiffPaths(t *testing.T) {
	diff := `diff --git a/pkg/a.go b/pkg/a.go
index 123..456 100644
--- a/pkg/a.go
+++ b/pkg/a.go
@@ -1 +1 @@
-old
+new
diff --git a/pkg/b_test.go b/pkg/b_test.go
--- a/pkg/b_test.go
+++ b/pkg/b_test.go
`
	paths := parseUnifiedDiffPaths(diff)
	if strings.Join(paths, ",") != "pkg/a.go,pkg/b_test.go" {
		t.Fatalf("unexpected diff paths: %#v", paths)
	}
}

func TestLoadReviewPolicyAndAnalyzeFileConstraints(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
layers:
  - name: service
    may_import: [domain]
banned_imports:
  - package: net/http
    allowed_in: [transport]
security:
  banned_apis: [fmt.Printf]
qa:
  require_tests_for: [public_api_changes]
performance:
  hot_path_tags: [handler]
wrappers: [ClientWrapper]
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

import (
	"fmt"
	"net/http"
)

func Serve() { fmt.Printf("%s", http.MethodGet) }
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	resp := rt.AnalyzeFile("pkg/service/service.go", result)
	if !containsString(resp.Constraints, "do not import net/http outside transport") {
		t.Fatalf("expected banned import constraint, got %#v", resp)
	}
	if !containsString(resp.Constraints, "avoid banned APIs: fmt.Printf") {
		t.Fatalf("expected banned api constraint, got %#v", resp)
	}
	if !containsString(resp.RecommendedPatterns, "ClientWrapper") {
		t.Fatalf("expected wrapper recommendation, got %#v", resp)
	}
}

func TestLoadReviewPolicyMediumExtensions(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
architecture:
  context_wrappers: [DoWithContext]
  resource_openers: [AcquireLease]
  resource_closers: [ReleaseLease]
  utility_packages: [pkg/shared]
security:
  validation_helpers: [ValidateRequest]
  auth_helpers: [Authorize]
  secret_field_patterns: [session_token]
performance:
  dependency_fanout_threshold: 4
  layer_span_threshold: 2
  batch_helpers: [BatchWrite]
  cache_helpers: [LookupCached]
observability:
  business_metric_prefixes: [payments_]
  trace_helpers: [StartSpan]
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadReviewPolicy(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Architecture.ContextWrappers) != 1 || loaded.Architecture.ContextWrappers[0] != "DoWithContext" {
		t.Fatalf("unexpected architecture wrappers: %#v", loaded.Architecture.ContextWrappers)
	}
	if len(loaded.Security.ValidationHelpers) != 1 || loaded.Security.ValidationHelpers[0] != "ValidateRequest" {
		t.Fatalf("unexpected validation helpers: %#v", loaded.Security.ValidationHelpers)
	}
	if loaded.Performance.DependencyFanoutThreshold != 4 || loaded.Performance.LayerSpanThreshold != 2 {
		t.Fatalf("unexpected performance thresholds: %#v", loaded.Performance)
	}
	if len(loaded.Observability.BusinessMetricPrefixes) != 1 || loaded.Observability.BusinessMetricPrefixes[0] != "payments_" {
		t.Fatalf("unexpected observability prefixes: %#v", loaded.Observability.BusinessMetricPrefixes)
	}
}

func TestStage2GoMediumPolicyDrivenExtensions(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
architecture:
  context_wrappers: [DoWithContext]
  resource_openers: [AcquireLease]
  resource_closers: [ReleaseLease]
security:
  secret_field_patterns: [credential]
performance:
  cache_helpers: [LookupCached]
observability:
  business_metric_prefixes: [orders_]
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

import (
	"context"
	"log"
)

type lease struct{}

func AcquireLease() lease { return lease{} }
func ReleaseLease(l lease) {}
func DoWithContext(ctx context.Context) error { return nil }
func Do() error { return nil }
func LookupCached(key string) string { return key }

var metrics metricSet
var db dbClient

type metricSet struct{}
func (metricSet) Counter(name string) metricCounter { return metricCounter{} }
type metricCounter struct{}
func (metricCounter) Inc() {}
type dbClient struct{}
func (dbClient) Query(q string) error { return nil }

func Process(ctx context.Context, credential string) error {
	l := AcquireLease()
	_ = l
	_ = Do()
	_ = db.Query("select 1")
	_ = db.Query("select 1")
	metrics.Counter("orders_created").Inc()
	log.Printf("%s", credential)
	return nil
}

func ReturnCredential(credential string) string {
	return credential
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertFindingRule(t, result, "arch_context_propagation")
	assertFindingRule(t, result, "arch_resource_lifecycle")
	assertFindingRule(t, result, "security_secret_propagation")
	assertFindingRule(t, result, "performance_cache_inefficiency")
	assertNoFindingForRuleSubject(t, result, "observability_business_metrics", "pkg/service")
	assertFindingDetailContains(t, result, "arch_context_propagation", "context-aware variant exists")
	assertFindingDetailContains(t, result, "arch_resource_lifecycle", "ReleaseLease")
	assertFindingDetailContains(t, result, "performance_cache_inefficiency", "cache helpers exist elsewhere")
}

func TestStage2SQLMediumObligationsAndRepoSummary(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "db", "postgres", "users.sql"), []byte(`UPDATE users SET status = 'disabled' WHERE id = $1;`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "db", "postgres", "schema.cql"), []byte(`CREATE TABLE users (id uuid PRIMARY KEY, email text);`), 0o600); err != nil {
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
	assertFindingRule(t, result, "qa_edge_case_obligations")
	assertFindingRule(t, result, "qa_regression_obligations")
	assertFindingDetailContains(t, result, "qa_regression_obligations", "SQL/CQL files")
	assertFindingDetailContains(t, result, "qa_edge_case_obligations", "db/postgres/users.sql")
}

func TestMediumArtifactPathsAndCacheCategories(t *testing.T) {
	filePath := artifactCachePath(goMediumFileRuleSpecs["arch_context_propagation"], "abc123")
	if filePath != "artifacts/files/go_medium/arch_context_propagation/abc123.json" {
		t.Fatalf("unexpected medium file artifact path: %s", filePath)
	}
	if category := cacheCategory(filePath); category != "file_go_medium" {
		t.Fatalf("unexpected medium file cache category: %s", category)
	}

	pkgPath := artifactCachePath(goMediumPackageRuleSpecs["qa_regression_obligations"], "def456")
	if pkgPath != "artifacts/packages/go_medium/qa_regression_obligations/def456.json" {
		t.Fatalf("unexpected medium package artifact path: %s", pkgPath)
	}
	if category := cacheCategory(pkgPath); category != "package_go_medium" {
		t.Fatalf("unexpected medium package cache category: %s", category)
	}

	repoPath := artifactCachePath(goMediumRepoRuleSpecs["qa_regression_obligations"], "ghi789")
	if repoPath != "artifacts/repo/medium/qa_regression_obligations/ghi789.json" {
		t.Fatalf("unexpected medium repo artifact path: %s", repoPath)
	}
	if category := cacheCategory(repoPath); category != "repo_medium" {
		t.Fatalf("unexpected medium repo cache category: %s", category)
	}
}

func TestDeterministicMediumFindingsPromoteFailures(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
architecture:
  context_wrappers: [DoWithContext]
  resource_openers: [AcquireLease]
  resource_closers: [ReleaseLease]
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

import "context"

type lease struct{}

func AcquireLease() lease { return lease{} }
func ReleaseLease(l lease) {}
func DoWithContext(ctx context.Context) error { return nil }
func Do() error { return nil }

func Process(ctx context.Context) error {
	l := AcquireLease()
	_ = l
	return Do()
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertRuleStatus(t, result, "arch_context_propagation", StatusFail)
	assertRuleStatus(t, result, "arch_resource_lifecycle", StatusFail)
	assertRuleStatus(t, result, "reliability_resource_leaks", StatusFail)
	assertFindingStatus(t, result, "arch_context_propagation", StatusFail)
	assertFindingStatus(t, result, "arch_resource_lifecycle", StatusFail)
}

func TestChangedPathsDriveRegressionObligations(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(`package service

import "context"

func Exported(ctx context.Context) error {
	if err := call(); err != nil {
		return err
	}
	return nil
}

func call() error { return nil }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "db", "postgres", "users.sql"), []byte(`UPDATE users SET status = 'disabled' WHERE id = $1;`), 0o600); err != nil {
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
	result, err := rt.ValidatePaths(context.Background(), []string{"pkg/service/service.go", "db/postgres/users.sql"})
	if err != nil {
		t.Fatal(err)
	}
	assertFindingRule(t, result, "qa_regression_obligations")
	assertFindingDetailContains(t, result, "qa_regression_obligations", "changed Go files with exported API surface changes")
	assertFindingDetailContains(t, result, "qa_regression_obligations", "changed SQL/CQL files")
	assertFindingDetailContains(t, result, "qa_regression_obligations", "pkg/service/service.go changes exported Go API surface")
	assertFindingDetailContains(t, result, "qa_regression_obligations", "db/postgres/users.sql is a changed query or migration file")
}

func TestValidateTurnUsesSemanticGoDiffsForRegressionObligations(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "pkg", "service", "service.go")
	beforeCode := `package service

func Exported(input string) string { return input }
`
	if err := os.WriteFile(path, []byte(beforeCode), 0o600); err != nil {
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
	before, err := rt.CaptureSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	afterCode := `package service

func Exported(input string, force bool) string {
	if force {
		return input
	}
	return ""
}
`
	if err := os.WriteFile(path, []byte(afterCode), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := rt.ValidateTurn(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	assertFindingDetailContains(t, result, "qa_regression_obligations", "changes exported signatures (Exported)")
}

func TestValidateTurnUsesSemanticSQLDiffsForRegressionObligations(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "db", "postgres", "users.sql")
	if err := os.WriteFile(path, []byte(`SELECT id FROM users;`), 0o600); err != nil {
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
	before, err := rt.CaptureSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`UPDATE users SET status = 'disabled' WHERE id = $1;`), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := rt.ValidateTurn(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	assertFindingDetailContains(t, result, "qa_regression_obligations", "changes query or migration semantics")
}

func TestValidateTurnUsesPackageSemanticDriftForArchitectureFindings(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
architecture:
  utility_packages: [shared]
performance:
  dependency_fanout_threshold: 1
  layer_span_threshold: 1
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{
		filepath.Join(repo, "pkg", "shared"),
		filepath.Join(repo, "pkg", "service"),
		filepath.Join(repo, "pkg", "domain"),
		filepath.Join(repo, "pkg", "repo"),
		filepath.Join(repo, "pkg", "httpclient"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "repo", "repo.go"), []byte(`package repo

func Save(v string) error { return nil }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "httpclient", "client.go"), []byte(`package httpclient

func Get() error { return nil }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeShared := `package shared

func Normalize(v string) string { return v }
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "shared", "shared.go"), []byte(beforeShared), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(`package service

import "example.com/test/pkg/shared"

func Use(v string) string { return shared.Normalize(v) }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "domain", "domain.go"), []byte(`package domain

import "example.com/test/pkg/shared"

func Use(v string) string { return shared.Normalize(v) }
`), 0o600); err != nil {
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
	before, err := rt.CaptureSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	afterShared := `package shared

import (
	"net/http"

	"example.com/test/pkg/httpclient"
	"example.com/test/pkg/repo"
)

type RequestDTO struct{}

func Normalize(v string) string {
	_, _ = http.Get("https://example.com")
	_ = httpclient.Get()
	_ = repo.Save(v)
	return v
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "shared", "shared.go"), []byte(afterShared), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := rt.ValidateTurn(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	assertFindingDetailContains(t, result, "arch_cross_layer_utils", "newly exposes cross-layer shortcut behavior")
	assertFindingDetailContains(t, result, "arch_dependency_explosion", "dependency spread grew")
	assertFindingDetailContains(t, result, "maintainability_poor_cohesion", "responsibility spread grew")
}

func TestAnalyzeModuleSurfacesMediumPackageFindings(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

import (
	"context"
	"net/http"
	"sync"
)

var mu sync.Mutex

func Process(ctx context.Context, values []string) error {
	for {
		mu.Lock()
		_, _ = http.Get("https://example.com")
		mu.Unlock()
		return nil
	}
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	resp := rt.AnalyzeModule("pkg/service", result)
	if !containsString(resp.Hazards, "module performs external IO") ||
		!containsString(resp.Hazards, "module has retry-sensitive logic") {
		t.Fatalf("expected module hazards from medium findings, got %#v", resp)
	}
	if !containsString(resp.TestObligations, "package has retry paths; add retry exhaustion and cancellation tests") {
		t.Fatalf("expected module test obligations from medium findings, got %#v", resp)
	}
}

func TestMediumSelectorTaintAndPackageLocalContextWrappers(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
architecture:
  context_wrappers: [DoWithContext]
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "other"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "other", "ctx.go"), []byte(`package other

import "context"

func DoWithContext(ctx context.Context) error { return nil }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	code := `package service

import (
	"context"
	"net/http"

	"example.com/test/pkg/other"
)

type Request struct {
	Config Config
}

type Config struct {
	Endpoint string
}

func Counter() error { return nil }

func Flow(ctx context.Context, req Request) error {
	cfg := req.Config
	_ = Counter()
	_ = other.DoWithContext
	_, _ = http.Get(cfg.Endpoint)
	return nil
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertFindingRule(t, result, "security_input_to_sink")
	assertNoFindingDetailContains(t, result, "arch_context_propagation", "Counter while a context-aware variant exists")
}

func TestMediumGenericResourceLifecycle(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "worker"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package worker

type worker struct{}

func StartWorker() worker { return worker{} }

func Run() error {
	w := StartWorker()
	_ = w
	return nil
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "worker", "worker.go"), []byte(code), 0o600); err != nil {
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
	assertFindingRule(t, result, "arch_resource_lifecycle")
	assertFindingDetailContains(t, result, "arch_resource_lifecycle", "without Stop")
}

func TestInterproceduralHelperTaintValidationAndAuth(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

import "os"

type Request struct {
	Path string
	ID   string
}

func pathFrom(req Request) string { return req.Path }

func validateReq(req Request) {
	ValidatePath(req.Path)
}

func authorizeReq(req Request) {
	Authorize(req.ID)
}

func openPath(path string) error {
	_, _ = os.Open(path)
	return nil
}

func Delete(id string) error { return nil }
func ValidatePath(path string) {}
func Authorize(id string) {}

func Handle(req Request) error {
	validateReq(req)
	authorizeReq(req)
	p := pathFrom(req)
	if err := openPath(p); err != nil {
		return err
	}
	return Delete(req.ID)
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertFindingRule(t, result, "security_input_to_sink")
	assertFindingDetailContains(t, result, "security_input_to_sink", "via helper openPath")
	assertNoFindingRule(t, result, "security_missing_validation")
	assertNoFindingRule(t, result, "security_missing_authorization")
}

func TestTwoHopHelperFlowAndGuardDominance(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

import "os"

type Request struct {
	Path string
	ID   string
}

func pathFrom(req Request) string { return normalizePath(req.Path) }
func normalizePath(path string) string { return path }
func ValidatePath(path string) bool { return true }
func Authorize(id string) bool { return true }
func Delete(id string) error { return nil }

func openPath(path string) error {
	_, _ = os.Open(path)
	return nil
}

func Handle(req Request) error {
	if ValidatePath(req.Path) {
		p := pathFrom(req)
		if err := openPath(p); err != nil {
			return err
		}
	}
	if Authorize(req.ID) {
		return Delete(req.ID)
	}
	return nil
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertFindingRule(t, result, "security_input_to_sink")
	assertFindingDetailContains(t, result, "security_input_to_sink", "via helper openPath")
	assertNoFindingRule(t, result, "security_missing_validation")
	assertNoFindingRule(t, result, "security_missing_authorization")
}

func TestConditionalResourceFinalizationStaysWarning(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "worker"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package worker

type resource struct{}

func StartWorker() resource { return resource{} }

func Run(flag bool) error {
	r := StartWorker()
	if flag {
		r.Stop()
	}
	return nil
}

func (resource) Stop() {}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "worker", "worker.go"), []byte(code), 0o600); err != nil {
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
	assertFindingDetailContains(t, result, "arch_resource_lifecycle", "only conditionally finalizes")
	assertRuleStatus(t, result, "arch_resource_lifecycle", StatusWarning)
	assertRuleStatus(t, result, "reliability_resource_leaks", StatusWarning)
}

func TestCompensationSuppressesPartialFailure(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

func publish() error { return nil }
func writeState() error { return nil }
func cleanup() {}

func Process() error {
	if err := publish(); err != nil {
		return err
	}
	if err := writeState(); err != nil {
		cleanup()
		return err
	}
	return nil
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertNoFindingRule(t, result, "reliability_partial_failure")
}

func TestRetryScopePrecisionAvoidsNonRetryMutations(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

import "net/http"

func retryStatus() error { return nil }
func Delete(id string) error { return nil }

func Process(id string) error {
	if err := retryStatus(); err != nil {
		return err
	}
	_, _ = http.Get("https://example.com")
	return Delete(id)
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertNoFindingRule(t, result, "reliability_retry_non_idempotent")
	assertNoFindingRule(t, result, "performance_retry_amplification")
}

func TestStructuredMetricParsingImprovesObservabilityRules(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
observability:
  business_metric_prefixes: [orders_]
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "service"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package service

type metricSet struct{}
type metricCounter struct{}

func (metricSet) Counter(name string) metricCounter { return metricCounter{} }
func (metricSet) WithLabelValues(values ...string) metricCounter { return metricCounter{} }
func (metricCounter) Inc() {}

var metrics metricSet

func Handle(orderID string) error {
	metrics.Counter("orders_created_total").Inc()
	metrics.WithLabelValues(orderID, "static").Inc()
	return nil
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(code), 0o600); err != nil {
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
	assertNoFindingForRuleSubject(t, result, "observability_business_metrics", "pkg/service")
	assertFindingRule(t, result, "observability_high_cardinality_metrics")
}

func TestUtilityPackageNeedsLeakyBehaviorForCrossLayerFinding(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	policy := `version: 1
architecture:
  utility_packages: [shared]
`
	if err := os.WriteFile(filepath.Join(repo, ".juju", "review-policy.yaml"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{
		filepath.Join(repo, "pkg", "service"),
		filepath.Join(repo, "pkg", "domain"),
		filepath.Join(repo, "pkg", "shared"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "shared", "shared.go"), []byte(`package shared

func Normalize(v string) string { return v }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(`package service

import "example.com/test/pkg/shared"

func Use(v string) string { return shared.Normalize(v) }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "domain", "domain.go"), []byte(`package domain

import "example.com/test/pkg/shared"

func Use(v string) string { return shared.Normalize(v) }
`), 0o600); err != nil {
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
	assertNoFindingForRuleSubject(t, result, "arch_cross_layer_utils", "pkg/shared")
}

func TestPackageLevelCohesionFinding(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{
		filepath.Join(repo, "pkg", "service"),
		filepath.Join(repo, "pkg", "repo"),
		filepath.Join(repo, "pkg", "httpclient"),
		filepath.Join(repo, "pkg", "formatting"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "repo", "repo.go"), []byte(`package repo

func Save(v string) error { return nil }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "httpclient", "client.go"), []byte(`package httpclient

func Get() error { return nil }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "formatting", "fmt.go"), []byte(`package formatting

func Format(v string) string { return v }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	service := `package service

import (
	"fmt"
	"net/http"
	"sync"

	"example.com/test/pkg/formatting"
	"example.com/test/pkg/httpclient"
	"example.com/test/pkg/repo"
)

var mu sync.Mutex

func Process(v string) error {
	mu.Lock()
	defer mu.Unlock()
	_ = formatting.Format(v)
	_ = httpclient.Get()
	_ = repo.Save(v)
	_, _ = http.Get("https://example.com")
	fmt.Sprintf("%s", v)
	return nil
}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "service", "service.go"), []byte(service), 0o600); err != nil {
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
	assertFindingRule(t, result, "maintainability_poor_cohesion")
	assertFindingDetailContains(t, result, "maintainability_poor_cohesion", "package mixes")
}

func assertFindingDetailContains(t *testing.T, result *RunResult, ruleID, fragment string) {
	t.Helper()
	for _, finding := range result.Findings {
		if finding.RuleID == ruleID && strings.Contains(finding.Detail, fragment) {
			return
		}
	}
	t.Fatalf("expected finding for rule %s containing %q, got %#v", ruleID, fragment, result.Findings)
}

func assertNoFindingForRuleSubject(t *testing.T, result *RunResult, ruleID, subject string) {
	t.Helper()
	for _, finding := range result.Findings {
		if finding.RuleID == ruleID && finding.Subject == subject {
			t.Fatalf("unexpected finding for rule %s on %s: %#v", ruleID, subject, finding)
		}
	}
}

func assertNoFindingDetailContains(t *testing.T, result *RunResult, ruleID, fragment string) {
	t.Helper()
	for _, finding := range result.Findings {
		if finding.RuleID == ruleID && strings.Contains(finding.Detail, fragment) {
			t.Fatalf("unexpected finding for rule %s containing %q: %#v", ruleID, fragment, finding)
		}
	}
}

func assertRuleStatus(t *testing.T, result *RunResult, ruleID string, want Status) {
	t.Helper()
	for _, rt := range result.ReviewTypes {
		for _, rule := range rt.RuleResults {
			if rule.RuleID == ruleID {
				if rule.Status != want {
					t.Fatalf("unexpected status for rule %s: got %s want %s", ruleID, rule.Status, want)
				}
				return
			}
		}
	}
	t.Fatalf("rule %s not found in review results", ruleID)
}

func assertFindingStatus(t *testing.T, result *RunResult, ruleID string, want Status) {
	t.Helper()
	for _, finding := range result.Findings {
		if finding.RuleID == ruleID {
			if finding.Status != want {
				t.Fatalf("unexpected finding status for rule %s: got %s want %s", ruleID, finding.Status, want)
			}
			return
		}
	}
	t.Fatalf("finding for rule %s not found", ruleID)
}

func TestPackContextBudgeting(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "svc"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := `package svc

func WrapClient() {}
func Use() {}
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "svc", "svc.go"), []byte(code), 0o600); err != nil {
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
	result, err := rt.ValidatePaths(context.Background(), []string{"pkg/svc/svc.go"})
	if err != nil {
		t.Fatal(err)
	}
	packed := rt.PackContext("update wrapper", []string{"pkg/svc/svc.go"}, 2, result)
	if len(packed.Items) == 0 || len(packed.Items) > 2 {
		t.Fatalf("unexpected packed items: %#v", packed)
	}
}

func TestVerifyPatchFile(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "a.go"), []byte("package pkg\n\nfunc A() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	diffPath := filepath.Join(repo, "change.diff")
	diff := `diff --git a/pkg/a.go b/pkg/a.go
index 123..456 100644
--- a/pkg/a.go
+++ b/pkg/a.go
@@ -1 +1 @@
-func A() {}
+func A() { println("x") }
`
	if err := os.WriteFile(diffPath, []byte(diff), 0o600); err != nil {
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
	patch, err := rt.VerifyPatchFile(context.Background(), diffPath)
	if err != nil {
		t.Fatal(err)
	}
	if patch == nil || len(patch.ChangedFiles) != 1 || patch.ChangedFiles[0] != "pkg/a.go" {
		t.Fatalf("unexpected patch result: %#v", patch)
	}
	if len(patch.VerifiedFiles) != 1 || patch.VerifiedFiles[0] != "pkg/a.go" {
		t.Fatalf("unexpected verified files: %#v", patch)
	}
	if len(patch.Advisories) == 0 {
		t.Fatalf("expected patch advisories")
	}
}

func TestValidateWorkspaceFlagsInvalidPostgresSQL(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n\nrequire github.com/jackc/pgx/v5 v5.7.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "postgres"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "db", "postgres", "broken.sql"), []byte("SELECT FROM users RETURNING ;"), 0o600); err != nil {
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
	assertFindingRule(t, result, "quality_sql_parseable")
}

func TestSQLDialectResolutionUsesMySQLSyntax(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db", "mysql"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "CREATE TABLE `users` (`id` BIGINT AUTO_INCREMENT PRIMARY KEY, `email` VARCHAR(255));"
	if err := os.WriteFile(filepath.Join(repo, "db", "mysql", "users.sql"), []byte(content), 0o600); err != nil {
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
	snap, err := rt.CaptureSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.resolveSQLDialect(context.Background(), newRunState(), snap, "db/mysql/users.sql", content, snap.Files["db/mysql/users.sql"], true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dialect != string(SQLDialectMySQL) {
		t.Fatalf("expected mysql dialect, got %#v", res)
	}
}

func TestSQLDialectResolutionUsesPackageJSONHints(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "package.json"), []byte(`{"dependencies":{"pg":"^8.0.0"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "SELECT now();"
	if err := os.WriteFile(filepath.Join(repo, "db", "query.sql"), []byte(content), 0o600); err != nil {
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
	snap, err := rt.CaptureSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.resolveSQLDialect(context.Background(), newRunState(), snap, "db/query.sql", content, snap.Files["db/query.sql"], true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dialect != string(SQLDialectPostgreSQL) {
		t.Fatalf("expected postgresql dialect from package.json hints, got %#v", res)
	}
}

func TestSQLSummaryCapturesJoinAndWindowUsage(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "package.json"), []byte(`{"dependencies":{"pg":"^8.0.0"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/test\n\ngo 1.26.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "db"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := `SELECT u.id, ROW_NUMBER() OVER (PARTITION BY u.org_id ORDER BY u.id) AS rn
FROM users u
JOIN orgs o ON o.id = u.org_id;`
	if err := os.WriteFile(filepath.Join(repo, "db", "analytic.sql"), []byte(content), 0o600); err != nil {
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
	summary := result.SQLSummaries["db/analytic.sql"]
	if summary.JoinCount != 1 {
		t.Fatalf("expected one join, got %#v", summary)
	}
	if !summary.UsesWindowFunctions {
		t.Fatalf("expected window usage, got %#v", summary)
	}
	if !containsString(summary.StatementKinds, "select") {
		t.Fatalf("expected select kind, got %#v", summary)
	}
	if !containsString(summary.Objects, "users") && !containsString(summary.Objects, "orgs") {
		t.Fatalf("expected parsed relation objects, got %#v", summary)
	}
	if !containsString(summary.SelectedColumns, "u.id") && !containsString(summary.SelectedColumns, "id") {
		t.Fatalf("expected parser-backed selected columns, got %#v", summary)
	}
}

func TestSQLSummaryCapturesCQLKeyMetadata(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "schema"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := `CREATE TABLE users_by_org (
org_id uuid,
user_id uuid,
created_at timestamp,
PRIMARY KEY ((org_id), user_id, created_at)
) WITH CLUSTERING ORDER BY (user_id ASC, created_at DESC);`
	if err := os.WriteFile(filepath.Join(repo, "schema", "users.cql"), []byte(content), 0o600); err != nil {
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
	summary := result.SQLSummaries["schema/users.cql"]
	if !containsString(summary.CQLPartitionKeys, "org_id") {
		t.Fatalf("expected org_id partition key, got %#v", summary)
	}
	if !containsString(summary.CQLClusteringKeys, "user_id") || !containsString(summary.CQLClusteringKeys, "created_at") {
		t.Fatalf("expected clustering keys, got %#v", summary)
	}
	if !summary.HasDDL {
		t.Fatalf("expected ddl summary, got %#v", summary)
	}
}

func TestSQLSummaryCapturesCQLSelectAndMutationColumns(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "queries"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := `BEGIN BATCH
INSERT INTO users_by_org (org_id, user_id, email) VALUES (1, 2, 'a@example.com');
UPDATE users_by_org SET email = 'b@example.com' WHERE org_id = 1 AND user_id = 2;
SELECT user_id, email FROM users_by_org WHERE org_id = 1;
APPLY BATCH;`
	if err := os.WriteFile(filepath.Join(repo, "queries", "users.cql"), []byte(content), 0o600); err != nil {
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
	summary := result.SQLSummaries["queries/users.cql"]
	if !containsString(summary.StatementKinds, "batch") || !containsString(summary.StatementKinds, "insert") || !containsString(summary.StatementKinds, "update") || !containsString(summary.StatementKinds, "select") {
		t.Fatalf("expected cql statement kinds, got %#v", summary)
	}
	if !containsString(summary.SelectedColumns, "user_id") || !containsString(summary.SelectedColumns, "email") {
		t.Fatalf("expected selected columns, got %#v", summary)
	}
	if !containsString(summary.MutatedColumns, "org_id") || !containsString(summary.MutatedColumns, "user_id") || !containsString(summary.MutatedColumns, "email") {
		t.Fatalf("expected mutated columns, got %#v", summary)
	}
	if !summary.HasWhere || !containsString(summary.PredicateColumns, "org_id") || !containsString(summary.PredicateColumns, "user_id") {
		t.Fatalf("expected cql predicate columns, got %#v", summary)
	}
}

type fakeReviewer struct{}

func (fakeReviewer) ReviewFiles(_ context.Context, req FileAnalysisBatchRequest) (*AIFileAnalysisBatchResult, error) {
	result := &AIFileAnalysisBatchResult{
		Usage: &domain.Usage{
			PromptTokens:     domain.NewActualTokenCount(10),
			CompletionTokens: domain.NewActualTokenCount(5),
			TotalTokens:      domain.NewActualTokenCount(15),
		},
	}
	for _, file := range req.Files {
		result.Files = append(result.Files, AIAnalyzedFile{
			RelativePath: file.RelativePath,
			Summary:      "ok",
			Architecture: ArchitectureFacts{
				PrimaryResponsibility: "Simple entrypoint",
				Responsibilities:      []string{"Program entrypoint"},
				ArchitecturalRole:     "entrypoint",
				Confidence:            "high",
			},
			Security: SecurityFacts{
				Confidence: "medium",
			},
			Backend: BackendFacts{
				SideEffects: []string{"writes to stdout"},
				Confidence:  "medium",
			},
			Quality: QualityFacts{
				Confidence: "high",
			},
		})
	}
	return result, nil
}

func (fakeReviewer) ResolveSQLDialect(_ context.Context, _ SQLDialectRequest) (*SQLDialectResult, error) {
	return &SQLDialectResult{
		Dialect:    string(SQLDialectUnknown),
		Confidence: "low",
		Reason:     "test fallback",
		Usage: &domain.Usage{
			PromptTokens:     domain.NewActualTokenCount(3),
			CompletionTokens: domain.NewActualTokenCount(2),
			TotalTokens:      domain.NewActualTokenCount(5),
		},
	}, nil
}

type countingReviewer struct {
	calls int
}

func (r *countingReviewer) ReviewFiles(_ context.Context, req FileAnalysisBatchRequest) (*AIFileAnalysisBatchResult, error) {
	r.calls++
	return fakeReviewer{}.ReviewFiles(context.Background(), req)
}

func (r *countingReviewer) ResolveSQLDialect(_ context.Context, req SQLDialectRequest) (*SQLDialectResult, error) {
	return fakeReviewer{}.ResolveSQLDialect(context.Background(), req)
}

type flakyReviewer struct {
	failFileCalls    int
	failDialectCalls int
	fileCalls        int
	dialectCalls     int
}

func (r *flakyReviewer) ReviewFiles(_ context.Context, req FileAnalysisBatchRequest) (*AIFileAnalysisBatchResult, error) {
	r.fileCalls++
	if r.fileCalls <= r.failFileCalls {
		return nil, fmt.Errorf("API error (status 429): rate limited")
	}
	return fakeReviewer{}.ReviewFiles(context.Background(), req)
}

func (r *flakyReviewer) ResolveSQLDialect(_ context.Context, req SQLDialectRequest) (*SQLDialectResult, error) {
	r.dialectCalls++
	if r.dialectCalls <= r.failDialectCalls {
		return nil, fmt.Errorf("API error (status 503): overloaded")
	}
	return fakeReviewer{}.ResolveSQLDialect(context.Background(), req)
}

type batchingReviewer struct {
	batchSizes []int
}

func (r *batchingReviewer) ReviewFiles(_ context.Context, req FileAnalysisBatchRequest) (*AIFileAnalysisBatchResult, error) {
	r.batchSizes = append(r.batchSizes, len(req.Files))
	return fakeReviewer{}.ReviewFiles(context.Background(), req)
}

func (r *batchingReviewer) ResolveSQLDialect(_ context.Context, req SQLDialectRequest) (*SQLDialectResult, error) {
	return fakeReviewer{}.ResolveSQLDialect(context.Background(), req)
}

type dialectCountingReviewer struct {
	dialectCalls int
}

func (r *dialectCountingReviewer) ReviewFiles(_ context.Context, req FileAnalysisBatchRequest) (*AIFileAnalysisBatchResult, error) {
	return fakeReviewer{}.ReviewFiles(context.Background(), req)
}

func (r *dialectCountingReviewer) ResolveSQLDialect(_ context.Context, req SQLDialectRequest) (*SQLDialectResult, error) {
	r.dialectCalls++
	return &SQLDialectResult{
		Dialect:    string(SQLDialectCQL),
		Confidence: "medium",
		Reason:     "test ai fallback",
		Usage: &domain.Usage{
			PromptTokens:     domain.NewActualTokenCount(7),
			CompletionTokens: domain.NewActualTokenCount(3),
			TotalTokens:      domain.NewActualTokenCount(10),
		},
	}, nil
}

func intsToStrings(values []int) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, fmt.Sprintf("%d", value))
	}
	return out
}

type fakeCommands struct {
	gitStatus string
	gofmtErr  error
	goTestErr error
}

func (f fakeCommands) Run(_ context.Context, _ string, name string, args ...string) (string, string, int, error) {
	switch name {
	case "gofmt":
		if f.gofmtErr != nil {
			return "", "", 0, f.gofmtErr
		}
		return "", "", 0, nil
	case "go":
		if f.goTestErr != nil {
			return "", "", 0, f.goTestErr
		}
		return "ok", "", 0, nil
	case "git":
		return f.gitStatus, "", 0, nil
	default:
		return "", "", 0, nil
	}
}
