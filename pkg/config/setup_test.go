package config

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunInteractiveSelectorArrowDownEnter(t *testing.T) {
	in := strings.NewReader("\x1b[B\r")
	var out bytes.Buffer
	options := []selectorOption{
		{Label: "first"},
		{Label: "second"},
		{Label: "third"},
	}

	idx, err := runInteractiveSelector(in, &out, "Model", options, 0)
	if err != nil {
		t.Fatalf("runInteractiveSelector returned error: %v", err)
	}
	if idx != 1 {
		t.Fatalf("idx = %d, want 1", idx)
	}
	if !strings.Contains(out.String(), "Use ↑/↓ to navigate, Enter to select.") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestRunInteractiveSelectorWrapsAround(t *testing.T) {
	in := strings.NewReader("\x1b[A\r")
	var out bytes.Buffer
	options := []selectorOption{
		{Label: "first"},
		{Label: "second"},
		{Label: "third"},
	}

	idx, err := runInteractiveSelector(in, &out, "Provider", options, 0)
	if err != nil {
		t.Fatalf("runInteractiveSelector returned error: %v", err)
	}
	if idx != 2 {
		t.Fatalf("idx = %d, want 2", idx)
	}
}
