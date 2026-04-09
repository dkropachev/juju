package domain

import "encoding/json"

// RestoredSession contains all the state needed to resume a conversation.
type RestoredSession struct {
	ConversationID ConversationID
	AgentID        string
	Model          string
	ProviderURL    string
	CWD            string
	Context        *Context
	MessageCount   int // number of user messages (for task/feedback wrapping)
	TotalUsage     int // accumulated token usage
}

// RestoreSession replays a SessionRecording's events to reconstruct the conversation Context.
// This allows resuming a conversation from a stored session recording.
func RestoreSession(rec *SessionRecording) (*RestoredSession, error) {
	restored := &RestoredSession{
		ConversationID: rec.ConversationID,
		Context:        &Context{},
	}

	var toolDefs []ToolDefinition

	for _, event := range rec.Events {
		switch event.Type {
		case EventSessionStart:
			var d SessionStartData
			if err := json.Unmarshal(event.Data, &d); err == nil {
				restored.AgentID = d.AgentID
				restored.Model = d.Model
				restored.ProviderURL = d.ProviderURL
				restored.CWD = d.CWD
			}

		case EventSystemPrompt:
			var d SystemPromptData
			if err := json.Unmarshal(event.Data, &d); err == nil {
				restored.Context.Messages = append(restored.Context.Messages, MessageEntry{
					ContextMessage: ContextMessage{
						Text: &TextMessage{
							Role:    d.Role,
							Content: d.Content,
						},
					},
				})
			}

		case EventToolDefinitions:
			var d ToolDefinitionsData
			if err := json.Unmarshal(event.Data, &d); err == nil {
				toolDefs = d.Tools
			}

		case EventContextConfig:
			var d ContextConfigData
			if err := json.Unmarshal(event.Data, &d); err == nil {
				restored.Context.Temperature = d.Temperature
				restored.Context.MaxTokens = d.MaxTokens
				restored.Context.TopP = d.TopP
				restored.Context.TopK = d.TopK
				restored.Context.Reasoning = d.Reasoning
			}

		case EventUserMessage:
			var d SessionUserMessageData
			if err := json.Unmarshal(event.Data, &d); err == nil {
				restored.Context.AppendUserMessage(d.Rendered)
				restored.MessageCount++
			}

		case EventLLMResponseDone:
			var d LLMResponseDoneData
			if err := json.Unmarshal(event.Data, &d); err == nil {
				restored.Context.AppendAssistantMessage(d.Content, d.ToolCalls, d.Reasoning, d.Usage)
				if d.Usage != nil {
					restored.TotalUsage += d.Usage.TotalTokenCount()
				}
			}

		case EventToolCallEnd:
			var d ToolCallEndData
			if err := json.Unmarshal(event.Data, &d); err == nil {
				restored.Context.AppendToolResult(d.Result)
			}
		}
	}

	// Set tool definitions (use the last recorded set)
	if len(toolDefs) > 0 {
		restored.Context.Tools = toolDefs
	}

	// Set conversation ID on context
	restored.Context.ConversationID = &restored.ConversationID

	return restored, nil
}
