package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chzyer/readline"
	"github.com/dkropachev/juju/pkg/config"
	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/provider"
)

// createTestApp creates a minimal App with captured stdout for testing output behavior.
// Returns the app, a function to read captured output, and a cleanup function.
// When useReadline is true, a readline instance is created (needed for spinner tests).
// When false, no readline is created (avoids readline library race conditions under -race).
func createTestApp(t *testing.T, useReadline bool) (*App, func() string, func()) {
	t.Helper()

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w

	cfg := testConfig(t)
	app := NewApp(cfg)

	tmpHistory := ""
	if useReadline {
		// Create a readline instance writing to our pipe
		tmpHistory = os.TempDir() + "/test_output_history"
		rl, rlErr := readline.NewEx(&readline.Config{
			Prompt:      "> ",
			HistoryFile: tmpHistory,
			Stdin:       io.NopCloser(strings.NewReader("")),
			Stdout:      w,
			Stderr:      w,
		})
		if rlErr != nil {
			w.Close()
			os.Stdout = oldStdout
			t.Skip("Cannot create readline instance")
		}
		app.rl = rl
	}

	readOutput := func() string {
		if app.rl != nil {
			app.rl.Close()
		}
		w.Close()
		os.Stdout = oldStdout
		var buf bytes.Buffer
		io.Copy(&buf, r)
		return buf.String()
	}

	cleanup := func() {
		if tmpHistory != "" {
			os.Remove(tmpHistory)
		}
	}

	return app, readOutput, cleanup
}

func newTestProvider(baseURL, apiKey, modelID string) *provider.ChatCompletionProvider {
	return provider.NewChatCompletionProvider(provider.Config{
		APIKey:  apiKey,
		BaseURL: baseURL,
		ModelID: modelID,
	})
}

// TestOutputStreamingTextNotLost verifies that all streaming text content from AI
// responses appears in the output and nothing is swallowed.
func TestOutputStreamingTextNotLost(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()

	// Simulate a series of streaming text chunks
	chunks := []string{
		"Hello, ",
		"I'm going to help you ",
		"with your problem.\n",
		"Here's what I found:\n",
		"- Issue 1: The spinner\n",
		"- Issue 2: The buffer\n",
	}

	for _, chunk := range chunks {
		app.handleResponse(domain.ChatResponse{
			TaskMessage: &domain.TaskMessageResponse{
				Content: chunk,
			},
		})
	}

	output := readOutput()
	stripped := stripANSI(output)

	// Every chunk's semantic content must appear in the output
	// Note: markdown rendering may transform characters (e.g., "- " becomes "  • ")
	expectedPhrases := []string{
		"Hello,",
		"I'm going to help you",
		"with your problem.",
		"Here's what I found:",
		"Issue 1: The spinner",
		"Issue 2: The buffer",
	}
	for _, phrase := range expectedPhrases {
		if !strings.Contains(stripped, phrase) {
			t.Errorf("Streaming text was lost. Expected to contain %q\nGot:\n%q", phrase, stripped)
		}
	}
}

// TestOutputSpinnerThenStreamText verifies that when spinner is running and AI text
// arrives, the spinner is properly cleared and text is displayed.
func TestOutputSpinnerThenStreamText(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, true) // needs readline for spinner
	defer cleanup()

	// Start spinner
	app.startSpinner()
	time.Sleep(200 * time.Millisecond) // Let spinner print a few frames

	// AI response arrives while spinner is running
	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "This is the AI response text.\n",
		},
	})

	// More text
	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "Second paragraph of response.\n",
		},
	})

	output := readOutput()
	screen := simulateTerminal(output)

	// The AI text must be visible on screen
	if !strings.Contains(screen, "This is the AI response text.") {
		t.Errorf("AI response text not visible after spinner.\nScreen:\n%s\nRaw:\n%s", screen, output)
	}
	if !strings.Contains(screen, "Second paragraph of response.") {
		t.Errorf("Second AI response paragraph not visible.\nScreen:\n%s", screen)
	}

	// Spinner frames should NOT be visible on the final screen
	spinnerChars := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	for _, ch := range spinnerChars {
		if strings.Contains(screen, ch) {
			t.Errorf("Spinner character %q still visible on screen after AI text arrived.\nScreen:\n%s", ch, screen)
		}
	}
}

func TestOutputSubmittedPromptNotOverwrittenBySpinner(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, true)
	defer cleanup()

	app.outputMu.Lock()
	fmt.Printf("%s%s\n", app.buildPrompt(), "keep this prompt visible")
	app.outputMu.Unlock()

	app.prepareSpinnerLine()
	app.startSpinner()
	time.Sleep(120 * time.Millisecond)
	app.stopSpinner()

	output := readOutput()
	screen := simulateTerminal(output)

	if !strings.Contains(screen, "keep this prompt visible") {
		t.Fatalf("submitted prompt was overwritten by spinner.\nScreen:\n%s\nRaw:\n%s", screen, output)
	}
}

// TestOutputToolStatusLinesBetweenText verifies that tool call status lines appear
// in the output between streaming text.
func TestOutputToolStatusLinesBetweenText(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()

	// AI streams some text
	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "Let me read the file.\n",
		},
	})

	// Tool call starts
	args := json.RawMessage(`{"file_path":"/tmp/test.go"}`)
	app.handleResponse(domain.ChatResponse{
		ToolCallStart: &domain.ToolCallStartResponse{
			ToolCall: domain.ToolCallFull{
				Name:      "read",
				Arguments: args,
			},
		},
	})

	// Tool call ends
	text := "file contents"
	app.handleResponse(domain.ChatResponse{
		ToolCallEnd: &domain.ToolCallEndResponse{
			Result: domain.ToolResult{
				Output: domain.ToolOutput{
					Values: []domain.ToolValue{{Text: &text}},
				},
			},
		},
	})

	// More AI text
	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "I found the issue.\n",
		},
	})

	output := readOutput()
	stripped := stripANSI(output)

	// Both text chunks must be present
	if !strings.Contains(stripped, "Let me read the file.") {
		t.Errorf("First AI text chunk not found.\nOutput:\n%s", stripped)
	}
	if !strings.Contains(stripped, "I found the issue.") {
		t.Errorf("Second AI text chunk not found.\nOutput:\n%s", stripped)
	}

	// Tool status line must be present
	if !strings.Contains(stripped, "Read") {
		t.Errorf("Tool status line not found.\nOutput:\n%s", stripped)
	}

	// Order must be: first text, then tool status, then second text
	idx1 := strings.Index(stripped, "Let me read the file.")
	idx2 := strings.Index(stripped, "Read")
	idx3 := strings.Index(stripped, "I found the issue.")
	if idx1 >= idx2 || idx2 >= idx3 {
		t.Errorf("Output order incorrect: text1@%d, tool@%d, text2@%d.\nOutput:\n%s", idx1, idx2, idx3, stripped)
	}
}

// TestOutputConcurrentHandleResponseNoDeadlock verifies that multiple goroutines
// calling handleResponse don't cause deadlock.
func TestOutputConcurrentHandleResponseNoDeadlock(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()

	var wg sync.WaitGroup
	const numGoroutines = 20

	// Simulate concurrent responses (like parallel tool calls completing at once)
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			app.handleResponse(domain.ChatResponse{
				TaskMessage: &domain.TaskMessageResponse{
					Content: fmt.Sprintf("Chunk %d\n", idx),
				},
			})
		}(i)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// Good - no deadlock
	case <-time.After(5 * time.Second):
		t.Fatal("Deadlock detected: concurrent handleResponse calls didn't complete within 5s")
	}

	output := readOutput()
	stripped := stripANSI(output)

	// All chunks should be present (order may vary)
	for i := 0; i < numGoroutines; i++ {
		expected := fmt.Sprintf("Chunk %d", i)
		if !strings.Contains(stripped, expected) {
			t.Errorf("Missing chunk %d in output.\nOutput:\n%s", i, stripped)
		}
	}
}

// TestOutputSpinnerAndResponseNoDeadlock verifies that spinner + handleResponse
// don't deadlock (the outputMu lock/unlock dance in stopSpinnerLocked).
func TestOutputSpinnerAndResponseNoDeadlock(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, true) // needs readline for spinner
	defer cleanup()

	// Run multiple cycles of: start spinner, send response (which stops spinner), repeat
	for cycle := 0; cycle < 5; cycle++ {
		app.startSpinner()
		time.Sleep(100 * time.Millisecond) // Let spinner grab the lock

		app.handleResponse(domain.ChatResponse{
			TaskMessage: &domain.TaskMessageResponse{
				Content: fmt.Sprintf("Response %d.\n", cycle),
			},
		})
	}

	output := readOutput()
	stripped := stripANSI(output)

	// All responses must be present
	for cycle := 0; cycle < 5; cycle++ {
		expected := fmt.Sprintf("Response %d.", cycle)
		if !strings.Contains(stripped, expected) {
			t.Errorf("Missing response %d in output.\nOutput:\n%s", cycle, stripped)
		}
	}
}

// TestOutputRetryIsInvisible verifies that retry attempts are completely
// invisible to the user -- no error messages, no spinner interruption.
func TestOutputRetryIsInvisible(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()

	// First: some normal AI output
	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "I'll help you with that.\n",
		},
	})

	// Then: retry attempt (should be invisible)
	app.handleResponse(domain.ChatResponse{
		RetryAttempt: &domain.RetryAttemptResponse{
			Cause:    "API error (status 401): token expired",
			Attempt:  1,
			Duration: "2s",
		},
	})

	// More retry attempts (all invisible)
	app.handleResponse(domain.ChatResponse{
		RetryAttempt: &domain.RetryAttemptResponse{
			Cause:    "API error (status 429): rate limited",
			Attempt:  2,
			Duration: "5s",
		},
	})

	// Successful response after retries
	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "Here is the result.\n",
		},
	})

	output := readOutput()
	stripped := stripANSI(output)

	// Verify the successful AI output appears
	if !strings.Contains(stripped, "help you with that") {
		t.Errorf("Missing first AI response in output:\n%s", stripped)
	}
	if !strings.Contains(stripped, "Here is the result") {
		t.Errorf("Missing second AI response in output:\n%s", stripped)
	}

	// Verify NO retry error messages appear
	for _, forbidden := range []string{"ERROR", "token expired", "rate limited", "401", "429", "Retry"} {
		if strings.Contains(stripped, forbidden) {
			t.Errorf("Retry info %q should not be visible to user:\n%s", forbidden, stripped)
		}
	}
}

// TestOutputInterruptLineShown verifies that interrupt/action lines are still shown.
func TestOutputInterruptLineShown(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()

	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "Attempting operation.\n",
		},
	})

	// Interrupt IS shown (it's a user-initiated action, not a retry)
	app.handleResponse(domain.ChatResponse{
		Interrupt: &domain.InterruptResponse{
			Reason: "User cancelled",
		},
	})

	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "Continued after interrupt.\n",
		},
	})

	output := readOutput()
	stripped := stripANSI(output)

	if !strings.Contains(stripped, "Attempting operation.") {
		t.Errorf("Initial text lost.\nOutput:\n%s", stripped)
	}
	if !strings.Contains(stripped, "User cancelled") {
		t.Errorf("Interrupt line should be visible.\nOutput:\n%s", stripped)
	}
	if !strings.Contains(stripped, "Continued after interrupt.") {
		t.Errorf("Post-interrupt text lost.\nOutput:\n%s", stripped)
	}
}

// TestOutputRetryDoesNotInterruptSpinner verifies that retries do not
// stop/restart the spinner -- it keeps spinning continuously.
func TestOutputRetryDoesNotInterruptSpinner(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, true)
	defer cleanup()

	app.startSpinner()

	// Send retry attempts while spinner is running
	app.handleResponse(domain.ChatResponse{
		RetryAttempt: &domain.RetryAttemptResponse{
			Cause: "API error: connection reset", Attempt: 1, Duration: "1s",
		},
	})
	app.handleResponse(domain.ChatResponse{
		RetryAttempt: &domain.RetryAttemptResponse{
			Cause: "API error: timeout", Attempt: 2, Duration: "2s",
		},
	})

	time.Sleep(150 * time.Millisecond)
	app.stopSpinner()

	output := readOutput()
	stripped := stripANSI(output)

	// No error text should appear
	for _, forbidden := range []string{"ERROR", "connection reset", "timeout"} {
		if strings.Contains(stripped, forbidden) {
			t.Errorf("Retry info %q should not appear during spinner:\n%s", forbidden, stripped)
		}
	}
}

// TestOutputMultipleRetriesThenSuccess is an integration-style test
// that simulates a real retry scenario end-to-end.
func TestOutputMultipleRetriesThenSuccess(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()

	// 3 retries then success
	for i := 1; i <= 3; i++ {
		app.handleResponse(domain.ChatResponse{
			RetryAttempt: &domain.RetryAttemptResponse{
				Cause: fmt.Sprintf("error %d", i), Attempt: i, Duration: fmt.Sprintf("%ds", i),
			},
		})
	}

	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "Successfully completed the task!\n",
		},
	})

	output := readOutput()
	stripped := stripANSI(output)

	if !strings.Contains(stripped, "Successfully completed the task") {
		t.Errorf("Successful response should be visible:\n%s", stripped)
	}

	for _, err := range []string{"error 1", "error 2", "error 3", "Retry"} {
		if strings.Contains(stripped, err) {
			t.Errorf("Retry error %q should not be visible:\n%s", err, stripped)
		}
	}
}

// TestOutputCommandOutputNotLeaked verifies that shell command output
// from tool execution is NOT streamed directly to the user.
func TestOutputCommandOutputNotLeaked(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()

	app.handleResponse(domain.ChatResponse{
		ToolCallStart: &domain.ToolCallStartResponse{
			ToolCall: domain.ToolCallFull{Name: "shell"},
		},
	})

	text := "secret command output that should not leak"
	app.handleResponse(domain.ChatResponse{
		ToolCallEnd: &domain.ToolCallEndResponse{
			Result: domain.ToolResult{
				Output: domain.ToolOutput{
					Values: []domain.ToolValue{{Text: &text}},
				},
			},
		},
	})

	output := readOutput()
	stripped := stripANSI(output)

	if strings.Contains(stripped, "secret command output") {
		t.Errorf("Command output should not be visible to user:\n%s", stripped)
	}
}

// TestOutputUsageTracking verifies that usage data from responses is accumulated.
func TestOutputUsageTracking(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)

	initialUsage := app.totalUsage

	// Send responses with usage data
	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "text",
			Usage: &domain.Usage{
				PromptTokens:     domain.NewActualTokenCount(100),
				CompletionTokens: domain.NewActualTokenCount(50),
				TotalTokens:      domain.NewActualTokenCount(150),
			},
		},
	})

	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "more text",
			Usage: &domain.Usage{
				PromptTokens:     domain.NewActualTokenCount(200),
				CompletionTokens: domain.NewActualTokenCount(100),
				TotalTokens:      domain.NewActualTokenCount(300),
			},
		},
	})

	expectedIncrease := 450 // 150 + 300
	actualIncrease := app.totalUsage - initialUsage
	if actualIncrease != expectedIncrease {
		t.Errorf("Usage tracking incorrect: expected increase of %d, got %d", expectedIncrease, actualIncrease)
	}
}

func TestPromptAuthFailureShowsPromptAndFriendlyError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	serverHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		http.Error(w, "IDE token expired: unauthorized: token expired", http.StatusUnauthorized)
	}))
	defer server.Close()

	app, readOutput, cleanup := createTestApp(t, true)
	defer cleanup()
	app.config.ProviderID = "github_copilot"
	app.config.APIKey = "expired-token"
	app.prov = newTestProvider(server.URL, "github_copilot", "claude-opus-4.6")

	app.startSpinner()
	time.Sleep(90 * time.Millisecond) // allow at most one spinner frame

	err := app.handlePrompt(context.Background(), "fix the spinner")
	if err == nil {
		t.Fatal("expected auth failure")
	}
	app.stopSpinner()
	app.reportPromptFailure("fix the spinner", err)

	output := readOutput()
	screen := simulateTerminal(output)
	stripped := stripANSI(screen)

	if serverHits != 1 {
		t.Fatalf("expected 1 provider request, got %d", serverHits)
	}
	if count := strings.Count(output, "Thinking..."); count == 0 {
		t.Fatalf("expected at least one Thinking... frame\nRaw output:\n%s", output)
	}
	if !strings.Contains(stripped, "fix the spinner") {
		t.Fatalf("prompt not shown in final screen:\n%s", stripped)
	}
	wantErr := "GitHub Copilot login expired. Refresh your credentials with /provider, then retry your prompt."
	if !strings.Contains(stripped, wantErr) {
		t.Fatalf("friendly error not shown.\nGot:\n%s", stripped)
	}
	if !strings.Contains(output, "\x1b[31m") {
		t.Fatalf("expected red error styling in raw output:\n%s", output)
	}
	if strings.Index(stripped, "fix the spinner") > strings.Index(stripped, wantErr) {
		t.Fatalf("prompt should appear before error.\nGot:\n%s", stripped)
	}
}

func TestPromptAuthFailureCanReauthenticateAndRetry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	serverHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "IDE token expired: unauthorized: token expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Recovered after reauth.\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	oldStdin := os.Stdin
	inR, inW, _ := os.Pipe()
	os.Stdin = inR
	defer func() { os.Stdin = oldStdin }()

	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()
	cfg, _ := config.LoadConfig()
	if cfg == nil {
		cfg = &config.Config{}
	}
	cfg.UpsertAccount("github_copilot", "github_copilot", server.URL)
	cfg.SetPurposeBinding(config.PurposeChatDefault, "github_copilot", "claude-opus-4.6")
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	app.config.ProviderID = "github_copilot"
	app.config.APIKey = "expired-token"
	app.config.BaseURL = server.URL
	app.prov = newTestProvider(server.URL, "expired-token", "claude-opus-4.6")

	_, _ = inW.WriteString("yes\n2\nfresh-token\n")
	_ = inW.Close()

	err := app.handlePrompt(context.Background(), "retry me")
	if err == nil {
		t.Fatal("expected initial auth failure")
	}
	handled := app.tryReauthenticateAndRetryPrompt("retry me", err)
	if !handled {
		t.Fatal("expected auth recovery path to handle the error")
	}

	output := readOutput()
	stripped := stripANSI(simulateTerminal(output))

	if serverHits != 2 {
		t.Fatalf("expected 2 provider calls (fail + retry), got %d", serverHits)
	}
	if app.config.APIKey != "fresh-token" {
		t.Fatalf("API key not updated, got %q", app.config.APIKey)
	}
	if !strings.Contains(stripped, "Credentials expired. Reauthenticate now?") {
		t.Fatalf("reauth prompt not shown:\n%s", stripped)
	}
	if !strings.Contains(stripped, "Reauthenticated github_copilot. Retrying.") {
		t.Fatalf("reauth action not shown:\n%s", stripped)
	}
	if !strings.Contains(stripped, "Recovered after reauth.") {
		t.Fatalf("retried prompt response not shown:\n%s", stripped)
	}
}

func TestPromptAuthFailureAutoRefreshesSilently(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	mux := http.NewServeMux()
	refreshHits := 0
	chatHits := 0
	mux.HandleFunc("/refresh", func(w http.ResponseWriter, r *http.Request) {
		refreshHits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"fresh-token","expires_at":1775227245,"refresh_in":1500,"tracking_id":"track-1"}`))
	})
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		chatHits++
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "IDE token expired: unauthorized: token expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Recovered silently.\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	server := httptest.NewServer(mux)
	defer server.Close()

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
	cfg, _ := config.LoadConfig()
	if cfg == nil {
		cfg = &config.Config{}
	}
	cfg.UpsertAccount("github_copilot", "github_copilot", server.URL)
	cfg.SetPurposeBinding(config.PurposeChatDefault, "github_copilot", "claude-opus-4.6")
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()
	app.config.ProviderID = "github_copilot"
	app.config.APIKey = "expired-token"
	app.config.BaseURL = server.URL
	app.prov = newTestProvider(server.URL, "expired-token", "claude-opus-4.6")

	err := app.handlePrompt(context.Background(), "retry me silently")
	if err == nil {
		t.Fatal("expected initial auth failure")
	}
	handled := app.tryReauthenticateAndRetryPrompt("retry me silently", err)
	if !handled {
		t.Fatal("expected auth recovery path to handle the error")
	}

	output := readOutput()
	stripped := stripANSI(simulateTerminal(output))

	if refreshHits != 1 || chatHits != 2 {
		t.Fatalf("expected 1 refresh and 2 chat calls, got refresh=%d chat=%d", refreshHits, chatHits)
	}
	if strings.Contains(stripped, "Credentials expired. Reauthenticate now?") {
		t.Fatalf("expected silent refresh without prompt:\n%s", stripped)
	}
	if !strings.Contains(stripped, "Recovered silently.") {
		t.Fatalf("expected recovered response, got:\n%s", stripped)
	}
}

func TestPromptAuthFailureGenericProviderCanReauthenticateAndRetry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	serverHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Recovered generic provider.\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	oldStdin := os.Stdin
	inR, inW, _ := os.Pipe()
	os.Stdin = inR
	defer func() { os.Stdin = oldStdin }()

	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()
	cfg, _ := config.LoadConfig()
	if cfg == nil {
		cfg = &config.Config{}
	}
	cfg.UpsertAccount("openai", "openai", server.URL)
	cfg.SetPurposeBinding(config.PurposeChatDefault, "openai", "gpt-4o")
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	app.config.ProviderID = "openai"
	app.config.APIKey = "expired-token"
	app.config.BaseURL = server.URL
	app.prov = newTestProvider(server.URL, "expired-token", "gpt-4o")

	_, _ = inW.WriteString("yes\nfresh-token\n")
	_ = inW.Close()

	err := app.handlePrompt(context.Background(), "retry generic")
	if err == nil {
		t.Fatal("expected initial auth failure")
	}
	handled := app.tryReauthenticateAndRetryPrompt("retry generic", err)
	if !handled {
		t.Fatal("expected auth recovery path to handle the error")
	}

	output := readOutput()
	stripped := stripANSI(simulateTerminal(output))

	if serverHits != 2 {
		t.Fatalf("expected 2 provider calls (fail + retry), got %d", serverHits)
	}
	for _, expected := range []string{
		"OpenAI authentication failed. Refresh your credentials with /provider, then retry your prompt.",
		"Credentials expired. Reauthenticate now? [y/N]:",
		"Enter your openai API key",
		"Reauthenticated openai. Retrying.",
		"Recovered generic provider.",
	} {
		if !strings.Contains(stripped, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, stripped)
		}
	}
}

func TestCompactAuthFailureCanReauthenticateAndRetry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	serverHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "IDE token expired: unauthorized: token expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Compacted summary.\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	oldStdin := os.Stdin
	inR, inW, _ := os.Pipe()
	os.Stdin = inR
	defer func() { os.Stdin = oldStdin }()

	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()
	cfg, _ := config.LoadConfig()
	if cfg == nil {
		cfg = &config.Config{}
	}
	cfg.UpsertAccount("github_copilot", "github_copilot", server.URL)
	cfg.SetPurposeBinding(config.PurposeChatDefault, "github_copilot", "claude-opus-4.6")
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	app.config.ProviderID = "github_copilot"
	app.config.APIKey = "expired-token"
	app.config.BaseURL = server.URL
	app.prov = newTestProvider(server.URL, "expired-token", "claude-opus-4.6")
	app.initConversation(app.getAgent())
	app.conversation.Context.AppendUserMessage("first message")
	app.conversation.Context.AppendAssistantMessage("assistant reply", nil, nil, nil)

	_, _ = inW.WriteString("yes\n2\nfresh-token\n")
	_ = inW.Close()

	app.doCompact()

	output := readOutput()
	stripped := stripANSI(simulateTerminal(output))

	if serverHits != 2 {
		t.Fatalf("expected 2 provider calls (fail + retry), got %d", serverHits)
	}
	for _, expected := range []string{
		"Compacting conversation...",
		"Credentials expired. Reauthenticate now? [y/N]:",
		"GitHub Copilot Authentication",
		"Enter your github_copilot API key",
		"Reauthenticated github_copilot. Retrying.",
		"Conversation compacted successfully. Context window reset.",
	} {
		if !strings.Contains(stripped, expected) {
			t.Fatalf("expected output to contain %q, got:\n%s", expected, stripped)
		}
	}
}

func TestHandlePromptAutoCompactsWhenContextHigh(t *testing.T) {
	serverHits := 0
	summaryHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(string(body), domain.CompactSummaryPrompt) {
			summaryHits++
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Summary.\"}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Final answer after auto compact.\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()
	app.config.BaseURL = server.URL
	app.prov = newTestProvider(server.URL, "test-key", "test-model")
	app.initConversation(app.getAgent())
	app.conversation.Context.AppendUserMessage("previous user")
	app.conversation.Context.AppendAssistantMessage("previous assistant", nil, nil, nil)
	app.totalUsage = domain.ErrorThreshold

	if err := app.handlePrompt(context.Background(), "next step"); err != nil {
		t.Fatalf("handlePrompt error: %v", err)
	}

	output := stripANSI(readOutput())
	if serverHits != 2 || summaryHits != 1 {
		t.Fatalf("expected 2 calls with 1 summary call, got total=%d summary=%d", serverHits, summaryHits)
	}
	if !strings.Contains(output, "Final answer after auto compact.") {
		t.Fatalf("final response missing:\n%s", output)
	}
	foundSeed := false
	for _, msg := range app.conversation.Context.Messages {
		if msg.Text != nil && strings.Contains(msg.Text.Content, domain.CompactSeedMessage) {
			foundSeed = true
			break
		}
	}
	if !foundSeed {
		t.Fatal("expected compact seed message in conversation")
	}
}

func TestHandlePromptCompactsAndRetriesOnPromptTooLong(t *testing.T) {
	serverHits := 0
	summaryHits := 0
	normalHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), domain.CompactSummaryPrompt) {
			summaryHits++
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Summary after overflow.\"}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		normalHits++
		if normalHits == 1 {
			http.Error(w, "prompt is too long", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Recovered after compaction.\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()
	app.config.BaseURL = server.URL
	app.prov = newTestProvider(server.URL, "test-key", "test-model")
	app.initConversation(app.getAgent())
	app.conversation.Context.AppendUserMessage("previous user")
	app.conversation.Context.AppendAssistantMessage("previous assistant", nil, nil, nil)

	if err := app.handlePrompt(context.Background(), "retry after compact"); err != nil {
		t.Fatalf("handlePrompt error: %v", err)
	}

	output := stripANSI(readOutput())
	if serverHits != 3 || summaryHits != 1 || normalHits != 2 {
		t.Fatalf("expected total=3 summary=1 normal=2, got total=%d summary=%d normal=%d", serverHits, summaryHits, normalHits)
	}
	if !strings.Contains(output, "Recovered after compaction.") {
		t.Fatalf("final response missing:\n%s", output)
	}
	renderedCount := 0
	for _, msg := range app.conversation.Context.Messages {
		if msg.Text != nil && strings.Contains(msg.Text.Content, "retry after compact") {
			renderedCount++
		}
	}
	if renderedCount != 1 {
		t.Fatalf("expected exactly one retained user prompt after retry, got %d", renderedCount)
	}
}

// TestOutputReasoningTextDisplayed verifies that reasoning/thinking text is displayed.
func TestOutputReasoningTextDisplayed(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()

	reasoningText := "Let me think about this carefully..."
	app.handleResponse(domain.ChatResponse{
		TaskReasoning: &domain.ReasoningDetail{
			Text: &reasoningText,
		},
	})

	app.handleResponse(domain.ChatResponse{
		TaskMessage: &domain.TaskMessageResponse{
			Content: "Here's my answer.\n",
		},
	})

	output := readOutput()
	stripped := stripANSI(output)

	if !strings.Contains(stripped, "Let me think about this carefully...") {
		t.Errorf("Reasoning text not displayed.\nOutput:\n%s", stripped)
	}
	if !strings.Contains(stripped, "Here's my answer.") {
		t.Errorf("Response text after reasoning not displayed.\nOutput:\n%s", stripped)
	}
}
