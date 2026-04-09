package domain

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNewSessionRecorder(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	if recorder == nil {
		t.Fatal("expected non-nil recorder")
	}
	if recorder.Recording().ConversationID != convID {
		t.Errorf("expected conversation ID %v, got %v", convID, recorder.Recording().ConversationID)
	}
	if recorder.Recording().Version != 1 {
		t.Errorf("expected version 1, got %d", recorder.Recording().Version)
	}
	if len(recorder.Recording().Events) != 0 {
		t.Errorf("expected 0 events, got %d", len(recorder.Recording().Events))
	}
}

func TestRecordSessionStart(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp/test", nil)

	events := recorder.Recording().Events
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Type != EventSessionStart {
		t.Errorf("expected event type %s, got %s", EventSessionStart, events[0].Type)
	}
	if events[0].Sequence != 0 {
		t.Errorf("expected sequence 0, got %d", events[0].Sequence)
	}

	var data SessionStartData
	if err := json.Unmarshal(events[0].Data, &data); err != nil {
		t.Fatalf("failed to unmarshal event data: %v", err)
	}
	if data.AgentID != "FORGE" {
		t.Errorf("expected agent ID FORGE, got %s", data.AgentID)
	}
	if data.Model != "claude-sonnet-4.5" {
		t.Errorf("expected model claude-sonnet-4.5, got %s", data.Model)
	}
}

func TestRecordUserMessage(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordUserMessage("read foo.txt", "Please read the file foo.txt")

	events := recorder.Recording().Events
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	var data SessionUserMessageData
	if err := json.Unmarshal(events[0].Data, &data); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if data.RawInput != "read foo.txt" {
		t.Errorf("expected raw input 'read foo.txt', got '%s'", data.RawInput)
	}
	if data.Rendered != "Please read the file foo.txt" {
		t.Errorf("expected rendered 'Please read the file foo.txt', got '%s'", data.Rendered)
	}
}

func TestRecordLLMResponseDone(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	callID := "call_1"
	toolCalls := []ToolCallFull{
		{CallID: &callID, Name: "read", Arguments: json.RawMessage(`{"file_path": "/tmp/test.txt"}`)},
	}
	usage := &Usage{PromptTokens: NewActualTokenCount(100), CompletionTokens: NewActualTokenCount(50)}
	fr := FinishReasonToolCalls
	recorder.RecordLLMResponseDone("I'll read the file.", toolCalls, nil, usage, &fr)

	events := recorder.Recording().Events
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	var data LLMResponseDoneData
	if err := json.Unmarshal(events[0].Data, &data); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if data.Content != "I'll read the file." {
		t.Errorf("expected content 'I'll read the file.', got '%s'", data.Content)
	}
	if len(data.ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(data.ToolCalls))
	}
	if data.ToolCalls[0].Name != "read" {
		t.Errorf("expected tool call name 'read', got '%s'", data.ToolCalls[0].Name)
	}
	if data.Usage.PromptTokens.Value() != 100 {
		t.Errorf("expected 100 prompt tokens, got %d", data.Usage.PromptTokens.Value())
	}
}

func TestRecordToolCallRoundtrip(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	callID := "call_123"
	tc := ToolCallFull{
		CallID:    &callID,
		Name:      "shell",
		Arguments: json.RawMessage(`{"command": "ls -la"}`),
	}
	result := ToolResult{
		CallID: &callID,
		Name:   "shell",
		Output: NewTextToolOutput("file1.txt\nfile2.txt"),
	}

	recorder.RecordToolCallStart(tc)
	recorder.RecordToolCallEnd(tc, result, 250*time.Millisecond)

	events := recorder.Recording().Events
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}

	// Check start event
	if events[0].Type != EventToolCallStart {
		t.Errorf("expected event type %s, got %s", EventToolCallStart, events[0].Type)
	}
	var startData ToolCallStartData
	if err := json.Unmarshal(events[0].Data, &startData); err != nil {
		t.Fatalf("failed to unmarshal start: %v", err)
	}
	if startData.ToolCall.Name != "shell" {
		t.Errorf("expected tool name 'shell', got '%s'", startData.ToolCall.Name)
	}

	// Check end event
	if events[1].Type != EventToolCallEnd {
		t.Errorf("expected event type %s, got %s", EventToolCallEnd, events[1].Type)
	}
	var endData ToolCallEndData
	if err := json.Unmarshal(events[1].Data, &endData); err != nil {
		t.Fatalf("failed to unmarshal end: %v", err)
	}
	if *endData.Result.Output.Values[0].Text != "file1.txt\nfile2.txt" {
		t.Errorf("expected result content 'file1.txt\\nfile2.txt', got '%s'", *endData.Result.Output.Values[0].Text)
	}
	if endData.Duration != 250*time.Millisecond {
		t.Errorf("expected duration 250ms, got %v", endData.Duration)
	}
}

func TestSessionRecorderObserverReceivesEvents(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	var seen []SessionEvent
	recorder.SetObserver(func(event SessionEvent) {
		seen = append(seen, event)
	})

	recorder.RecordUserMessage("raw", "rendered")
	recorder.RecordLLMRequestStart(1, 1)

	if len(seen) != 2 {
		t.Fatalf("expected 2 observed events, got %d", len(seen))
	}
	if seen[0].Type != EventUserMessage {
		t.Fatalf("expected first event %s, got %s", EventUserMessage, seen[0].Type)
	}
	if seen[1].Type != EventLLMRequestStart {
		t.Fatalf("expected second event %s, got %s", EventLLMRequestStart, seen[1].Type)
	}
}

func TestRecordFullSession(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	// 1. Session start
	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp/project", nil)

	// 2. System prompt
	recorder.RecordSystemPrompt(RoleSystem, "You are a helpful assistant.")

	// 3. Tool definitions
	recorder.RecordToolDefinitions([]ToolDefinition{
		{Name: "read", Description: "Read files"},
		{Name: "write", Description: "Write files"},
	})

	// 4. Context config
	temp := float32(0.7)
	maxTokens := 4096
	recorder.RecordContextConfig(&temp, &maxTokens, nil, nil, nil)

	// 5. User message
	recorder.RecordUserMessage("read main.go", "Please read the file main.go and explain it")

	// 6. LLM request
	recorder.RecordLLMRequestStart(1, 3)

	// 7. LLM response with tool call
	callID := "call_001"
	toolCalls := []ToolCallFull{
		{CallID: &callID, Name: "read", Arguments: json.RawMessage(`{"file_path": "main.go"}`)},
	}
	fr := FinishReasonToolCalls
	recorder.RecordLLMResponseDone("Let me read that file.", toolCalls, nil,
		&Usage{PromptTokens: NewActualTokenCount(200), CompletionTokens: NewActualTokenCount(30)}, &fr)

	// 8. Tool execution
	tc := toolCalls[0]
	recorder.RecordToolCallStart(tc)
	result := ToolResult{
		CallID: &callID,
		Name:   "read",
		Output: NewTextToolOutput("package main\n\nfunc main() {}"),
	}
	recorder.RecordToolCallEnd(tc, result, 50*time.Millisecond)

	// 9. Turn complete
	recorder.RecordTurnComplete(1, false, 1, 0)

	// 10. Second LLM request (after tool result)
	recorder.RecordLLMRequestStart(2, 5)

	// 11. LLM final response
	fr2 := FinishReasonStop
	recorder.RecordLLMResponseDone("This is a simple Go program.", nil, nil,
		&Usage{PromptTokens: NewActualTokenCount(350), CompletionTokens: NewActualTokenCount(80)}, &fr2)

	// 12. Turn complete
	recorder.RecordTurnComplete(2, true, 0, 0)

	// 13. Session end
	recorder.RecordSessionEnd(2, &Usage{PromptTokens: NewActualTokenCount(550), CompletionTokens: NewActualTokenCount(110)}, "completed")

	// Verify the complete recording
	recording := recorder.Recording()

	// We recorded 14 explicit events above (1-13 in comments, but that's actually 14 distinct calls)
	if len(recording.Events) != 14 {
		// Debug: print all event types
		for i, e := range recording.Events {
			t.Logf("event %d: type=%s", i, e.Type)
		}
		t.Fatalf("expected 14 events, got %d", len(recording.Events))
	}

	// Verify event order and types
	expectedTypes := []SessionEventType{
		EventSessionStart,
		EventSystemPrompt,
		EventToolDefinitions,
		EventContextConfig,
		EventUserMessage,
		EventLLMRequestStart,
		EventLLMResponseDone,
		EventToolCallStart,
		EventToolCallEnd,
		EventTurnComplete,
		EventLLMRequestStart,
		EventLLMResponseDone,
		EventTurnComplete,
		EventSessionEnd,
	}

	for i, expected := range expectedTypes {
		if recording.Events[i].Type != expected {
			t.Errorf("event %d: expected type %s, got %s", i, expected, recording.Events[i].Type)
		}
		if recording.Events[i].Sequence != i {
			t.Errorf("event %d: expected sequence %d, got %d", i, i, recording.Events[i].Sequence)
		}
	}

	// Verify timestamps are monotonically increasing
	for i := 1; i < len(recording.Events); i++ {
		if recording.Events[i].Timestamp.Before(recording.Events[i-1].Timestamp) {
			t.Errorf("event %d timestamp %v is before event %d timestamp %v",
				i, recording.Events[i].Timestamp, i-1, recording.Events[i-1].Timestamp)
		}
	}
}

func TestRecordingJSONRoundtrip(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)
	recorder.RecordUserMessage("hello", "hello")
	fr := FinishReasonStop
	recorder.RecordLLMResponseDone("Hi!", nil, nil,
		&Usage{PromptTokens: NewActualTokenCount(10), CompletionTokens: NewActualTokenCount(5)}, &fr)
	recorder.RecordSessionEnd(1, &Usage{PromptTokens: NewActualTokenCount(10), CompletionTokens: NewActualTokenCount(5)}, "completed")

	recording := recorder.Recording()

	// Marshal to JSON
	data, err := json.MarshalIndent(recording, "", "  ")
	if err != nil {
		t.Fatalf("failed to marshal recording: %v", err)
	}

	// Unmarshal back
	var restored SessionRecording
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("failed to unmarshal recording: %v", err)
	}

	// Verify
	if restored.Version != recording.Version {
		t.Errorf("version mismatch: expected %d, got %d", recording.Version, restored.Version)
	}
	if restored.ConversationID != recording.ConversationID {
		t.Errorf("conversation ID mismatch")
	}
	if len(restored.Events) != len(recording.Events) {
		t.Fatalf("event count mismatch: expected %d, got %d", len(recording.Events), len(restored.Events))
	}

	// Verify we can decode individual events from the restored recording
	var startData SessionStartData
	if err := json.Unmarshal(restored.Events[0].Data, &startData); err != nil {
		t.Fatalf("failed to decode start event: %v", err)
	}
	if startData.AgentID != "FORGE" {
		t.Errorf("expected agent ID FORGE, got %s", startData.AgentID)
	}

	var endData SessionEndData
	if err := json.Unmarshal(restored.Events[3].Data, &endData); err != nil {
		t.Fatalf("failed to decode end event: %v", err)
	}
	if endData.TotalTurns != 1 {
		t.Errorf("expected 1 total turn, got %d", endData.TotalTurns)
	}
}

func TestFinish(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)
	recorder.RecordUserMessage("test", "test")

	// Finish should add session_end automatically
	recording := recorder.Finish()

	lastEvent := recording.Events[len(recording.Events)-1]
	if lastEvent.Type != EventSessionEnd {
		t.Errorf("expected last event type %s, got %s", EventSessionEnd, lastEvent.Type)
	}

	// Calling Finish again should NOT add another session_end
	recording2 := recorder.Finish()
	if len(recording2.Events) != len(recording.Events) {
		t.Errorf("expected same event count after double Finish, got %d vs %d",
			len(recording.Events), len(recording2.Events))
	}
}

func TestRecordRetryAttempt(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordRetryAttempt("rate_limit", 1, "30s")
	recorder.RecordRetryAttempt("rate_limit", 2, "60s")

	events := recorder.Recording().Events
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}

	var data RetryAttemptData
	if err := json.Unmarshal(events[1].Data, &data); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if data.Attempt != 2 {
		t.Errorf("expected attempt 2, got %d", data.Attempt)
	}
	if data.Duration != "60s" {
		t.Errorf("expected duration '60s', got '%s'", data.Duration)
	}
}

func TestRecordInterrupt(t *testing.T) {
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordInterrupt("user_cancelled")

	events := recorder.Recording().Events
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	var data InterruptData
	if err := json.Unmarshal(events[0].Data, &data); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if data.Reason != "user_cancelled" {
		t.Errorf("expected reason 'user_cancelled', got '%s'", data.Reason)
	}
}

func TestHasUserMessagesEmpty(t *testing.T) {
	rec := NewSessionRecording(ConversationID(uuid.New()))
	if rec.HasUserMessages() {
		t.Error("empty recording should not have user messages")
	}
}

func TestHasUserMessagesOnlySystemEvents(t *testing.T) {
	rec := NewSessionRecording(ConversationID(uuid.New()))
	rec.Append(EventSessionStart, SessionStartData{AgentID: "FORGE"}, nil)
	rec.Append(EventSystemPrompt, SystemPromptData{Role: RoleSystem, Content: "You are helpful"}, nil)
	rec.Append(EventToolDefinitions, ToolDefinitionsData{}, nil)

	if rec.HasUserMessages() {
		t.Error("recording with only system events should not have user messages")
	}
}

func TestHasUserMessagesWithUserMessage(t *testing.T) {
	rec := NewSessionRecording(ConversationID(uuid.New()))
	rec.Append(EventSessionStart, SessionStartData{AgentID: "FORGE"}, nil)
	rec.Append(EventUserMessage, SessionUserMessageData{RawInput: "hello"}, nil)

	if !rec.HasUserMessages() {
		t.Error("recording with a user message should return true")
	}
}

func TestHasUserMessagesWithMultipleEvents(t *testing.T) {
	rec := NewSessionRecording(ConversationID(uuid.New()))
	rec.Append(EventSessionStart, SessionStartData{AgentID: "FORGE"}, nil)
	rec.Append(EventSystemPrompt, SystemPromptData{Role: RoleSystem, Content: "sys"}, nil)
	rec.Append(EventToolDefinitions, ToolDefinitionsData{}, nil)
	rec.Append(EventUserMessage, SessionUserMessageData{RawInput: "fix the bug"}, nil)
	rec.Append(EventLLMResponseDone, LLMResponseDoneData{Content: "Done"}, nil)
	rec.Append(EventSessionEnd, SessionEndData{TotalTurns: 1}, nil)

	if !rec.HasUserMessages() {
		t.Error("recording with user message among many events should return true")
	}
}
