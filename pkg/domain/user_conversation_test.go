package domain

import (
	"encoding/json"
	"testing"
)

func TestToUserConversation(t *testing.T) {
	log := NewAIMessageLog()

	// Add internal nodes that should NOT appear in user conversation
	log.AddSystemMessage("System prompt", RoleSystem, nil, "agent_instructions")
	tools := []ToolDefinition{
		{Name: "read", Description: "Read"},
	}
	log.AddToolDefinition(tools, nil, "available_tools")
	maxTokens := 1000
	log.AddContextMetadata(&maxTokens, nil, nil, nil, nil, nil, nil)

	// Add user-visible nodes
	log.AddUserMessage("Hello", false)
	callID := "call_1"
	toolCalls := []ToolCallFull{
		{
			CallID:    &callID,
			Name:      ToolName("read"),
			Arguments: json.RawMessage(`{"file": "test.txt"}`),
		},
	}
	log.AddAIResponse("I'll read that", toolCalls, nil, nil, nil)
	log.AddUserMessage("Thanks", false)

	// Convert to user conversation
	userConv := log.ToUserConversation()

	if userConv == nil {
		t.Fatal("ToUserConversation returned nil")
	}

	// Should only have 3 messages (2 user + 1 assistant), not 6 nodes
	if len(userConv.Messages) != 3 {
		t.Fatalf("Expected 3 user-facing messages, got %d", len(userConv.Messages))
	}

	// Check first message (user)
	if userConv.Messages[0].Type != UserMessageType {
		t.Errorf("Expected type %s, got %s", UserMessageType, userConv.Messages[0].Type)
	}
	if userConv.Messages[0].Content != "Hello" {
		t.Errorf("Expected content 'Hello', got %s", userConv.Messages[0].Content)
	}

	// Check second message (assistant with tool call)
	if userConv.Messages[1].Type != AssistantMessageType {
		t.Errorf("Expected type %s, got %s", AssistantMessageType, userConv.Messages[1].Type)
	}
	if userConv.Messages[1].Content != "I'll read that" {
		t.Errorf("Expected content 'I'll read that', got %s", userConv.Messages[1].Content)
	}
	if len(userConv.Messages[1].ToolCalls) != 1 {
		t.Errorf("Expected 1 tool call, got %d", len(userConv.Messages[1].ToolCalls))
	}
	if userConv.Messages[1].ToolCalls[0].Tool != "read" {
		t.Errorf("Expected tool 'read', got %s", userConv.Messages[1].ToolCalls[0].Tool)
	}

	// Check third message (user)
	if userConv.Messages[2].Type != UserMessageType {
		t.Errorf("Expected type %s, got %s", UserMessageType, userConv.Messages[2].Type)
	}
	if userConv.Messages[2].Content != "Thanks" {
		t.Errorf("Expected content 'Thanks', got %s", userConv.Messages[2].Content)
	}
}

func TestToUserConversationEmpty(t *testing.T) {
	log := NewAIMessageLog()

	// Add only internal nodes
	log.AddSystemMessage("System", RoleSystem, nil, "instructions")
	log.AddContextMetadata(nil, nil, nil, nil, nil, nil, nil)

	userConv := log.ToUserConversation()

	if userConv == nil {
		t.Fatal("ToUserConversation returned nil")
	}

	// Should have no user-facing messages
	if len(userConv.Messages) != 0 {
		t.Errorf("Expected 0 user-facing messages, got %d", len(userConv.Messages))
	}
}

func TestUserConversationJSON(t *testing.T) {
	log := NewAIMessageLog()
	log.AddUserMessage("Test", false)
	log.AddAIResponse("Response", nil, nil, nil, nil)

	userConv := log.ToUserConversation()

	// Marshal to JSON
	data, err := json.Marshal(userConv)
	if err != nil {
		t.Fatalf("Failed to marshal user conversation: %v", err)
	}

	// Unmarshal from JSON
	var userConv2 UserConversation
	err = json.Unmarshal(data, &userConv2)
	if err != nil {
		t.Fatalf("Failed to unmarshal user conversation: %v", err)
	}

	if len(userConv2.Messages) != len(userConv.Messages) {
		t.Errorf("Expected %d messages, got %d", len(userConv.Messages), len(userConv2.Messages))
	}
}
