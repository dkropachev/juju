package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestResolveGitRequest(t *testing.T) {
	tests := []struct {
		name    string
		request string
		want    []string
		mode    string
	}{
		{name: "direct command", request: `git status --short`, want: []string{"status", "--short"}, mode: "command"},
		{name: "quoted command", request: `git commit -m "test commit"`, want: []string{"commit", "-m", "test commit"}, mode: "command"},
		{name: "natural rebase", request: `rebase on master`, want: []string{"rebase", "master"}, mode: "prompt"},
		{name: "natural switch", request: `switch to feature/demo`, want: []string{"switch", "feature/demo"}, mode: "prompt"},
		{name: "natural status", request: `status`, want: []string{"status"}, mode: "prompt"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, mode, err := resolveGitRequest(tt.request)
			if err != nil {
				t.Fatalf("resolveGitRequest returned error: %v", err)
			}
			if mode != tt.mode {
				t.Fatalf("mode = %q, want %q", mode, tt.mode)
			}
			if strings.Join(got, "\x00") != strings.Join(tt.want, "\x00") {
				t.Fatalf("args = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestExecuteDirectCommand(t *testing.T) {
	repo := initGitRepo(t)
	svc := NewService(repo)

	out := svc.Execute(context.Background(), &GitInput{Prompt: "git status --short"})
	if out.IsError {
		t.Fatalf("expected success, got error output")
	}
	if got := firstText(out); !strings.Contains(got, `<git_output`) || !strings.Contains(got, `command="git status --short"`) {
		t.Fatalf("unexpected output: %s", got)
	}
	if stats := svc.Stats(); !strings.Contains(stats, "last command   git status --short") {
		t.Fatalf("unexpected stats: %s", stats)
	}
}

func TestExecuteNaturalPrompt(t *testing.T) {
	repo := initGitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("dirty\n"), 0644); err != nil {
		t.Fatalf("write dirty file: %v", err)
	}

	svc := NewService(repo)
	out := svc.Execute(context.Background(), &GitInput{Prompt: "status"})
	if out.IsError {
		t.Fatalf("expected success, got error output")
	}
	got := firstText(out)
	if !strings.Contains(got, `mode="prompt"`) || !strings.Contains(got, `command="git status"`) {
		t.Fatalf("unexpected output: %s", got)
	}
	if !strings.Contains(got, "dirty.txt") {
		t.Fatalf("expected status output to mention dirty file, got: %s", got)
	}
}

func TestExecuteUnsupportedPrompt(t *testing.T) {
	repo := initGitRepo(t)
	svc := NewService(repo)

	out := svc.Execute(context.Background(), &GitInput{Prompt: "do some git magic"})
	if !out.IsError {
		t.Fatalf("expected error output")
	}
	if got := firstText(out); !strings.Contains(got, "unsupported git request") {
		t.Fatalf("unexpected output: %s", got)
	}
}

func TestExecuteStructuredShowFileAndChangedFiles(t *testing.T) {
	repo := initGitRepo(t)
	baseBranch := gitCurrentBranch(t, repo)
	runGit(t, repo, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("changed\n"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "update readme")

	svc := NewService(repo)
	show, err := svc.ExecuteStructured(context.Background(), &StructuredRequest{
		Operation: "show_file",
		Ref:       "HEAD",
		Path:      "README.md",
	})
	if err != nil {
		t.Fatalf("ExecuteStructured show_file: %v", err)
	}
	showData := show.Data.(map[string]interface{})
	if showData["content"] != "changed" {
		t.Fatalf("unexpected show_file content: %#v", showData["content"])
	}

	changed, err := svc.ExecuteStructured(context.Background(), &StructuredRequest{
		Operation: "changed_files",
		BaseRef:   baseBranch,
	})
	if err != nil {
		t.Fatalf("ExecuteStructured changed_files: %v", err)
	}
	files := changed.Data.(map[string]interface{})["files"].([]string)
	if len(files) != 1 || files[0] != "README.md" {
		t.Fatalf("unexpected changed files: %#v", files)
	}
}

func TestExecuteStructuredBlameAndDiffBase(t *testing.T) {
	repo := initGitRepo(t)
	baseBranch := gitCurrentBranch(t, repo)
	runGit(t, repo, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("changed\n"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "update readme")

	svc := NewService(repo)
	blame, err := svc.ExecuteStructured(context.Background(), &StructuredRequest{
		Operation: "blame",
		Path:      "README.md",
	})
	if err != nil {
		t.Fatalf("ExecuteStructured blame: %v", err)
	}
	if !strings.Contains(blame.Data.(map[string]interface{})["blame"].(string), "Test") {
		t.Fatalf("unexpected blame output: %#v", blame.Data)
	}

	diff, err := svc.ExecuteStructured(context.Background(), &StructuredRequest{
		Operation: "diff_base",
		BaseRef:   baseBranch,
	})
	if err != nil {
		t.Fatalf("ExecuteStructured diff_base: %v", err)
	}
	if !strings.Contains(diff.Data.(map[string]interface{})["diff"].(string), "changed") {
		t.Fatalf("unexpected diff output: %#v", diff.Data)
	}
}

func initGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "test@test.com")
	runGit(t, dir, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "initial")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %s: %v", args, strings.TrimSpace(string(out)), err)
	}
}

func gitCurrentBranch(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "branch", "--show-current")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git branch --show-current failed: %s: %v", strings.TrimSpace(string(out)), err)
	}
	return strings.TrimSpace(string(out))
}

func firstText(out domain.ToolOutput) string {
	if len(out.Values) == 0 || out.Values[0].Text == nil {
		return ""
	}
	return *out.Values[0].Text
}
