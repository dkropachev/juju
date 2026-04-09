package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

const failureLogFile = "managed_tool_failures.jsonl"

type failureContextKey struct{}

// FailureContext captures runtime metadata attached to tool executions.
type FailureContext struct {
	ConversationID string `json:"conversation_id,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
	CWD            string `json:"cwd,omitempty"`
	RepoRoot       string `json:"repo_root,omitempty"`
}

// WithFailureContext attaches execution metadata to a context.
func WithFailureContext(ctx context.Context, meta FailureContext) context.Context {
	return context.WithValue(ctx, failureContextKey{}, meta)
}

// FailureContextFromContext returns attached failure metadata when available.
func FailureContextFromContext(ctx context.Context) FailureContext {
	meta, _ := ctx.Value(failureContextKey{}).(FailureContext)
	return meta
}

// FailureRecord stores one managed-tool failure.
type FailureRecord struct {
	ID               string                   `json:"id"`
	ToolName         domain.ToolName          `json:"tool_name"`
	CallID           string                   `json:"call_id,omitempty"`
	RecordedAt       time.Time                `json:"recorded_at"`
	ConversationID   string                   `json:"conversation_id,omitempty"`
	SessionID        string                   `json:"session_id,omitempty"`
	CWD              string                   `json:"cwd,omitempty"`
	RepoRoot         string                   `json:"repo_root,omitempty"`
	Arguments        json.RawMessage          `json:"arguments,omitempty"`
	ErrorText        string                   `json:"error_text,omitempty"`
	FallbackAttempts []domain.FallbackAttempt `json:"fallback_attempts,omitempty"`
}

// FailureFilter controls listing failure records.
type FailureFilter struct {
	ToolNames []domain.ToolName
	Limit     int
}

// FailureStore appends and reads managed-tool failures from JSONL.
type FailureStore struct {
	path string
	mu   sync.Mutex
}

// DefaultFailureStoreDir resolves the durable location for managed-tool failures.
func DefaultFailureStoreDir(homeDir, sessionDir string) string {
	if strings.TrimSpace(sessionDir) != "" {
		return filepath.Join(sessionDir, "tool_failures")
	}
	return filepath.Join(homeDir, ".juju", "tool_failures")
}

// NewFailureStore creates or opens a JSONL-backed failure store.
func NewFailureStore(dir string) (*FailureStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("failure store dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create failure store dir: %w", err)
	}
	return &FailureStore{path: filepath.Join(dir, failureLogFile)}, nil
}

// Path returns the underlying JSONL path.
func (s *FailureStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Record appends a failure record to the JSONL store.
func (s *FailureStore) Record(record FailureRecord) error {
	if s == nil {
		return nil
	}
	if record.ID == "" {
		record.ID = domain.NewNodeID().String()
	}
	if record.RecordedAt.IsZero() {
		record.RecordedAt = time.Now().UTC()
	}
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("marshal failure record: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open failure log: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("append failure log: %w", err)
	}
	return nil
}

// List returns failure records ordered from newest to oldest.
func (s *FailureStore) List(filter FailureFilter) ([]FailureRecord, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := os.Open(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("open failure log: %w", err)
	}
	defer f.Close()

	var records []FailureRecord
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var record FailureRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			continue
		}
		if len(filter.ToolNames) > 0 && !slices.Contains(filter.ToolNames, record.ToolName) {
			continue
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan failure log: %w", err)
	}
	slices.Reverse(records)
	if filter.Limit > 0 && len(records) > filter.Limit {
		records = records[:filter.Limit]
	}
	return records, nil
}

func (s *FailureStore) Get(id string) (*FailureRecord, error) {
	items, err := s.List(FailureFilter{})
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == id {
			copy := item
			return &copy, nil
		}
	}
	return nil, nil
}

func buildFailureRecord(ctx context.Context, call domain.ToolCallFull, result domain.ToolResult, fallbackAttempts []domain.FallbackAttempt) FailureRecord {
	meta := FailureContextFromContext(ctx)
	return FailureRecord{
		ToolName:         call.Name,
		CallID:           derefString(call.CallID),
		RecordedAt:       time.Now().UTC(),
		ConversationID:   meta.ConversationID,
		SessionID:        meta.SessionID,
		CWD:              meta.CWD,
		RepoRoot:         meta.RepoRoot,
		Arguments:        append(json.RawMessage(nil), call.Arguments...),
		ErrorText:        truncateForRecord(firstToolResultText(result), 4000),
		FallbackAttempts: append([]domain.FallbackAttempt(nil), fallbackAttempts...),
	}
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func firstToolResultText(result domain.ToolResult) string {
	for _, value := range result.Output.Values {
		if value.Text != nil {
			return strings.TrimSpace(*value.Text)
		}
	}
	return ""
}

func truncateForRecord(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	if limit < 16 {
		return value[:limit]
	}
	head := limit / 2
	tail := limit - head - len("\n...\n")
	return value[:head] + "\n...\n" + value[len(value)-tail:]
}
