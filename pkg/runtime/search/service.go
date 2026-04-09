package search

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

// Service provides ripgrep-based search functionality.
type Service struct {
	defaultPath string
	mu          sync.Mutex
	stats       searchStats
}

type searchStats struct {
	LastPattern    string
	LastPath       string
	LastOutputMode string
	LastEngine     string
	LastOutcome    string
	LastRunAt      time.Time
}

// NewService creates a new search service.
func NewService(defaultPath string) *Service {
	return &Service{defaultPath: defaultPath}
}

// Search executes a ripgrep search and returns formatted results.
func (s *Service) Search(input *FsSearchInput) domain.ToolOutput {
	searchPath := s.defaultPath
	if input.Path != nil && *input.Path != "" {
		searchPath = *input.Path
	}

	// Build ripgrep command
	args := []string{}

	// Output mode
	outputMode := "files_with_matches"
	if input.OutputMode != nil {
		outputMode = *input.OutputMode
	}

	switch outputMode {
	case "files_with_matches":
		args = append(args, "--files-with-matches")
	case "count":
		args = append(args, "--count")
	case "content":
		// Default: show matching lines
	}

	// Context lines
	if input.ContextA != nil && outputMode == "content" {
		args = append(args, "-A", strconv.Itoa(*input.ContextA))
	}
	if input.ContextB != nil && outputMode == "content" {
		args = append(args, "-B", strconv.Itoa(*input.ContextB))
	}
	if input.ContextC != nil && outputMode == "content" {
		args = append(args, "-C", strconv.Itoa(*input.ContextC))
	}

	// Line numbers
	if input.LineNumbers != nil && *input.LineNumbers && outputMode == "content" {
		args = append(args, "-n")
	}

	// Case insensitive
	if input.CaseInsensitive != nil && *input.CaseInsensitive {
		args = append(args, "-i")
	}

	// Multiline
	if input.Multiline != nil && *input.Multiline {
		args = append(args, "-U", "--multiline-dotall")
	}

	// Glob filter
	if input.Glob != nil && *input.Glob != "" {
		args = append(args, "--glob", *input.Glob)
	}

	// Type filter
	if input.Type != nil && *input.Type != "" {
		args = append(args, "--type", *input.Type)
	}

	// Pattern and path
	args = append(args, input.Pattern, searchPath)

	// Try to find rg (ripgrep)
	rgPath, err := exec.LookPath("rg")
	if err != nil {
		// Fallback to grep
		s.recordStats(input.Pattern, searchPath, outputMode, "fallback", "using builtin walker")
		return s.fallbackGrep(input, searchPath, outputMode)
	}

	cmd := exec.Command(rgPath, args...)
	cmd.Dir = s.defaultPath

	output, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			if exitErr.ExitCode() == 1 {
				// No matches found
				s.recordStats(input.Pattern, searchPath, outputMode, "rg", "no matches")
				return domain.NewTextToolOutput("No matches found.")
			}
		}
		s.recordStats(input.Pattern, searchPath, outputMode, "rg", "search failed")
		return domain.NewErrorToolOutput(fmt.Sprintf("search failed: %v", err))
	}

	result := string(output)

	// Apply head_limit and offset
	result = applyLimits(result, input.Offset, input.HeadLimit)

	if result == "" {
		s.recordStats(input.Pattern, searchPath, outputMode, "rg", "empty after limits")
		return domain.NewTextToolOutput("No matches found.")
	}

	s.recordStats(input.Pattern, searchPath, outputMode, "rg", "matches found")
	return domain.NewTextToolOutput(result)
}

// fallbackGrep uses Go's standard library for basic search when ripgrep is unavailable.
func (s *Service) fallbackGrep(input *FsSearchInput, searchPath string, outputMode string) domain.ToolOutput {
	var results []string

	err := filepath.Walk(searchPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // Skip errors
		}
		if info.IsDir() {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer file.Close()

		scanner := bufio.NewScanner(file)
		lineNum := 0
		found := false

		for scanner.Scan() {
			lineNum++
			line := scanner.Text()
			if strings.Contains(line, input.Pattern) {
				found = true
				if outputMode == "content" {
					results = append(results, fmt.Sprintf("%s:%d:%s", path, lineNum, line))
				}
			}
		}

		if found && outputMode == "files_with_matches" {
			results = append(results, path)
		}

		return nil
	})

	if err != nil {
		s.recordStats(input.Pattern, searchPath, outputMode, "walker", "search failed")
		return domain.NewErrorToolOutput(fmt.Sprintf("search failed: %v", err))
	}

	if len(results) == 0 {
		s.recordStats(input.Pattern, searchPath, outputMode, "walker", "no matches")
		return domain.NewTextToolOutput("No matches found.")
	}

	result := strings.Join(results, "\n")
	result = applyLimits(result, input.Offset, input.HeadLimit)
	s.recordStats(input.Pattern, searchPath, outputMode, "walker", "matches found")

	return domain.NewTextToolOutput(result)
}

func (s *Service) recordStats(pattern, path, outputMode, engine, outcome string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats = searchStats{
		LastPattern:    pattern,
		LastPath:       path,
		LastOutputMode: outputMode,
		LastEngine:     engine,
		LastOutcome:    outcome,
		LastRunAt:      time.Now(),
	}
}

func (s *Service) Stats() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.stats.LastPattern == "" {
		return ""
	}

	var b strings.Builder
	b.WriteString("Search Tool Status\n")
	b.WriteString(fmt.Sprintf("  last pattern   %s\n", s.stats.LastPattern))
	b.WriteString(fmt.Sprintf("  last path      %s\n", s.stats.LastPath))
	b.WriteString(fmt.Sprintf("  output mode    %s\n", s.stats.LastOutputMode))
	b.WriteString(fmt.Sprintf("  engine         %s\n", s.stats.LastEngine))
	b.WriteString(fmt.Sprintf("  last outcome   %s\n", s.stats.LastOutcome))
	b.WriteString(fmt.Sprintf("  last run       %s", s.stats.LastRunAt.Format(time.RFC3339)))
	return b.String()
}

func applyLimits(content string, offset, limit *int) string {
	lines := strings.Split(content, "\n")

	start := 0
	if offset != nil {
		start = *offset
		if start > len(lines) {
			return ""
		}
	}

	end := len(lines)
	if limit != nil {
		end = start + *limit
		if end > len(lines) {
			end = len(lines)
		}
	}

	return strings.Join(lines[start:end], "\n")
}
