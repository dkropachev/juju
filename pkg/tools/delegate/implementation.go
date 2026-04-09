package delegate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	basetools "github.com/dkropachev/juju/pkg/tools"
)

const (
	InvestigateToolName domain.ToolName = "investigate"
	ImplementToolName   domain.ToolName = "implement"
)

type Input struct {
	Prompt string `json:"prompt"`
}

type RunResult struct {
	ConversationID domain.ConversationID
	Summary        string
	TotalTokens    int
	ToolCalls      int
	Turns          int
	Plan           []domain.CompositePlanStep
	CandidateFiles []string
	TargetFile     string
	VerifyTargets  []string
	FallbackReason string
	Checks         []domain.CompositeCheck
	Findings       []domain.CompositeFinding
	Artifacts      []domain.ArtifactRef
	NextStep       string
}

type Runner func(ctx context.Context, toolName domain.ToolName, prompt string) (*RunResult, error)

type Tool struct {
	name        domain.ToolName
	description string
	runner      Runner
	stats       basetools.ToolStats

	mu                 sync.Mutex
	lastPrompt         string
	lastSummary        string
	lastConversationID string
	lastTotalTokens    int
	lastToolCalls      int
	lastTurns          int
}

func NewInvestigateTool(runner Runner) *Tool {
	return &Tool{
		name:        InvestigateToolName,
		description: investigateDescription(),
		runner:      runner,
	}
}

func NewImplementTool(runner Runner) *Tool {
	return &Tool{
		name:        ImplementToolName,
		description: implementDescription(),
		runner:      runner,
	}
}

func (t *Tool) Name() domain.ToolName {
	return t.name
}

func (t *Tool) Description() string {
	return t.description
}

func (t *Tool) Schema() *json.RawMessage {
	schema := inputSchema()
	return &schema
}

func (t *Tool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        t.name,
		Description: t.description,
		InputSchema: t.Schema(),
	}
}

func (t *Tool) Execute(ctx context.Context, call domain.ToolCallFull) domain.ToolResult {
	start := time.Now()

	input, err := parseInput(call.Arguments)
	if err != nil {
		t.stats.Record(time.Since(start), true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(err.Error()))
	}

	result, err := t.runner(ctx, t.name, input.Prompt)
	if err != nil {
		t.stats.Record(time.Since(start), true, err.Error())
		return domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput(err.Error()))
	}

	t.stats.Record(time.Since(start), false, "")
	t.recordResult(input.Prompt, result)

	output := formatResult(t.name, result)
	return domain.NewToolResult(call.Name, call.CallID, domain.NewTextToolOutput(output))
}

func (t *Tool) Stats() string {
	base := t.stats.String()

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.lastPrompt == "" {
		return "Delegating Tool Status\n" + base
	}

	var b strings.Builder
	b.WriteString("Delegating Tool Status\n")
	b.WriteString(base)
	b.WriteString(fmt.Sprintf("\n  last prompt    %s", truncateSingleLine(t.lastPrompt, 120)))
	if t.lastConversationID != "" {
		b.WriteString(fmt.Sprintf("\n  last convo     %s", t.lastConversationID))
	}
	if t.lastTotalTokens > 0 {
		b.WriteString(fmt.Sprintf("\n  last tokens    %d", t.lastTotalTokens))
	}
	if t.lastToolCalls > 0 {
		b.WriteString(fmt.Sprintf("\n  last tools     %d", t.lastToolCalls))
	}
	if t.lastTurns > 0 {
		b.WriteString(fmt.Sprintf("\n  last turns     %d", t.lastTurns))
	}
	if t.lastSummary != "" {
		b.WriteString(fmt.Sprintf("\n  last summary   %s", truncateSingleLine(t.lastSummary, 120)))
	}
	return b.String()
}

func (t *Tool) recordResult(prompt string, result *RunResult) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lastPrompt = prompt
	t.lastSummary = result.Summary
	t.lastConversationID = result.ConversationID.String()
	t.lastTotalTokens = result.TotalTokens
	t.lastToolCalls = result.ToolCalls
	t.lastTurns = result.Turns
}

func parseInput(raw json.RawMessage) (*Input, error) {
	var input Input
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, fmt.Errorf("parse prompt: %w", err)
	}

	if input.Prompt == "" {
		var aliases map[string]string
		if err := json.Unmarshal(raw, &aliases); err == nil {
			for _, key := range []string{"task", "request", "query"} {
				if value := strings.TrimSpace(aliases[key]); value != "" {
					input.Prompt = value
					break
				}
			}
		}
	}

	if strings.TrimSpace(input.Prompt) == "" {
		return nil, fmt.Errorf("%s prompt is required", toolLabel(""))
	}

	input.Prompt = strings.TrimSpace(input.Prompt)
	return &input, nil
}

func formatResult(name domain.ToolName, result *RunResult) string {
	envelope := domain.CompositeResult{
		Status:              "completed",
		Tool:                string(name),
		ConversationID:      result.ConversationID,
		Summary:             result.Summary,
		TotalTokens:         result.TotalTokens,
		ToolCalls:           result.ToolCalls,
		Turns:               result.Turns,
		Plan:                result.Plan,
		CandidateFiles:      result.CandidateFiles,
		TargetFile:          result.TargetFile,
		VerificationTargets: result.VerifyTargets,
		FallbackReason:      result.FallbackReason,
		Checks:              result.Checks,
		Findings:            result.Findings,
		Artifacts:           result.Artifacts,
		RecommendedNextStep: result.NextStep,
	}
	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		fallback := fmt.Sprintf("{\"status\":\"completed\",\"tool\":%q,\"conversation_id\":%q,\"summary\":%q}", name, result.ConversationID.String(), result.Summary)
		return fallback
	}
	return string(data)
}

func inputSchema() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "properties": {
    "prompt": {
      "type": "string",
      "description": "Task for the delegated worker."
    }
  },
  "required": ["prompt"],
  "additionalProperties": false
}`)
}

func investigateDescription() string {
	return "Starts a private investigation worker with its own context window and full Juju tooling. Use this for debugging, codebase exploration, and root-cause analysis without polluting the main conversation context. The investigation worker should avoid lasting file changes."
}

func implementDescription() string {
	return "Starts a private implementation worker with its own context window and full Juju tooling. Use this for code changes, validation, and multi-step execution when you want the main conversation to stay compact."
}

func truncateSingleLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	if max < 4 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

func toolLabel(name domain.ToolName) string {
	switch name {
	case InvestigateToolName:
		return "investigation"
	case ImplementToolName:
		return "implementation"
	default:
		return "delegated"
	}
}
