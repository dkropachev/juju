package domain

import (
	"encoding/json"
	"testing"
	"time"
)

func intPtrR(v int) *int { return &v }

func mkTokenCount(n int) TokenCount {
	return TokenCount{Actual: intPtrR(n)}
}

func TestRestoreSessionEmpty(t *testing.T) {
	convID := NewConversationID()
	rec := NewSessionRecording(convID)

	restored, err := RestoreSession(rec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if restored.ConversationID != convID {
		t.Errorf("conversation ID mismatch: got %v, want %v", restored.ConversationID, convID)
	}
	if restored.MessageCount != 0 {
		t.Errorf("expected 0 messages, got %d", restored.MessageCount)
	}
	if restored.Context == nil {
		t.Fatal("expected non-nil context")
	}
	if len(restored.Context.Messages) != 0 {
		t.Errorf("expected 0 context messages, got %d", len(restored.Context.Messages))
	}
}

func TestRestoreSessionWithSystemPrompt(t *testing.T) {
	convID := NewConversationID()
	rec := NewSessionRecording(convID)

	appendRawEvent(rec, EventSystemPrompt, SystemPromptData{
		Role:    RoleSystem,
		Content: "You are a helpful assistant.",
	})

	restored, err := RestoreSession(rec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(restored.Context.Messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(restored.Context.Messages))
	}
	msg := restored.Context.Messages[0]
	if msg.Text == nil {
		t.Fatal("expected text message")
	}
	if msg.Text.Role != RoleSystem {
		t.Errorf("expected system role, got %s", msg.Text.Role)
	}
	if msg.Text.Content != "You are a helpful assistant." {
		t.Errorf("unexpected content: %s", msg.Text.Content)
	}
}

func TestRestoreSessionFullConversation(t *testing.T) {
	convID := NewConversationID()
	rec := NewSessionRecording(convID)

	appendRawEvent(rec, EventSessionStart, SessionStartData{
		ConversationID: convID,
		AgentID:        "FORGE",
		Model:          "test-model",
		ProviderURL:    "https://api.test.com",
		CWD:            "/tmp/test",
	})

	appendRawEvent(rec, EventSystemPrompt, SystemPromptData{
		Role:    RoleSystem,
		Content: "System prompt",
	})

	appendRawEvent(rec, EventToolDefinitions, ToolDefinitionsData{
		Tools: []ToolDefinition{
			{Name: "read", Description: "Read files"},
			{Name: "write", Description: "Write files"},
		},
	})

	temp := float32(0.7)
	maxTok := 4000
	appendRawEvent(rec, EventContextConfig, ContextConfigData{
		Temperature: &temp,
		MaxTokens:   &maxTok,
	})

	appendRawEvent(rec, EventUserMessage, SessionUserMessageData{
		RawInput: "Hello!",
		Rendered: "<task>Hello!</task>\n<system_date>2026-04-02</system_date>",
	})

	appendRawEvent(rec, EventLLMResponseDone, LLMResponseDoneData{
		Content: "Hi there! How can I help?",
		Usage: &Usage{
			PromptTokens:     mkTokenCount(100),
			CompletionTokens: mkTokenCount(50),
			TotalTokens:      mkTokenCount(150),
		},
	})

	appendRawEvent(rec, EventUserMessage, SessionUserMessageData{
		RawInput: "Read file.txt",
		Rendered: "<feedback>Read file.txt</feedback>\n<system_date>2026-04-02</system_date>",
	})

	callID := "call_123"
	appendRawEvent(rec, EventLLMResponseDone, LLMResponseDoneData{
		Content: "I'll read that file.",
		ToolCalls: []ToolCallFull{
			{CallID: &callID, Name: "read", Arguments: json.RawMessage(`{"file_path": "file.txt"}`)},
		},
		Usage: &Usage{
			PromptTokens:     mkTokenCount(200),
			CompletionTokens: mkTokenCount(80),
			TotalTokens:      mkTokenCount(280),
		},
	})

	text := "file contents here"
	appendRawEvent(rec, EventToolCallEnd, ToolCallEndData{
		ToolCall: ToolCallFull{CallID: &callID, Name: "read", Arguments: json.RawMessage(`{"file_path": "file.txt"}`)},
		Result: ToolResult{
			CallID: &callID,
			Output: ToolOutput{Values: []ToolValue{{Text: &text}}},
		},
		Duration: 50 * time.Millisecond,
	})

	appendRawEvent(rec, EventLLMResponseDone, LLMResponseDoneData{
		Content: "The file contains: file contents here",
		Usage: &Usage{
			PromptTokens:     mkTokenCount(300),
			CompletionTokens: mkTokenCount(100),
			TotalTokens:      mkTokenCount(400),
		},
	})

	restored, err := RestoreSession(rec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if restored.AgentID != "FORGE" {
		t.Errorf("agent ID: got %s, want FORGE", restored.AgentID)
	}
	if restored.Model != "test-model" {
		t.Errorf("model: got %s, want test-model", restored.Model)
	}
	if restored.ProviderURL != "https://api.test.com" {
		t.Errorf("provider URL: got %s, want https://api.test.com", restored.ProviderURL)
	}
	if restored.CWD != "/tmp/test" {
		t.Errorf("CWD: got %s, want /tmp/test", restored.CWD)
	}

	if restored.MessageCount != 2 {
		t.Errorf("message count: got %d, want 2", restored.MessageCount)
	}

	if restored.TotalUsage == 0 {
		t.Error("expected non-zero total usage")
	}

	if restored.Context.Temperature == nil || *restored.Context.Temperature != 0.7 {
		t.Errorf("temperature: got %v, want 0.7", restored.Context.Temperature)
	}
	if restored.Context.MaxTokens == nil || *restored.Context.MaxTokens != 4000 {
		t.Errorf("max tokens: got %v, want 4000", restored.Context.MaxTokens)
	}

	// system, user1, assistant1, user2, assistant2(with tool calls), tool_result, assistant3 = 7
	expectedMessages := 7
	if len(restored.Context.Messages) != expectedMessages {
		t.Errorf("context messages: got %d, want %d", len(restored.Context.Messages), expectedMessages)
		for i, msg := range restored.Context.Messages {
			if msg.Text != nil {
				t.Logf("  [%d] Text role=%s content=%q", i, msg.Text.Role, truncateStr(msg.Text.Content, 40))
			} else if msg.Tool != nil {
				t.Logf("  [%d] Tool callID=%v", i, msg.Tool.CallID)
			}
		}
	}

	if len(restored.Context.Tools) != 2 {
		t.Errorf("tool definitions: got %d, want 2", len(restored.Context.Tools))
	}

	if restored.Context.ConversationID == nil || *restored.Context.ConversationID != convID {
		t.Error("conversation ID not set on context")
	}
}

func TestRestoreSessionPreservesToolResults(t *testing.T) {
	convID := NewConversationID()
	rec := NewSessionRecording(convID)

	appendRawEvent(rec, EventUserMessage, SessionUserMessageData{
		RawInput: "test",
		Rendered: "test",
	})

	callID := "tool_1"
	appendRawEvent(rec, EventLLMResponseDone, LLMResponseDoneData{
		Content:   "Calling tool...",
		ToolCalls: []ToolCallFull{{CallID: &callID, Name: "read", Arguments: json.RawMessage(`{}`)}},
	})

	text := "result data"
	appendRawEvent(rec, EventToolCallEnd, ToolCallEndData{
		Result: ToolResult{
			CallID: &callID,
			Output: ToolOutput{Values: []ToolValue{{Text: &text}}},
		},
	})

	appendRawEvent(rec, EventLLMResponseDone, LLMResponseDoneData{
		Content: "Done!",
	})

	restored, err := RestoreSession(rec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	foundToolResult := false
	for _, msg := range restored.Context.Messages {
		if msg.Tool != nil {
			foundToolResult = true
			if msg.Tool.CallID == nil || *msg.Tool.CallID != callID {
				t.Errorf("tool call ID mismatch: got %v, want %s", msg.Tool.CallID, callID)
			}
		}
	}
	if !foundToolResult {
		t.Error("tool result not found in restored messages")
	}
}

func TestRestoreSessionRoundtripWithStore(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSessionStore(dir)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	convID := NewConversationID()
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordSessionStart("FORGE", "test-model", "https://api.test.com", "/tmp", nil)
	recorder.RecordSystemPrompt(RoleSystem, "Be helpful")
	recorder.RecordUserMessage("Hello", "<task>Hello</task>\n<system_date>2026-04-02</system_date>")
	recorder.RecordLLMResponseDone("Hi!", nil, nil, &Usage{
		PromptTokens:     mkTokenCount(50),
		CompletionTokens: mkTokenCount(20),
		TotalTokens:      mkTokenCount(70),
	}, nil)
	recorder.RecordUserMessage("Bye", "<feedback>Bye</feedback>\n<system_date>2026-04-02</system_date>")
	recorder.RecordLLMResponseDone("Goodbye!", nil, nil, nil, nil)

	if err := store.Save(recorder.Finish()); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := store.Load(convID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	restored, err := RestoreSession(loaded)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}

	if restored.ConversationID != convID {
		t.Error("conversation ID mismatch")
	}
	if restored.AgentID != "FORGE" {
		t.Errorf("agent ID: got %s, want FORGE", restored.AgentID)
	}
	if restored.MessageCount != 2 {
		t.Errorf("message count: got %d, want 2", restored.MessageCount)
	}

	// system, user1, assistant1, user2, assistant2 = 5
	if len(restored.Context.Messages) != 5 {
		t.Errorf("context messages: got %d, want 5", len(restored.Context.Messages))
	}
}

// Helper to append raw events to a recording
func appendRawEvent(rec *SessionRecording, eventType SessionEventType, data interface{}) {
	raw, _ := json.Marshal(data)
	rec.Events = append(rec.Events, SessionEvent{
		Sequence:  len(rec.Events),
		Timestamp: time.Now(),
		Type:      eventType,
		Data:      raw,
	})
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
