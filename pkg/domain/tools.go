package domain

import (
	"encoding/json"
	"fmt"
)

// ToolName is the name of a tool.
type ToolName string

// ToolCallID is the unique identifier of a tool call.
type ToolCallID string

// ToolChoice controls how the LLM uses tools.
type ToolChoice string

const (
	ToolChoiceNone     ToolChoice = "none"
	ToolChoiceAuto     ToolChoice = "auto"
	ToolChoiceRequired ToolChoice = "required"
)

// ToolDefinition describes a tool available to the LLM.
type ToolDefinition struct {
	Name        ToolName         `json:"name"`
	Description string           `json:"description"`
	InputSchema *json.RawMessage `json:"input_schema"`
}

// ToolCallFull represents a complete tool call from the LLM.
type ToolCallFull struct {
	Name             ToolName        `json:"name"`
	CallID           *string         `json:"call_id,omitempty"`
	Arguments        json.RawMessage `json:"arguments"`
	ThoughtSignature *string         `json:"thought_signature,omitempty"`
}

// ToolCallPart represents a streaming partial tool call.
type ToolCallPart struct {
	CallID           *string `json:"call_id,omitempty"`
	Name             *string `json:"name,omitempty"`
	ArgumentsPart    string  `json:"arguments_part"`
	ThoughtSignature *string `json:"thought_signature,omitempty"`
}

// ToolResult represents the result of executing a tool.
type ToolResult struct {
	Name   ToolName   `json:"name"`
	CallID *string    `json:"call_id,omitempty"`
	Output ToolOutput `json:"output"`
}

// ToolOutput wraps the output values from a tool execution.
type ToolOutput struct {
	IsError bool        `json:"is_error"`
	Values  []ToolValue `json:"values"`
}

// ToolValue represents a single value in a tool's output.
type ToolValue struct {
	Text  *string  `json:"text,omitempty"`
	AI    *AIValue `json:"aI,omitempty"`
	Image *Image   `json:"image,omitempty"`
	Empty bool     `json:"empty,omitempty"`
}

// AIValue represents output from a sub-agent call.
type AIValue struct {
	Value          string         `json:"value"`
	ConversationID ConversationID `json:"conversation_id"`
}

// NewTextToolOutput creates a successful text tool output.
func NewTextToolOutput(text string) ToolOutput {
	return ToolOutput{
		IsError: false,
		Values:  []ToolValue{{Text: &text}},
	}
}

// NewErrorToolOutput creates an error tool output with XML-formatted reflection prompt.
// Long error messages are truncated using middle-cut strategy to stay within context limits.
func NewErrorToolOutput(errMsg string) ToolOutput {
	truncated := TruncateErrorOutput(errMsg)
	errorXML := fmt.Sprintf("<tool_call_error>\n  <cause>%s</cause>\n  <reflection>You must now deeply reflect on the error above:\n1. Pinpoint exactly what was wrong with the tool call.\n2. Explain why that mistake happened.\n3. Make the correct tool call as it should have been made.\n\nDo NOT skip this reflection.</reflection>\n</tool_call_error>", truncated)
	return ToolOutput{
		IsError: true,
		Values:  []ToolValue{{Text: &errorXML}},
	}
}

// NewToolResult creates a new tool result with text output.
func NewToolResult(name ToolName, callID *string, output ToolOutput) ToolResult {
	return ToolResult{
		Name:   name,
		CallID: callID,
		Output: output,
	}
}

// ToolErrorTracker tracks consecutive tool failures.
type ToolErrorTracker struct {
	Counts map[ToolName]int
	Limit  int
}

// NewToolErrorTracker creates a new error tracker with the given limit.
func NewToolErrorTracker(limit int) ToolErrorTracker {
	return ToolErrorTracker{
		Counts: make(map[ToolName]int),
		Limit:  limit,
	}
}

// AdjustRecord updates the error tracker with the results of tool executions.
// Failed tools increment their counter; tools that succeeded reset their counter.
func (t *ToolErrorTracker) AdjustRecord(results []ToolCallRecord) {
	failedTools := make(map[ToolName]bool)
	succeededTools := make(map[ToolName]bool)

	for _, r := range results {
		if r.Result.Output.IsError {
			failedTools[r.Call.Name] = true
		} else {
			succeededTools[r.Call.Name] = true
		}
	}

	for name := range failedTools {
		t.Counts[name]++
	}
	for name := range succeededTools {
		if !failedTools[name] {
			delete(t.Counts, name)
		}
	}
}

// LimitReached returns true if any tool has hit the error limit.
func (t *ToolErrorTracker) LimitReached() bool {
	for _, count := range t.Counts {
		if count >= t.Limit {
			return true
		}
	}
	return false
}

// RemainingAttempts returns the number of remaining attempts for a tool.
func (t *ToolErrorTracker) RemainingAttempts(name ToolName) int {
	count, ok := t.Counts[name]
	if !ok {
		return t.Limit
	}
	remaining := t.Limit - count
	if remaining < 0 {
		return 0
	}
	return remaining
}

// ToolCallRecord pairs a tool call with its result.
type ToolCallRecord struct {
	Call   ToolCallFull
	Result ToolResult
}
