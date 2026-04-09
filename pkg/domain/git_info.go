package domain

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// DetectGitInfo probes the given directory for git repository state.
// Returns nil if the directory is not inside a git repository.
func DetectGitInfo(dir string) *GitInfo {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}

	// Quick check: is this a git repo at all?
	if _, err := runGit(absDir, "rev-parse", "--is-inside-work-tree"); err != nil {
		return nil
	}

	info := &GitInfo{}

	// Branch name (or "HEAD" if detached)
	if branch, err := runGit(absDir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		info.Branch = branch
	}

	// Commit hash (short)
	if hash, err := runGit(absDir, "rev-parse", "--short", "HEAD"); err == nil {
		info.CommitHash = hash
	}

	// Commit message (first line only)
	if msg, err := runGit(absDir, "log", "-1", "--format=%s"); err == nil {
		info.CommitMsg = msg
	}

	// Working tree dirty?
	if status, err := runGit(absDir, "status", "--porcelain"); err == nil {
		info.Dirty = status != ""
	}

	// Remote URL (origin, if present)
	if remote, err := runGit(absDir, "remote", "get-url", "origin"); err == nil {
		info.RemoteURL = remote
	}

	return info
}

// runGit executes a git command in the given directory and returns
// the trimmed stdout. Returns an error if git is not found or the
// command fails.
func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
