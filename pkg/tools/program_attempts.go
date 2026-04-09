package tools

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

const programAttemptLogFile = "tool_api_program_attempts.jsonl"

type ProgramAttemptOutcome string

const (
	ProgramAttemptValidated      ProgramAttemptOutcome = "validated"
	ProgramAttemptCompileFailed  ProgramAttemptOutcome = "compile_failed"
	ProgramAttemptRuntimeFailed  ProgramAttemptOutcome = "runtime_failed"
	ProgramAttemptRejectedImport ProgramAttemptOutcome = "rejected_imports"
	ProgramAttemptInvalidOutput  ProgramAttemptOutcome = "invalid_output"
	ProgramAttemptModelFailed    ProgramAttemptOutcome = "model_failed"
)

type ProgramAttempt struct {
	ID          string                `json:"id"`
	CreatedAt   time.Time             `json:"created_at"`
	ToolName    domain.ToolName       `json:"tool_name"`
	AllowWrite  bool                  `json:"allow_write"`
	ModuleDir   string                `json:"module_dir,omitempty"`
	Input       json.RawMessage       `json:"input,omitempty"`
	Request     json.RawMessage       `json:"request,omitempty"`
	Diagnostics json.RawMessage       `json:"diagnostics,omitempty"`
	Source      string                `json:"source,omitempty"`
	Result      json.RawMessage       `json:"result,omitempty"`
	Summary     string                `json:"summary,omitempty"`
	Outcome     ProgramAttemptOutcome `json:"outcome"`
	Error       string                `json:"error,omitempty"`
}

type ProgramAttemptStore struct {
	path string
	mu   sync.Mutex
}

type ProgramAttemptFilter struct {
	ToolName   domain.ToolName
	Outcome    ProgramAttemptOutcome
	AllowWrite *bool
	Limit      int
}

func DefaultProgramAttemptStoreDir(homeDir, sessionDir string) string {
	if strings.TrimSpace(sessionDir) != "" {
		return filepath.Join(sessionDir, "tool_api_programs")
	}
	return filepath.Join(homeDir, ".juju", "tool_api_programs")
}

func NewProgramAttemptStore(dir string) (*ProgramAttemptStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("program attempt dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create program attempt dir: %w", err)
	}
	return &ProgramAttemptStore{path: filepath.Join(dir, programAttemptLogFile)}, nil
}

func (s *ProgramAttemptStore) Record(item ProgramAttempt) error {
	if s == nil {
		return nil
	}
	if item.ID == "" {
		item.ID = domain.NewNodeID().String()
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	data, err := json.Marshal(item)
	if err != nil {
		return fmt.Errorf("marshal program attempt: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open program attempt log: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("append program attempt log: %w", err)
	}
	return nil
}

func (s *ProgramAttemptStore) List(filter ProgramAttemptFilter) ([]ProgramAttempt, error) {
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
		return nil, fmt.Errorf("open program attempt log: %w", err)
	}
	defer f.Close()
	var items []ProgramAttempt
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var item ProgramAttempt
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			continue
		}
		if filter.ToolName != "" && item.ToolName != filter.ToolName {
			continue
		}
		if filter.Outcome != "" && item.Outcome != filter.Outcome {
			continue
		}
		if filter.AllowWrite != nil && item.AllowWrite != *filter.AllowWrite {
			continue
		}
		items = append(items, item)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan program attempt log: %w", err)
	}
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	if filter.Limit > 0 && len(items) > filter.Limit {
		items = items[:filter.Limit]
	}
	return items, nil
}

func (s *ProgramAttemptStore) Get(id string) (*ProgramAttempt, error) {
	items, err := s.List(ProgramAttemptFilter{})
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
