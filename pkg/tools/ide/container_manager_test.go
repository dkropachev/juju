package ide

import (
	"testing"
	"time"
)

func TestContainerManagerNew(t *testing.T) {
	cm := NewContainerManager(t.TempDir(), 5*time.Minute)
	if cm == nil {
		t.Fatal("expected non-nil ContainerManager")
	}
	if len(cm.containers) != 0 {
		t.Errorf("expected 0 containers, got %d", len(cm.containers))
	}
	if cm.stateDir == "" {
		t.Error("expected non-empty stateDir")
	}
}

func TestContainerNameDeterministic(t *testing.T) {
	name1 := containerName("rust", "/home/user/project")
	name2 := containerName("rust", "/home/user/project")
	if name1 != name2 {
		t.Errorf("expected same name, got %q and %q", name1, name2)
	}

	// Different language should produce different name
	name3 := containerName("go", "/home/user/project")
	if name1 == name3 {
		t.Error("expected different names for different languages")
	}

	// Different project should produce different name
	name4 := containerName("rust", "/home/user/other")
	if name1 == name4 {
		t.Error("expected different names for different projects")
	}
}

func TestContainerNameFormat(t *testing.T) {
	name := containerName("rust", "/tmp/myproject")
	if len(name) == 0 {
		t.Fatal("expected non-empty name")
	}
	// Should start with "juju-lsp-"
	expected := "juju-lsp-rust-"
	if name[:len(expected)] != expected {
		t.Errorf("expected name to start with %q, got %q", expected, name)
	}
}

func TestHasContainerSupport(t *testing.T) {
	supported := []string{"go", "rust", "typescript", "javascript", "python"}
	for _, lang := range supported {
		if !HasContainerSupport(lang) {
			t.Errorf("expected container support for %q", lang)
		}
	}

	unsupported := []string{"fortran", "cobol", "haskell"}
	for _, lang := range unsupported {
		if HasContainerSupport(lang) {
			t.Errorf("did not expect container support for %q", lang)
		}
	}
}

func TestGetContainerImage(t *testing.T) {
	tests := map[string]string{
		"go":         "lspcontainers/gopls:latest",
		"rust":       "lspcontainers/rust-analyzer:latest",
		"typescript": "lspcontainers/typescript-language-server:latest",
		"python":     "lspcontainers/pyright-langserver:latest",
	}

	for lang, expected := range tests {
		got := GetContainerImage(lang)
		if got != expected {
			t.Errorf("GetContainerImage(%q) = %q, want %q", lang, got, expected)
		}
	}

	if img := GetContainerImage("unknown"); img != "" {
		t.Errorf("expected empty image for unknown, got %q", img)
	}
}

func TestContainerManagerListEmpty(t *testing.T) {
	cm := NewContainerManager(t.TempDir(), 5*time.Minute)
	containers := cm.ListContainers()
	if len(containers) != 0 {
		t.Errorf("expected 0 containers, got %d", len(containers))
	}
}

func TestContainerManagerStopAll(t *testing.T) {
	cm := NewContainerManager(t.TempDir(), 5*time.Minute)
	// StopAll on empty manager should not panic
	cm.StopAll()
	if len(cm.containers) != 0 {
		t.Error("expected empty containers map after StopAll")
	}
}

func TestContainerManagerStopIdle(t *testing.T) {
	cm := NewContainerManager(t.TempDir(), 1*time.Millisecond) // very short timeout
	// StopIdleContainers on empty manager should not panic
	cm.StopIdleContainers()
}

func TestContainerManagerReleaseConnection(t *testing.T) {
	cm := NewContainerManager(t.TempDir(), 5*time.Minute)
	// ReleaseConnection for non-existent container should not panic
	cm.ReleaseConnection("nonexistent")
}
