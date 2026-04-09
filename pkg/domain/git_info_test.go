package domain

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

func TestDetectGitInfoInGitRepo(t *testing.T) {
	// We are running inside the juju repo itself, so this should work.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get cwd: %v", err)
	}

	info := DetectGitInfo(cwd)
	if info == nil {
		t.Fatal("expected git info, got nil (test must run inside a git repo)")
	}

	if info.Branch == "" {
		t.Error("expected non-empty branch")
	}
	if info.CommitHash == "" {
		t.Error("expected non-empty commit hash")
	}
	if info.CommitMsg == "" {
		t.Error("expected non-empty commit message")
	}
	// Dirty can be true or false depending on repo state, just check it's set
	t.Logf("branch=%s commit=%s dirty=%v msg=%q remote=%s",
		info.Branch, info.CommitHash, info.Dirty, info.CommitMsg, info.RemoteURL)
}

func TestDetectGitInfoNotARepo(t *testing.T) {
	tmpDir := t.TempDir()
	info := DetectGitInfo(tmpDir)
	if info != nil {
		t.Errorf("expected nil for non-git directory, got %+v", info)
	}
}

func TestDetectGitInfoFreshRepo(t *testing.T) {
	// Create a fresh git repo with one commit so we get deterministic results
	tmpDir := t.TempDir()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	cmds := [][]string{
		{"git", "init"},
		{"git", "config", "user.email", "test@test.com"},
		{"git", "config", "user.name", "Test"},
		{"git", "commit", "--allow-empty", "-m", "initial commit"},
	}
	for _, args := range cmds {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = tmpDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cmd %v failed: %v\n%s", args, err, out)
		}
	}

	info := DetectGitInfo(tmpDir)
	if info == nil {
		t.Fatal("expected git info from fresh repo")
	}

	// Fresh repo: should be on main or master
	if info.Branch == "" {
		t.Error("expected branch name")
	}
	if info.CommitHash == "" {
		t.Error("expected commit hash")
	}
	if info.CommitMsg != "initial commit" {
		t.Errorf("expected commit msg 'initial commit', got %q", info.CommitMsg)
	}
	if info.Dirty {
		t.Error("expected clean repo, got dirty")
	}
	// No remote configured
	if info.RemoteURL != "" {
		t.Errorf("expected no remote, got %q", info.RemoteURL)
	}
}

func TestDetectGitInfoDirtyRepo(t *testing.T) {
	tmpDir := t.TempDir()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	cmds := [][]string{
		{"git", "init"},
		{"git", "config", "user.email", "test@test.com"},
		{"git", "config", "user.name", "Test"},
		{"git", "commit", "--allow-empty", "-m", "first"},
	}
	for _, args := range cmds {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = tmpDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cmd %v failed: %v\n%s", args, err, out)
		}
	}

	// Create an untracked file to make repo dirty
	if err := os.WriteFile(filepath.Join(tmpDir, "dirty.txt"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	info := DetectGitInfo(tmpDir)
	if info == nil {
		t.Fatal("expected git info")
	}
	if !info.Dirty {
		t.Error("expected dirty repo after adding untracked file")
	}
}

func TestGitInfoJSONRoundtrip(t *testing.T) {
	info := &GitInfo{
		Branch:     "feature/session-recording",
		CommitHash: "abc1234",
		CommitMsg:  "Add session recording",
		Dirty:      true,
		RemoteURL:  "https://github.com/user/repo.git",
	}

	data, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	var restored GitInfo
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if restored.Branch != info.Branch {
		t.Errorf("branch: got %q, want %q", restored.Branch, info.Branch)
	}
	if restored.CommitHash != info.CommitHash {
		t.Errorf("commit hash: got %q, want %q", restored.CommitHash, info.CommitHash)
	}
	if restored.CommitMsg != info.CommitMsg {
		t.Errorf("commit msg: got %q, want %q", restored.CommitMsg, info.CommitMsg)
	}
	if restored.Dirty != info.Dirty {
		t.Errorf("dirty: got %v, want %v", restored.Dirty, info.Dirty)
	}
	if restored.RemoteURL != info.RemoteURL {
		t.Errorf("remote: got %q, want %q", restored.RemoteURL, info.RemoteURL)
	}
}

func TestSessionStartWithGitInfo(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	gitInfo := &GitInfo{
		Branch:     "main",
		CommitHash: "deadbeef",
		CommitMsg:  "Fix spinner",
		Dirty:      false,
		RemoteURL:  "git@github.com:user/juju.git",
	}

	recorder.RecordSessionStart("JUJU", "claude-sonnet-4.5", "https://api.example.com", "/tmp", gitInfo)

	events := recorder.Recording().Events
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Type != EventSessionStart {
		t.Errorf("expected session_start, got %s", events[0].Type)
	}

	// Verify git info is in the event data
	var data SessionStartData
	if err := json.Unmarshal(events[0].Data, &data); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if data.Git == nil {
		t.Fatal("expected git info in session start data")
	}
	if data.Git.Branch != "main" {
		t.Errorf("branch: got %q, want %q", data.Git.Branch, "main")
	}
	if data.Git.CommitHash != "deadbeef" {
		t.Errorf("commit: got %q, want %q", data.Git.CommitHash, "deadbeef")
	}
	if data.Git.CommitMsg != "Fix spinner" {
		t.Errorf("msg: got %q, want %q", data.Git.CommitMsg, "Fix spinner")
	}
	if data.Git.Dirty {
		t.Error("expected clean, got dirty")
	}
	if data.Git.RemoteURL != "git@github.com:user/juju.git" {
		t.Errorf("remote: got %q", data.Git.RemoteURL)
	}
}

func TestSessionStartWithoutGitInfo(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordSessionStart("JUJU", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)

	var data SessionStartData
	if err := json.Unmarshal(recorder.Recording().Events[0].Data, &data); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if data.Git != nil {
		t.Errorf("expected nil git info, got %+v", data.Git)
	}

	// Verify "git" key is omitted from JSON (omitempty)
	raw := string(recorder.Recording().Events[0].Data)
	if containsSubstring(raw, `"git"`) {
		t.Errorf("expected git key to be omitted from JSON, got: %s", raw)
	}
}

func containsSubstring(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && findSubstring(s, sub))
}

func findSubstring(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
