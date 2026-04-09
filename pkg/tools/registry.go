package tools

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

// ToolExecStats holds per-tool execution statistics tracked by the Registry.
type ToolExecStats struct {
	CallCount     int64
	TotalDuration time.Duration
	LastCallAt    time.Time
	ErrorCount    int64
}

// AvgDuration returns the average duration per call.
func (s *ToolExecStats) AvgDuration() time.Duration {
	if s.CallCount == 0 {
		return 0
	}
	return s.TotalDuration / time.Duration(s.CallCount)
}

var defaultRegistry *Registry

func init() {
	defaultRegistry = NewRegistry()
}

// GetDefaultRegistry returns the global default registry.
func GetDefaultRegistry() *Registry {
	return defaultRegistry
}

// Registry is the central tool dispatcher that routes tool calls to the appropriate tool implementation.
type Registry struct {
	tools        map[domain.ToolName]Tool
	managed      map[domain.ToolName]ManagedToolMetadata
	stats        map[domain.ToolName]*ToolExecStats
	failureStore *FailureStore
	mu           sync.RWMutex
}

// NewRegistry creates a new empty tool registry.
func NewRegistry() *Registry {
	return &Registry{
		tools:   make(map[domain.ToolName]Tool),
		managed: make(map[domain.ToolName]ManagedToolMetadata),
		stats:   make(map[domain.ToolName]*ToolExecStats),
	}
}

// RegisterTool adds a tool to the registry (new API implementing ToolRegistry interface).
func (r *Registry) RegisterTool(tool Tool) error {
	name := tool.Name()
	if _, exists := r.tools[name]; exists {
		return fmt.Errorf("tool %s is already registered", name)
	}
	r.tools[name] = tool
	if managedTool, ok := tool.(ManagedTool); ok {
		meta := managedTool.ManagedMetadata()
		if err := meta.Validate(); err != nil {
			return fmt.Errorf("register managed tool %s: %w", name, err)
		}
		r.managed[name] = meta
	}
	return nil
}

// Get retrieves a tool by name (ToolRegistry interface).
func (r *Registry) Get(name domain.ToolName) (Tool, bool) {
	tool, ok := r.tools[name]
	return tool, ok
}

// GetAll returns all registered tools (ToolRegistry interface).
func (r *Registry) GetAll() []Tool {
	tools := make([]Tool, 0, len(r.tools))
	for _, tool := range r.tools {
		tools = append(tools, tool)
	}
	return tools
}

// GetDefinitions returns tool definitions for all registered tools (ToolRegistry interface).
func (r *Registry) GetDefinitions() []domain.ToolDefinition {
	definitions := make([]domain.ToolDefinition, 0, len(r.tools))
	for _, tool := range r.tools {
		definitions = append(definitions, tool.Definition())
	}
	return definitions
}

// GetManaged returns lifecycle metadata for a managed tool.
func (r *Registry) GetManaged(name domain.ToolName) (ManagedToolMetadata, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	meta, ok := r.managed[name]
	return meta, ok
}

// GetAllManaged returns lifecycle metadata for all managed tools.
func (r *Registry) GetAllManaged() []ManagedToolMetadata {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ManagedToolMetadata, 0, len(r.managed))
	for _, meta := range r.managed {
		out = append(out, meta)
	}
	return out
}

// SetFailureStore configures where managed-tool failures are recorded.
func (r *Registry) SetFailureStore(store *FailureStore) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failureStore = store
}

// GetStats returns the execution stats for a specific tool.
func (r *Registry) GetStats(name domain.ToolName) *ToolExecStats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if s, ok := r.stats[name]; ok {
		cpy := *s
		return &cpy
	}
	return &ToolExecStats{}
}

// GetAllStats returns execution stats for all tools that have been called.
func (r *Registry) GetAllStats() map[domain.ToolName]*ToolExecStats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[domain.ToolName]*ToolExecStats, len(r.stats))
	for k, v := range r.stats {
		cpy := *v
		out[k] = &cpy
	}
	return out
}

// recordCall records stats for a tool execution.
func (r *Registry) recordCall(name domain.ToolName, duration time.Duration, isError bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.stats[name]
	if !ok {
		s = &ToolExecStats{}
		r.stats[name] = s
	}
	s.CallCount++
	s.TotalDuration += duration
	s.LastCallAt = time.Now()
	if isError {
		s.ErrorCount++
	}
}

// Execute dispatches a tool call to the appropriate tool.
func (r *Registry) Execute(ctx context.Context, tc domain.ToolCallFull) domain.ToolResult {
	start := time.Now()

	if tool, ok := r.tools[tc.Name]; ok {
		result := tool.Execute(ctx, tc)
		r.recordCall(tc.Name, time.Since(start), result.Output.IsError)
		if result.Output.IsError {
			r.recordManagedFailure(ctx, tool, tc, result)
		}
		return result
	}

	return domain.NewToolResult(
		tc.Name,
		tc.CallID,
		domain.NewErrorToolOutput("unknown tool: "+string(tc.Name)),
	)
}

func (r *Registry) recordManagedFailure(ctx context.Context, tool Tool, tc domain.ToolCallFull, result domain.ToolResult) {
	r.mu.RLock()
	store := r.failureStore
	meta, managed := r.managed[tc.Name]
	r.mu.RUnlock()
	if store == nil || !managed {
		return
	}
	_ = meta
	var fallbackAttempts []domain.FallbackAttempt
	if withFallback, ok := tool.(FallbackAwareTool); ok {
		fallbackAttempts = withFallback.FallbackAttempts(result)
	}
	_ = store.Record(buildFailureRecord(ctx, tc, result, fallbackAttempts))
}
