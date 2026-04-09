package cli

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chzyer/readline"
)

// TestSpinnerNoTrace verifies that the spinner properly cleans up after itself
// and doesn't leave any trace characters (⠴, ⠦, ⠏, ⠸, etc.) in the output.
func TestSpinnerNoTrace(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create a mock readline instance to enable spinner
	// We need to initialize readline properly for the test
	cfg := testConfig(t)
	app := NewApp(cfg)

	// Create a minimal readline config for testing
	// We'll use a temporary history file
	tmpHistoryFile := os.TempDir() + "/test_juju_history"
	defer os.Remove(tmpHistoryFile)

	rl, err := readline.NewEx(&readline.Config{
		Prompt:      "> ",
		HistoryFile: tmpHistoryFile,
		Stdin:       io.NopCloser(strings.NewReader("")), // Dummy stdin
		Stdout:      w,
		Stderr:      w,
	})
	if err != nil {
		// If we can't create readline, skip the test
		t.Skip("Cannot create readline instance for testing")
	}
	defer rl.Close()

	app.rl = rl

	// Start and stop spinner quickly
	app.startSpinner()
	time.Sleep(250 * time.Millisecond) // Let it spin a few times
	app.stopSpinner()

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := buf.String()

	// Simulate terminal ANSI processing - apply the escape sequences
	// to see what would actually appear on screen
	screenOutput := simulateTerminal(output)

	// Check for spinner characters in the final screen output
	spinnerChars := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	for _, char := range spinnerChars {
		if strings.Contains(screenOutput, char) {
			t.Errorf("Spinner trace found: screen output contains '%s'.\nScreen output:\n%s\nRaw output:\n%s",
				char, screenOutput, output)
		}
	}

	// Check for "Thinking..." text
	if strings.Contains(screenOutput, "Thinking...") {
		t.Errorf("Spinner text 'Thinking...' found in screen output. Output should be completely clean.\nScreen output:\n%s\nRaw output:\n%s",
			screenOutput, output)
	}

	// The screen output should be empty or only whitespace
	if len(strings.TrimSpace(screenOutput)) > 0 {
		t.Errorf("Visible characters found after spinner cleanup: %q\nScreen output:\n%s\nRaw output:\n%s",
			screenOutput, screenOutput, output)
	}
}

// TestSpinnerNotRunningInNonInteractive verifies that spinner doesn't run
// in non-interactive mode (when rl is nil)
func TestSpinnerNotRunningInNonInteractive(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create app instance
	cfg := testConfig(t)
	app := NewApp(cfg)

	// Don't set rl (leave it nil) to simulate non-interactive mode

	// Start and stop spinner
	app.startSpinner()
	time.Sleep(100 * time.Millisecond)
	app.stopSpinner()

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := buf.String()

	// Output should be completely empty in non-interactive mode
	if len(output) > 0 {
		t.Errorf("Spinner produced output in non-interactive mode. Expected empty output, got:\n%s", output)
	}
}

// simulateTerminal simulates a terminal by processing ANSI escape sequences
// and returning what would actually be visible on screen
func simulateTerminal(s string) string {
	lines := []string{""}
	row := 0
	col := 0

	i := 0
	for i < len(s) {
		if s[i] == '\r' {
			// Carriage return - go to start of line
			col = 0
			i++
			continue
		}

		if s[i] == '\n' {
			// Newline - move to next line
			row++
			col = 0
			if row >= len(lines) {
				lines = append(lines, "")
			}
			i++
			continue
		}

		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			// CSI sequence
			i += 2
			// Parse the sequence
			numStr := ""
			for i < len(s) && s[i] >= '0' && s[i] <= '9' || s[i] == ';' {
				numStr += string(s[i])
				i++
			}
			if i < len(s) {
				cmd := s[i]
				i++

				switch cmd {
				case 'A': // Cursor up
					if row > 0 {
						row--
					}
				case 'B': // Cursor down
					row++
					if row >= len(lines) {
						lines = append(lines, "")
					}
				case 'K': // Erase in line
					// K or 0K - clear from cursor to end of line
					// 1K - clear from start to cursor
					// 2K - clear entire line
					if numStr == "" || numStr == "0" {
						// Clear from cursor to end
						if row < len(lines) && col < len(lines[row]) {
							lines[row] = lines[row][:col]
						}
					} else if numStr == "2" {
						// Clear entire line
						if row < len(lines) {
							lines[row] = ""
						}
					}
				}
			}
			continue
		}

		// Regular character - add to current line at current column
		if row >= len(lines) {
			lines = append(lines, "")
		}
		// Extend line if needed
		for len(lines[row]) < col {
			lines[row] += " "
		}
		if col < len(lines[row]) {
			// Overwrite
			lines[row] = lines[row][:col] + string(s[i]) + lines[row][col+1:]
		} else {
			// Append
			lines[row] += string(s[i])
		}
		col++
		i++
	}

	return strings.Join(lines, "\n")
}
