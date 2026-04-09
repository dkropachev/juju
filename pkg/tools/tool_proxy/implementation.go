package toolproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	runtimetoolproxy "github.com/dkropachev/juju/pkg/runtime/toolproxy"
	basetools "github.com/dkropachev/juju/pkg/tools"
)

const ToolName domain.ToolName = "tool_proxy"

type Runner func(ctx context.Context, input *runtimetoolproxy.Input) (*runtimetoolproxy.Response, error)

type Tool struct {
	runner  Runner
	statsFn func() string
	stats   basetools.ToolStats

	mu             sync.Mutex
	completedCount int
	failedCount    int
	noMatchCount   int
	ambiguousCount int
	lastAdapter    string
	lastCapability string
	lastStatus     string
	lastConfidence int
	lastAt         time.Time
}

func New(runner Runner) *Tool {
	return &Tool{runner: runner}
}

func NewWithStats(runner Runner, statsFn func() string) *Tool {
	return &Tool{runner: runner, statsFn: statsFn}
}

func (t *Tool) Name() domain.ToolName { return ToolName }

func (t *Tool) Description() string {
	return "Universal retrieval-backed proxy tool. Accepts a normalized request with area/action/where/what/return, selects the best matching adapter capability, executes it, and returns a structured JSON envelope."
}

func (t *Tool) Schema() *json.RawMessage {
	s := json.RawMessage(`{
  "type": "object",
  "properties": {
    "query": {"type": "string"},
    "area": {"type": "string", "enum": ["code", "file", "git", "github", "web"]},
    "action": {"type": "string", "enum": ["read", "write", "conditional-write"]},
    "target_kind": {"type": "string", "enum": ["file", "directory", "symbol", "issue", "pull_request", "repository", "url", "query"]},
    "where": {"type": "string"},
    "what": {"type": "string"},
    "return": {"type": "string", "enum": ["summary", "content", "matches", "status", "json"]},
    "return_detail": {"type": "string"},
    "constraints": {
      "type": "object",
      "description": "For writes, prefer explicit guards such as content, old_string, new_string, overwrite, replace_all, ref, or limit."
    },
    "guard": {
      "type": "object",
      "description": "Execution preconditions such as must_exist, must_not_exist, expected_contains, expected_not_contains, or expected_hash."
    }
  },
  "additionalProperties": false
}`)
	return &s
}

func (t *Tool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{Name: t.Name(), Description: t.Description(), InputSchema: t.Schema()}
}

func (t *Tool) FallbackAttempts(result domain.ToolResult) []domain.FallbackAttempt {
	text, ok := firstToolResultText(result)
	if !ok {
		return nil
	}
	var parsed struct {
		Diagnostics *struct {
			FallbackAttempts []domain.FallbackAttempt `json:"fallback_attempts,omitempty"`
		} `json:"diagnostics,omitempty"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil || parsed.Diagnostics == nil {
		return nil
	}
	return append([]domain.FallbackAttempt(nil), parsed.Diagnostics.FallbackAttempts...)
}

func (t *Tool) Execute(ctx context.Context, call domain.ToolCallFull) domain.ToolResult {
	start := time.Now()
	var input runtimetoolproxy.Input
	if err := json.Unmarshal(call.Arguments, &input); err != nil {
		t.stats.Record(time.Since(start), true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(fmt.Sprintf("invalid input: %v", err)))
	}

	response, err := t.runner(ctx, &input)
	if err != nil {
		t.stats.Record(time.Since(start), true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(err.Error()))
	}
	data, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		t.stats.Record(time.Since(start), true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(fmt.Sprintf("marshal response: %v", err)))
	}

	t.stats.Record(time.Since(start), response.Status == "failed", "")
	t.record(response)
	return domain.NewToolResult(call.Name, call.CallID, domain.NewTextToolOutput(string(data)))
}

func (t *Tool) Stats() string {
	base := t.stats.String()
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.lastStatus == "" {
		return "Tool Proxy Status\n" + base
	}
	var b strings.Builder
	b.WriteString("Tool Proxy Status\n")
	b.WriteString(base)
	if t.completedCount+t.failedCount+t.noMatchCount+t.ambiguousCount > 0 {
		b.WriteString(fmt.Sprintf("\n  completed      %d", t.completedCount))
		b.WriteString(fmt.Sprintf("\n  failed         %d", t.failedCount))
		b.WriteString(fmt.Sprintf("\n  no match       %d", t.noMatchCount))
		b.WriteString(fmt.Sprintf("\n  ambiguous      %d", t.ambiguousCount))
	}
	b.WriteString(fmt.Sprintf("\n  last adapter   %s", t.lastAdapter))
	b.WriteString(fmt.Sprintf("\n  last cap       %s", t.lastCapability))
	b.WriteString(fmt.Sprintf("\n  last status    %s", t.lastStatus))
	b.WriteString(fmt.Sprintf("\n  confidence     %d", t.lastConfidence))
	if !t.lastAt.IsZero() {
		b.WriteString(fmt.Sprintf("\n  last call      %s", t.lastAt.Format(time.RFC3339)))
	}
	if t.statsFn != nil {
		if extra := strings.TrimSpace(t.statsFn()); extra != "" {
			b.WriteString("\n")
			b.WriteString(extra)
		}
	}
	return b.String()
}

func (t *Tool) record(response *runtimetoolproxy.Response) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch response.Status {
	case "completed":
		t.completedCount++
	case "no_match":
		t.noMatchCount++
	case "ambiguous":
		t.ambiguousCount++
	default:
		t.failedCount++
	}
	t.lastAdapter = response.Adapter
	t.lastCapability = response.CapabilityID
	t.lastStatus = response.Status
	t.lastConfidence = response.Confidence
	t.lastAt = time.Now()
}

func firstToolResultText(result domain.ToolResult) (string, bool) {
	for _, value := range result.Output.Values {
		if value.Text != nil {
			return *value.Text, true
		}
	}
	return "", false
}
