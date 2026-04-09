package debuglog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoggerWritesJSONLAndMasks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "juju-debug.jsonl")
	logger, err := Open(path, func(s string) string {
		return strings.ReplaceAll(s, "secret-token", "***")
	})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer logger.Close()

	logger.Log("tool_call", map[string]string{
		"token": "secret-token",
		"name":  "shell",
	})

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	text := string(data)
	if !strings.Contains(text, `"kind":"tool_call"`) {
		t.Fatalf("expected tool_call entry, got %s", text)
	}
	if strings.Contains(text, "secret-token") {
		t.Fatalf("expected masked output, got %s", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("expected masked token marker, got %s", text)
	}
}
