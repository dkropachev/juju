package review

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type repoOnboardingCandidate struct {
	RelPath string
	Size    int64
}

const repoOnboardingSchemaVersion = "v2"

func (r *Runtime) repoOnboarding(state *runState) (*RepoOnboarding, error) {
	candidates, fileListHash, err := listRepoOnboardingCandidates(r.cwd)
	if err != nil {
		return nil, err
	}
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "repo", "onboarding", repoOnboardingSchemaVersion+"-"+fileListHash+".json"))
	var cached RepoOnboarding
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return &cached, nil
	}

	out := &RepoOnboarding{
		FileListHash:       fileListHash,
		Files:              make(map[string]RepoOnboardingFile, len(candidates)),
		Modules:            map[string]RepoOnboardingModule{},
		ValidationCommands: nil,
	}
	for _, item := range candidates {
		role, reason := classifyOnboardingRoleFromPath(item.RelPath)
		peeked := false
		if role == "" && shouldPeekForOnboarding(item.RelPath) {
			peekRole, peekReason, didPeek := peekOnboardingRole(filepath.Join(r.cwd, filepath.FromSlash(item.RelPath)))
			if peekRole != "" {
				role = peekRole
				reason = peekReason
			}
			peeked = didPeek
		}
		if role == "" {
			continue
		}
		out.Files[item.RelPath] = RepoOnboardingFile{
			Role:   role,
			Reason: reason,
			Peeked: peeked,
		}
		moduleKey := folderKeyForFile(item.RelPath)
		mod := out.Modules[moduleKey]
		mod.Roles = append(mod.Roles, role)
		out.Modules[moduleKey] = mod
	}
	for key, mod := range out.Modules {
		mod.Roles = uniqueStrings(mod.Roles)
		sort.Strings(mod.Roles)
		out.Modules[key] = mod
	}
	out.ValidationCommands = discoverRepoValidationCommands(r.cwd, candidates)
	if err := r.saveJSON(state, cachePath, out); err != nil {
		return nil, err
	}
	return out, nil
}

func discoverRepoValidationCommands(root string, candidates []repoOnboardingCandidate) []RepoValidationCommand {
	var out []RepoValidationCommand
	githubRepo := detectGitHubRepo(root)
	for _, item := range candidates {
		lower := strings.ToLower(filepath.ToSlash(item.RelPath))
		switch {
		case strings.HasPrefix(lower, ".github/workflows/") && (strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml")):
			out = append(out, parseGitHubWorkflowValidationCommands(root, githubRepo, filepath.Join(root, filepath.FromSlash(item.RelPath)), item.RelPath)...)
		}
	}
	out = dedupeValidationCommands(out)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind == out[j].Kind {
			if out[i].SourceFile == out[j].SourceFile {
				if out[i].Job == out[j].Job {
					return out[i].Step < out[j].Step
				}
				return out[i].Job < out[j].Job
			}
			return out[i].SourceFile < out[j].SourceFile
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

type githubWorkflow struct {
	On   interface{} `yaml:"on"`
	Jobs map[string]struct {
		Name     string `yaml:"name"`
		Strategy struct {
			Matrix map[string]interface{} `yaml:"matrix"`
		} `yaml:"strategy"`
		Steps []struct {
			Name string `yaml:"name"`
			Run  string `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func parseGitHubWorkflowValidationCommands(root, githubRepo, path, relPath string) []RepoValidationCommand {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var wf githubWorkflow
	if err := yaml.Unmarshal(data, &wf); err != nil {
		return nil
	}
	events := workflowEvents(wf.On)
	if len(events) == 0 {
		events = []string{"unknown"}
	}
	stepDurations := fetchGitHubWorkflowStepDurations(githubRepo, relPath)
	workflowHash := hashStrings(relPath, string(data))
	var out []RepoValidationCommand
	for jobID, job := range wf.Jobs {
		jobName := strings.TrimSpace(job.Name)
		if jobName == "" {
			jobName = jobID
		}
		for idx, step := range job.Steps {
			run := strings.TrimSpace(step.Run)
			if run == "" {
				continue
			}
			stepName := strings.TrimSpace(step.Name)
			if stepName == "" {
				stepName = fmt.Sprintf("step-%d", idx+1)
			}
			kind := classifyValidationCommand(run)
			if kind == "" {
				continue
			}
			avgDurationMs, observedRuns := lookupStepDuration(stepDurations, jobName, stepName)
			sourceFiles := inferValidationSourceFiles(root, relPath, run)
			category, localSafe, skipReason := classifyValidationCost(kind, run, avgDurationMs, len(job.Strategy.Matrix) > 0)
			for _, event := range events {
				out = append(out, RepoValidationCommand{
					SourceFile:       relPath,
					SourceFiles:      sourceFiles,
					Provider:         "github_actions",
					Event:            event,
					Job:              jobName,
					Step:             stepName,
					Command:          run,
					Kind:             kind,
					Category:         category,
					AvgDurationMs:    avgDurationMs,
					LocalSafe:        localSafe,
					SkipLocalReason:  skipReason,
					ObservedRuns:     observedRuns,
					WorkflowFileHash: workflowHash,
				})
			}
		}
	}
	return out
}

type workflowStepDurations map[string]workflowStepDuration

type workflowStepDuration struct {
	AverageMs int
	Runs      int
}

func detectGitHubRepo(root string) string {
	cmd := exec.Command("git", "-C", root, "remote", "get-url", "origin")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return parseGitHubRepoURL(strings.TrimSpace(string(out)))
}

func parseGitHubRepoURL(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSuffix(raw, ".git")
	switch {
	case strings.HasPrefix(raw, "git@github.com:"):
		return strings.TrimPrefix(raw, "git@github.com:")
	case strings.HasPrefix(raw, "https://github.com/"):
		return strings.TrimPrefix(raw, "https://github.com/")
	case strings.HasPrefix(raw, "ssh://git@github.com/"):
		return strings.TrimPrefix(raw, "ssh://git@github.com/")
	default:
		return ""
	}
}

func fetchGitHubWorkflowStepDurations(repo, workflowPath string) workflowStepDurations {
	if strings.TrimSpace(repo) == "" || strings.TrimSpace(workflowPath) == "" {
		return nil
	}
	client := &http.Client{Timeout: 20 * time.Second}
	escapedWorkflow := url.PathEscape(workflowPath)
	runsURL := fmt.Sprintf("https://api.github.com/repos/%s/actions/workflows/%s/runs?status=completed&per_page=5", repo, escapedWorkflow)
	req, err := http.NewRequest(http.MethodGet, runsURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "juju-repo-onboarding")
	if token := firstNonEmptyEnv("GITHUB_TOKEN", "GH_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil
	}
	var payload struct {
		WorkflowRuns []struct {
			ID int64 `json:"id"`
		} `json:"workflow_runs"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil
	}
	out := workflowStepDurations{}
	for _, run := range payload.WorkflowRuns {
		collectWorkflowRunStepDurations(client, repo, run.ID, out)
	}
	return out
}

func collectWorkflowRunStepDurations(client *http.Client, repo string, runID int64, out workflowStepDurations) {
	if runID <= 0 {
		return
	}
	jobsURL := fmt.Sprintf("https://api.github.com/repos/%s/actions/runs/%d/jobs?per_page=100", repo, runID)
	req, err := http.NewRequest(http.MethodGet, jobsURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "juju-repo-onboarding")
	if token := firstNonEmptyEnv("GITHUB_TOKEN", "GH_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return
	}
	var payload struct {
		Jobs []struct {
			Name  string `json:"name"`
			Steps []struct {
				Name        string `json:"name"`
				StartedAt   string `json:"started_at"`
				CompletedAt string `json:"completed_at"`
			} `json:"steps"`
		} `json:"jobs"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return
	}
	for _, job := range payload.Jobs {
		for _, step := range job.Steps {
			durationMs := parseStepDurationMs(step.StartedAt, step.CompletedAt)
			if durationMs <= 0 {
				continue
			}
			key := job.Name + "\x00" + step.Name
			item := out[key]
			total := item.AverageMs*item.Runs + durationMs
			item.Runs++
			item.AverageMs = total / item.Runs
			out[key] = item
		}
	}
}

func parseStepDurationMs(startedAt, completedAt string) int {
	start, err := time.Parse(time.RFC3339, strings.TrimSpace(startedAt))
	if err != nil {
		return 0
	}
	end, err := time.Parse(time.RFC3339, strings.TrimSpace(completedAt))
	if err != nil {
		return 0
	}
	if !end.After(start) {
		return 0
	}
	return int(end.Sub(start) / time.Millisecond)
}

func lookupStepDuration(durations workflowStepDurations, jobName, stepName string) (int, int) {
	if len(durations) == 0 {
		return 0, 0
	}
	item, ok := durations[jobName+"\x00"+stepName]
	if !ok {
		return 0, 0
	}
	return item.AverageMs, item.Runs
}

func inferValidationSourceFiles(root, workflowPath, command string) []string {
	var out []string
	out = append(out, workflowPath)
	lower := strings.ToLower(command)
	if strings.Contains(lower, "make ") {
		if _, err := os.Stat(filepath.Join(root, "Makefile")); err == nil {
			out = append(out, "Makefile")
		}
	}
	if strings.Contains(lower, "mvn ") || strings.Contains(lower, "maven") {
		if _, err := os.Stat(filepath.Join(root, "pom.xml")); err == nil {
			out = append(out, "pom.xml")
		}
	}
	if strings.Contains(lower, "gradle") {
		for _, name := range []string{"build.gradle", "build.gradle.kts"} {
			if _, err := os.Stat(filepath.Join(root, name)); err == nil {
				out = append(out, name)
			}
		}
	}
	return dedupeValidationStrings(out)
}

func classifyValidationCost(kind, command string, avgDurationMs int, hasMatrix bool) (string, bool, string) {
	lower := strings.ToLower(command)
	switch {
	case kind == "integration":
		return "expensive", false, "integration workflows are intentionally skipped for local pre-push validation"
	case avgDurationMs > 10*60*1000:
		return "expensive", false, fmt.Sprintf("average runtime %dms exceeds local validation budget", avgDurationMs)
	case strings.Contains(lower, "docker"), strings.Contains(lower, "docker compose"), strings.Contains(lower, "make test-all"), strings.Contains(lower, "integration"), strings.Contains(lower, "demo"):
		return "expensive", false, "command appears to require expensive environment or integration setup"
	case kind == "lint":
		return "fast", true, ""
	case kind == "compile":
		return "moderate", true, ""
	case hasMatrix && kind == "unit":
		return "moderate", true, ""
	case kind == "unit":
		return "moderate", true, ""
	default:
		return "unknown", false, "command category is unknown"
	}
}

func firstNonEmptyEnv(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

func dedupeValidationStrings(values []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func workflowEvents(raw interface{}) []string {
	switch v := raw.(type) {
	case string:
		return []string{strings.TrimSpace(v)}
	case []interface{}:
		var out []string
		for _, item := range v {
			if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
				out = append(out, strings.TrimSpace(text))
			}
		}
		return out
	case map[string]interface{}:
		var out []string
		for key := range v {
			key = strings.TrimSpace(key)
			if key != "" {
				out = append(out, key)
			}
		}
		sort.Strings(out)
		return out
	default:
		return nil
	}
}

func classifyValidationCommand(command string) string {
	lower := strings.ToLower(strings.TrimSpace(command))
	switch {
	case lower == "":
		return ""
	case strings.Contains(lower, "lint"), strings.Contains(lower, "checkstyle"), strings.Contains(lower, "fmt:check"), strings.Contains(lower, "javadoc"):
		return "lint"
	case strings.Contains(lower, "test-unit"), strings.Contains(lower, "mvn test"), strings.Contains(lower, "pytest"), strings.Contains(lower, "go test"):
		return "unit"
	case strings.Contains(lower, "compile"), strings.Contains(lower, "test-compile"), strings.Contains(lower, "build"):
		return "compile"
	case strings.Contains(lower, "integration"), strings.Contains(lower, "test-all"), strings.Contains(lower, "demo"):
		return "integration"
	default:
		return ""
	}
}

func dedupeValidationCommands(in []RepoValidationCommand) []RepoValidationCommand {
	seen := map[string]struct{}{}
	var out []RepoValidationCommand
	for _, item := range in {
		key := strings.Join([]string{item.Provider, item.Event, item.Job, item.Step, item.Kind, item.Command}, "\x00")
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	return out
}

func listRepoOnboardingCandidates(root string) ([]repoOnboardingCandidate, string, error) {
	var out []repoOnboardingCandidate
	var parts []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if isIgnoredRepoOnboardingDir(info.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		out = append(out, repoOnboardingCandidate{RelPath: rel, Size: info.Size()})
		parts = append(parts, fmt.Sprintf("%s:%d", rel, info.Size()))
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
	sort.Strings(parts)
	return out, hashStrings(parts...), nil
}

func isIgnoredRepoOnboardingDir(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, ".juju") {
		return true
	}
	switch name {
	case ".git", "node_modules", "vendor", "target", "build", "dist", "out":
		return true
	default:
		return false
	}
}

func classifyOnboardingRoleFromPath(relPath string) (string, string) {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	base := filepath.Base(lower)
	switch {
	case strings.HasPrefix(lower, "testdata/"), strings.Contains(lower, "/testdata/"), strings.Contains(lower, "/test-data/"), strings.HasPrefix(lower, "fixtures/"), strings.Contains(lower, "/fixtures/"), strings.Contains(lower, "/fixture/"):
		return "test_data", "path indicates fixture or test data"
	case strings.Contains(lower, "/src/test/"), strings.Contains(lower, "/src/integration-test/"), strings.Contains(lower, "/__tests__/"), strings.Contains(lower, "/tests/"), strings.HasSuffix(lower, "_test.go"), strings.HasSuffix(lower, "test.java"), strings.HasSuffix(lower, "it.java"):
		return "test", "path indicates test source"
	case strings.HasPrefix(lower, ".github/workflows/"), strings.HasPrefix(lower, ".circleci/"), strings.Contains(lower, "/.github/actions/"), base == ".gitlab-ci.yml", base == "jenkinsfile", base == "buildkite.yml", base == "buildkite.yaml":
		return "ci_cd", "path indicates ci/cd configuration"
	case strings.HasPrefix(lower, "scripts/"), strings.HasPrefix(lower, "hack/"), strings.HasPrefix(lower, "tools/"):
		if looksEnvSetupName(base) {
			return "env_setup_script", "script name indicates environment setup"
		}
		return "script", "path indicates project script"
	case base == "docker-compose.yml", base == "docker-compose.yaml", base == "compose.yml", base == "compose.yaml", base == "dockerfile", strings.HasPrefix(lower, ".devcontainer/"):
		return "env_setup_script", "file configures local execution environment"
	case strings.HasPrefix(lower, "migrations/"), strings.Contains(lower, "/migrations/"), strings.Contains(lower, "/migration/"), strings.Contains(lower, "/schema/"):
		if strings.HasSuffix(lower, ".sql") || strings.HasSuffix(lower, ".cql") || strings.HasSuffix(lower, ".ddl") {
			return "migration", "path indicates schema or migration file"
		}
	case strings.HasPrefix(lower, "demo/"), strings.Contains(lower, "/demo/"), strings.HasPrefix(lower, "example/"), strings.Contains(lower, "/example/"), strings.Contains(lower, "/examples/"):
		return "demo", "path indicates demo or example"
	case strings.HasPrefix(lower, "docs/"), base == "readme.md", strings.HasSuffix(lower, ".md"):
		return "docs", "path indicates documentation"
	case strings.HasPrefix(lower, "cmd/"), base == "main.go":
		return "entrypoint", "path indicates entrypoint"
	case strings.HasPrefix(lower, "generated/"), strings.Contains(lower, "/generated/"), strings.HasPrefix(lower, "gen/"), strings.Contains(lower, "/gen/"):
		return "generated_output", "path indicates generated source"
	}
	return "", ""
}

func shouldPeekForOnboarding(relPath string) bool {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	switch filepath.Ext(lower) {
	case ".sh", ".bash", ".zsh", ".ps1", ".yml", ".yaml", ".json", ".xml", ".toml", ".gradle":
		return true
	default:
		return lower == "makefile"
	}
}

func peekOnboardingRole(path string) (role, reason string, didPeek bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", "", false
	}
	content := strings.ToLower(string(buf[:n]))
	didPeek = true
	switch {
	case strings.Contains(content, "runs-on:") || strings.Contains(content, "workflow_dispatch:") || strings.Contains(content, "pull_request:") || strings.Contains(content, "on:"):
		return "ci_cd", "file contents match ci/cd workflow markers", didPeek
	case strings.Contains(content, "docker compose") || strings.Contains(content, "docker-compose") || strings.Contains(content, "kind create cluster") || strings.Contains(content, "minikube") || strings.Contains(content, "java_home") || strings.Contains(content, "mvn test") || strings.Contains(content, "gradle test") || strings.Contains(content, "export aws_") || strings.Contains(content, "scylla"):
		return "env_setup_script", "file contents match environment setup markers", didPeek
	case strings.Contains(content, "generated by") || strings.Contains(content, "do not edit") || strings.Contains(content, "auto-generated"):
		return "generated_output", "file contents indicate generated output", didPeek
	default:
		return "", "", didPeek
	}
}

func looksEnvSetupName(base string) bool {
	for _, marker := range []string{"setup", "bootstrap", "install", "env", "up", "down", "dev", "local", "cluster"} {
		if strings.Contains(base, marker) {
			return true
		}
	}
	return false
}

func (r *Runtime) repoOnboardingFileInfo(relPath string) (RepoOnboardingFile, bool) {
	if r == nil {
		return RepoOnboardingFile{}, false
	}
	onboarding, err := r.repoOnboarding(nil)
	if err != nil || onboarding == nil {
		return RepoOnboardingFile{}, false
	}
	info, ok := onboarding.Files[filepath.ToSlash(relPath)]
	return info, ok
}

func (r *Runtime) repoOnboardingModuleInfo(module string) (RepoOnboardingModule, bool) {
	if r == nil {
		return RepoOnboardingModule{}, false
	}
	onboarding, err := r.repoOnboarding(nil)
	if err != nil || onboarding == nil {
		return RepoOnboardingModule{}, false
	}
	info, ok := onboarding.Modules[filepath.ToSlash(module)]
	return info, ok
}

func isSupportRole(role string) bool {
	switch strings.TrimSpace(role) {
	case "test_data", "docs", "demo", "generated_output", "ci_cd", "env_setup_script", "script":
		return true
	default:
		return false
	}
}

func isTestLikeRole(role string) bool {
	switch strings.TrimSpace(role) {
	case "test", "test_data":
		return true
	default:
		return false
	}
}

func isSupportOrTestRole(role string) bool {
	return isSupportRole(role) || isTestLikeRole(role)
}
