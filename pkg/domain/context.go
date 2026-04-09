package domain

import "encoding/json"

// ResponseFormat specifies the expected response format from the LLM.
type ResponseFormat struct {
	Type   string           `json:"type"` // "text" or "json_schema"
	Schema *json.RawMessage `json:"json_schema,omitempty"`
}

// TextMessage represents a text-based message in a conversation.
type TextMessage struct {
	Role             Role              `json:"role"`
	Content          string            `json:"content"`
	RawContent       *EventValue       `json:"raw_content,omitempty"`
	ToolCalls        []ToolCallFull    `json:"tool_calls,omitempty"`
	ThoughtSignature *string           `json:"thought_signature,omitempty"`
	Model            *string           `json:"model,omitempty"`
	ReasoningDetails []ReasoningDetail `json:"reasoning_details,omitempty"`
	Droppable        bool              `json:"droppable,omitempty"`
	Phase            *MessagePhase     `json:"phase,omitempty"`
}

// ContextMessage represents a message in the conversation context.
// It can be a text message, a tool result, or an image.
type ContextMessage struct {
	Text  *TextMessage `json:"text,omitempty"`
	Tool  *ToolResult  `json:"tool,omitempty"`
	Image *Image       `json:"image,omitempty"`
}

// Content returns the text content of the message if it's a text message.
func (cm *ContextMessage) Content() *string {
	if cm.Text != nil {
		return &cm.Text.Content
	}
	return nil
}

// IsText returns true if this is a text message.
func (cm *ContextMessage) IsText() bool {
	return cm.Text != nil
}

// IsTool returns true if this is a tool result.
func (cm *ContextMessage) IsTool() bool {
	return cm.Tool != nil
}

// MessageEntry wraps a ContextMessage with optional usage data.
type MessageEntry struct {
	ContextMessage
	ID    string `json:"id,omitempty"`
	Usage *Usage `json:"usage,omitempty"`
}

// Context represents the full request context sent to an LLM provider.
type Context struct {
	ConversationID *ConversationID  `json:"conversation_id,omitempty"`
	Messages       []MessageEntry   `json:"messages,omitempty"`
	Tools          []ToolDefinition `json:"tools,omitempty"`
	ToolChoice     *ToolChoice      `json:"tool_choice,omitempty"`
	MaxTokens      *int             `json:"max_tokens,omitempty"`
	Temperature    *float32         `json:"temperature,omitempty"`
	TopP           *float32         `json:"top_p,omitempty"`
	TopK           *int             `json:"top_k,omitempty"`
	Reasoning      *ReasoningConfig `json:"reasoning,omitempty"`
	Stream         *bool            `json:"stream,omitempty"`
	ResponseFormat *ResponseFormat  `json:"response_format,omitempty"`
}

// AppendUserMessage adds a user text message to the context.
func (c *Context) AppendUserMessage(content string) {
	c.Messages = append(c.Messages, MessageEntry{
		ID: newMessageEntryID(),
		ContextMessage: ContextMessage{
			Text: &TextMessage{
				Role:    RoleUser,
				Content: content,
			},
		},
	})
}

// AppendAssistantMessage adds an assistant text message to the context.
func (c *Context) AppendAssistantMessage(content string, toolCalls []ToolCallFull, reasoning []ReasoningDetail, usage *Usage) {
	entry := MessageEntry{
		ID: newMessageEntryID(),
		ContextMessage: ContextMessage{
			Text: &TextMessage{
				Role:             RoleAssistant,
				Content:          content,
				ToolCalls:        toolCalls,
				ReasoningDetails: reasoning,
			},
		},
		Usage: usage,
	}
	c.Messages = append(c.Messages, entry)
}

// AppendToolResult adds a tool result message to the context.
func (c *Context) AppendToolResult(result ToolResult) {
	c.Messages = append(c.Messages, MessageEntry{
		ID: newMessageEntryID(),
		ContextMessage: ContextMessage{
			Tool: &result,
		},
	})
}

// AppendDroppableUserMessage adds a droppable user message (for additional context).
func (c *Context) AppendDroppableUserMessage(content string) {
	c.Messages = append(c.Messages, MessageEntry{
		ID: newMessageEntryID(),
		ContextMessage: ContextMessage{
			Text: &TextMessage{
				Role:      RoleUser,
				Content:   content,
				Droppable: true,
			},
		},
	})
}

// AppendSystemMessage adds a system message to the context.
func (c *Context) AppendSystemMessage(content string) {
	c.Messages = append(c.Messages, MessageEntry{
		ID: newMessageEntryID(),
		ContextMessage: ContextMessage{
			Text: &TextMessage{
				Role:    RoleSystem,
				Content: content,
			},
		},
	})
}

func newMessageEntryID() string {
	return NewNodeID().String()
}
