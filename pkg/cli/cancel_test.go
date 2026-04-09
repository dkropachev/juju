package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestCtrlCDuringThinking verifies that cancelling the context during an LLM
// request (the "Thinking..." phase) causes the orchestrator to stop and control
// returns to the REPL.
func TestCtrlCDuringThinking(t *testing.T) {
	// Mock server that blocks for a long time (simulates slow LLM)
	// Uses a done channel to signal the handler to stop, avoiding reliance
	// on httptest's server-side context propagation.
	serverReady := make(chan struct{})
	handlerDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case serverReady <- struct{}{}:
		default:
		}
		// Block until test signals us to stop OR client disconnects
		select {
		case <-handlerDone:
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer func() {
		close(handlerDone)
		server.CloseClientConnections()
		server.Close()
	}()

	cfg := testConfig(t)
	cfg.Prompt = "test prompt that will block" // single-shot mode
	cfg.BaseURL = server.URL

	app := NewApp(cfg)

	// Capture output
	pipeR, pipeW, _ := os.Pipe()
	origStdout := os.Stdout
	os.Stdout = pipeW
	defer func() { os.Stdout = origStdout }()

	// Run handlePrompt with a cancellable context
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		done <- app.handlePrompt(ctx, "test prompt that will block")
	}()

	// Wait for the server to receive the request
	select {
	case <-serverReady:
		// Provider is now blocking
	case <-time.After(5 * time.Second):
		t.Fatal("Timed out waiting for LLM request to reach mock server")
	}

	// Give a tiny bit more time for the goroutine to settle
	time.Sleep(50 * time.Millisecond)

	// Simulate Ctrl+C
	cancel()

	// handlePrompt should return quickly after cancellation
	select {
	case <-done:
		// Success - handlePrompt returned (error is acceptable, we just need it to return)
	case <-time.After(5 * time.Second):
		t.Fatal("handlePrompt did not return within 5s after Ctrl+C - context cancellation not propagated to provider")
	}

	pipeW.Close()
	buf := make([]byte, 64*1024)
	n, _ := pipeR.Read(buf)
	output := string(buf[:n])

	// No LLM response should have appeared
	if strings.Contains(output, "Should never see this") {
		t.Error("LLM response appeared even though context was cancelled")
	}
}

// TestCtrlCDuringToolExecution verifies that cancelling the context during
// tool execution causes the tool to stop and control returns.
func TestCtrlCDuringToolExecution(t *testing.T) {
	// Track tool execution state
	toolStarted := make(chan struct{})
	handlerDone := make(chan struct{})
	toolMu := sync.Mutex{}
	requestCount := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		toolMu.Lock()
		requestCount++
		rc := requestCount
		toolMu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		if rc == 1 {
			// First request: return a tool call that will block
			resp := map[string]interface{}{
				"choices": []map[string]interface{}{{
					"delta": map[string]interface{}{
						"tool_calls": []map[string]interface{}{{
							"id":   "call-1",
							"type": "function",
							"function": map[string]interface{}{
								"name":      "shell",
								"arguments": `{"command":"sleep 999"}`,
							},
						}},
					},
					"finish_reason": "tool_calls",
				}},
			}
			data, _ := json.Marshal(resp)
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

			// Signal that we've sent the tool call
			close(toolStarted)
		} else {
			// Second request (after tool result): block until test teardown or cancellation.
			select {
			case <-handlerDone:
			case <-r.Context().Done():
			case <-time.After(30 * time.Second):
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer func() {
		close(handlerDone)
		server.CloseClientConnections()
		server.Close()
	}()

	cfg := testConfig(t)
	cfg.Prompt = "run a long command"
	cfg.BaseURL = server.URL

	app := NewApp(cfg)

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		done <- app.handlePrompt(ctx, "run a long command")
	}()

	// Wait for the tool call to be sent
	select {
	case <-toolStarted:
		// Tool call was requested, shell execution should start soon
	case <-time.After(10 * time.Second):
		t.Fatal("Timed out waiting for tool call request")
	}

	// Give the tool handler time to start the shell command
	time.Sleep(500 * time.Millisecond)

	// Simulate Ctrl+C
	cancel()

	// handlePrompt should return within a reasonable time
	select {
	case <-done:
		// Success - control returned
	case <-time.After(10 * time.Second):
		t.Fatal("handlePrompt did not return within 10s after Ctrl+C during tool execution")
	}
}

// TestCtrlCWithAlreadyCancelledContext verifies that handlePrompt with an
// already-cancelled context returns immediately without hanging.
func TestCtrlCWithAlreadyCancelledContext(t *testing.T) {
	// Server that would block forever
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer func() {
		server.CloseClientConnections()
		server.Close()
	}()

	cfg := testConfig(t)
	cfg.Prompt = "test"
	cfg.BaseURL = server.URL

	app := NewApp(cfg)

	// Cancel immediately (before calling handlePrompt)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	_ = app.handlePrompt(ctx, "test")
	elapsed := time.Since(start)

	// Should return very quickly, not hang
	if elapsed > 3*time.Second {
		t.Errorf("handlePrompt took %v with pre-cancelled context, expected < 3s", elapsed)
	}
}

// TestCtrlCMultipleTimesDoesNotPanic verifies that cancelling the context
// multiple times (or sending SIGINT multiple times) doesn't cause a panic.
func TestCtrlCMultipleTimesDoesNotPanic(t *testing.T) {
	serverReady := make(chan struct{}, 1)
	handlerDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case serverReady <- struct{}{}:
		default:
		}
		select {
		case <-handlerDone:
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer func() {
		close(handlerDone)
		server.CloseClientConnections()
		server.Close()
	}()

	cfg := testConfig(t)
	cfg.Prompt = "test"
	cfg.BaseURL = server.URL

	app := NewApp(cfg)

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		done <- app.handlePrompt(ctx, "test")
	}()

	<-serverReady
	time.Sleep(50 * time.Millisecond)

	// Cancel multiple times -- should not panic
	cancel()
	cancel()
	cancel()

	select {
	case <-done:
		// Success
	case <-time.After(5 * time.Second):
		t.Fatal("handlePrompt did not return after multiple cancels")
	}
}
