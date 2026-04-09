package ide

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLSPStateDirectoriesDeterministic(t *testing.T) {
	base := t.TempDir()
	a := lspStateDirectories(base, "/tmp/project-a", "java")
	b := lspStateDirectories(base, "/tmp/project-a", "java")
	c := lspStateDirectories(base, "/tmp/project-b", "java")
	if a.Root != b.Root {
		t.Fatalf("expected deterministic state root, got %q vs %q", a.Root, b.Root)
	}
	if a.Root == c.Root {
		t.Fatalf("expected different repos to have different roots")
	}
	if !strings.HasPrefix(a.Root, filepath.Join(base, "java")) {
		t.Fatalf("unexpected state root: %q", a.Root)
	}
}

func TestLSPLaunchForProjectSetsJdtlsWorkspaceAndXDG(t *testing.T) {
	base := t.TempDir()
	args, env, err := lspLaunchForProject(base, "/tmp/project-a", "java", &lspServerInfo{Language: "java", Command: "jdtls"})
	if err != nil {
		t.Fatal(err)
	}
	foundData := false
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "-data" {
			foundData = true
			break
		}
	}
	if !foundData {
		t.Fatalf("expected jdtls -data arg, got %#v", args)
	}
	wantPrefixes := []string{"XDG_CACHE_HOME=", "XDG_CONFIG_HOME=", "XDG_DATA_HOME=", "JDTLS_WORKSPACE="}
	for _, prefix := range wantPrefixes {
		found := false
		for _, item := range env {
			if strings.HasPrefix(item, prefix) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected env with prefix %q in %#v", prefix, env)
		}
	}
}
