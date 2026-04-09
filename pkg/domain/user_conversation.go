package domain

import "time"

// UserConversation represents a user-facing view of the conversation.
// This is what the user sees - a clean dialogue without internal details.
// It's derived from the AIMessageLog but only contains user-visible messages.
type UserConversation struct {
	Messages []UserConversationMessage `json:"messages"`
}

// UserConversationMessage represents a single message in the user-facing conversation.
type UserConversationMessage struct {
	Timestamp time.Time                   `json:"timestamp"`
	Type      UserConversationMessageType `json:"type"`
	Content   string                      `json:"content"`
	ToolCalls []UserToolCall              `json:"tool_calls,omitempty"` // Simplified tool call info
}

// UserConversationMessageType represents the type of user-facing message.
type UserConversationMessageType string

const (
	UserMessageType      UserConversationMessageType = "user"
	AssistantMessageType UserConversationMessageType = "assistant"
)

// UserToolCall represents a simplified tool call for user display.
type UserToolCall struct {
	Tool   ToolName `json:"tool"`
	Status string   `json:"status"` // "pending", "executing", "completed", "failed"
}

// ToUserConversation converts an AIMessageLog to a user-facing conversation.
// This filters out internal nodes (system messages, tool definitions, metadata)
// and only includes what the user should see in the conversation history.
func (log *AIMessageLog) ToUserConversation() *UserConversation {
	conv := &UserConversation{
		Messages: make([]UserConversationMessage, 0),
	}

	nodes := log.GetNodesInOrder()

	for _, node := range nodes {
		switch node.Type {
		case NodeTypeUserMessage:
			if node.Data.UserMessage != nil {
				conv.Messages = append(conv.Messages, UserConversationMessage{
					Timestamp: node.Timestamp,
					Type:      UserMessageType,
					Content:   node.Data.UserMessage.Content,
				})
			}

		case NodeTypeAIResponse:
			if node.Data.AIResponse != nil {
				// Simplify tool calls to just tool name and status
				var toolCalls []UserToolCall
				for _, req := range node.Data.AIResponse.ToolRequests {
					toolCalls = append(toolCalls, UserToolCall{
						Tool:   req.ToolCall.Name,
						Status: string(req.Status),
					})
				}

				conv.Messages = append(conv.Messages, UserConversationMessage{
					Timestamp: node.Timestamp,
					Type:      AssistantMessageType,
					Content:   node.Data.AIResponse.Content,
					ToolCalls: toolCalls,
				})
			}

			// Skip internal nodes:
			// - NodeTypeSystemMessage (internal system prompts)
			// - NodeTypeToolDefinition (internal tool definitions)
			// - NodeTypeContextMetadata (internal context settings)
			// - NodeTypeToolExecResult (internal, tool results shown via next AI response)
			// - NodeTypeAgentExecResult (internal, agent results shown via next AI response)
		}
	}

	return conv
}
