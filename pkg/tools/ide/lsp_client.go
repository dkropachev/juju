package ide

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

type lspLaunchOptions struct {
	Dir string
	Env []string
}

// lspClient is a minimal LSP JSON-RPC client that communicates with a
// language server over stdin/stdout.
type lspClient struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	mu     sync.Mutex   // serializes writes
	nextID atomic.Int64 // request ID counter

	// pending tracks in-flight requests awaiting responses.
	pending   map[int64]chan json.RawMessage
	pendingMu sync.Mutex
}

// jsonRPCRequest is a JSON-RPC 2.0 request message.
type jsonRPCRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int64       `json:"id"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

// jsonRPCNotification is a JSON-RPC 2.0 notification (no ID).
type jsonRPCNotification struct {
	JSONRPC string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

// jsonRPCResponse is a JSON-RPC 2.0 response message.
type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// newLSPClient starts a language server process and returns a client.
func newLSPClient(command string, args ...string) (*lspClient, error) {
	return newLSPClientWithOptions(command, lspLaunchOptions{}, args...)
}

func newLSPClientWithOptions(command string, opts lspLaunchOptions, args ...string) (*lspClient, error) {
	cmd := exec.Command(command, args...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	if len(opts.Env) > 0 {
		cmd.Env = append(cmd.Environ(), opts.Env...)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	// Discard stderr to avoid blocking
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", command, err)
	}

	c := &lspClient{
		cmd:     cmd,
		stdin:   stdin,
		stdout:  bufio.NewReaderSize(stdout, 256*1024),
		pending: make(map[int64]chan json.RawMessage),
	}

	// Start reading responses
	go c.readLoop()

	return c, nil
}

// request sends a JSON-RPC request and waits for the response.
func (c *lspClient) request(method string, params interface{}) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan json.RawMessage, 1)

	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}

	if err := c.send(req); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, err
	}

	result, ok := <-ch
	if !ok {
		return nil, fmt.Errorf("connection closed while waiting for response to %s", method)
	}
	return result, nil
}

// notify sends a JSON-RPC notification (no response expected).
func (c *lspClient) notify(method string, params interface{}) error {
	msg := jsonRPCNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	return c.send(msg)
}

// send marshals and writes a message with LSP content-length header.
func (c *lspClient) send(msg interface{}) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, err := io.WriteString(c.stdin, header); err != nil {
		return err
	}
	if _, err := c.stdin.Write(data); err != nil {
		return err
	}
	return nil
}

// readLoop reads LSP messages from stdout and dispatches responses.
func (c *lspClient) readLoop() {
	for {
		msg, err := c.readMessage()
		if err != nil {
			// Server closed or read error — close all pending channels
			c.pendingMu.Lock()
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.pendingMu.Unlock()
			return
		}

		var resp jsonRPCResponse
		if err := json.Unmarshal(msg, &resp); err != nil {
			continue // Skip malformed messages
		}

		// Only dispatch if it has an ID (it's a response, not a notification)
		if resp.ID == nil {
			continue
		}

		c.pendingMu.Lock()
		ch, ok := c.pending[*resp.ID]
		if ok {
			delete(c.pending, *resp.ID)
		}
		c.pendingMu.Unlock()

		if ok {
			if resp.Error != nil {
				// Return nil to signal error — caller checks for nil result
				ch <- nil
			} else {
				ch <- resp.Result
			}
		}
	}
}

// readMessage reads one LSP message (Content-Length header + body).
func (c *lspClient) readMessage() ([]byte, error) {
	// Read headers until blank line
	contentLength := -1
	for {
		line, err := c.stdout.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break // End of headers
		}
		if strings.HasPrefix(line, "Content-Length:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "Content-Length:"))
			contentLength, _ = strconv.Atoi(val)
		}
	}

	if contentLength < 0 {
		return nil, fmt.Errorf("missing Content-Length header")
	}

	body := make([]byte, contentLength)
	if _, err := io.ReadFull(c.stdout, body); err != nil {
		return nil, err
	}

	return body, nil
}

// close shuts down the language server gracefully.
func (c *lspClient) close() {
	// Send shutdown request (ignore error — server may already be dead)
	c.request("shutdown", nil) //nolint:errcheck
	// Send exit notification
	c.notify("exit", nil) //nolint:errcheck
	c.stdin.Close()
	c.cmd.Wait() //nolint:errcheck
}
