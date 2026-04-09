package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ConversationID is a unique identifier for a conversation.
type ConversationID = uuid.UUID

// NewConversationID creates a new random conversation ID.
func NewConversationID() ConversationID {
	return uuid.New()
}

// Conversation represents a full conversation state.
// It separates two concepts:
// - MessageLog: Internal AI message log (all nodes, tool requests, system messages, etc.)
// - Context: Legacy direct context storage (for backward compatibility)
type Conversation struct {
	ID         ConversationID `json:"id"`
	Title      *string        `json:"title,omitempty"`
	Context    *Context       `json:"context,omitempty"`     // Legacy: direct context storage
	MessageLog *AIMessageLog  `json:"message_log,omitempty"` // New: graph-based storage
	Metrics    Metrics        `json:"metrics"`
	Metadata   MetaData       `json:"metadata"`
}

// NewConversation creates a new empty conversation with message log based storage.
func NewConversation() Conversation {
	now := time.Now()
	log := NewAIMessageLog()
	return Conversation{
		ID:         log.ID,
		MessageLog: log,
		Metrics:    Metrics{},
		Metadata:   MetaData{CreatedAt: now},
	}
}

// GetContext returns the Context for LLM API calls.
// If using message log based storage, it converts the log to a Context.
// If using legacy context storage, it returns the context directly.
func (c *Conversation) GetContext(tools []ToolDefinition, temperature *float32) *Context {
	if c.MessageLog != nil {
		return c.MessageLog.ToContext(tools, temperature)
	}
	return c.Context
}

// MetaData contains timestamps for a conversation.
type MetaData struct {
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// Metrics tracks usage metrics for a conversation.
type Metrics struct {
	StartedAt     *time.Time               `json:"started_at,omitempty"`
	FileOps       map[string]FileOperation `json:"file_operations,omitempty"`
	FilesAccessed []string                 `json:"files_accessed,omitempty"`
	Todos         []Todo                   `json:"todos,omitempty"`
}

// FileOperation records an operation performed on a file.
type FileOperation struct {
	Type string `json:"type"`
	Path string `json:"path"`
}

// Todo represents a tracked task item.
type Todo struct {
	ID      string     `json:"id"`
	Content string     `json:"content"`
	Status  TodoStatus `json:"status"`
}

// TodoStatus represents the status of a todo item.
type TodoStatus string

const (
	TodoStatusPending    TodoStatus = "pending"
	TodoStatusInProgress TodoStatus = "in_progress"
	TodoStatusCompleted  TodoStatus = "completed"
	TodoStatusCancelled  TodoStatus = "cancelled"
)

func (ts TodoStatus) MarshalJSON() ([]byte, error) {
	return json.Marshal(string(ts))
}

func (ts *TodoStatus) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	*ts = TodoStatus(s)
	return nil
}
