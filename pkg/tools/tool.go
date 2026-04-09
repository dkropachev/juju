package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

// Tool is the interface that all tools must implement.
type Tool interface {
	Name() domain.ToolName
	Description() string
	Schema() *json.RawMessage
	Definition() domain.ToolDefinition
	Execute(ctx context.Context, call domain.ToolCallFull) domain.ToolResult
}

// ToolRegistry is the interface for registering and retrieving tools.
type ToolRegistry interface {
	RegisterTool(tool Tool) error
	Get(name domain.ToolName) (Tool, bool)
}

// ToolWithStats is an optional interface that tools can implement
// to provide custom stats beyond the base call count and duration.
// The Stats() method should return a formatted string for display.
type ToolWithStats interface {
	Tool
	Stats() string
}

// FallbackAwareTool is an optional interface for tools that emit explicit
// fallback telemetry as part of their tool results.
type FallbackAwareTool interface {
	Tool
	FallbackAttempts(result domain.ToolResult) []domain.FallbackAttempt
}

// FallbackRequestBuilder is an optional interface for tools that can request
// a generic runtime-level fallback after a semantic failure.
type FallbackRequestBuilder interface {
	Tool
	BuildFallbackRequest(call domain.ToolCallFull, result domain.ToolResult) (*domain.FallbackRequest, bool)
}

// ToolStats tracks execution statistics for a single tool.
type ToolStats struct {
	mu            sync.Mutex
	CallCount     int
	TotalDuration time.Duration
	ErrorCount    int
	LastCallAt    time.Time
	LastError     string
}

// Record records a tool execution.
func (s *ToolStats) Record(duration time.Duration, err bool, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.CallCount++
	s.TotalDuration += duration
	s.LastCallAt = time.Now()
	if err {
		s.ErrorCount++
		s.LastError = errMsg
	}
}

// String returns a formatted string of the base stats.
func (s *ToolStats) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.CallCount == 0 {
		return "  calls          0"
	}
	avg := s.TotalDuration / time.Duration(s.CallCount)
	result := fmt.Sprintf("  calls          %d\n", s.CallCount)
	result += fmt.Sprintf("  errors         %d\n", s.ErrorCount)
	result += fmt.Sprintf("  total time     %s\n", s.TotalDuration.Round(time.Millisecond))
	result += fmt.Sprintf("  avg time       %s", avg.Round(time.Millisecond))
	if !s.LastCallAt.IsZero() {
		result += fmt.Sprintf("\n  last call      %s", s.LastCallAt.Format("15:04:05"))
	}
	if s.LastError != "" {
		result += fmt.Sprintf("\n  last error     %s", s.LastError)
	}
	return result
}

// Snapshot returns a copy of the stats for safe reading.
func (s *ToolStats) Snapshot() ToolStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ToolStats{
		CallCount:     s.CallCount,
		TotalDuration: s.TotalDuration,
		ErrorCount:    s.ErrorCount,
		LastCallAt:    s.LastCallAt,
		LastError:     s.LastError,
	}
}
