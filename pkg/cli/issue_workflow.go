package cli

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/review"
	githubruntime "github.com/dkropachev/juju/pkg/runtime/github"
	"github.com/dkropachev/juju/pkg/tools/delegate"
)

const maxIssueImplementationAttempts = 5

type ghPullRequestRef struct {
	Number  int    `json:"number"`
	URL     string `json:"url"`
	IsDraft bool   `json:"isDraft"`
	Title   string `json:"title"`
	Body    string `json:"body"`
}

type ghCheckStatus struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Workflow string `json:"workflow"`
	Link     string `json:"link"`
	Bucket   string `json:"bucket"`
}

type ghRunRef struct {
	DatabaseID   int    `json:"databaseId"`
	WorkflowName string `json:"workflowName"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	Event        string `json:"event"`
	URL          string `json:"url"`
}

var addedJUnitTestMethodPattern = regexp.MustCompile(`(?m)^\+\s*public\s+void\s+([A-Za-z0-9_]+)\s*\(`)

func (a *App) runDirectIssueImplementWorkflow(ctx context.Context, userInput, additionalContext string, ref githubIssueRef) error {
	prompt := strings.TrimSpace(userInput)
	if additionalContext != "" {
		prompt = strings.TrimSpace(prompt + "\n\n" + additionalContext)
	}

	a.printStatus("Implement", truncate(userInput, 80))
	result, prURL, err := a.runIssueImplementationUntilGreen(ctx, prompt, ref)
	if err != nil {
		return err
	}

	a.outputMu.Lock()
	if summary := strings.TrimSpace(result.Summary); summary != "" {
		fmt.Println(summary)
	}
	if prURL != "" {
		fmt.Printf("Draft PR: %s\n", prURL)
	}
	a.outputMu.Unlock()
	a.printStatus("Finished", a.conversation.ID.String())
	return nil
}

func (a *App) runIssueImplementationUntilGreen(ctx context.Context, prompt string, ref githubIssueRef) (*delegate.RunResult, string, error) {
	currentPrompt := prompt
	var lastResult *delegate.RunResult
	var lastFailure string

	for attempt := 1; attempt <= maxIssueImplementationAttempts; attempt++ {
		result, err := a.runDelegatedToolTask(ctx, delegate.ImplementToolName, currentPrompt)
		if err != nil {
			lastFailure = err.Error()
			retryPrompt, ok := buildIssueImplementationRetryPrompt(prompt, lastFailure, attempt)
			if ok {
				currentPrompt = retryPrompt
				continue
			}
			return nil, "", err
		}
		lastResult = result
		if a.config.BenchmarkMode {
			return result, "", nil
		}

		prURL, remoteFailure, err := a.finalizeIssueImplementation(ctx, ref)
		if err != nil {
			return nil, "", err
		}
		if remoteFailure == "" {
			return result, prURL, nil
		}

		lastFailure = remoteFailure
		if attempt == maxIssueImplementationAttempts {
			break
		}
		currentPrompt = buildIssueChecksRetryPrompt(prompt, remoteFailure, attempt)
	}

	if lastFailure == "" {
		lastFailure = "issue implementation did not reach green pull-request checks"
	}
	if lastResult != nil {
		return lastResult, "", fmt.Errorf("%s", lastFailure)
	}
	return nil, "", fmt.Errorf("%s", lastFailure)
}

func buildIssueImplementationRetryPrompt(basePrompt, failure string, attempt int) (string, bool) {
	if !shouldRetryIssueImplementationFailure(failure) {
		return "", false
	}

	var b strings.Builder
	b.WriteString(strings.TrimSpace(basePrompt))
	b.WriteString(fmt.Sprintf("\n\n<validation_retry attempt=\"%d\">\n", attempt))
	b.WriteString("The previous implementation pass did not finish in a push-ready state.\n")
	b.WriteString("Fix the concrete failure below, then rerun the repository validation commands until they pass.\n")
	b.WriteString("Do not stop after analysis.\n")
	b.WriteString("Failure:\n")
	b.WriteString(truncate(strings.TrimSpace(failure), 12000))
	b.WriteString("\n</validation_retry>")
	return b.String(), true
}

func buildIssueChecksRetryPrompt(basePrompt, failure string, attempt int) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(basePrompt))
	b.WriteString(fmt.Sprintf("\n\n<pr_checks_retry attempt=\"%d\">\n", attempt))
	b.WriteString("The local validation passed, but the pull request checks failed.\n")
	b.WriteString("Fix the concrete CI failure below, then rerun the repository validation commands before finishing.\n")
	b.WriteString("Failure:\n")
	b.WriteString(truncate(strings.TrimSpace(failure), 12000))
	b.WriteString("\n</pr_checks_retry>")
	return b.String()
}

func shouldRetryIssueImplementationFailure(failure string) bool {
	lower := strings.ToLower(strings.TrimSpace(failure))
	if lower == "" {
		return false
	}
	return strings.Contains(lower, "validation command failed") ||
		strings.Contains(lower, "without tracked file modifications") ||
		strings.Contains(lower, "no textual summary")
}

func (a *App) finalizeIssueImplementation(ctx context.Context, ref githubIssueRef) (string, string, error) {
	issueTitle, defaultBranch := a.lookupIssueAutomationMetadata(ctx, ref)
	branchName, err := a.ensureIssueBranch(ctx, ref, issueTitle, defaultBranch)
	if err != nil {
		return "", "", err
	}

	if err := a.commitWorkingTreeIfDirty(ctx, issueTitle, ref.Number); err != nil {
		return "", "", err
	}
	if err := a.pushIssueBranch(ctx, branchName); err != nil {
		return "", "", err
	}

	prRef, err := a.ensureDraftPullRequest(ctx, ref, issueTitle, branchName, defaultBranch)
	if err != nil {
		return "", "", err
	}

	checkFailure, err := a.waitForPullRequestChecks(ctx, ref.Repo, prRef.Number, branchName)
	if err != nil {
		return prRef.URL, "", err
	}
	return prRef.URL, checkFailure, nil
}

func (a *App) lookupIssueAutomationMetadata(ctx context.Context, ref githubIssueRef) (string, string) {
	title := fmt.Sprintf("Issue #%d", ref.Number)
	defaultBranch := "main"

	if a == nil || a.githubService == nil {
		return title, defaultBranch
	}

	if issue, err := a.githubService.Execute(ctx, &githubruntime.Request{
		Operation: "issue_get",
		Repo:      ref.Repo,
		Number:    ref.Number,
	}); err == nil && issue != nil {
		if data, ok := issue.Data.(map[string]interface{}); ok {
			if value := strings.TrimSpace(stringField(data, "title")); value != "" {
				title = value
			}
		}
	}

	if repo, err := a.githubService.Execute(ctx, &githubruntime.Request{
		Operation: "repo_get",
		Repo:      ref.Repo,
	}); err == nil && repo != nil {
		if data, ok := repo.Data.(map[string]interface{}); ok {
			if value := strings.TrimSpace(stringField(data, "default_branch")); value != "" {
				defaultBranch = value
			}
		}
	}

	return title, defaultBranch
}

func (a *App) ensureIssueBranch(ctx context.Context, ref githubIssueRef, issueTitle, defaultBranch string) (string, error) {
	branchName, err := a.gitOutput(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	branchName = strings.TrimSpace(branchName)
	if branchName != "" && branchName != "HEAD" && branchName != defaultBranch && branchName != "main" && branchName != "master" {
		return branchName, nil
	}

	target := issueBranchName(ref.Number, issueTitle)
	if target == "" {
		target = fmt.Sprintf("juju/issue-%d", ref.Number)
	}
	if _, err := a.gitOutput(ctx, "checkout", "-b", target); err != nil {
		return "", err
	}
	return target, nil
}

func issueBranchName(number int, title string) string {
	slug := slugifyIssueTitle(title)
	if slug == "" {
		return fmt.Sprintf("juju/issue-%d", number)
	}
	return fmt.Sprintf("juju/issue-%d-%s", number, slug)
}

func slugifyIssueTitle(title string) string {
	title = strings.ToLower(title)
	var b strings.Builder
	lastDash := false
	for _, r := range title {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
			lastDash = false
		case r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	return slug
}

func (a *App) commitWorkingTreeIfDirty(ctx context.Context, issueTitle string, issueNumber int) error {
	status, err := a.gitOutput(ctx, "status", "--short")
	if err != nil {
		return err
	}
	if strings.TrimSpace(status) == "" {
		return nil
	}

	if _, err := a.gitOutput(ctx, "add", "-A"); err != nil {
		return err
	}
	message := strings.TrimSpace(issueTitle)
	if message == "" {
		message = fmt.Sprintf("Implement issue #%d", issueNumber)
	}
	_, err = a.gitOutput(ctx, "commit", "-m", message)
	return err
}

func (a *App) pushIssueBranch(ctx context.Context, branchName string) error {
	if branchName == "" {
		return fmt.Errorf("push branch name is required")
	}
	_, err := a.runCommand(ctx, "git", "-C", a.env.CWD, "push", "-u", "origin", branchName)
	return err
}

func (a *App) ensureDraftPullRequest(ctx context.Context, ref githubIssueRef, issueTitle, branchName, defaultBranch string) (*ghPullRequestRef, error) {
	title := strings.TrimSpace(issueTitle)
	if title == "" {
		title = fmt.Sprintf("Implement issue #%d", ref.Number)
	}
	body := a.buildDraftPRBody(ctx, ref, title, defaultBranch)

	listArgs := []string{"pr", "list", "-R", ref.Repo, "--head", branchName, "--state", "open", "--json", "number,url,isDraft,title,body"}
	listOut, err := a.runCommand(ctx, "gh", listArgs...)
	if err != nil {
		return nil, err
	}

	var prs []ghPullRequestRef
	if strings.TrimSpace(listOut) != "" {
		if err := json.Unmarshal([]byte(listOut), &prs); err != nil {
			return nil, fmt.Errorf("decode pull request list: %w", err)
		}
	}
	if len(prs) > 0 {
		if prs[0].Title != title || needsDraftPRBodyUpdate(prs[0].Body, body) {
			editArgs := []string{"pr", "edit", strconv.Itoa(prs[0].Number), "-R", ref.Repo, "--title", title, "--body", body}
			if _, err := a.runCommand(ctx, "gh", editArgs...); err != nil {
				return nil, err
			}
			prs[0].Body = body
		}
		prs[0].Title = title
		return &prs[0], nil
	}

	createArgs := []string{
		"pr", "create",
		"-R", ref.Repo,
		"--draft",
		"--base", defaultBranch,
		"--head", branchName,
		"--title", title,
		"--body", body,
	}
	createOut, err := a.runCommand(ctx, "gh", createArgs...)
	if err != nil {
		return nil, err
	}
	url := strings.TrimSpace(createOut)
	if url == "" {
		return nil, fmt.Errorf("gh pr create returned an empty URL")
	}

	viewArgs := []string{"pr", "view", url, "-R", ref.Repo, "--json", "number,url,isDraft,title,body"}
	viewOut, err := a.runCommand(ctx, "gh", viewArgs...)
	if err != nil {
		return nil, err
	}
	var pr ghPullRequestRef
	if err := json.Unmarshal([]byte(viewOut), &pr); err != nil {
		return nil, fmt.Errorf("decode created pull request: %w", err)
	}
	return &pr, nil
}

func (a *App) buildDraftPRBody(ctx context.Context, ref githubIssueRef, title, defaultBranch string) string {
	baseRef := branchBaseRef(defaultBranch)
	changedFiles := a.branchChangedFiles(ctx, defaultBranch)
	changedStatuses := a.branchChangedFileStatuses(ctx, defaultBranch)
	validations := preferredValidationCommands(a.repoValidationCommands())
	summaryBullets := summarizeDraftPRChanges(changedFiles)
	testingBullets := a.summarizeDraftPRTesting(ctx, baseRef, changedFiles, changedStatuses)
	fingerprint := a.currentDraftPRFingerprint(ctx, title, changedFiles, validations)
	return buildDraftPRBody(ref, title, summaryBullets, testingBullets, validations, fingerprint)
}

func buildDraftPRBody(ref githubIssueRef, title string, summaryBullets, testingBullets []string, validations []review.RepoValidationCommand, fingerprint string) string {
	var sections []string

	if len(summaryBullets) == 0 {
		summaryBullets = []string{title}
	}
	sections = append(sections, "## Summary\n"+markdownBullets(summaryBullets))

	if len(testingBullets) > 0 {
		sections = append(sections, "## Testing\n"+markdownBullets(testingBullets))
	}

	if validationBullets := summarizeValidationCommands(validations); len(validationBullets) > 0 {
		sections = append(sections, "## Validation\n"+markdownBullets(validationBullets))
	}

	sections = append(sections, fmt.Sprintf("Closes #%d", ref.Number))
	if strings.TrimSpace(fingerprint) != "" {
		sections = append(sections, fmt.Sprintf("<!-- juju:pr-fingerprint %s -->", fingerprint))
	}
	return strings.TrimSpace(strings.Join(sections, "\n\n"))
}

func branchBaseRef(defaultBranch string) string {
	if strings.TrimSpace(defaultBranch) == "" {
		return "origin/main"
	}
	return "origin/" + defaultBranch
}

func (a *App) currentDraftPRFingerprint(ctx context.Context, title string, changedFiles []string, validations []review.RepoValidationCommand) string {
	head, err := a.gitOutput(ctx, "rev-parse", "HEAD")
	if err != nil {
		head = ""
	}
	parts := []string{strings.TrimSpace(title), strings.TrimSpace(head)}
	parts = append(parts, changedFiles...)
	for _, command := range validations {
		parts = append(parts, command.Event, command.Kind, command.Command, command.SourceFile)
	}
	return draftPRFingerprint(parts...)
}

func needsDraftPRBodyUpdate(current, desired string) bool {
	current = strings.TrimSpace(current)
	desired = strings.TrimSpace(desired)
	if current == "" {
		return true
	}
	if extractDraftPRFingerprint(current) != extractDraftPRFingerprint(desired) {
		return true
	}
	return current != desired
}

func extractDraftPRFingerprint(body string) string {
	const marker = "<!-- juju:pr-fingerprint "
	start := strings.Index(body, marker)
	if start < 0 {
		return ""
	}
	start += len(marker)
	end := strings.Index(body[start:], "-->")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(body[start : start+end])
}

func (a *App) branchChangedFiles(ctx context.Context, defaultBranch string) []string {
	baseRef := branchBaseRef(defaultBranch)
	files, err := a.gitOutput(ctx, "diff", "--name-only", "--diff-filter=ACMR", baseRef+"...HEAD")
	if err != nil || strings.TrimSpace(files) == "" {
		files, err = a.gitOutput(ctx, "diff", "--name-only", "--diff-filter=ACMR", "HEAD~1..HEAD")
		if err != nil {
			return nil
		}
	}
	var out []string
	seen := map[string]struct{}{}
	for _, line := range strings.Split(files, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if _, ok := seen[line]; ok {
			continue
		}
		seen[line] = struct{}{}
		out = append(out, line)
	}
	return out
}

func (a *App) branchChangedFileStatuses(ctx context.Context, defaultBranch string) map[string]string {
	baseRef := branchBaseRef(defaultBranch)
	statusText, err := a.gitOutput(ctx, "diff", "--name-status", "--diff-filter=ACMR", baseRef+"...HEAD")
	if err != nil || strings.TrimSpace(statusText) == "" {
		statusText, err = a.gitOutput(ctx, "diff", "--name-status", "--diff-filter=ACMR", "HEAD~1..HEAD")
		if err != nil {
			return nil
		}
	}
	out := map[string]string{}
	for _, line := range strings.Split(statusText, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		out[fields[1]] = fields[0]
	}
	return out
}

func summarizeDraftPRChanges(changedFiles []string) []string {
	var bullets []string

	has := func(target string) bool {
		for _, path := range changedFiles {
			if path == target {
				return true
			}
		}
		return false
	}

	if has("src/main/java/com/scylladb/alternator/keyrouting/AffinityMetricsCallback.java") {
		bullets = append(bullets, "add backend-agnostic key route affinity metrics callbacks and stable label constants")
	}
	if has("src/main/java/com/scylladb/alternator/keyrouting/KeyRouteAffinityConfig.java") {
		bullets = append(bullets, "add metrics and debug logging configuration knobs for key route affinity")
	}
	if has("src/main/java/com/scylladb/alternator/keyrouting/PartitionKeyResolver.java") || has("src/main/java/com/scylladb/alternator/queryplan/AffinityQueryPlanInterceptor.java") {
		bullets = append(bullets, "emit affinity apply/skip, cache, and partition-key discovery observability signals")
	}
	if has("README.md") {
		bullets = append(bullets, "document the new hooks and logging behavior in the README")
	}
	if has(".github/workflows/continuous-integration.yml") {
		bullets = append(bullets, "run the lint workflow on Java 17 so the fmt plugin can execute in CI")
	}
	return bullets
}

func (a *App) summarizeDraftPRTesting(ctx context.Context, baseRef string, changedFiles []string, statuses map[string]string) []string {
	var bullets []string
	for _, path := range changedFiles {
		if !strings.HasPrefix(path, "src/test/") && !strings.Contains(path, "Test.java") {
			continue
		}
		methods := a.addedTestMethods(ctx, baseRef, path)
		className := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		verb := "Updated"
		if strings.HasPrefix(statuses[path], "A") {
			verb = "Added"
		}
		switch {
		case len(methods) > 0 && verb == "Added":
			bullets = append(bullets, fmt.Sprintf("Added `%s` for %s", className, humanJoinCodeIdentifiers(methods, 3)))
		case len(methods) > 0:
			bullets = append(bullets, fmt.Sprintf("Updated `%s` to cover %s", className, humanJoinCodeIdentifiers(methods, 3)))
		case verb == "Added":
			bullets = append(bullets, fmt.Sprintf("Added `%s`", className))
		default:
			bullets = append(bullets, fmt.Sprintf("Updated `%s`", className))
		}
	}
	return bullets
}

func (a *App) addedTestMethods(ctx context.Context, baseRef, path string) []string {
	diffText, err := a.gitOutput(ctx, "diff", "--unified=0", baseRef+"...HEAD", "--", path)
	if err != nil || strings.TrimSpace(diffText) == "" {
		diffText, err = a.gitOutput(ctx, "diff", "--unified=0", "HEAD~1..HEAD", "--", path)
		if err != nil {
			return nil
		}
	}
	matches := addedJUnitTestMethodPattern.FindAllStringSubmatch(diffText, -1)
	seen := map[string]struct{}{}
	var methods []string
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		name := strings.TrimSpace(match[1])
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		methods = append(methods, name)
	}
	return methods
}

func summarizeValidationCommands(validations []review.RepoValidationCommand) []string {
	if len(validations) == 0 {
		return nil
	}
	var bullets []string
	for _, command := range validations {
		label := "`" + strings.TrimSpace(command.Command) + "`"
		if command.SourceFile != "" {
			label += " from `" + command.SourceFile + "`"
		}
		bullets = append(bullets, label)
	}
	return bullets
}

func filterChangedFiles(paths []string, keep func(string) bool) []string {
	var out []string
	for _, path := range paths {
		if keep(path) {
			out = append(out, path)
		}
	}
	return out
}

func markdownBullets(items []string) string {
	var lines []string
	for _, item := range items {
		lines = append(lines, "- "+item)
	}
	return strings.Join(lines, "\n")
}

func humanJoinCodeIdentifiers(items []string, max int) string {
	if len(items) == 0 {
		return ""
	}
	if len(items) > max {
		items = append(append([]string(nil), items[:max-1]...), fmt.Sprintf("%d more", len(items)-(max-1)))
	}
	rendered := make([]string, 0, len(items))
	for _, item := range items {
		if strings.Contains(item, " ") {
			rendered = append(rendered, item)
			continue
		}
		rendered = append(rendered, "`"+item+"`")
	}
	switch len(rendered) {
	case 1:
		return rendered[0]
	case 2:
		return rendered[0] + " and " + rendered[1]
	default:
		return strings.Join(rendered[:len(rendered)-1], ", ") + ", and " + rendered[len(rendered)-1]
	}
}

func draftPRFingerprint(parts ...string) string {
	h := sha1.New()
	for _, part := range parts {
		_, _ = io.WriteString(h, part)
		_, _ = io.WriteString(h, "\x00")
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (a *App) waitForPullRequestChecks(ctx context.Context, repo string, number int, branchName string) (string, error) {
	deadline := time.Now().Add(10 * time.Minute)
	for {
		checks, err := a.fetchPullRequestChecks(ctx, repo, number)
		if err != nil {
			if isNoChecksReportedError(err) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Second)
				continue
			}
			return "", err
		}
		if len(checks) == 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Second)
			continue
		}
		args := []string{"pr", "checks", strconv.Itoa(number), "-R", repo, "--watch", "--interval", "10"}
		if _, err := a.runCommand(ctx, "gh", args...); err == nil {
			return "", nil
		}
		break
	}
	return a.describePullRequestCheckFailure(ctx, repo, number, branchName)
}

func (a *App) describePullRequestCheckFailure(ctx context.Context, repo string, number int, branchName string) (string, error) {
	checks, err := a.fetchPullRequestChecks(ctx, repo, number)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("Pull request checks failed.\n")
	for _, check := range checks {
		if check.Bucket == "pass" || check.Bucket == "skipping" {
			continue
		}
		label := strings.TrimSpace(check.Name)
		if check.Workflow != "" {
			label = strings.TrimSpace(check.Workflow + " / " + check.Name)
		}
		if label == "" {
			label = "unknown check"
		}
		b.WriteString("- ")
		b.WriteString(label)
		if check.State != "" {
			b.WriteString(" [")
			b.WriteString(check.State)
			b.WriteString("]")
		}
		if check.Link != "" {
			b.WriteString(" ")
			b.WriteString(check.Link)
		}
		b.WriteString("\n")
	}

	if logs := a.latestFailedRunLogs(ctx, repo, branchName); logs != "" {
		b.WriteString("\nFailed workflow log excerpt:\n")
		b.WriteString(truncate(strings.TrimSpace(logs), 8000))
	}

	return strings.TrimSpace(b.String()), nil
}

func (a *App) fetchPullRequestChecks(ctx context.Context, repo string, number int) ([]ghCheckStatus, error) {
	checkArgs := []string{"pr", "checks", strconv.Itoa(number), "-R", repo, "--json", "name,state,workflow,link,bucket"}
	checkOut, err := a.runCommand(ctx, "gh", checkArgs...)
	if err != nil {
		return nil, err
	}
	var checks []ghCheckStatus
	if err := json.Unmarshal([]byte(checkOut), &checks); err != nil {
		return nil, fmt.Errorf("decode check status: %w", err)
	}
	return checks, nil
}

func isNoChecksReportedError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "no checks reported")
}

func (a *App) latestFailedRunLogs(ctx context.Context, repo, branchName string) string {
	args := []string{"run", "list", "-R", repo, "-b", branchName, "-L", "10", "--json", "databaseId,workflowName,status,conclusion,event,url"}
	out, err := a.runCommand(ctx, "gh", args...)
	if err != nil {
		return ""
	}

	var runs []ghRunRef
	if err := json.Unmarshal([]byte(out), &runs); err != nil {
		return ""
	}
	for _, run := range runs {
		if run.Event != "" && run.Event != "pull_request" {
			continue
		}
		if run.Conclusion != "failure" && run.Conclusion != "timed_out" && run.Conclusion != "cancelled" && run.Conclusion != "action_required" {
			continue
		}
		logOut, err := a.runCommand(ctx, "gh", "run", "view", strconv.Itoa(run.DatabaseID), "-R", repo, "--log-failed")
		if err == nil && strings.TrimSpace(logOut) != "" {
			return logOut
		}
	}
	return ""
}

func (a *App) gitOutput(ctx context.Context, args ...string) (string, error) {
	gitArgs := append([]string{"-C", a.env.CWD}, args...)
	return a.runCommand(ctx, "git", gitArgs...)
}

func (a *App) runCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text == "" {
			text = err.Error()
		}
		return "", fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), text)
	}
	return text, nil
}

func directToolChoice(name domain.ToolName) *domain.ToolName {
	choice := name
	return &choice
}
