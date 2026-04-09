package ide

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// WorktreeManager manages git worktrees for branch-isolated LSP analysis.
// Each (project, branch) pair gets its own worktree directory so that
// multiple juju instances on different branches don't interfere.
type WorktreeManager struct {
	baseDir string // e.g. ~/.config/juju/worktrees
	mu      sync.Mutex
}

// WorktreeInfo describes a managed worktree.
type WorktreeInfo struct {
	Path       string // absolute path to worktree directory
	Branch     string // branch name
	CommitHash string // HEAD commit in the worktree
	ProjectID  string // hash-based ID for the project
}

// NewWorktreeManager creates a worktree manager that stores worktrees
// under baseDir.
func NewWorktreeManager(baseDir string) (*WorktreeManager, error) {
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, fmt.Errorf("create worktree base dir: %w", err)
	}
	return &WorktreeManager{baseDir: baseDir}, nil
}

// GetOrCreateWorktree returns a worktree for the given project and branch.
// If the main branch is checked out (or we're already on it), it returns
// the original project directory. For other branches, it creates/reuses
// a git worktree.
func (wm *WorktreeManager) GetOrCreateWorktree(projectDir, branch string) (*WorktreeInfo, error) {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	// Detect current branch
	currentBranch := gitCurrentBranch(projectDir)
	if currentBranch == "" {
		// Not a git repo — just return the project dir
		return &WorktreeInfo{
			Path:   projectDir,
			Branch: "",
		}, nil
	}

	// If we're on the requested branch (or no specific branch requested),
	// use the original directory — no worktree needed
	if branch == "" || branch == currentBranch {
		return &WorktreeInfo{
			Path:       projectDir,
			Branch:     currentBranch,
			CommitHash: gitCurrentCommit(projectDir),
			ProjectID:  projectID(projectDir),
		}, nil
	}

	// Need a worktree for a different branch
	pid := projectID(projectDir)
	branchSafe := sanitizeBranchName(branch)
	worktreePath := filepath.Join(wm.baseDir, pid, branchSafe)

	// Check if worktree already exists
	if info, err := os.Stat(filepath.Join(worktreePath, ".git")); err == nil && info != nil {
		// Worktree exists — make sure it's on the right branch
		wtBranch := gitCurrentBranch(worktreePath)
		if wtBranch == branch {
			return &WorktreeInfo{
				Path:       worktreePath,
				Branch:     branch,
				CommitHash: gitCurrentCommit(worktreePath),
				ProjectID:  pid,
			}, nil
		}
		// Wrong branch — remove and recreate
		wm.removeWorktree(projectDir, worktreePath)
	}

	// Create new worktree
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0755); err != nil {
		return nil, fmt.Errorf("create worktree parent dir: %w", err)
	}

	cmd := exec.Command("git", "worktree", "add", worktreePath, branch)
	cmd.Dir = projectDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git worktree add: %s: %w", strings.TrimSpace(string(output)), err)
	}

	return &WorktreeInfo{
		Path:       worktreePath,
		Branch:     branch,
		CommitHash: gitCurrentCommit(worktreePath),
		ProjectID:  pid,
	}, nil
}

// RemoveWorktree removes a worktree for a specific branch.
func (wm *WorktreeManager) RemoveWorktree(projectDir, branch string) error {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	pid := projectID(projectDir)
	branchSafe := sanitizeBranchName(branch)
	worktreePath := filepath.Join(wm.baseDir, pid, branchSafe)

	return wm.removeWorktree(projectDir, worktreePath)
}

// Cleanup removes all worktrees for a project.
func (wm *WorktreeManager) Cleanup(projectDir string) error {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	pid := projectID(projectDir)
	projectWorktreeDir := filepath.Join(wm.baseDir, pid)

	// List all worktree subdirs
	entries, err := os.ReadDir(projectWorktreeDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			wtPath := filepath.Join(projectWorktreeDir, entry.Name())
			wm.removeWorktree(projectDir, wtPath)
		}
	}

	return os.RemoveAll(projectWorktreeDir)
}

// ListWorktrees returns all managed worktrees for a project.
func (wm *WorktreeManager) ListWorktrees(projectDir string) ([]WorktreeInfo, error) {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	pid := projectID(projectDir)
	projectWorktreeDir := filepath.Join(wm.baseDir, pid)

	entries, err := os.ReadDir(projectWorktreeDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var infos []WorktreeInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		wtPath := filepath.Join(projectWorktreeDir, entry.Name())
		branch := gitCurrentBranch(wtPath)
		infos = append(infos, WorktreeInfo{
			Path:       wtPath,
			Branch:     branch,
			CommitHash: gitCurrentCommit(wtPath),
			ProjectID:  pid,
		})
	}

	return infos, nil
}

func (wm *WorktreeManager) removeWorktree(projectDir, worktreePath string) error {
	cmd := exec.Command("git", "worktree", "remove", "--force", worktreePath)
	cmd.Dir = projectDir
	if err := cmd.Run(); err != nil {
		// Fallback: just remove the directory
		os.RemoveAll(worktreePath)
	}
	return nil
}

// --- Helpers ---

// projectID creates a stable short hash from the project's git remote or path.
func projectID(dir string) string {
	// Try to use the git remote URL for a stable ID
	cmd := exec.Command("git", "remote", "get-url", "origin")
	cmd.Dir = dir
	output, err := cmd.Output()
	key := dir // fallback to directory path
	if err == nil {
		key = strings.TrimSpace(string(output))
	}

	h := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%x", h[:8])
}

func sanitizeBranchName(branch string) string {
	r := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_")
	return r.Replace(branch)
}

func gitCurrentBranch(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

func gitCurrentCommit(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--short", "HEAD")
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}
