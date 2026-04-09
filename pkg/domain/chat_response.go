package domain

// ChatResponse represents a streaming response from the orchestrator to the UI.
type ChatResponse struct {
	// TaskMessage carries content text from the LLM.
	TaskMessage *TaskMessageResponse `json:"task_message,omitempty"`
	// TaskReasoning carries reasoning/thinking text.
	TaskReasoning *ReasoningDetail `json:"task_reasoning,omitempty"`
	// TaskComplete signals the task has finished.
	TaskComplete bool `json:"task_complete,omitempty"`
	// ToolCallStart signals a tool execution is beginning.
	ToolCallStart *ToolCallStartResponse `json:"tool_call_start,omitempty"`
	// ToolCallEnd signals a tool execution has finished.
	ToolCallEnd *ToolCallEndResponse `json:"tool_call_end,omitempty"`
	// RetryAttempt signals an API retry.
	RetryAttempt *RetryAttemptResponse `json:"retry_attempt,omitempty"`
	// FallbackAttempt signals an explicit AI fallback escalation.
	FallbackAttempt *FallbackAttemptResponse `json:"fallback_attempt,omitempty"`
	// Interrupt signals a forced stop.
	Interrupt *InterruptResponse `json:"interrupt,omitempty"`
}

// TaskMessageResponse carries content from the LLM.
type TaskMessageResponse struct {
	Content      string        `json:"content"`
	FinishReason *FinishReason `json:"finish_reason,omitempty"`
	Usage        *Usage        `json:"usage,omitempty"`
}

// ToolCallStartResponse signals the start of a tool call.
type ToolCallStartResponse struct {
	ToolCall ToolCallFull `json:"tool_call"`
}

// ToolCallEndResponse signals the end of a tool call.
type ToolCallEndResponse struct {
	Result ToolResult `json:"result"`
}

// RetryAttemptResponse signals an API retry attempt.
type RetryAttemptResponse struct {
	Cause    string `json:"cause"`
	Duration string `json:"duration"`
	Attempt  int    `json:"attempt"`
}

// FallbackAttemptResponse signals an explicit fallback escalation attempt.
type FallbackAttemptResponse struct {
	Attempt FallbackAttempt `json:"attempt"`
}

// InterruptResponse signals a forced stop.
type InterruptResponse struct {
	Reason string `json:"reason"`
}

// InterruptReasonMaxToolFailure is the reason when too many tool failures occur.
const InterruptReasonMaxToolFailure = "max_tool_failure_per_turn_limit_reached"

// InterruptReasonMaxRequests is the reason when too many requests occur.
const InterruptReasonMaxRequests = "max_request_per_turn_limit_reached"
