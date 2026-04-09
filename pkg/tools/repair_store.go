package tools

import (
	"bufio"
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

const repairLogFile = "managed_tool_repairs.jsonl"

type RepairAttemptOutcome string

const (
	RepairOutcomeValidated       RepairAttemptOutcome = "validated"
	RepairOutcomeFailedStructure RepairAttemptOutcome = "failed_structure"
	RepairOutcomeFailedTests     RepairAttemptOutcome = "failed_tests"
	RepairOutcomeFailedApply     RepairAttemptOutcome = "failed_apply"
	RepairOutcomeFailedModel     RepairAttemptOutcome = "failed_model"
	RepairOutcomeNoChanges       RepairAttemptOutcome = "no_changes"
)

type RepairFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type RepairProposal struct {
	Summary string       `json:"summary"`
	Files   []RepairFile `json:"files"`
}

type RepairAttempt struct {
	ID              string               `json:"id"`
	ToolName        domain.ToolName      `json:"tool_name"`
	FailureIDs      []string             `json:"failure_ids,omitempty"`
	RepoRoot        string               `json:"repo_root"`
	WorktreePath    string               `json:"worktree_path,omitempty"`
	PromptHash      string               `json:"prompt_hash,omitempty"`
	ChangedFiles    []string             `json:"changed_files,omitempty"`
	CreatedAt       time.Time            `json:"created_at"`
	CompletedAt     time.Time            `json:"completed_at,omitempty"`
	Outcome         RepairAttemptOutcome `json:"outcome"`
	Summary         string               `json:"summary,omitempty"`
	Error           string               `json:"error,omitempty"`
	StructureBefore StructureReport      `json:"structure_before"`
	StructureAfter  StructureReport      `json:"structure_after"`
	TestRuns        []TestRunResult      `json:"test_runs,omitempty"`
}

type RepairFilter struct {
	ToolName  domain.ToolName
	FailureID string
	Outcome   RepairAttemptOutcome
	Limit     int
}

type RepairStore struct {
	path string
	mu   sync.Mutex
}

func DefaultRepairStoreDir(homeDir, sessionDir string) string {
	if strings.TrimSpace(sessionDir) != "" {
		return filepath.Join(sessionDir, "tool_repairs")
	}
	return filepath.Join(homeDir, ".juju", "tool_repairs")
}

func NewRepairStore(dir string) (*RepairStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("repair store dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create repair store dir: %w", err)
	}
	return &RepairStore{path: filepath.Join(dir, repairLogFile)}, nil
}

func (s *RepairStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

func (s *RepairStore) Record(attempt RepairAttempt) error {
	if s == nil {
		return nil
	}
	if attempt.ID == "" {
		attempt.ID = domain.NewNodeID().String()
	}
	if attempt.CreatedAt.IsZero() {
		attempt.CreatedAt = time.Now().UTC()
	}
	if attempt.CompletedAt.IsZero() {
		attempt.CompletedAt = attempt.CreatedAt
	}
	data, err := json.Marshal(attempt)
	if err != nil {
		return fmt.Errorf("marshal repair attempt: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open repair log: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("append repair log: %w", err)
	}
	return nil
}

func (s *RepairStore) List(filter RepairFilter) ([]RepairAttempt, error) {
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
		return nil, fmt.Errorf("open repair log: %w", err)
	}
	defer f.Close()
	var items []RepairAttempt
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var item RepairAttempt
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			continue
		}
		if filter.ToolName != "" && item.ToolName != filter.ToolName {
			continue
		}
		if filter.FailureID != "" && !slices.Contains(item.FailureIDs, filter.FailureID) {
			continue
		}
		if filter.Outcome != "" && item.Outcome != filter.Outcome {
			continue
		}
		items = append(items, item)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan repair log: %w", err)
	}
	slices.Reverse(items)
	if filter.Limit > 0 && len(items) > filter.Limit {
		items = items[:filter.Limit]
	}
	return items, nil
}

func (s *RepairStore) Get(id string) (*RepairAttempt, error) {
	items, err := s.List(RepairFilter{})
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
