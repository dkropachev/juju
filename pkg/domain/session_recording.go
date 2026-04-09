package domain

import (
	"encoding/json"
	"time"
)

// SessionEventType identifies the kind of event in a session recording.
type SessionEventType string

const (
	// Initialization events
	EventSessionStart    SessionEventType = "session_start"
	EventSystemPrompt    SessionEventType = "system_prompt"
	EventToolDefinitions SessionEventType = "tool_definitions"
	EventContextConfig   SessionEventType = "context_config"

	// User events
	EventUserMessage SessionEventType = "user_message"

	// LLM events
	EventLLMRequestStart SessionEventType = "llm_request_start"
	EventLLMResponseDone SessionEventType = "llm_response_done"

	// Tool events
	EventToolCallStart SessionEventType = "tool_call_start"
	EventToolCallEnd   SessionEventType = "tool_call_end"

	// Control events
	EventRetryAttempt    SessionEventType = "retry_attempt"
	EventFallbackAttempt SessionEventType = "fallback_attempt"
	EventInterrupt       SessionEventType = "interrupt"
	EventTurnComplete    SessionEventType = "turn_complete"
	EventSessionEnd      SessionEventType = "session_end"
)

// SessionEvent is a single timestamped entry in the session recording.
// Each event is a self-contained record that can be replayed or analyzed.
type SessionEvent struct {
	Sequence  int              `json:"seq"`
	Timestamp time.Time        `json:"ts"`
	Type      SessionEventType `json:"type"`
	Data      json.RawMessage  `json:"data"`
}

// --- Event data payloads ---

// GitInfo holds the git repository state at session start.
type GitInfo struct {
	Branch     string `json:"branch"`
	CommitHash string `json:"commit_hash"`
	CommitMsg  string `json:"commit_msg,omitempty"`
	Dirty      bool   `json:"dirty"`
	RemoteURL  string `json:"remote_url,omitempty"`
}

// SessionStartData records the beginning of a session.
type SessionStartData struct {
	ConversationID ConversationID `json:"conversation_id"`
	AgentID        string         `json:"agent_id"`
	Model          string         `json:"model"`
	ProviderURL    string         `json:"provider_url"`
	CWD            string         `json:"cwd"`
	Git            *GitInfo       `json:"git,omitempty"`
}

// SystemPromptData records a system prompt being added.
type SystemPromptData struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// ToolDefinitionsData records the tools made available to the model.
type ToolDefinitionsData struct {
	Tools []ToolDefinition `json:"tools"`
}

// ContextConfigData records LLM configuration parameters.
type ContextConfigData struct {
	Temperature *float32         `json:"temperature,omitempty"`
	MaxTokens   *int             `json:"max_tokens,omitempty"`
	TopP        *float32         `json:"top_p,omitempty"`
	TopK        *int             `json:"top_k,omitempty"`
	Reasoning   *ReasoningConfig `json:"reasoning,omitempty"`
}

// SessionUserMessageData records a user message.
type SessionUserMessageData struct {
	RawInput string `json:"raw_input"`
	Rendered string `json:"rendered"`
}

// LLMRequestStartData records the start of an LLM request.
type LLMRequestStartData struct {
	Turn         int `json:"turn"`
	MessageCount int `json:"message_count"`
}

// LLMResponseDoneData records a completed LLM response.
type LLMResponseDoneData struct {
	Content      string            `json:"content"`
	ToolCalls    []ToolCallFull    `json:"tool_calls,omitempty"`
	Reasoning    []ReasoningDetail `json:"reasoning,omitempty"`
	Usage        *Usage            `json:"usage,omitempty"`
	FinishReason *FinishReason     `json:"finish_reason,omitempty"`
}

// ToolCallStartData records the start of a tool execution.
type ToolCallStartData struct {
	ToolCall ToolCallFull `json:"tool_call"`
}

// ToolCallEndData records the result of a tool execution.
type ToolCallEndData struct {
	ToolCall ToolCallFull  `json:"tool_call"`
	Result   ToolResult    `json:"result"`
	Duration time.Duration `json:"duration_ns"`
}

// RetryAttemptData records a retry attempt.
type RetryAttemptData struct {
	Cause    string `json:"cause"`
	Attempt  int    `json:"attempt"`
	Duration string `json:"duration"`
}

// FallbackAttemptData records an explicit AI fallback attempt.
type FallbackAttemptData struct {
	Layer    FallbackLayer   `json:"layer"`
	Trigger  FallbackTrigger `json:"trigger"`
	Attempt  int             `json:"attempt"`
	ToolName ToolName        `json:"tool_name,omitempty"`
	Outcome  FallbackOutcome `json:"outcome"`
	Summary  string          `json:"summary,omitempty"`
	Details  json.RawMessage `json:"details,omitempty"`
}

// InterruptData records a forced stop.
type InterruptData struct {
	Reason string `json:"reason"`
}

// TurnCompleteData records the end of an orchestrator turn.
type TurnCompleteData struct {
	Turn       int  `json:"turn"`
	IsComplete bool `json:"is_complete"`
	ToolCalls  int  `json:"tool_calls"`
	ToolErrors int  `json:"tool_errors"`
}

// SessionEndData records the end of a session.
type SessionEndData struct {
	TotalTurns   int    `json:"total_turns"`
	TotalUsage   *Usage `json:"total_usage,omitempty"`
	FinishReason string `json:"finish_reason"`
}

// SessionRecording is the complete recording of a session.
type SessionRecording struct {
	Version        int            `json:"version"`
	ConversationID ConversationID `json:"conversation_id"`
	CreatedAt      time.Time      `json:"created_at"`
	Events         []SessionEvent `json:"events"`
	observer       func(SessionEvent)
}

// NewSessionRecording creates a new empty session recording.
func NewSessionRecording(convID ConversationID) *SessionRecording {
	return &SessionRecording{
		Version:        1,
		ConversationID: convID,
		CreatedAt:      time.Now(),
		Events:         make([]SessionEvent, 0, 128),
	}
}

// Append adds an event to the recording with automatic sequencing and timestamping.
// If a SecretStore is set on the recording, the serialized event data is masked.
func (r *SessionRecording) Append(eventType SessionEventType, data interface{}, secrets *SecretStore) {
	raw, _ := json.Marshal(data)
	if secrets != nil && secrets.Count() > 0 {
		raw = json.RawMessage(secrets.Mask(string(raw)))
	}
	event := SessionEvent{
		Sequence:  len(r.Events),
		Timestamp: time.Now(),
		Type:      eventType,
		Data:      raw,
	}
	r.Events = append(r.Events, event)
	if r.observer != nil {
		r.observer(event)
	}
}

// HasUserMessages returns true if the recording contains at least one user message event.
func (r *SessionRecording) HasUserMessages() bool {
	for _, e := range r.Events {
		if e.Type == EventUserMessage {
			return true
		}
	}
	return false
}

// SessionRecorder provides a high-level API for recording session events.
type SessionRecorder struct {
	recording *SessionRecording
	secrets   *SecretStore
}

// NewSessionRecorder creates a new recorder for the given conversation.
func NewSessionRecorder(convID ConversationID, secrets *SecretStore) *SessionRecorder {
	return &SessionRecorder{
		recording: NewSessionRecording(convID),
		secrets:   secrets,
	}
}

// Recording returns the underlying session recording.
func (r *SessionRecorder) Recording() *SessionRecording {
	return r.recording
}

func (r *SessionRecorder) SetObserver(observer func(SessionEvent)) {
	if r == nil || r.recording == nil {
		return
	}
	r.recording.observer = observer
}

// Snapshot returns a deep copy of the current recording without modifying it.
func (r *SessionRecorder) Snapshot() *SessionRecording {
	if r == nil || r.recording == nil {
		return nil
	}
	return r.recording.Clone()
}

// Len returns the number of currently recorded events.
func (r *SessionRecorder) Len() int {
	if r == nil || r.recording == nil {
		return 0
	}
	return len(r.recording.Events)
}

// Truncate discards recorded events after the given length.
func (r *SessionRecorder) Truncate(n int) {
	if r == nil || r.recording == nil {
		return
	}
	if n < 0 {
		n = 0
	}
	if n > len(r.recording.Events) {
		return
	}
	r.recording.Events = r.recording.Events[:n]
}

// RecordSessionStart records the beginning of a session.
func (r *SessionRecorder) RecordSessionStart(agentID, model, providerURL, cwd string, git *GitInfo) {
	r.recording.Append(EventSessionStart, SessionStartData{
		ConversationID: r.recording.ConversationID,
		AgentID:        agentID,
		Model:          model,
		ProviderURL:    providerURL,
		CWD:            cwd,
		Git:            git,
	}, r.secrets)
}

// RecordSystemPrompt records a system prompt.
func (r *SessionRecorder) RecordSystemPrompt(role Role, content string) {
	r.recording.Append(EventSystemPrompt, SystemPromptData{
		Role:    role,
		Content: content,
	}, r.secrets)
}

// RecordToolDefinitions records tool availability.
func (r *SessionRecorder) RecordToolDefinitions(tools []ToolDefinition) {
	r.recording.Append(EventToolDefinitions, ToolDefinitionsData{
		Tools: tools,
	}, r.secrets)
}

// RecordContextConfig records LLM configuration.
func (r *SessionRecorder) RecordContextConfig(temp *float32, maxTokens *int, topP *float32, topK *int, reasoning *ReasoningConfig) {
	r.recording.Append(EventContextConfig, ContextConfigData{
		Temperature: temp,
		MaxTokens:   maxTokens,
		TopP:        topP,
		TopK:        topK,
		Reasoning:   reasoning,
	}, r.secrets)
}

// RecordUserMessage records a user message (raw + rendered).
func (r *SessionRecorder) RecordUserMessage(rawInput, rendered string) {
	r.recording.Append(EventUserMessage, SessionUserMessageData{
		RawInput: rawInput,
		Rendered: rendered,
	}, r.secrets)
}

// RecordLLMRequestStart records the start of an LLM call.
func (r *SessionRecorder) RecordLLMRequestStart(turn, messageCount int) {
	r.recording.Append(EventLLMRequestStart, LLMRequestStartData{
		Turn:         turn,
		MessageCount: messageCount,
	}, r.secrets)
}

// RecordLLMResponseDone records a completed LLM response.
func (r *SessionRecorder) RecordLLMResponseDone(content string, toolCalls []ToolCallFull, reasoning []ReasoningDetail, usage *Usage, finishReason *FinishReason) {
	r.recording.Append(EventLLMResponseDone, LLMResponseDoneData{
		Content:      content,
		ToolCalls:    toolCalls,
		Reasoning:    reasoning,
		Usage:        usage,
		FinishReason: finishReason,
	}, r.secrets)
}

// RecordToolCallStart records the start of a tool execution.
func (r *SessionRecorder) RecordToolCallStart(tc ToolCallFull) {
	r.recording.Append(EventToolCallStart, ToolCallStartData{
		ToolCall: tc,
	}, r.secrets)
}

// RecordToolCallEnd records the result of a tool execution.
func (r *SessionRecorder) RecordToolCallEnd(tc ToolCallFull, result ToolResult, duration time.Duration) {
	r.recording.Append(EventToolCallEnd, ToolCallEndData{
		ToolCall: tc,
		Result:   result,
		Duration: duration,
	}, r.secrets)
}

// RecordRetryAttempt records a retry attempt.
func (r *SessionRecorder) RecordRetryAttempt(cause string, attempt int, duration string) {
	r.recording.Append(EventRetryAttempt, RetryAttemptData{
		Cause:    cause,
		Attempt:  attempt,
		Duration: duration,
	}, r.secrets)
}

// RecordFallbackAttempt records an explicit fallback escalation attempt.
func (r *SessionRecorder) RecordFallbackAttempt(attempt FallbackAttempt) {
	r.recording.Append(EventFallbackAttempt, FallbackAttemptData{
		Layer:    attempt.Layer,
		Trigger:  attempt.Trigger,
		Attempt:  attempt.Attempt,
		ToolName: attempt.ToolName,
		Outcome:  attempt.Outcome,
		Summary:  attempt.Summary,
		Details:  attempt.Details,
	}, r.secrets)
}

// RecordInterrupt records a forced stop.
func (r *SessionRecorder) RecordInterrupt(reason string) {
	r.recording.Append(EventInterrupt, InterruptData{
		Reason: reason,
	}, r.secrets)
}

// RecordTurnComplete records the end of an orchestrator turn.
func (r *SessionRecorder) RecordTurnComplete(turn int, isComplete bool, toolCalls, toolErrors int) {
	r.recording.Append(EventTurnComplete, TurnCompleteData{
		Turn:       turn,
		IsComplete: isComplete,
		ToolCalls:  toolCalls,
		ToolErrors: toolErrors,
	}, r.secrets)
}

// RecordSessionEnd records the end of a session.
func (r *SessionRecorder) RecordSessionEnd(totalTurns int, usage *Usage, finishReason string) {
	r.recording.Append(EventSessionEnd, SessionEndData{
		TotalTurns:   totalTurns,
		TotalUsage:   usage,
		FinishReason: finishReason,
	}, r.secrets)
}

// Finish records the session end and returns the complete recording.
func (r *SessionRecorder) Finish() *SessionRecording {
	// Only add session_end if not already present
	if len(r.recording.Events) == 0 || r.recording.Events[len(r.recording.Events)-1].Type != EventSessionEnd {
		r.RecordSessionEnd(0, nil, "finished")
	}
	return r.recording
}

// Clone returns a deep copy of the recording and all event payloads.
func (r *SessionRecording) Clone() *SessionRecording {
	if r == nil {
		return nil
	}
	clone := &SessionRecording{
		Version:        r.Version,
		ConversationID: r.ConversationID,
		CreatedAt:      r.CreatedAt,
		Events:         make([]SessionEvent, len(r.Events)),
	}
	for i, event := range r.Events {
		data := make(json.RawMessage, len(event.Data))
		copy(data, event.Data)
		clone.Events[i] = SessionEvent{
			Sequence:  event.Sequence,
			Timestamp: event.Timestamp,
			Type:      event.Type,
			Data:      data,
		}
	}
	return clone
}
