package ide

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorktreeManagerNonGitDir(t *testing.T) {
	dir := t.TempDir()
	baseDir := t.TempDir()

	wm, err := NewWorktreeManager(baseDir)
	if err != nil {
		t.Fatalf("NewWorktreeManager: %v", err)
	}

	info, err := wm.GetOrCreateWorktree(dir, "main")
	if err != nil {
		t.Fatalf("GetOrCreateWorktree: %v", err)
	}

	// Non-git dir should return the original path
	if info.Path != dir {
		t.Errorf("expected path %q, got %q", dir, info.Path)
	}
	if info.Branch != "" {
		t.Errorf("expected empty branch, got %q", info.Branch)
	}
}

func TestWorktreeManagerCurrentBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	// Create a temporary git repo
	dir := t.TempDir()
	initGitRepo(t, dir)

	baseDir := t.TempDir()
	wm, err := NewWorktreeManager(baseDir)
	if err != nil {
		t.Fatalf("NewWorktreeManager: %v", err)
	}

	// Request the current branch — should return original dir
	currentBranch := gitCurrentBranch(dir)
	info, err := wm.GetOrCreateWorktree(dir, currentBranch)
	if err != nil {
		t.Fatalf("GetOrCreateWorktree: %v", err)
	}

	if info.Path != dir {
		t.Errorf("expected original dir %q, got %q", dir, info.Path)
	}
	if info.Branch != currentBranch {
		t.Errorf("expected branch %q, got %q", currentBranch, info.Branch)
	}
}

func TestWorktreeManagerDifferentBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	initGitRepo(t, dir)

	// Create a second branch
	runGit(t, dir, "branch", "feature-branch")

	baseDir := t.TempDir()
	wm, err := NewWorktreeManager(baseDir)
	if err != nil {
		t.Fatalf("NewWorktreeManager: %v", err)
	}

	info, err := wm.GetOrCreateWorktree(dir, "feature-branch")
	if err != nil {
		t.Fatalf("GetOrCreateWorktree: %v", err)
	}

	// Should be a different path from the original
	if info.Path == dir {
		t.Error("expected worktree path to differ from original dir")
	}
	if info.Branch != "feature-branch" {
		t.Errorf("expected branch 'feature-branch', got %q", info.Branch)
	}

	// Worktree directory should exist
	if _, err := os.Stat(info.Path); os.IsNotExist(err) {
		t.Error("worktree directory does not exist")
	}
}

func TestWorktreeManagerReuseExisting(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	initGitRepo(t, dir)
	runGit(t, dir, "branch", "reuse-branch")

	baseDir := t.TempDir()
	wm, err := NewWorktreeManager(baseDir)
	if err != nil {
		t.Fatalf("NewWorktreeManager: %v", err)
	}

	// Create worktree
	info1, err := wm.GetOrCreateWorktree(dir, "reuse-branch")
	if err != nil {
		t.Fatalf("first GetOrCreateWorktree: %v", err)
	}

	// Request same branch again — should reuse
	info2, err := wm.GetOrCreateWorktree(dir, "reuse-branch")
	if err != nil {
		t.Fatalf("second GetOrCreateWorktree: %v", err)
	}

	if info1.Path != info2.Path {
		t.Errorf("expected same path, got %q and %q", info1.Path, info2.Path)
	}
}

func TestWorktreeManagerCleanup(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	initGitRepo(t, dir)
	runGit(t, dir, "branch", "cleanup-branch")

	baseDir := t.TempDir()
	wm, err := NewWorktreeManager(baseDir)
	if err != nil {
		t.Fatalf("NewWorktreeManager: %v", err)
	}

	info, err := wm.GetOrCreateWorktree(dir, "cleanup-branch")
	if err != nil {
		t.Fatalf("GetOrCreateWorktree: %v", err)
	}

	wtPath := info.Path

	// Cleanup should remove worktrees
	if err := wm.Cleanup(dir); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}

	// Worktree path should no longer exist
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Error("expected worktree directory to be removed after cleanup")
	}
}

func TestWorktreeManagerListWorktrees(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	initGitRepo(t, dir)
	runGit(t, dir, "branch", "list-branch-1")
	runGit(t, dir, "branch", "list-branch-2")

	baseDir := t.TempDir()
	wm, err := NewWorktreeManager(baseDir)
	if err != nil {
		t.Fatalf("NewWorktreeManager: %v", err)
	}

	wm.GetOrCreateWorktree(dir, "list-branch-1")
	wm.GetOrCreateWorktree(dir, "list-branch-2")

	worktrees, err := wm.ListWorktrees(dir)
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}

	if len(worktrees) != 2 {
		t.Errorf("expected 2 worktrees, got %d", len(worktrees))
	}
}

func TestProjectIDStable(t *testing.T) {
	dir := t.TempDir()
	id1 := projectID(dir)
	id2 := projectID(dir)
	if id1 != id2 {
		t.Errorf("expected same projectID for same dir, got %q and %q", id1, id2)
	}
	if id1 == "" {
		t.Error("expected non-empty projectID")
	}
}

func TestSanitizeBranchName(t *testing.T) {
	tests := map[string]string{
		"main":          "main",
		"feature/login": "feature_login",
		"user/fix:bug":  "user_fix_bug",
		"my branch":     "my_branch",
	}
	for input, expected := range tests {
		got := sanitizeBranchName(input)
		if got != expected {
			t.Errorf("sanitizeBranchName(%q) = %q, want %q", input, got, expected)
		}
	}
}

// --- Helpers ---

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "test@test.com")
	runGit(t, dir, "config", "user.name", "Test")
	// Create an initial commit
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("test"), 0644)
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "initial")
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, output, err)
	}
}
