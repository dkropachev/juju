package domain

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

func newTestStore(t *testing.T) *SessionStore {
	t.Helper()
	dir := t.TempDir()
	store, err := NewSessionStore(dir)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestSessionStoreNew(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSessionStore(dir)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer store.Close()

	if store == nil {
		t.Fatal("expected non-nil store")
	}

	// Verify database file exists
	dbPath := filepath.Join(dir, "sessions.db")
	if _, err := filepath.Glob(dbPath); err != nil {
		t.Fatalf("database file not found at %s", dbPath)
	}
}

func TestSessionStoreSaveAndLoad(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)
	recorder.RecordUserMessage("hello", "hello world")
	fr := FinishReasonStop
	recorder.RecordLLMResponseDone("Hi there!", nil, nil,
		&Usage{PromptTokens: NewActualTokenCount(10), CompletionTokens: NewActualTokenCount(5)}, &fr)
	recorder.RecordSessionEnd(1, &Usage{PromptTokens: NewActualTokenCount(10), CompletionTokens: NewActualTokenCount(5)}, "completed")

	recording := recorder.Recording()

	// Save
	if err := store.Save(recording); err != nil {
		t.Fatalf("failed to save: %v", err)
	}

	// Load
	loaded, err := store.Load(convID)
	if err != nil {
		t.Fatalf("failed to load: %v", err)
	}

	if loaded.Version != recording.Version {
		t.Errorf("version mismatch: expected %d, got %d", recording.Version, loaded.Version)
	}
	if loaded.ConversationID != recording.ConversationID {
		t.Errorf("conversation ID mismatch")
	}
	if len(loaded.Events) != len(recording.Events) {
		t.Fatalf("event count mismatch: expected %d, got %d", len(recording.Events), len(loaded.Events))
	}

	// Verify event types preserved
	for i := range recording.Events {
		if loaded.Events[i].Type != recording.Events[i].Type {
			t.Errorf("event %d: type mismatch: expected %s, got %s",
				i, recording.Events[i].Type, loaded.Events[i].Type)
		}
		if loaded.Events[i].Sequence != recording.Events[i].Sequence {
			t.Errorf("event %d: sequence mismatch: expected %d, got %d",
				i, recording.Events[i].Sequence, loaded.Events[i].Sequence)
		}
	}

	// Verify we can decode event data after round-trip
	var startData SessionStartData
	if err := json.Unmarshal(loaded.Events[0].Data, &startData); err != nil {
		t.Fatalf("failed to decode start event data: %v", err)
	}
	if startData.AgentID != "FORGE" {
		t.Errorf("expected agent ID FORGE, got %s", startData.AgentID)
	}
	if startData.Model != "claude-sonnet-4.5" {
		t.Errorf("expected model claude-sonnet-4.5, got %s", startData.Model)
	}
}

func TestSessionStoreLoadNonExistent(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	_, err := store.Load(convID)
	if err == nil {
		t.Fatal("expected error loading non-existent session")
	}
}

func TestSessionStoreList(t *testing.T) {
	store := newTestStore(t)

	// Save 3 sessions
	for i := 0; i < 3; i++ {
		convID := ConversationID(uuid.New())
		recorder := NewSessionRecorder(convID, nil)
		recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)
		recorder.RecordSessionEnd(0, nil, "completed")
		if err := store.Save(recorder.Recording()); err != nil {
			t.Fatalf("failed to save session %d: %v", i, err)
		}
	}

	// List sessions
	sessions, err := store.List()
	if err != nil {
		t.Fatalf("failed to list sessions: %v", err)
	}
	if len(sessions) != 3 {
		t.Errorf("expected 3 sessions, got %d", len(sessions))
	}
}

func TestSessionStoreOverwrite(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())

	// Save first version
	recorder1 := NewSessionRecorder(convID, nil)
	recorder1.RecordSessionStart("FORGE", "model-v1", "https://api.example.com", "/tmp", nil)
	recorder1.RecordSessionEnd(0, nil, "completed")
	if err := store.Save(recorder1.Recording()); err != nil {
		t.Fatalf("failed to save v1: %v", err)
	}

	// Save second version (overwrite)
	recorder2 := NewSessionRecorder(convID, nil)
	recorder2.RecordSessionStart("FORGE", "model-v2", "https://api.example.com", "/tmp", nil)
	recorder2.RecordUserMessage("extra", "extra message")
	recorder2.RecordSessionEnd(1, nil, "completed")
	if err := store.Save(recorder2.Recording()); err != nil {
		t.Fatalf("failed to save v2: %v", err)
	}

	// Load should get v2
	loaded, err := store.Load(convID)
	if err != nil {
		t.Fatalf("failed to load: %v", err)
	}
	if len(loaded.Events) != 3 { // start + user_message + end
		t.Errorf("expected 3 events (v2), got %d", len(loaded.Events))
	}

	var startData SessionStartData
	if err := json.Unmarshal(loaded.Events[0].Data, &startData); err != nil {
		t.Fatalf("failed to decode: %v", err)
	}
	if startData.Model != "model-v2" {
		t.Errorf("expected model-v2, got %s", startData.Model)
	}
}

func TestSessionStoreListSummaryIncludesFirstUserMsg(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)
	recorder.RecordUserMessage("fix the spinner bug", "fix the spinner bug")
	recorder.RecordSessionEnd(0, nil, "completed")
	if err := store.Save(recorder.Recording()); err != nil {
		t.Fatalf("failed to save: %v", err)
	}

	sessions, err := store.List()
	if err != nil {
		t.Fatalf("failed to list: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	if sessions[0].FirstUserMsg != "fix the spinner bug" {
		t.Errorf("expected first user msg 'fix the spinner bug', got '%s'", sessions[0].FirstUserMsg)
	}
}

func TestSessionStoreDelete(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)
	recorder.RecordSessionEnd(0, nil, "completed")
	if err := store.Save(recorder.Recording()); err != nil {
		t.Fatalf("failed to save: %v", err)
	}

	// Verify it exists
	if _, err := store.Load(convID); err != nil {
		t.Fatalf("failed to load before delete: %v", err)
	}

	// Delete
	if err := store.Delete(convID); err != nil {
		t.Fatalf("failed to delete: %v", err)
	}

	// Verify it's gone
	if _, err := store.Load(convID); err == nil {
		t.Fatal("expected error after delete")
	}
}

func TestSessionStoreQueryEventsByType(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)
	recorder.RecordUserMessage("first", "first")
	recorder.RecordUserMessage("second", "second")
	recorder.RecordUserMessage("third", "third")
	fr := FinishReasonStop
	recorder.RecordLLMResponseDone("response", nil, nil, nil, &fr)
	recorder.RecordSessionEnd(0, nil, "completed")
	if err := store.Save(recorder.Recording()); err != nil {
		t.Fatalf("failed to save: %v", err)
	}

	// Query only user messages
	events, err := store.QueryEventsByType(convID, EventUserMessage)
	if err != nil {
		t.Fatalf("failed to query: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 user message events, got %d", len(events))
	}

	var msg SessionUserMessageData
	if err := json.Unmarshal(events[0].Data, &msg); err != nil {
		t.Fatalf("failed to decode: %v", err)
	}
	if msg.RawInput != "first" {
		t.Errorf("expected 'first', got '%s'", msg.RawInput)
	}

	// Query tool calls (should be empty)
	toolEvents, err := store.QueryEventsByType(convID, EventToolCallStart)
	if err != nil {
		t.Fatalf("failed to query tool events: %v", err)
	}
	if len(toolEvents) != 0 {
		t.Errorf("expected 0 tool events, got %d", len(toolEvents))
	}
}

func TestSessionStoreAppendEvent(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())

	// Append events one at a time
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5", "https://api.example.com", "/tmp", nil)
	for _, event := range recorder.Recording().Events {
		if err := store.AppendEvent(convID, event); err != nil {
			t.Fatalf("failed to append: %v", err)
		}
	}

	// Append a user message
	recorder.RecordUserMessage("hello", "hello world")
	lastEvent := recorder.Recording().Events[len(recorder.Recording().Events)-1]
	if err := store.AppendEvent(convID, lastEvent); err != nil {
		t.Fatalf("failed to append user message: %v", err)
	}

	// Load should get all events
	loaded, err := store.Load(convID)
	if err != nil {
		t.Fatalf("failed to load: %v", err)
	}
	if len(loaded.Events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(loaded.Events))
	}
	if loaded.Events[0].Type != EventSessionStart {
		t.Errorf("expected first event session_start, got %s", loaded.Events[0].Type)
	}
	if loaded.Events[1].Type != EventUserMessage {
		t.Errorf("expected second event user_message, got %s", loaded.Events[1].Type)
	}

	// List should show first user message
	sessions, err := store.List()
	if err != nil {
		t.Fatalf("failed to list: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	if sessions[0].FirstUserMsg != "hello" {
		t.Errorf("expected first user msg 'hello', got '%s'", sessions[0].FirstUserMsg)
	}
}

func TestSessionStoreMultipleSessionsIsolated(t *testing.T) {
	store := newTestStore(t)

	// Create two sessions
	conv1 := ConversationID(uuid.New())
	conv2 := ConversationID(uuid.New())

	rec1 := NewSessionRecorder(conv1, nil)
	rec1.RecordSessionStart("FORGE", "model-a", "https://a.com", "/tmp/a", nil)
	rec1.RecordUserMessage("session 1 msg", "session 1 msg")
	rec1.RecordSessionEnd(0, nil, "completed")

	rec2 := NewSessionRecorder(conv2, nil)
	rec2.RecordSessionStart("FORGE", "model-b", "https://b.com", "/tmp/b", nil)
	rec2.RecordUserMessage("session 2 msg", "session 2 msg")
	rec2.RecordUserMessage("session 2 extra", "session 2 extra")
	rec2.RecordSessionEnd(0, nil, "completed")

	if err := store.Save(rec1.Recording()); err != nil {
		t.Fatalf("failed to save session 1: %v", err)
	}
	if err := store.Save(rec2.Recording()); err != nil {
		t.Fatalf("failed to save session 2: %v", err)
	}

	// Load session 1 - should only have its events
	loaded1, err := store.Load(conv1)
	if err != nil {
		t.Fatalf("failed to load session 1: %v", err)
	}
	if len(loaded1.Events) != 3 { // start + msg + end
		t.Errorf("session 1: expected 3 events, got %d", len(loaded1.Events))
	}

	// Load session 2 - should only have its events
	loaded2, err := store.Load(conv2)
	if err != nil {
		t.Fatalf("failed to load session 2: %v", err)
	}
	if len(loaded2.Events) != 4 { // start + 2 msgs + end
		t.Errorf("session 2: expected 4 events, got %d", len(loaded2.Events))
	}

	// Delete session 1 should not affect session 2
	if err := store.Delete(conv1); err != nil {
		t.Fatalf("failed to delete session 1: %v", err)
	}
	if _, err := store.Load(conv2); err != nil {
		t.Fatalf("session 2 should still be loadable after deleting session 1: %v", err)
	}
}
