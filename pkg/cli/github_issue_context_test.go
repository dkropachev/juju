package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/review"
	githubruntime "github.com/dkropachev/juju/pkg/runtime/github"
)

type stubGitHubFetcher struct {
	result *githubruntime.Result
	err    error
	calls  []*githubruntime.Request
}

func (s *stubGitHubFetcher) Execute(ctx context.Context, input *githubruntime.Request) (*githubruntime.Result, error) {
	s.calls = append(s.calls, input)
	return s.result, s.err
}

func TestExtractGitHubIssueRefs(t *testing.T) {
	refs := extractGitHubIssueRefs("implement https://github.com/dkropachev/alternator-client-java/issues/1 and check https://github.com/dkropachev/alternator-client-java/issues/1")
	if len(refs) != 1 {
		t.Fatalf("expected 1 ref, got %d", len(refs))
	}
	if refs[0].Repo != "dkropachev/alternator-client-java" {
		t.Fatalf("repo = %q", refs[0].Repo)
	}
	if refs[0].Number != 1 {
		t.Fatalf("number = %d", refs[0].Number)
	}
	if refs[0].Kind != "issues" {
		t.Fatalf("kind = %q", refs[0].Kind)
	}
}

func TestPrefetchGitHubIssueContext(t *testing.T) {
	fetcher := &stubGitHubFetcher{
		result: &githubruntime.Result{
			Operation: "issue_get",
			Repo:      "dkropachev/alternator-client-java",
			Number:    1,
			URL:       "https://github.com/dkropachev/alternator-client-java/issues/1",
			Data: map[string]interface{}{
				"title":  "Add metrics and logging",
				"state":  "open",
				"labels": []interface{}{"enhancement"},
				"body":   "Real issue body",
			},
		},
	}
	app := &App{githubService: fetcher}
	contextText := app.prefetchGitHubIssueContext(context.Background(), "implement https://github.com/dkropachev/alternator-client-java/issues/1")
	if len(fetcher.calls) != 1 {
		t.Fatalf("expected 1 github call, got %d", len(fetcher.calls))
	}
	if !strings.Contains(contextText, "Add metrics and logging") {
		t.Fatalf("expected title in context, got %q", contextText)
	}
	if !strings.Contains(contextText, "Real issue body") {
		t.Fatalf("expected body in context, got %q", contextText)
	}
	if !strings.Contains(contextText, "Labels: enhancement") {
		t.Fatalf("expected labels in context, got %q", contextText)
	}
}

func TestInitialToolChoiceForExplicitImplementPrompt(t *testing.T) {
	app := &App{}
	choice := app.initialToolChoiceForPrompt("implement https://github.com/dkropachev/alternator-client-java/issues/1")
	if choice == nil {
		t.Fatal("expected tool choice")
	}
	if got := string(*choice); got != "implement" {
		t.Fatalf("tool choice = %q, want implement", got)
	}
}

func TestInitialToolChoiceForExplicitInvestigatePrompt(t *testing.T) {
	app := &App{}
	choice := app.initialToolChoiceForPrompt("investigate https://github.com/dkropachev/alternator-client-java/issues/1")
	if choice == nil {
		t.Fatal("expected tool choice")
	}
	if got := string(*choice); got != "investigate" {
		t.Fatalf("tool choice = %q, want investigate", got)
	}
}

func TestShouldSkipCompositeShortcutForIssueImplementPrompt(t *testing.T) {
	if !shouldSkipCompositeShortcut("implement", "implement https://github.com/dkropachev/alternator-client-java/issues/1") {
		t.Fatal("expected composite shortcut to be skipped for issue implement prompt")
	}
}

func TestShouldSkipCompositeShortcutForAnyImplementPrompt(t *testing.T) {
	if !shouldSkipCompositeShortcut("implement", "implement only touch src/main/java/Foo.java and add one method") {
		t.Fatal("expected composite shortcut to be skipped for implement prompts")
	}
}

func TestPreferredValidationCommandsPrefersPullRequestLintCompileUnit(t *testing.T) {
	commands := preferredValidationCommands([]review.RepoValidationCommand{
		{Event: "push", Kind: "lint", Command: "make lint", LocalSafe: true},
		{Event: "pull_request", Kind: "unit", Command: "make test-unit", LocalSafe: true},
		{Event: "pull_request", Kind: "compile", Command: "make compile", LocalSafe: true},
		{Event: "pull_request", Kind: "lint", Command: "make lint", LocalSafe: true},
		{Event: "pull_request", Kind: "integration", Command: "make test-all", LocalSafe: false},
	})
	if len(commands) != 3 {
		t.Fatalf("expected 3 preferred commands, got %#v", commands)
	}
	if commands[0].Command != "make lint" || commands[1].Command != "make compile" || commands[2].Command != "make test-unit" {
		t.Fatalf("unexpected preferred order: %#v", commands)
	}
}

func TestPreferredValidationCommandsUsesFastestSafeCommand(t *testing.T) {
	commands := preferredValidationCommands([]review.RepoValidationCommand{
		{Event: "pull_request", Kind: "lint", Command: "make lint", LocalSafe: true, AvgDurationMs: 120000, ObservedRuns: 5},
		{Event: "pull_request", Kind: "lint", Command: "mvn -q checkstyle:check", LocalSafe: true, AvgDurationMs: 30000, ObservedRuns: 5},
	})
	if len(commands) != 1 {
		t.Fatalf("expected 1 command, got %#v", commands)
	}
	if commands[0].Command != "mvn -q checkstyle:check" {
		t.Fatalf("expected fastest command, got %#v", commands)
	}
}

func TestShouldRetryIssueImplementationFailure(t *testing.T) {
	if !shouldRetryIssueImplementationFailure("validation command failed (make lint)") {
		t.Fatal("expected validation failure to be retryable")
	}
	if !shouldRetryIssueImplementationFailure("implement run finished without tracked file modifications") {
		t.Fatal("expected tracked write failure to be retryable")
	}
	if shouldRetryIssueImplementationFailure("github authentication failed") {
		t.Fatal("did not expect auth failure to be treated as retryable")
	}
}

func TestBuildIssueImplementationRetryPrompt(t *testing.T) {
	prompt, ok := buildIssueImplementationRetryPrompt("implement https://github.com/dkropachev/alternator-client-java/issues/1", "validation command failed (make lint)", 2)
	if !ok {
		t.Fatal("expected retry prompt")
	}
	if !strings.Contains(prompt, "<validation_retry attempt=\"2\">") {
		t.Fatalf("expected retry marker, got %q", prompt)
	}
	if !strings.Contains(prompt, "validation command failed (make lint)") {
		t.Fatalf("expected failure details, got %q", prompt)
	}
}

func TestSlugifyIssueTitle(t *testing.T) {
	got := slugifyIssueTitle("Add optional metrics and debug logging!")
	if got != "add-optional-metrics-and-debug-logging" {
		t.Fatalf("slug = %q", got)
	}
}

func TestIsNoChecksReportedError(t *testing.T) {
	if isNoChecksReportedError(context.DeadlineExceeded) {
		t.Fatal("expected generic deadline error text to be ignored")
	}
	if !isNoChecksReportedError(errors.New("gh pr checks: no checks reported on the branch")) {
		t.Fatal("expected no-checks error to be detected")
	}
}

func TestBuildDraftPRBodyUsesFilesAndValidation(t *testing.T) {
	body := buildDraftPRBody(
		githubIssueRef{
			Repo:   "dkropachev/alternator-client-java",
			Number: 1,
			URL:    "https://github.com/dkropachev/alternator-client-java/issues/1",
		},
		"Add metrics and logging for key route affinity decisions",
		[]string{
			"add backend-agnostic key route affinity metrics callbacks and stable label constants",
			"emit affinity apply/skip, cache, and partition-key discovery observability signals",
			"run the lint workflow on Java 17 so the fmt plugin can execute in CI",
		},
		[]string{
			"Updated `PartitionKeyResolverTest` to cover `testCacheHitAndMissMetrics` and `testAsyncDiscoveryReportsMetrics`",
		},
		[]review.RepoValidationCommand{
			{Command: "make lint", SourceFile: ".github/workflows/continuous-integration.yml"},
			{Command: "make test-unit", SourceFile: ".github/workflows/continuous-integration.yml"},
		},
		"abc123",
	)
	if !strings.Contains(body, "add backend-agnostic key route affinity metrics callbacks and stable label constants") {
		t.Fatalf("expected implementation summary, got %q", body)
	}
	if !strings.Contains(body, "## Testing") {
		t.Fatalf("expected test summary, got %q", body)
	}
	if !strings.Contains(body, "Updated `PartitionKeyResolverTest` to cover `testCacheHitAndMissMetrics` and `testAsyncDiscoveryReportsMetrics`") {
		t.Fatalf("expected testing detail, got %q", body)
	}
	if !strings.Contains(body, "run the lint workflow on Java 17 so the fmt plugin can execute in CI") {
		t.Fatalf("expected workflow summary, got %q", body)
	}
	if !strings.Contains(body, "`make lint` from `.github/workflows/continuous-integration.yml`") {
		t.Fatalf("expected validation command, got %q", body)
	}
	if !strings.Contains(body, "Closes #1") {
		t.Fatalf("expected closes reference, got %q", body)
	}
	if strings.Contains(body, "Issue: https://github.com/dkropachev/alternator-client-java/issues/1") {
		t.Fatalf("did not expect redundant issue URL, got %q", body)
	}
	if !strings.Contains(body, "<!-- juju:pr-fingerprint abc123 -->") {
		t.Fatalf("expected fingerprint marker, got %q", body)
	}
}

func TestNeedsDraftPRBodyUpdateUsesFingerprint(t *testing.T) {
	current := "## Summary\n- old\n\n<!-- juju:pr-fingerprint oldhash -->"
	desired := "## Summary\n- old\n\n<!-- juju:pr-fingerprint newhash -->"
	if !needsDraftPRBodyUpdate(current, desired) {
		t.Fatal("expected different fingerprints to require update")
	}

	same := "## Summary\n- old\n\n<!-- juju:pr-fingerprint samehash -->"
	if needsDraftPRBodyUpdate(same, same) {
		t.Fatal("expected identical body to skip update")
	}
}
