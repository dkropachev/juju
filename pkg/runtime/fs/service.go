package fs

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dkropachev/juju/pkg/domain"
)

const maxReadLines = 2000

// Snapshots stores file snapshots for undo operations.
type Snapshots struct {
	mu        sync.Mutex
	snapshots map[string][]byte // path -> previous content (nil means file didn't exist)
	exists    map[string]bool   // whether the file existed before
}

// NewSnapshots creates a new snapshot store.
func NewSnapshots() *Snapshots {
	return &Snapshots{
		snapshots: make(map[string][]byte),
		exists:    make(map[string]bool),
	}
}

// Save captures the current state of a file for potential undo.
func (s *Snapshots) Save(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	content, err := os.ReadFile(path)
	if err != nil {
		// File doesn't exist - record that for undo
		s.snapshots[path] = nil
		s.exists[path] = false
		return
	}
	s.snapshots[path] = content
	s.exists[path] = true
}

// Restore reverts a file to its snapshot state.
func (s *Snapshots) Restore(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	content, ok := s.snapshots[path]
	if !ok {
		return fmt.Errorf("no snapshot found for %s", path)
	}

	if !s.exists[path] {
		// File didn't exist before, remove it
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove file: %w", err)
		}
	} else {
		if err := os.WriteFile(path, content, 0644); err != nil {
			return fmt.Errorf("restore file: %w", err)
		}
	}

	delete(s.snapshots, path)
	delete(s.exists, path)
	return nil
}

func (s *Snapshots) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.snapshots)
}

// Service implements file system tools.
type Service struct {
	snapshots   *Snapshots
	readTracker map[string]bool // tracks which files have been read
	mu          sync.Mutex
	opStats     map[string]fsOpStats
}

type fsOpStats struct {
	LastPath      string
	LastOutcome   string
	LastLineCount int
}

// NewService creates a new file system service.
func NewService() *Service {
	return &Service{
		snapshots:   NewSnapshots(),
		readTracker: make(map[string]bool),
		opStats:     make(map[string]fsOpStats),
	}
}

func (s *Service) recordStat(kind, path, outcome string, lineCount int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opStats[kind] = fsOpStats{
		LastPath:      path,
		LastOutcome:   outcome,
		LastLineCount: lineCount,
	}
}

func (s *Service) Stats(kind string) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats, ok := s.opStats[kind]
	if !ok {
		return ""
	}

	var b strings.Builder
	b.WriteString("File Tool Status\n")
	if stats.LastPath != "" {
		b.WriteString(fmt.Sprintf("  last path      %s\n", stats.LastPath))
	}
	if stats.LastOutcome != "" {
		b.WriteString(fmt.Sprintf("  last outcome   %s\n", stats.LastOutcome))
	}
	if stats.LastLineCount > 0 {
		b.WriteString(fmt.Sprintf("  last lines     %d\n", stats.LastLineCount))
	}
	b.WriteString(fmt.Sprintf("  tracked files  %d\n", len(s.readTracker)))
	b.WriteString(fmt.Sprintf("  undo entries   %d", s.snapshots.Count()))
	return b.String()
}

// Read reads a file and returns its content with line numbers.
func (s *Service) Read(input *ReadInput) domain.ToolOutput {
	path := input.FilePath

	// Validate absolute path
	if !filepath.IsAbs(path) {
		return domain.NewErrorToolOutput(fmt.Sprintf("path must be absolute: %s", path))
	}

	file, err := os.Open(path)
	if err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("cannot read file: %v", err))
	}
	defer file.Close()

	showLineNumbers := true
	if input.ShowLineNumbers != nil {
		showLineNumbers = *input.ShowLineNumbers
	}

	startLine := 1
	if input.StartLine != nil {
		startLine = *input.StartLine
	}
	endLine := startLine + maxReadLines - 1
	if input.EndLine != nil {
		endLine = *input.EndLine
	}

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1024*1024), 1024*1024)

	var lines []string
	lineNum := 0
	totalLines := 0

	for scanner.Scan() {
		totalLines++
		lineNum++
		if lineNum < startLine {
			continue
		}
		if lineNum > endLine {
			continue
		}

		line := scanner.Text()
		// Truncate very long lines
		if len(line) > 2000 {
			line = line[:2000] + "... (truncated)"
		}

		if showLineNumbers {
			lines = append(lines, fmt.Sprintf("%d:%s", lineNum, line))
		} else {
			lines = append(lines, line)
		}
	}

	if err := scanner.Err(); err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("error reading file: %v", err))
	}

	s.mu.Lock()
	s.readTracker[path] = true
	s.mu.Unlock()
	s.recordStat("read", path, "read", len(lines))

	result := fmt.Sprintf("<file\n  path=\"%s\"\n  display_lines=\"%d-%d\"\n  total_lines=\"%d\"\n>\n%s\n</file>",
		path, startLine, startLine+len(lines)-1, totalLines, strings.Join(lines, "\n"))

	return domain.NewTextToolOutput(result)
}

// Write writes content to a file.
func (s *Service) Write(input *WriteInput) domain.ToolOutput {
	path := input.FilePath

	if !filepath.IsAbs(path) {
		return domain.NewErrorToolOutput(fmt.Sprintf("path must be absolute: %s", path))
	}

	// Check if file exists and overwrite flag
	if _, err := os.Stat(path); err == nil {
		overwrite := false
		if input.Overwrite != nil {
			overwrite = *input.Overwrite
		}
		if !overwrite {
			// Check if file was read in this session
			s.mu.Lock()
			wasRead := s.readTracker[path]
			s.mu.Unlock()
			if !wasRead {
				content, _ := os.ReadFile(path)
				return domain.NewErrorToolOutput(fmt.Sprintf(
					"File already exists at %s. You must read the file first or set overwrite to true.\nExisting content:\n%s",
					path, string(content)))
			}
		}
	}

	// Snapshot for undo
	s.snapshots.Save(path)

	// Create parent directories
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("cannot create directory: %v", err))
	}

	if err := os.WriteFile(path, []byte(input.Content), 0644); err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("cannot write file: %v", err))
	}

	lineCount := strings.Count(input.Content, "\n") + 1
	s.recordStat("write", path, "wrote file", lineCount)
	return domain.NewTextToolOutput(fmt.Sprintf("<file_created\n  path=\"%s\"\n  total_lines=\"%d\"\n>\n</file_created>", path, lineCount))
}

// Patch performs an exact string replacement in a file.
func (s *Service) Patch(input *PatchInput) domain.ToolOutput {
	path := input.FilePath

	if !filepath.IsAbs(path) {
		return domain.NewErrorToolOutput(fmt.Sprintf("path must be absolute: %s", path))
	}

	// Check if file was read
	s.mu.Lock()
	wasRead := s.readTracker[path]
	s.mu.Unlock()
	if !wasRead {
		return domain.NewErrorToolOutput(fmt.Sprintf("you must read the file %s before editing it", path))
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("cannot read file: %v", err))
	}

	fileContent := string(content)

	replaceAll := false
	if input.ReplaceAll != nil {
		replaceAll = *input.ReplaceAll
	}

	if !strings.Contains(fileContent, input.OldString) {
		return domain.NewErrorToolOutput(fmt.Sprintf(
			"old_string not found in %s. Make sure the string matches exactly, including whitespace and indentation.",
			path))
	}

	// Check uniqueness if not replace_all
	if !replaceAll {
		count := strings.Count(fileContent, input.OldString)
		if count > 1 {
			return domain.NewErrorToolOutput(fmt.Sprintf(
				"old_string found %d times in %s. Provide more context to make it unique, or use replace_all=true.",
				count, path))
		}
	}

	// Snapshot for undo
	s.snapshots.Save(path)

	var newContent string
	if replaceAll {
		newContent = strings.ReplaceAll(fileContent, input.OldString, input.NewString)
	} else {
		newContent = strings.Replace(fileContent, input.OldString, input.NewString, 1)
	}

	if err := os.WriteFile(path, []byte(newContent), 0644); err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("cannot write file: %v", err))
	}

	s.recordStat("patch", path, "patched file", 0)
	return domain.NewTextToolOutput(fmt.Sprintf("<file_patched\n  path=\"%s\"\n>\n</file_patched>", path))
}

// Remove deletes a file.
func (s *Service) Remove(input *RemoveInput) domain.ToolOutput {
	path := input.Path

	if !filepath.IsAbs(path) {
		return domain.NewErrorToolOutput(fmt.Sprintf("path must be absolute: %s", path))
	}

	// Snapshot for undo
	s.snapshots.Save(path)

	if err := os.Remove(path); err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("cannot remove file: %v", err))
	}

	s.recordStat("remove", path, "removed file", 0)
	return domain.NewTextToolOutput(fmt.Sprintf("File removed: %s", path))
}

// Undo reverts the most recent file operation.
func (s *Service) Undo(input *UndoInput) domain.ToolOutput {
	path := input.Path

	if !filepath.IsAbs(path) {
		return domain.NewErrorToolOutput(fmt.Sprintf("path must be absolute: %s", path))
	}

	if err := s.snapshots.Restore(path); err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("undo failed: %v", err))
	}

	s.recordStat("undo", path, "restored snapshot", 0)
	return domain.NewTextToolOutput(fmt.Sprintf("File reverted: %s", path))
}

// TodoStore manages todo items in memory.
type TodoStore struct {
	mu     sync.Mutex
	todos  []domain.Todo
	nextID int
	reads  int
	writes int
	lastOp string
}

// NewTodoStore creates a new todo store.
func NewTodoStore() *TodoStore {
	return &TodoStore{
		todos: []domain.Todo{},
	}
}

// Write creates or updates todo items.
func (ts *TodoStore) Write(input *TodoWriteInput) domain.ToolOutput {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	for _, newTodo := range input.Todos {
		found := false
		for i, existing := range ts.todos {
			if existing.Content == newTodo.Content {
				if newTodo.Status == domain.TodoStatusCancelled {
					// Remove the item
					ts.todos = append(ts.todos[:i], ts.todos[i+1:]...)
				} else {
					ts.todos[i].Status = newTodo.Status
				}
				found = true
				break
			}
		}
		if !found && newTodo.Status != domain.TodoStatusCancelled {
			ts.nextID++
			ts.todos = append(ts.todos, domain.Todo{
				ID:      fmt.Sprintf("%d", ts.nextID),
				Content: newTodo.Content,
				Status:  newTodo.Status,
			})
		}
	}

	ts.writes++
	ts.lastOp = fmt.Sprintf("updated %d items", len(input.Todos))

	result, _ := json.MarshalIndent(map[string]interface{}{
		"changes": len(input.Todos),
		"total":   len(ts.todos),
	}, "", "  ")

	return domain.NewTextToolOutput(string(result))
}

// Read returns the current todo list.
func (ts *TodoStore) Read() domain.ToolOutput {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	ts.reads++
	ts.lastOp = fmt.Sprintf("read %d todos", len(ts.todos))

	result, _ := json.MarshalIndent(ts.todos, "", "  ")
	return domain.NewTextToolOutput(string(result))
}

func (ts *TodoStore) Stats(kind string) string {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	var b strings.Builder
	b.WriteString("Todo Tool Status\n")
	b.WriteString(fmt.Sprintf("  total todos     %d\n", len(ts.todos)))
	b.WriteString(fmt.Sprintf("  reads           %d\n", ts.reads))
	b.WriteString(fmt.Sprintf("  writes          %d\n", ts.writes))
	if ts.lastOp != "" {
		b.WriteString(fmt.Sprintf("  last action     %s", ts.lastOp))
	}
	if kind == "todo_read" && len(ts.todos) == 0 && ts.lastOp == "" {
		return ""
	}
	return b.String()
}
