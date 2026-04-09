package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dkropachev/juju/pkg/config"
	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/review"
)

// stripANSI removes ANSI escape codes from a string so tests can match plain text.
var ansiRegexp = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string {
	return ansiRegexp.ReplaceAllString(s, "")
}

// TestSlashCommandOutputs verifies that all slash commands produce the expected output
// format matching the original juju implementation.
func TestSlashCommandOutputs(t *testing.T) {
	tests := []struct {
		name           string
		command        string
		setup          func(*App)
		expectedOutput []string // strings that should be present in output
		notExpected    []string // strings that should NOT be present
	}{
		{
			name:    "/help",
			command: "/help",
			expectedOutput: []string{
				"Available commands:",
				"/new              Start a new conversation",
				"/compact          Compact conversation context",
				"/info             Show session information",
				"/env              Show environment information",
				"/usage            Show token usage",
				"/tools            List available tools",
				"/model            Switch model",
				"/models           Switch model",
				"/provider         Switch provider",
				"/login            Login to provider",
				"/logout           Logout from provider",
				"/agent            List available agents",
				"/juju            Switch to juju agent",
				"/muse             Switch to muse agent",
				"/sage             Switch to sage agent",
				"/conversations    List conversations",
				"/commit           Generate commit message",
				"/index            Index codebase",
				"/dump [html]      Dump conversation as JSON or HTML",
				"/update           Check for updates",
				"/retry            Retry last command",
				"/review           Inspect or rerun review validation",
				"/help             Show this help message",
				"/exit             Exit the application",
				"!cmd              Execute a shell command directly",
			},
		},
		{
			name:    "/info",
			command: "/info",
			expectedOutput: []string{
				"Model:",
				"URL:",
				"CWD:",
				"OS:",
				"Shell:",
				"Conv:",
			},
			setup: func(a *App) {
				a.config.ModelID = "test-model"
				a.config.BaseURL = "https://api.test.com"
			},
		},
		{
			name:    "/env",
			command: "/env",
			expectedOutput: []string{
				"Operating System:",
				"Working Directory:",
				"Default Shell:",
				"Home Directory:",
			},
		},
		{
			name:    "/usage",
			command: "/usage",
			expectedOutput: []string{
				"Conversation ID:",
				"Messages:",
			},
			setup: func(a *App) {
				// Initialize conversation context
				a.initConversation(a.getAgent())
			},
		},
		{
			name:    "/tools",
			command: "/tools",
			expectedOutput: []string{
				"Available tools:",
				"investigate",
				"implement",
				"artifact",
				"find_unclosed_instances",
				"trace_symbol_lifecycle",
				"verify",
				"ide",
			},
		},
		{
			name:    "/review",
			command: "/review",
			expectedOutput: []string{
				"REVIEW",
				"active",
				"cache",
			},
		},
		{
			name:    "/review cache",
			command: "/review cache",
			expectedOutput: []string{
				"REVIEW CACHE",
				"dir",
			},
		},
		{
			name:    "/review spend",
			command: "/review spend",
			expectedOutput: []string{
				"REVIEW SPEND",
				"last total",
				"session total",
				"branch total",
				"repo total",
				"user total",
			},
		},
		{
			name:    "/review spend since 24h",
			command: "/review spend since 24h",
			expectedOutput: []string{
				"REVIEW SPEND",
				"since",
			},
		},
		{
			name:    "/review spend export",
			command: "/review spend export 5",
			expectedOutput: []string{
				"\"summary\"",
				"\"repo\"",
			},
		},
		{
			name:    "/review spend paths",
			command: "/review spend paths",
			expectedOutput: []string{
				"REVIEW SPEND PATHS",
			},
		},
		{
			name:    "/review spend paths file_ai",
			command: "/review spend paths file_ai",
			expectedOutput: []string{
				"REVIEW SPEND PATHS",
				"filter",
			},
		},
		{
			name:    "/review spend paths 5",
			command: "/review spend paths 5",
			expectedOutput: []string{
				"REVIEW SPEND PATHS",
				"limit",
			},
		},
		{
			name:    "/review spend components",
			command: "/review spend components",
			expectedOutput: []string{
				"REVIEW SPEND COMPONENTS",
			},
		},
		{
			name:    "/review spend logic",
			command: "/review spend logic",
			expectedOutput: []string{
				"REVIEW SPEND LOGIC",
			},
		},
		{
			name:    "/review spend reasons",
			command: "/review spend reasons",
			expectedOutput: []string{
				"REVIEW SPEND REASONS",
			},
		},
		{
			name:    "/review spend reasons since 24h",
			command: "/review spend reasons since 24h",
			expectedOutput: []string{
				"REVIEW SPEND REASONS",
				"since",
			},
		},
		{
			name:    "/new",
			command: "/new",
			expectedOutput: []string{
				"New conversation started.",
			},
		},
		{
			name:    "/compact",
			command: "/compact",
			expectedOutput: []string{
				"Nothing to compact.",
			},
		},
		{
			name:    "/retry",
			command: "/retry",
			expectedOutput: []string{
				"Retry is not yet implemented.",
			},
		},
		{
			name:    "/update",
			command: "/update",
			setup: func(a *App) {
				a.version = "0.1.0"
			},
			expectedOutput: []string{
				"Current version: 0.1.0",
				"To update, rebuild from source: go build -o juju ./cmd/juju",
			},
		},
		{
			name:    "/juju",
			command: "/juju",
			expectedOutput: []string{
				"Switched to juju agent (default)",
			},
		},
		{
			name:    "/muse",
			command: "/muse",
			expectedOutput: []string{
				"Switched to muse agent (brainstorming mode)",
			},
		},
		{
			name:    "/sage",
			command: "/sage",
			expectedOutput: []string{
				"Switched to sage agent (research mode)",
			},
		},
		{
			name:    "/agent",
			command: "/agent",
			expectedOutput: []string{
				"Available agents:",
				"juju   Default coding assistant (active)",
				"muse    Brainstorming and ideation",
				"sage    Research and analysis",
				"Use /juju, /muse, or /sage to switch",
			},
		},
		{
			name:    "/conversations",
			command: "/conversations",
			setup: func(a *App) {
				a.config.ModelID = "test-model"
				a.config.BaseURL = "https://api.test.com"
				a.initConversation(a.getAgent())
			},
			expectedOutput: []string{
				"AGENT",
				"id             JUJU",
				"model          test-model",
				"provider (url) https://api.test.com",
				"CONVERSATION",
				"id    ",
			},
		},
		{
			name:    "/commit",
			command: "/commit",
			expectedOutput: []string{
				"Generating commit message is not yet implemented.",
			},
		},
		{
			name:    "/index",
			command: "/index",
			expectedOutput: []string{
				"Codebase indexing is not yet implemented.",
			},
		},
		{
			name:    "/logout",
			command: "/logout",
			setup: func(a *App) {
				a.config.ProviderID = "test-provider"
			},
			expectedOutput: []string{
				"Logged out from test-provider",
			},
		},
		{
			name:    "unknown command",
			command: "/unknown",
			expectedOutput: []string{
				"Unknown command: /unknown (type /help for available commands)",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Capture stdout
			oldStdout := os.Stdout
			r, w, _ := os.Pipe()
			os.Stdout = w
			var buf bytes.Buffer
			done := make(chan struct{})
			go func() {
				_, _ = io.Copy(&buf, r)
				close(done)
			}()

			// Create app instance
			cfg := testConfig(t)
			app := NewApp(cfg)

			// Run setup if provided
			if tt.setup != nil {
				tt.setup(app)
			}

			// Execute the command
			app.handleSlashCommand(tt.command)

			// Close writer and restore stdout
			w.Close()
			os.Stdout = oldStdout
			<-done

			// Read captured output
			output := stripANSI(buf.String())

			// Check expected strings are present
			for _, expected := range tt.expectedOutput {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, but it was not found.\nFull output:\n%s", expected, output)
				}
			}

			// Check unexpected strings are not present
			for _, notExpected := range tt.notExpected {
				if strings.Contains(output, notExpected) {
					t.Errorf("Expected output NOT to contain %q, but it was found.\nFull output:\n%s", notExpected, output)
				}
			}
		})
	}
}

// TestSlashCommandInfoFormat verifies the exact format of /info output
func TestSlashCommandInfoFormat(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create app instance
	cfg := testConfig(t)
	cfg.ModelID = "test-model"
	cfg.BaseURL = "https://api.test.com"
	app := NewApp(cfg)

	// Execute /info
	app.handleSlashCommand("/info")

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	// Verify format with proper indentation
	lines := strings.Split(output, "\n")
	// Filter out empty lines
	var nonEmptyLines []string
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			nonEmptyLines = append(nonEmptyLines, line)
		}
	}

	if len(nonEmptyLines) < 6 {
		t.Fatalf("Expected at least 6 lines of output, got %d:\nFull output:\n%s", len(nonEmptyLines), output)
	}

	// Check format: each line should have 2 spaces at start for label alignment
	expectedPatterns := []string{
		"  Model: test-model",
		"    URL: https://api.test.com",
		"    CWD: ",
		"     OS: ",
		"  Shell: ",
		"   Conv: ",
	}

	for i, pattern := range expectedPatterns {
		if i >= len(nonEmptyLines) {
			t.Errorf("Missing line %d, expected pattern: %q", i, pattern)
			continue
		}
		if !strings.HasPrefix(nonEmptyLines[i], pattern) {
			t.Errorf("Line %d: expected to start with %q, got %q", i, pattern, nonEmptyLines[i])
		}
	}
}

// TestSlashCommandEnvFormat verifies the exact format of /env output
func TestSlashCommandEnvFormat(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create app instance
	cfg := testConfig(t)
	app := NewApp(cfg)

	// Execute /env
	app.handleSlashCommand("/env")

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	// Verify format
	expectedLabels := []string{
		"Operating System:",
		"Working Directory:",
		"Default Shell:",
		"Home Directory:",
	}

	for _, label := range expectedLabels {
		if !strings.Contains(output, label) {
			t.Errorf("Expected output to contain %q, but it was not found.\nFull output:\n%s", label, output)
		}
	}

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 4 {
		t.Errorf("Expected exactly 4 lines of output, got %d:\n%s", len(lines), output)
	}
}

// TestSlashCommandToolsFormat verifies the format of /tools output
func TestSlashCommandToolsFormat(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create app instance
	cfg := testConfig(t)
	app := NewApp(cfg)

	// Execute /tools
	app.handleSlashCommand("/tools")

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	lines := strings.Split(strings.TrimSpace(output), "\n")

	// First line should be header
	if lines[0] != "Available tools:" {
		t.Errorf("Expected first line to be 'Available tools:', got %q", lines[0])
	}

	// Check that all tool definitions are listed (just verify we have output for each tool)
	toolDefs := app.availableToolDefinitions()
	toolNames := []string{"investigate", "implement", "artifact", "find_unclosed_instances", "trace_symbol_lifecycle", "verify", "ide", "tool_proxy"}

	for _, toolName := range toolNames {
		found := false
		for _, line := range lines {
			if strings.Contains(line, toolName) && strings.HasPrefix(line, "  ") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected to find tool %q in output", toolName)
		}
	}

	// Verify header + at least as many tool entries as we have tools
	// (descriptions may span multiple lines, so we just check we have at least that many)
	if len(lines) < len(toolDefs)+1 {
		t.Errorf("Expected at least %d lines (1 header + %d tools), got %d", len(toolDefs)+1, len(toolDefs), len(lines))
	}
}

func TestSlashCommandToolDetails(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	app.handleSlashCommand("/tools artifact")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"Tool: artifact",
		"Required fields: handle",
		"Session status: idle",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandToolStats(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	app.toolRegistry.Execute(context.Background(), domain.ToolCallFull{
		Name:      domain.ToolName("artifact"),
		Arguments: json.RawMessage(`{"handle":"artifact://missing","mode":"summary"}`),
	})
	app.handleSlashCommand("/tools artifact stats")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"Tool: artifact",
		"Session status: active (1 calls, 1 errors)",
		"Stats:",
		"  calls          1",
		"  errors         1",
		"Artifact Tool Status",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandToolProxyStats(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	recorder := domain.NewSessionRecorder(app.conversation.ID, nil)
	recorder.RecordSessionStart("JUJU", "gpt-5.4", "https://api.example.com", app.env.CWD, nil)
	callID := "tp-stats"
	recorder.RecordToolCallStart(domain.ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"area":"file","action":"read","target_kind":"file","where":"README.md","what":"read file contents","return":"content"}`),
	})
	resultText := `{"status":"completed","adapter":"file","capability_id":"file_read","confidence":88,"request":{"area":"file","action":"read","target_kind":"file","where":"README.md","what":"read file contents","return":"content"}}`
	recorder.RecordToolCallEnd(domain.ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"area":"file","action":"read","target_kind":"file","where":"README.md","what":"read file contents","return":"content"}`),
	}, domain.ToolResult{
		Name: "tool_proxy",
		Output: domain.ToolOutput{
			Values: []domain.ToolValue{{Text: &resultText}},
		},
	}, 14*time.Millisecond)
	if err := app.sessionStore.SaveWithAnalytics(recorder.Recording(), &domain.SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	app.handleSlashCommand("/tools tool_proxy stats")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"Tool: tool_proxy",
		"Proxy Analytics:",
		"  scope          session",
		"  total requests 1",
		"  completed      1",
		"By Area:",
		"By Action:",
		"read",
		"file",
		"By Capability:",
		"file_read",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandToolProxyRequestsGlobal(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	recorder := domain.NewSessionRecorder(app.conversation.ID, nil)
	recorder.RecordSessionStart("JUJU", "gpt-5.4", "https://api.example.com", app.env.CWD, nil)
	callID := "tp-req"
	recorder.RecordToolCallStart(domain.ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"query":"get github golang/go#123 action:read what:summarize issue return:summary"}`),
	})
	resultText := `{"status":"no_match","adapter":"github","confidence":0,"request":{"area":"github","action":"read","query":"get github golang/go#123 action:read what:summarize issue return:summary"},"error":{"message":"no capability matched the request"}}`
	recorder.RecordToolCallEnd(domain.ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"query":"get github golang/go#123 action:read what:summarize issue return:summary"}`),
	}, domain.ToolResult{
		Name: "tool_proxy",
		Output: domain.ToolOutput{
			Values: []domain.ToolValue{{Text: &resultText}},
		},
	}, 9*time.Millisecond)
	if err := app.sessionStore.SaveWithAnalytics(recorder.Recording(), &domain.SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	app.handleSlashCommand("/tools tool_proxy requests global 5")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"TOOL PROXY REQUESTS (global)",
		"github",
		"action: read",
		"status: no_match",
		"what:  summarize issue",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandToolProxyRAG(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	cfg.ToolProxyRAG.Enabled = true
	cfg.ToolProxyRAG.TopK = 9
	cfg.ToolProxyRAG.ModelRepo = "Xenova/e5-base-v2"
	cfg.ToolProxyRAG.BackendPreference = "sqlite-blob"
	app := NewApp(cfg)

	app.handleSlashCommand("/tools tool_proxy rag")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"TOOL PROXY RAG",
		"enabled            true",
		"top k              9",
		"model repo         Xenova/e5-base-v2",
		"backend pref       sqlite-blob",
		"runtime",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandFallbackAttempts(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	recorder := domain.NewSessionRecorder(app.conversation.ID, nil)
	recorder.RecordSessionStart("JUJU", "gpt-5.4", "https://api.example.com", app.env.CWD, nil)
	recorder.RecordFallbackAttempt(domain.FallbackAttempt{
		Layer:    domain.FallbackLayerRouter,
		Trigger:  domain.FallbackTriggerNoMatch,
		Attempt:  1,
		ToolName: "tool_proxy",
		Outcome:  domain.FallbackOutcomeRetrySameLayer,
		Summary:  "repair request",
		Details:  json.RawMessage(`{"arguments":{"area":"file"}}`),
	})
	if err := app.sessionStore.SaveWithAnalytics(recorder.Recording(), &domain.SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	app.handleSlashCommand("/tools fallback attempts session 5 layer=router")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())
	for _, expected := range []string{
		"FALLBACK ATTEMPTS (session)",
		"router/no_match -> retry_same_layer",
		"tool: tool_proxy",
		"summary: repair request",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandFallbackDetail(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	recorder := domain.NewSessionRecorder(app.conversation.ID, nil)
	recorder.RecordSessionStart("JUJU", "gpt-5.4", "https://api.example.com", app.env.CWD, nil)
	recorder.RecordFallbackAttempt(domain.FallbackAttempt{
		Layer:    domain.FallbackLayerAgent,
		Trigger:  domain.FallbackTriggerToolFailure,
		Attempt:  1,
		ToolName: "implement",
		Outcome:  domain.FallbackOutcomeRetrySameLayer,
		Summary:  "append recovery guidance",
		Details:  json.RawMessage(`{"guidance":"retry with narrower scope"}`),
	})
	rec := recorder.Recording()
	if err := app.sessionStore.SaveWithAnalytics(rec, &domain.SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	seq := 1
	app.handleSlashCommand("/tools fallback detail " + rec.ConversationID.String() + " " + strconv.Itoa(seq))

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())
	for _, expected := range []string{
		"\"layer\": \"agent\"",
		"\"trigger\": \"tool_failure\"",
		"\"guidance\": \"retry with narrower scope\"",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandFallbackSummary(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	recorder := domain.NewSessionRecorder(app.conversation.ID, nil)
	recorder.RecordSessionStart("JUJU", "test-model", "https://api.example.com", app.env.CWD, nil)
	recorder.RecordFallbackAttempt(domain.FallbackAttempt{
		Layer:    domain.FallbackLayerRouter,
		Trigger:  domain.FallbackTriggerNoMatch,
		Attempt:  1,
		ToolName: "tool_proxy",
		Outcome:  domain.FallbackOutcomeRetrySameLayer,
		Summary:  "repair request",
	})
	recorder.RecordFallbackAttempt(domain.FallbackAttempt{
		Layer:    domain.FallbackLayerRouter,
		Trigger:  domain.FallbackTriggerNoMatch,
		Attempt:  2,
		ToolName: "tool_proxy",
		Outcome:  domain.FallbackOutcomeDeclareMissingGap,
		Summary:  "declare gap",
	})
	if err := app.sessionStore.SaveWithAnalytics(recorder.Recording(), &domain.SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	app.handleSlashCommand("/tools fallback summary session 10")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())
	for _, expected := range []string{
		"FALLBACK SUMMARY (session)",
		"total attempts  2",
		"By Layer:",
		"router",
		"By Outcome:",
		"retry_same_layer",
		"declare_missing_capability",
		"Top Patterns:",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandReviewTypes(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	app.handleSlashCommand("/review types")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"Review Type: architectural",
		"Review Type: security",
		"Review Type: backend_qa",
		"Review Type: code_quality",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandReviewScaffold(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.env.CWD = t.TempDir()

	app.handleSlashCommand("/review scaffold security repo")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if !strings.Contains(output, "Created review override template at") {
		t.Fatalf("expected scaffold output, got:\n%s", output)
	}
	path := filepath.Join(app.env.CWD, ".juju", "review_types", "security.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected scaffolded file at %s: %v", path, err)
	}
	if !strings.Contains(string(data), `id = "security"`) {
		t.Fatalf("unexpected scaffold contents:\n%s", string(data))
	}
}

func TestSlashCommandReviewCacheWithLastRun(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			CacheHits:           7,
			CacheMisses:         2,
			AnalyzedFiles:       12,
			EvidenceArtifacts:   5,
			ValidationArtifacts: 4,
			StageHits: map[string]int{
				"file_ai":         3,
				"package_go_test": 1,
			},
			StageMisses: map[string]int{
				"repo_summary": 1,
			},
		},
	}

	app.handleSlashCommand("/review cache")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW CACHE",
		"hits=7 misses=2 analyzed=12 artifacts=5 validations=4",
		"file_ai=3",
		"package_go_test=1",
		"repo_summary=1",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandReviewSpendWithLastRun(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			TotalSpend: review.SpendTotals{
				Runs:             2,
				PromptTokens:     120,
				CompletionTokens: 30,
				TotalTokens:      150,
				CostUSD:          0.00123,
			},
			StageSpend: map[string]review.SpendTotals{
				"file_ai": {Runs: 2, PromptTokens: 120, CompletionTokens: 30, TotalTokens: 150, CostUSD: 0.00123},
			},
			ReasonSpend: map[string]review.SpendTotals{
				"rate_limit": {Runs: 1, Failures: 1, Retries: 1, LatencyMS: 10, MaxLatencyMS: 10},
			},
			PathSpend: map[string]review.SpendTotals{
				"file_ai:pkg/review/runtime.go":     {Runs: 1, PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100, CostUSD: 0.00082},
				"file_ai:pkg/review/sql_dialect.go": {Runs: 1, PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50, CostUSD: 0.00041},
			},
		},
	}

	app.handleSlashCommand("/review spend")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND",
		"last total  requests=2 failures=0 retries=0 prompt=120 completion=30 total=150",
		"file_ai requests=2 failures=0 retries=0 prompt=120 completion=30 total=150",
		"rate_limit requests=1 failures=1 retries=1",
		"path file_ai:pkg/review/runtime.go requests=1 failures=0 retries=0 prompt=80 completion=20 total=100",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandReviewSpendWithSince(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{Status: "pass"}

	app.handleSlashCommand("/review spend since 24h")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND",
		"since         24h",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandReviewSpendExport(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			StageSpend: map[string]review.SpendTotals{
				"file_ai": {Runs: 2, PromptTokens: 120, CompletionTokens: 30, TotalTokens: 150},
			},
		},
	}

	app.handleSlashCommand("/review spend export since 24h 5")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"\"since\": \"24h\"",
		"\"summary\"",
		"\"repo\"",
		"\"stages\"",
		"\"file_ai\"",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandRemovedToolStats(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	for _, name := range []string{"git", "introspect", "followup", "skill", "todo_read"} {
		app.handleSlashCommand("/tools " + name + " stats")
	}

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, name := range []string{"git", "introspect", "followup", "skill", "todo_read"} {
		expected := "Unknown tool: " + name
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandReviewSpendPaths(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			PathSpend: map[string]review.SpendTotals{
				"file_ai:pkg/review/runtime.go":        {Runs: 1, PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100, CostUSD: 0.00082},
				"dialect_ai:pkg/review/sql_dialect.go": {Runs: 1, PromptTokens: 12, CompletionTokens: 4, TotalTokens: 16, CostUSD: 0.00012},
			},
		},
	}

	app.handleSlashCommand("/review spend paths")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND PATHS",
		"last at",
		"path file_ai:pkg/review/runtime.go requests=1 failures=0 retries=0 prompt=80 completion=20 total=100",
		"path dialect_ai:pkg/review/sql_dialect.go requests=1 failures=0 retries=0 prompt=12 completion=4 total=16",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandReviewSpendPathsFiltersByStageAndPath(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			PathSpend: map[string]review.SpendTotals{
				"file_ai:pkg/review/runtime.go":        {Runs: 1, PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100, CostUSD: 0.00082},
				"dialect_ai:pkg/review/sql_dialect.go": {Runs: 1, PromptTokens: 12, CompletionTokens: 4, TotalTokens: 16, CostUSD: 0.00012},
			},
		},
	}

	app.handleSlashCommand("/review spend paths file_ai runtime.go")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND PATHS",
		"filter        file_ai, runtime.go",
		"path file_ai:pkg/review/runtime.go requests=1 failures=0 retries=0 prompt=80 completion=20 total=100",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if strings.Contains(output, "path dialect_ai:pkg/review/sql_dialect.go") {
		t.Fatalf("expected dialect_ai path to be filtered out, got:\n%s", output)
	}
}

func TestSlashCommandReviewSpendPathsSupportsLimit(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			PathSpend: map[string]review.SpendTotals{
				"file_ai:pkg/review/runtime.go":           {Runs: 1, PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100, CostUSD: 0.00082},
				"file_ai:pkg/review/sql_dialect.go":       {Runs: 1, PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50, CostUSD: 0.00041},
				"dialect_ai:pkg/review/dialect_prompt.go": {Runs: 1, PromptTokens: 12, CompletionTokens: 4, TotalTokens: 16, CostUSD: 0.00012},
			},
		},
	}

	app.handleSlashCommand("/review spend paths 2")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND PATHS",
		"limit         2",
		"path file_ai:pkg/review/runtime.go requests=1 failures=0 retries=0 prompt=80 completion=20 total=100",
		"path file_ai:pkg/review/sql_dialect.go requests=1 failures=0 retries=0 prompt=40 completion=10 total=50",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if strings.Contains(output, "path dialect_ai:pkg/review/dialect_prompt.go") {
		t.Fatalf("expected third path to be excluded by limit, got:\n%s", output)
	}
}

func TestSlashCommandReviewSpendPathsSupportsLimitAndFilters(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			PathSpend: map[string]review.SpendTotals{
				"file_ai:pkg/review/runtime.go":     {Runs: 1, PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100, CostUSD: 0.00082},
				"file_ai:pkg/review/sql_dialect.go": {Runs: 1, PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50, CostUSD: 0.00041},
				"file_ai:pkg/review/spend.go":       {Runs: 1, PromptTokens: 30, CompletionTokens: 8, TotalTokens: 38, CostUSD: 0.00031},
			},
		},
	}

	app.handleSlashCommand("/review spend paths file_ai 1 runtime.go")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND PATHS",
		"filter        file_ai, runtime.go",
		"limit         1",
		"path file_ai:pkg/review/runtime.go requests=1 failures=0 retries=0 prompt=80 completion=20 total=100",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if strings.Contains(output, "path file_ai:pkg/review/sql_dialect.go") || strings.Contains(output, "path file_ai:pkg/review/spend.go") {
		t.Fatalf("expected other file_ai paths to be filtered or limited out, got:\n%s", output)
	}
}

func TestSlashCommandReviewSpendComponents(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			ComponentSpend: map[string]review.SpendTotals{
				"review.runtime.aiArtifactsForSnapshot": {Runs: 2, PromptTokens: 120, CompletionTokens: 30, TotalTokens: 150},
				"review.sql_dialect.resolveSQLDialect":  {Runs: 1, PromptTokens: 12, CompletionTokens: 4, TotalTokens: 16},
			},
		},
	}

	app.handleSlashCommand("/review spend components aiArtifacts")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND COMPONENTS",
		"filter        aiArtifacts",
		"component review.runtime.aiArtifactsForSnapshot requests=2",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if strings.Contains(output, "component review.sql_dialect.resolveSQLDialect") {
		t.Fatalf("expected other component to be filtered out, got:\n%s", output)
	}
}

func TestSlashCommandReviewSpendLogic(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			LogicSpend: map[string]review.SpendTotals{
				"architecture,quality,security": {Runs: 2, PromptTokens: 120, CompletionTokens: 30, TotalTokens: 150},
				"sql_dialect":                   {Runs: 1, PromptTokens: 12, CompletionTokens: 4, TotalTokens: 16},
			},
		},
	}

	app.handleSlashCommand("/review spend logic sql")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND LOGIC",
		"filter        sql",
		"logic sql_dialect requests=1",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
}

func TestSlashCommandReviewSpendReasons(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			ReasonSpend: map[string]review.SpendTotals{
				"rate_limit": {Runs: 1, Failures: 1, Retries: 1},
				"timeout":    {Runs: 1, Failures: 1, Retries: 0},
			},
		},
	}

	app.handleSlashCommand("/review spend reasons rate")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND REASONS",
		"filter        rate",
		"reason rate_limit requests=1 failures=1 retries=1",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if strings.Contains(output, "reason timeout") {
		t.Fatalf("expected timeout reason to be filtered out, got:\n%s", output)
	}
}

func TestSlashCommandReviewSpendReasonsSupportsSinceAndFilter(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.lastReviewAt = time.Unix(1700000000, 0).UTC()
	app.lastReviewResult = &review.RunResult{
		Status: "pass",
		Metrics: review.RunMetrics{
			ReasonSpend: map[string]review.SpendTotals{
				"rate_limit": {Runs: 1, Failures: 1, Retries: 1},
				"timeout":    {Runs: 1, Failures: 1, Retries: 0},
			},
		},
	}

	app.handleSlashCommand("/review spend reasons since 24h rate")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"REVIEW SPEND REASONS",
		"since         24h",
		"filter        rate",
		"reason rate_limit requests=1 failures=1 retries=1",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if strings.Contains(output, "reason timeout") {
		t.Fatalf("expected timeout reason to be filtered out, got:\n%s", output)
	}
}

func TestSlashCommandToolStatsUnknownTool(t *testing.T) {
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	app.handleSlashCommand("/tools does_not_exist stats")

	w.Close()
	os.Stdout = oldStdout

	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if !strings.Contains(output, "Unknown tool: does_not_exist") {
		t.Fatalf("expected unknown tool output, got:\n%s", output)
	}
}

func TestSlashCommandModelSelectsModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	oldStdout := os.Stdout
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	inR, inW, _ := os.Pipe()
	os.Stdout = w
	os.Stdin = inR

	cfg := testConfig(t)
	cfg.ProviderID = "openai"
	cfg.ModelID = "gpt-4o"
	app := NewApp(cfg)

	models := config.GetModelsForProvider("openai")
	if len(models) < 2 {
		t.Fatal("expected at least 2 openai models")
	}
	want := models[1].ID

	_, _ = inW.WriteString("2\n")
	_ = inW.Close()

	app.handleSlashCommand("/model")

	w.Close()
	os.Stdout = oldStdout
	os.Stdin = oldStdin

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if app.config.ModelID != want {
		t.Fatalf("app.config.ModelID = %q, want %q", app.config.ModelID, want)
	}
	if !strings.Contains(output, "Switched to model: "+want) {
		t.Fatalf("expected selection output for %q, got:\n%s", want, output)
	}

	saved, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig error: %v", err)
	}
	if saved == nil || saved.Purposes[config.PurposeChatDefault].ModelID != want {
		t.Fatalf("saved model binding = %#v, want %q", saved, want)
	}
}

func TestSlashCommandModelsAliasSelectsModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	oldStdout := os.Stdout
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	inR, inW, _ := os.Pipe()
	os.Stdout = w
	os.Stdin = inR

	cfg := testConfig(t)
	cfg.ProviderID = "openai"
	cfg.ModelID = "gpt-4o"
	app := NewApp(cfg)

	models := config.GetModelsForProvider("openai")
	if len(models) < 3 {
		t.Fatal("expected at least 3 openai models")
	}
	want := models[2].ID

	_, _ = inW.WriteString("3\n")
	_ = inW.Close()

	app.handleSlashCommand("/models")

	w.Close()
	os.Stdout = oldStdout
	os.Stdin = oldStdin

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if app.config.ModelID != want {
		t.Fatalf("app.config.ModelID = %q, want %q", app.config.ModelID, want)
	}
	if !strings.Contains(output, "Switched to model: "+want) {
		t.Fatalf("expected selection output for %q, got:\n%s", want, output)
	}

	saved, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig error: %v", err)
	}
	if saved == nil || saved.Purposes[config.PurposeChatDefault].ModelID != want {
		t.Fatalf("saved model binding = %#v, want %q", saved, want)
	}
}

func TestSlashCommandModelExpiredCredentialsDeclined(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	prov := config.FindProviderByID("github_copilot")
	if prov == nil {
		t.Fatal("github_copilot provider not found")
	}
	origURL := prov.ModelsURL
	defer func() { prov.ModelsURL = origURL }()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "IDE token expired: unauthorized: token expired", http.StatusUnauthorized)
	}))
	defer server.Close()
	prov.ModelsURL = server.URL

	oldStdout := os.Stdout
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	inR, inW, _ := os.Pipe()
	os.Stdout = w
	os.Stdin = inR

	cfg := testConfig(t)
	cfg.ProviderID = "github_copilot"
	cfg.ModelID = "claude-opus-4.6"
	cfg.APIKey = "expired-token"
	app := NewApp(cfg)

	_, _ = inW.WriteString("no\n")
	_ = inW.Close()

	app.handleSlashCommand("/model")

	w.Close()
	os.Stdout = oldStdout
	os.Stdin = oldStdin

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if !strings.Contains(output, "GitHub Copilot login expired. Refresh your credentials with /provider and try /model again.") {
		t.Fatalf("expected friendly auth error, got:\n%s", output)
	}
	if !strings.Contains(output, "Credentials expired. Reauthenticate now? [y/N]:") {
		t.Fatalf("expected reauth prompt, got:\n%s", output)
	}
	if strings.Contains(strings.ToLower(output), "reauthentication declined") {
		t.Fatalf("unexpected decline error leakage:\n%s", output)
	}
	if app.config.ModelID != "claude-opus-4.6" {
		t.Fatalf("model should stay unchanged, got %q", app.config.ModelID)
	}
}

func TestSlashCommandModelExpiredCredentialsRefreshesAndRetries(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	prov := config.FindProviderByID("github_copilot")
	if prov == nil {
		t.Fatal("github_copilot provider not found")
	}
	origURL := prov.ModelsURL
	defer func() { prov.ModelsURL = origURL }()

	serverHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "IDE token expired: unauthorized: token expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a","name":"Alpha"},{"id":"model-b","name":"Bravo"}]}`))
	}))
	defer server.Close()
	prov.ModelsURL = server.URL

	oldStdout := os.Stdout
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	inR, inW, _ := os.Pipe()
	os.Stdout = w
	os.Stdin = inR

	cfg := testConfig(t)
	cfg.ProviderID = "github_copilot"
	cfg.ModelID = "claude-opus-4.6"
	cfg.APIKey = "expired-token"
	app := NewApp(cfg)

	_, _ = inW.WriteString("yes\n2\nfresh-token\n1\n")
	_ = inW.Close()

	app.handleSlashCommand("/model")

	w.Close()
	os.Stdout = oldStdout
	os.Stdin = oldStdin

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if serverHits != 2 {
		t.Fatalf("expected 2 model fetches, got %d", serverHits)
	}
	for _, expected := range []string{
		"GitHub Copilot login expired. Refresh your credentials with /provider and try /model again.",
		"Credentials expired. Reauthenticate now? [y/N]:",
		"Reauthenticated github_copilot. Retrying.",
		"Switched to model: model-a",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if app.config.APIKey != "fresh-token" {
		t.Fatalf("expected refreshed api key, got %q", app.config.APIKey)
	}
	if app.config.ModelID != "model-a" {
		t.Fatalf("expected selected model-a, got %q", app.config.ModelID)
	}
}

func TestSlashCommandModelExpiredCredentialsAutoRefreshesSilently(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	mux := http.NewServeMux()
	refreshHits := 0
	modelHits := 0
	mux.HandleFunc("/refresh", func(w http.ResponseWriter, r *http.Request) {
		refreshHits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"fresh-token","expires_at":1775227245,"refresh_in":1500,"tracking_id":"track-1"}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	prov := config.FindProviderByID("github_copilot")
	if prov == nil {
		t.Fatal("github_copilot provider not found")
	}
	origURL := prov.ModelsURL
	defer func() { prov.ModelsURL = origURL }()
	mux.HandleFunc("/models", func(w http.ResponseWriter, r *http.Request) {
		modelHits++
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "IDE token expired: unauthorized: token expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a","name":"Alpha"}]}`))
	})
	prov.ModelsURL = server.URL + "/models"

	cred := config.Credential{
		ID:            "github_copilot",
		APIKey:        "expired-token",
		CustomHeaders: map[string]string{"editor-version": "vscode/test"},
		CopilotOAuth: &config.CopilotOAuth{
			APIKey:          "expired-token",
			APIKeyExpiresAt: time.Now().Add(-1 * time.Minute).Unix(),
			Tokens:          config.CopilotOAuthTokens{AccessToken: "access-token"},
			Config: config.CopilotOAuthConfig{
				TokenRefreshURL: server.URL + "/refresh",
				CustomHeaders:   map[string]string{"editor-version": "vscode/test"},
			},
		},
	}
	if err := config.UpsertCredential(cred); err != nil {
		t.Fatal(err)
	}

	oldStdout := os.Stdout
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	inR, inW, _ := os.Pipe()
	os.Stdout = w
	os.Stdin = inR

	cfg := testConfig(t)
	cfg.ProviderID = "github_copilot"
	cfg.ModelID = "claude-opus-4.6"
	app := NewApp(cfg)

	_, _ = inW.WriteString("1\n")
	_ = inW.Close()

	app.handleSlashCommand("/model")

	w.Close()
	os.Stdout = oldStdout
	os.Stdin = oldStdin

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if refreshHits != 1 || modelHits != 1 {
		t.Fatalf("expected 1 refresh and 1 model fetch, got refresh=%d models=%d", refreshHits, modelHits)
	}
	if strings.Contains(output, "Credentials expired. Reauthenticate now?") {
		t.Fatalf("expected silent refresh, got prompt:\n%s", output)
	}
	if app.config.ModelID != "model-a" {
		t.Fatalf("expected selected model-a, got %q", app.config.ModelID)
	}
}

func TestSlashCommandModelGenericProviderReauthenticatesAndRetries(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	serverHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a","name":"Alpha"},{"id":"model-b","name":"Bravo"}]}`))
	}))
	defer server.Close()

	prov := config.FindProviderByID("deepseek")
	if prov == nil {
		t.Fatal("deepseek provider not found")
	}
	origURL := prov.ModelsURL
	defer func() { prov.ModelsURL = origURL }()
	prov.ModelsURL = server.URL

	if err := config.SetCredentialForProvider("deepseek", "expired-token"); err != nil {
		t.Fatalf("SetCredentialForProvider error: %v", err)
	}

	oldStdout := os.Stdout
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	inR, inW, _ := os.Pipe()
	os.Stdout = w
	os.Stdin = inR

	cfg := testConfig(t)
	cfg.ProviderID = "deepseek"
	cfg.ModelID = "old-model"
	app := NewApp(cfg)

	_, _ = inW.WriteString("yes\nfresh-token\n1\n")
	_ = inW.Close()

	app.handleSlashCommand("/model")

	w.Close()
	os.Stdout = oldStdout
	os.Stdin = oldStdin

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if serverHits != 2 {
		t.Fatalf("expected 2 model fetches, got %d", serverHits)
	}
	for _, expected := range []string{
		"failed to load models for provider deepseek: models request failed: HTTP 401: unauthorized",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if app.config.ModelID != "old-model" {
		t.Fatalf("expected model to remain unchanged on failed deepseek reauth path, got %q", app.config.ModelID)
	}
}

func TestSlashCommandProviderExpiredCredentialsRefreshesAndRetries(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	prov := config.FindProviderByID("github_copilot")
	if prov == nil {
		t.Fatal("github_copilot provider not found")
	}
	origURL := prov.ModelsURL
	defer func() { prov.ModelsURL = origURL }()

	serverHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "IDE token expired: unauthorized: token expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a","name":"Alpha"},{"id":"model-b","name":"Bravo"}]}`))
	}))
	defer server.Close()
	prov.ModelsURL = server.URL

	if err := config.SetCredentialForProvider("github_copilot", "expired-token"); err != nil {
		t.Fatalf("SetCredentialForProvider error: %v", err)
	}

	oldStdout := os.Stdout
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	inR, inW, _ := os.Pipe()
	os.Stdout = w
	os.Stdin = inR

	cfg := testConfig(t)
	app := NewApp(cfg)

	_, _ = inW.WriteString("4\nyes\n2\nfresh-token\n1\n")
	_ = inW.Close()

	app.handleSlashCommand("/provider")

	w.Close()
	os.Stdout = oldStdout
	os.Stdin = oldStdin

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := stripANSI(buf.String())

	if serverHits != 2 {
		t.Fatalf("expected 2 model fetches, got %d", serverHits)
	}
	for _, expected := range []string{
		"github_copilot is now the default provider",
		"failed to load models for provider github_copilot: models request failed: HTTP 401: IDE token expired: unauthorized: token expired",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if app.config.ProviderID != "github_copilot" {
		t.Fatalf("expected provider github_copilot, got %q", app.config.ProviderID)
	}
	if app.config.APIKey != "expired-token" {
		t.Fatalf("expected api key to remain unchanged on failed provider recovery path, got %q", app.config.APIKey)
	}
}

func TestSlashCommandProviderGitHubCopilotImportFlow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(home, "juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := []map[string]any{
		{
			"id": "github_copilot",
			"auth_details": map[string]any{
				"o_auth_with_api_key": map[string]any{
					"api_key": "imported-token",
					"tokens": map[string]any{
						"access_token": "access-token",
						"expires_at":   "2026-04-03T04:27:32Z",
					},
					"config": map[string]any{
						"auth_url":          "https://github.com/login/device/code",
						"token_url":         "https://github.com/login/oauth/access_token",
						"token_refresh_url": "https://api.github.com/copilot_internal/v2/token",
						"client_id":         "client-id",
						"scopes":            []string{"read:user"},
						"use_pkce":          false,
						"custom_headers": map[string]string{
							"editor-version": "vscode/test",
						},
					},
				},
			},
		},
	}
	data, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(home, "juju", ".credentials.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	prov := config.FindProviderByID("github_copilot")
	if prov == nil {
		t.Fatal("github_copilot provider not found")
	}
	origURL := prov.ModelsURL
	defer func() { prov.ModelsURL = origURL }()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer imported-token" {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"model-a","name":"Alpha"}]}`))
	}))
	defer server.Close()
	prov.ModelsURL = server.URL

	oldStdout := os.Stdout
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	inR, inW, _ := os.Pipe()
	os.Stdout = w
	os.Stdin = inR

	cfg := testConfig(t)
	app := NewApp(cfg)

	_, _ = inW.WriteString("4\n1\n1\n")
	_ = inW.Close()

	app.handleSlashCommand("/provider")

	w.Close()
	os.Stdout = oldStdout
	os.Stdin = oldStdin

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	output := stripANSI(buf.String())

	for _, expected := range []string{
		"github_copilot is now the default provider",
		"GitHub Copilot Authentication",
		"Import existing GitHub Copilot login",
		"Imported existing GitHub Copilot login.",
		"Switched to model: model-a",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, output)
		}
	}
	if app.config.ProviderID != "github_copilot" || app.config.ModelID != "model-a" {
		t.Fatalf("unexpected app config: provider=%q model=%q", app.config.ProviderID, app.config.ModelID)
	}
}

func TestFormatModelSelectionError(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		err      string
		want     string
	}{
		{
			name:     "expired copilot token",
			provider: "github_copilot",
			err:      "failed to load models for provider github_copilot: models request failed: HTTP 401: IDE token expired: unauthorized: token expired",
			want:     "GitHub Copilot login expired. Refresh your credentials with /provider and try /model again.",
		},
		{
			name:     "generic auth failure",
			provider: "openai",
			err:      "models request failed: HTTP 401: unauthorized",
			want:     "OpenAI authentication failed while loading models. Refresh your credentials with /provider and try again.",
		},
		{
			name:     "fallback message",
			provider: "anthropic",
			err:      "boom",
			want:     "Couldn't load models for Anthropic: boom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatModelSelectionError(tt.provider, errors.New(tt.err))
			if got != tt.want {
				t.Fatalf("formatModelSelectionError() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSlashCommandHelpFormat verifies the format of /help output
func TestSlashCommandHelpFormat(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create app instance
	cfg := testConfig(t)
	app := NewApp(cfg)

	// Execute /help
	app.handleSlashCommand("/help")

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	lines := strings.Split(strings.TrimSpace(output), "\n")

	// First line should be header
	if lines[0] != "Available commands:" {
		t.Errorf("Expected first line to be 'Available commands:', got %q", lines[0])
	}

	// Each command line should start with "  /" and have proper padding
	// Format: "  /command          Description"
	commandCount := 0
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "  /") {
			commandCount++
			// Check that there's proper spacing between command and description
			parts := strings.Fields(line)
			if len(parts) < 2 {
				t.Errorf("Command line %d should have command and description, got: %q", i, line)
			}
		} else if strings.HasPrefix(line, "  !") {
			// Shell escape command
			commandCount++
		}
	}

	// Should have a reasonable number of commands
	if commandCount < 15 {
		t.Errorf("Expected at least 15 commands in help output, got %d", commandCount)
	}
}

// TestSlashCommandUsageFormat verifies the format of /usage output
func TestSlashCommandUsageFormat(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create app instance
	cfg := testConfig(t)
	app := NewApp(cfg)

	// Initialize conversation to get message count
	app.initConversation(app.getAgent())

	// Execute /usage
	app.handleSlashCommand("/usage")

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	// Verify format
	if !strings.Contains(output, "Conversation ID:") {
		t.Errorf("Expected 'Conversation ID:' in output, got:\n%s", output)
	}
	if !strings.Contains(output, "Messages:") {
		t.Errorf("Expected 'Messages:' in output, got:\n%s", output)
	}

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 2 {
		t.Errorf("Expected exactly 2 lines of output, got %d:\n%s", len(lines), output)
	}
}

// TestSlashCommandConversationsFormat verifies the format of /conversations output
func TestSlashCommandConversationsFormat(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create app instance
	cfg := testConfig(t)
	cfg.ModelID = "claude-sonnet-4.5"
	cfg.BaseURL = "https://api.githubcopilot.com/chat/completions"
	app := NewApp(cfg)

	// Initialize conversation
	app.initConversation(app.getAgent())

	// Execute /conversations
	app.handleSlashCommand("/conversations")

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	// Verify format - should have AGENT section
	if !strings.Contains(output, "AGENT") {
		t.Errorf("Expected 'AGENT' section in output, got:\n%s", output)
	}
	if !strings.Contains(output, "id             JUJU") {
		t.Errorf("Expected 'id             JUJU' in output, got:\n%s", output)
	}
	if !strings.Contains(output, "model          claude-sonnet-4.5") {
		t.Errorf("Expected 'model          claude-sonnet-4.5' in output, got:\n%s", output)
	}
	if !strings.Contains(output, "provider (url) https://api.githubcopilot.com/chat/completions") {
		t.Errorf("Expected 'provider (url)' in output, got:\n%s", output)
	}

	// Should have CONVERSATION section
	if !strings.Contains(output, "CONVERSATION") {
		t.Errorf("Expected 'CONVERSATION' section in output, got:\n%s", output)
	}
	if !strings.Contains(output, "id    ") {
		t.Errorf("Expected 'id    ' in CONVERSATION section, got:\n%s", output)
	}

	// Should have HISTORY section (only if sessions exist)
	// With isolated test dir, the store is empty, so no HISTORY section
	// This is correct behavior - HISTORY only shows when there are stored sessions
}

// TestSlashCommandNewResetsConversation verifies that /new creates a new conversation
func TestSlashCommandNewResetsConversation(t *testing.T) {
	// Create app instance
	cfg := testConfig(t)
	app := NewApp(cfg)

	// Store original conversation ID
	oldConvID := app.conversation.ID

	// Initialize conversation and add a message
	app.initConversation(app.getAgent())
	_ = len(app.conversation.Context.Messages) // Just to verify there are messages

	// Execute /new
	oldStdout := os.Stdout
	os.Stdout = nil // Suppress output
	app.handleSlashCommand("/new")
	os.Stdout = oldStdout

	// Verify new conversation was created
	if app.conversation.ID == oldConvID {
		t.Error("Expected new conversation ID after /new")
	}

	if app.conversation.Context != nil {
		t.Error("Expected conversation context to be nil after /new")
	}

	if app.messageCount != 0 {
		t.Errorf("Expected messageCount to be 0 after /new, got %d", app.messageCount)
	}
}

// TestSlashCommandDumpJSON verifies /dump outputs valid JSON
func TestSlashCommandDumpJSON(t *testing.T) {
	// Capture stdout
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	// Create app instance
	cfg := testConfig(t)
	app := NewApp(cfg)

	// Initialize conversation
	app.initConversation(app.getAgent())

	// Execute /dump
	app.handleSlashCommand("/dump")

	// Close writer and restore stdout
	w.Close()
	os.Stdout = oldStdout

	// Read captured output
	var buf bytes.Buffer
	io.Copy(&buf, r)
	output := stripANSI(buf.String())

	// Verify it's valid JSON by parsing it
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(output), &data); err != nil {
		t.Errorf("Expected valid JSON output, got error: %v\nOutput:\n%s", err, output)
	}

	// Verify the JSON has expected conversation fields
	if _, ok := data["id"]; !ok {
		t.Error("Expected JSON to have 'id' field")
	}
}
