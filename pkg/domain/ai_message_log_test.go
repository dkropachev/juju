package domain

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNewAIMessageLog(t *testing.T) {
	log := NewAIMessageLog()

	if log == nil {
		t.Fatal("NewAIMessageLog returned nil")
	}

	if log.ID == uuid.Nil {
		t.Error("MessageLog ID should not be nil")
	}

	if log.Nodes == nil {
		t.Error("Nodes map should be initialized")
	}

	if len(log.Nodes) != 0 {
		t.Errorf("Expected 0 nodes, got %d", len(log.Nodes))
	}

	if len(log.RootIDs) != 0 {
		t.Error("RootIDs should be empty for empty log")
	}

	if len(log.HeadIDs) != 0 {
		t.Error("HeadIDs should be empty for empty log")
	}
}

func TestAddUserMessage(t *testing.T) {
	log := NewAIMessageLog()

	node := log.AddUserMessage("Hello, world!", false)

	if node == nil {
		t.Fatal("AddUserMessage returned nil")
	}

	if node.Type != NodeTypeUserMessage {
		t.Errorf("Expected node type %s, got %s", NodeTypeUserMessage, node.Type)
	}

	if node.Data.UserMessage == nil {
		t.Fatal("UserMessage data is nil")
	}

	if node.Data.UserMessage.Content != "Hello, world!" {
		t.Errorf("Expected content 'Hello, world!', got %s", node.Data.UserMessage.Content)
	}

	if node.Data.UserMessage.Droppable {
		t.Error("Expected droppable to be false")
	}

	if len(log.RootIDs) != 1 {
		t.Error("RootIDs should have 1 entry")
	}

	if len(log.HeadIDs) != 1 {
		t.Error("HeadIDs should have 1 entry")
	}

	if log.RootIDs[0] != node.ID {
		t.Error("First RootID should match node ID")
	}

	if log.HeadIDs[0] != node.ID {
		t.Error("First HeadID should match node ID")
	}

	if len(log.Nodes) != 1 {
		t.Errorf("Expected 1 node, got %d", len(log.Nodes))
	}
}

func TestAddAIResponse(t *testing.T) {
	log := NewAIMessageLog()

	// Add a user message first
	log.AddUserMessage("Test", false)

	// Add AI response
	callID := "call_123"
	toolCalls := []ToolCallFull{
		{
			CallID:    &callID,
			Name:      ToolName("read"),
			Arguments: json.RawMessage(`{"file_path": "test.txt"}`),
		},
	}

	model := "claude-3"
	node := log.AddAIResponse("Here's the response", toolCalls, nil, &model, nil)

	if node == nil {
		t.Fatal("AddAIResponse returned nil")
	}

	if node.Type != NodeTypeAIResponse {
		t.Errorf("Expected node type %s, got %s", NodeTypeAIResponse, node.Type)
	}

	if node.Data.AIResponse == nil {
		t.Fatal("AIResponse data is nil")
	}

	if node.Data.AIResponse.Content != "Here's the response" {
		t.Errorf("Expected content 'Here's the response', got %s", node.Data.AIResponse.Content)
	}

	if len(node.Data.AIResponse.ToolRequests) != 1 {
		t.Errorf("Expected 1 tool request, got %d", len(node.Data.AIResponse.ToolRequests))
	}

	if node.Data.AIResponse.ToolRequests[0].RequestID == uuid.Nil {
		t.Error("Tool request should have a UUID")
	}

	if node.Data.AIResponse.ToolRequests[0].Status != RequestStatusPending {
		t.Errorf("Expected status %s, got %s", RequestStatusPending, node.Data.AIResponse.ToolRequests[0].Status)
	}

	if len(log.Nodes) != 2 {
		t.Errorf("Expected 2 nodes, got %d", len(log.Nodes))
	}
}

func TestAddToolExecResult(t *testing.T) {
	log := NewAIMessageLog()

	// Add user message and AI response
	log.AddUserMessage("Test", false)
	aiNode := log.AddAIResponse("Response", nil, nil, nil, nil)

	// Add tool execution result
	callID := "call_123"
	result := ToolResult{
		Name:   ToolName("read"),
		CallID: &callID,
		Output: ToolOutput{
			Values: []ToolValue{
				{Text: stringPtr("Tool output")},
			},
		},
	}

	node := log.AddToolExecResult(aiNode.ID, result)

	if node == nil {
		t.Fatal("AddToolExecResult returned nil")
	}

	if node.Type != NodeTypeToolExecResult {
		t.Errorf("Expected node type %s, got %s", NodeTypeToolExecResult, node.Type)
	}

	if node.Data.ToolExecResult == nil {
		t.Fatal("ToolExecResult data is nil")
	}

	if node.Data.ToolExecResult.RequestID != aiNode.ID {
		t.Error("RequestID should match AI response node ID")
	}

	if len(log.Nodes) != 3 {
		t.Errorf("Expected 3 nodes, got %d", len(log.Nodes))
	}
}

func TestGetNodesInOrder(t *testing.T) {
	log := NewAIMessageLog()

	// Add nodes in sequence
	node1 := log.AddUserMessage("Message 1", false)
	node2 := log.AddAIResponse("Response 1", nil, nil, nil, nil)
	node3 := log.AddUserMessage("Message 2", false)
	node4 := log.AddAIResponse("Response 2", nil, nil, nil, nil)

	nodes := log.GetNodesInOrder()

	if len(nodes) != 4 {
		t.Fatalf("Expected 4 nodes, got %d", len(nodes))
	}

	if nodes[0].ID != node1.ID {
		t.Error("First node should be node1")
	}

	if nodes[1].ID != node2.ID {
		t.Error("Second node should be node2")
	}

	if nodes[2].ID != node3.ID {
		t.Error("Third node should be node3")
	}

	if nodes[3].ID != node4.ID {
		t.Error("Fourth node should be node4")
	}
}

func TestToContext(t *testing.T) {
	log := NewAIMessageLog()

	// Build a conversation
	log.AddUserMessage("Hello", false)
	log.AddAIResponse("Hi there", nil, nil, nil, nil)
	log.AddUserMessage("How are you?", false)

	tools := []ToolDefinition{
		{Name: "read", Description: "Read a file"},
	}
	temp := float32(0.7)

	ctx := log.ToContext(tools, &temp)

	if ctx == nil {
		t.Fatal("ToContext returned nil")
	}

	if ctx.ConversationID == nil {
		t.Error("ConversationID should be set")
	}

	if *ctx.ConversationID != log.ID {
		t.Error("ConversationID should match log ID")
	}

	if len(ctx.Tools) != 1 {
		t.Errorf("Expected 1 tool, got %d", len(ctx.Tools))
	}

	if ctx.Temperature == nil || *ctx.Temperature != 0.7 {
		t.Error("Temperature should be 0.7")
	}

	if len(ctx.Messages) != 3 {
		t.Fatalf("Expected 3 messages, got %d", len(ctx.Messages))
	}

	// Check first message (user)
	if !ctx.Messages[0].IsText() {
		t.Error("First message should be text")
	}
	if ctx.Messages[0].Text.Role != RoleUser {
		t.Error("First message should have user role")
	}
	if ctx.Messages[0].Text.Content != "Hello" {
		t.Errorf("First message content should be 'Hello', got %s", ctx.Messages[0].Text.Content)
	}

	// Check second message (AI)
	if !ctx.Messages[1].IsText() {
		t.Error("Second message should be text")
	}
	if ctx.Messages[1].Text.Role != RoleAssistant {
		t.Error("Second message should have assistant role")
	}
	if ctx.Messages[1].Text.Content != "Hi there" {
		t.Errorf("Second message content should be 'Hi there', got %s", ctx.Messages[1].Text.Content)
	}

	// Check third message (user)
	if !ctx.Messages[2].IsText() {
		t.Error("Third message should be text")
	}
	if ctx.Messages[2].Text.Role != RoleUser {
		t.Error("Third message should have user role")
	}
}

func TestAIMessageLogJSON(t *testing.T) {
	log := NewAIMessageLog()
	log.AddUserMessage("Test message", false)
	log.AddAIResponse("Test response", nil, nil, nil, nil)

	// Marshal to JSON
	data, err := json.Marshal(log)
	if err != nil {
		t.Fatalf("Failed to marshal log: %v", err)
	}

	// Unmarshal from JSON
	var graph2 AIMessageLog
	err = json.Unmarshal(data, &graph2)
	if err != nil {
		t.Fatalf("Failed to unmarshal log: %v", err)
	}

	// Compare
	if graph2.ID != log.ID {
		t.Error("IDs should match")
	}

	if len(graph2.Nodes) != len(log.Nodes) {
		t.Errorf("Expected %d nodes, got %d", len(log.Nodes), len(graph2.Nodes))
	}

	if len(graph2.RootIDs) != len(log.RootIDs) {
		t.Error("RootIDs length should match")
	}

	if len(log.RootIDs) > 0 && graph2.RootIDs[0] != log.RootIDs[0] {
		t.Error("First RootID should match")
	}

	if len(graph2.HeadIDs) != len(log.HeadIDs) {
		t.Error("HeadIDs length should match")
	}

	if len(log.HeadIDs) > 0 && graph2.HeadIDs[0] != log.HeadIDs[0] {
		t.Error("First HeadID should match")
	}
}

func TestNewConversationUsesMessageLog(t *testing.T) {
	conv := NewConversation()

	if conv.MessageLog == nil {
		t.Error("New conversation should have a log")
	}

	if conv.MessageLog.ID != conv.ID {
		t.Error("Conversation ID should match log ID")
	}

	if len(conv.MessageLog.Nodes) != 0 {
		t.Error("New conversation log should be empty")
	}
}

func TestGetContext(t *testing.T) {
	conv := NewConversation()

	// Add some messages to the log
	conv.MessageLog.AddUserMessage("Test", false)
	conv.MessageLog.AddAIResponse("Response", nil, nil, nil, nil)

	tools := []ToolDefinition{
		{Name: "test", Description: "Test tool"},
	}
	temp := float32(0.5)

	ctx := conv.GetContext(tools, &temp)

	if ctx == nil {
		t.Fatal("GetContext returned nil")
	}

	if len(ctx.Messages) != 2 {
		t.Errorf("Expected 2 messages in context, got %d", len(ctx.Messages))
	}

	if len(ctx.Tools) != 1 {
		t.Errorf("Expected 1 tool, got %d", len(ctx.Tools))
	}
}

func stringPtr(s string) *string {
	return &s
}

func TestToContextForBranch(t *testing.T) {
	log := NewAIMessageLog()

	// Create branching structure:
	// User1 -> AI1 -> ToolResult1 -> AI2
	//              \-> ToolResult2 -> AI3

	_ = log.AddUserMessage("Hello", false)
	node2 := log.AddAIResponse("Processing", nil, nil, nil, nil)

	// Branch 1: ToolResult1 -> AI2
	result1 := ToolResult{
		Name: ToolName("read"),
		Output: ToolOutput{
			Values: []ToolValue{{Text: stringPtr("Data 1")}},
		},
	}
	toolNode1 := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeToolExecResult,
		Timestamp: time.Now(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			ToolExecResult: &ToolExecResultData{
				RequestID: node2.ID,
				Result:    result1,
			},
		},
	}
	log.AddChildToParent(toolNode1, &node2.ID)
	ai2 := log.AddUserMessage("Done with branch 1", false)

	// Branch 2: ToolResult2 -> AI3 (need to explicitly set parent to node2)
	result2 := ToolResult{
		Name: ToolName("write"),
		Output: ToolOutput{
			Values: []ToolValue{{Text: stringPtr("Data 2")}},
		},
	}
	toolNode2 := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeToolExecResult,
		Timestamp: time.Now(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			ToolExecResult: &ToolExecResultData{
				RequestID: node2.ID,
				Result:    result2,
			},
		},
	}
	log.AddChildToParent(toolNode2, &node2.ID)

	ai3Node := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeUserMessage,
		Timestamp: time.Now(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			UserMessage: &UserMessageData{
				Content: "Done with branch 2",
			},
		},
	}
	log.AddChildToParent(ai3Node, &toolNode2.ID)

	// Get context for branch 1 only
	ctx1 := log.ToContextForBranch(&ai2.ID, nil, nil)
	// Should have: User1, AI1, ToolResult1, AI2 = 4 messages
	if len(ctx1.Messages) != 4 {
		t.Errorf("Expected 4 messages in branch 1 context, got %d", len(ctx1.Messages))
	}

	// Get context for branch 2 only
	ctx2 := log.ToContextForBranch(&ai3Node.ID, nil, nil)
	// Should have: User1, AI1, ToolResult2, AI3 = 4 messages
	if len(ctx2.Messages) != 4 {
		t.Errorf("Expected 4 messages in branch 2 context, got %d", len(ctx2.Messages))
	}

	// Get context for all branches (default)
	ctxAll := log.ToContext(nil, nil)
	// Should include all nodes: 6 messages
	if len(ctxAll.Messages) != 6 {
		t.Errorf("Expected 6 messages in full context, got %d", len(ctxAll.Messages))
	}
}

func TestGraphBranching(t *testing.T) {
	log := NewAIMessageLog()

	// Create main path: User -> AI -> Tool Result -> AI
	node1 := log.AddUserMessage("Hello", false)
	node2 := log.AddAIResponse("Hi", nil, nil, nil, nil)

	// Now branch: Add two tool results as parallel children of node2
	result1 := ToolResult{
		Name: ToolName("read"),
		Output: ToolOutput{
			Values: []ToolValue{{Text: stringPtr("Result 1")}},
		},
	}
	result2 := ToolResult{
		Name: ToolName("write"),
		Output: ToolOutput{
			Values: []ToolValue{{Text: stringPtr("Result 2")}},
		},
	}

	// Both should be children of node2 (parallel execution)
	toolNode1 := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeToolExecResult,
		Timestamp: time.Now(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			ToolExecResult: &ToolExecResultData{
				RequestID: node2.ID,
				Result:    result1,
			},
		},
	}
	log.AddChildToParent(toolNode1, &node2.ID)

	toolNode2 := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeToolExecResult,
		Timestamp: time.Now(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			ToolExecResult: &ToolExecResultData{
				RequestID: node2.ID,
				Result:    result2,
			},
		},
	}
	log.AddChildToParent(toolNode2, &node2.ID)

	// Verify graph structure
	if len(log.Nodes) != 4 {
		t.Errorf("Expected 4 nodes, got %d", len(log.Nodes))
	}

	// node2 should have 2 children
	children := log.GetChildren(node2.ID)
	if len(children) != 2 {
		t.Errorf("Expected node2 to have 2 children, got %d", len(children))
	}

	// Should have 2 head nodes now (the two tool results)
	if len(log.HeadIDs) != 2 {
		t.Errorf("Expected 2 head nodes, got %d", len(log.HeadIDs))
	}

	// Should still have 1 root
	if len(log.RootIDs) != 1 {
		t.Errorf("Expected 1 root node, got %d", len(log.RootIDs))
	}

	// GetPath should work for each branch
	path1 := log.GetPath(toolNode1.ID)
	if len(path1) != 3 { // user -> ai -> tool1
		t.Errorf("Expected path length 3 for branch 1, got %d", len(path1))
	}

	path2 := log.GetPath(toolNode2.ID)
	if len(path2) != 3 { // user -> ai -> tool2
		t.Errorf("Expected path length 3 for branch 2, got %d", len(path2))
	}

	// Both paths should share the first 2 nodes
	if path1[0].ID != node1.ID || path2[0].ID != node1.ID {
		t.Error("Both paths should start with node1")
	}

	if path1[1].ID != node2.ID || path2[1].ID != node2.ID {
		t.Error("Both paths should have node2 as second node")
	}
}

func TestGetPathAndBranches(t *testing.T) {
	log := NewAIMessageLog()

	// Create: A -> B -> C
	//              \-> D
	nodeA := log.AddUserMessage("A", false)
	nodeB := log.AddAIResponse("B", nil, nil, nil, nil)
	nodeC := log.AddUserMessage("C", false)

	// Add D as another child of B
	nodeD := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeUserMessage,
		Timestamp: time.Now(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			UserMessage: &UserMessageData{
				Content: "D",
			},
		},
	}
	log.AddChildToParent(nodeD, &nodeB.ID)

	// Should have 2 branches (C and D)
	branches := log.GetBranches()
	if len(branches) != 2 {
		t.Errorf("Expected 2 branches, got %d", len(branches))
	}

	// GetPath(C) should be A -> B -> C
	pathC := log.GetPath(nodeC.ID)
	if len(pathC) != 3 {
		t.Errorf("Expected path length 3, got %d", len(pathC))
	}
	if pathC[0].ID != nodeA.ID || pathC[1].ID != nodeB.ID || pathC[2].ID != nodeC.ID {
		t.Error("Path to C should be A -> B -> C")
	}

	// GetPath(D) should be A -> B -> D
	pathD := log.GetPath(nodeD.ID)
	if len(pathD) != 3 {
		t.Errorf("Expected path length 3, got %d", len(pathD))
	}
	if pathD[0].ID != nodeA.ID || pathD[1].ID != nodeB.ID || pathD[2].ID != nodeD.ID {
		t.Error("Path to D should be A -> B -> D")
	}
}

func TestAddSystemMessage(t *testing.T) {
	log := NewAIMessageLog()

	node := log.AddSystemMessage("You are a helpful assistant", RoleSystem, nil, "agent_instructions")

	if node == nil {
		t.Fatal("AddSystemMessage returned nil")
	}

	if node.Type != NodeTypeSystemMessage {
		t.Errorf("Expected node type %s, got %s", NodeTypeSystemMessage, node.Type)
	}

	if node.Data.SystemMessage == nil {
		t.Fatal("SystemMessage data is nil")
	}

	if node.Data.SystemMessage.Content != "You are a helpful assistant" {
		t.Errorf("Expected content 'You are a helpful assistant', got %s", node.Data.SystemMessage.Content)
	}

	if node.Data.SystemMessage.Role != RoleSystem {
		t.Errorf("Expected role %s, got %s", RoleSystem, node.Data.SystemMessage.Role)
	}

	if node.Data.SystemMessage.Purpose != "agent_instructions" {
		t.Errorf("Expected purpose 'agent_instructions', got %s", node.Data.SystemMessage.Purpose)
	}

	if len(log.Nodes) != 1 {
		t.Errorf("Expected 1 node, got %d", len(log.Nodes))
	}
}

func TestAddToolDefinition(t *testing.T) {
	log := NewAIMessageLog()

	tools := []ToolDefinition{
		{Name: "read", Description: "Read a file"},
		{Name: "write", Description: "Write a file"},
	}

	node := log.AddToolDefinition(tools, nil, "available_tools")

	if node == nil {
		t.Fatal("AddToolDefinition returned nil")
	}

	if node.Type != NodeTypeToolDefinition {
		t.Errorf("Expected node type %s, got %s", NodeTypeToolDefinition, node.Type)
	}

	if node.Data.ToolDefinition == nil {
		t.Fatal("ToolDefinition data is nil")
	}

	if len(node.Data.ToolDefinition.Tools) != 2 {
		t.Errorf("Expected 2 tools, got %d", len(node.Data.ToolDefinition.Tools))
	}

	if node.Data.ToolDefinition.Purpose != "available_tools" {
		t.Errorf("Expected purpose 'available_tools', got %s", node.Data.ToolDefinition.Purpose)
	}

	if len(log.Nodes) != 1 {
		t.Errorf("Expected 1 node, got %d", len(log.Nodes))
	}
}

func TestAddContextMetadata(t *testing.T) {
	log := NewAIMessageLog()

	maxTokens := 1000
	temp := float32(0.7)
	topP := float32(0.9)

	node := log.AddContextMetadata(&maxTokens, &temp, &topP, nil, nil, nil, nil)

	if node == nil {
		t.Fatal("AddContextMetadata returned nil")
	}

	if node.Type != NodeTypeContextMetadata {
		t.Errorf("Expected node type %s, got %s", NodeTypeContextMetadata, node.Type)
	}

	if node.Data.ContextMetadata == nil {
		t.Fatal("ContextMetadata data is nil")
	}

	if node.Data.ContextMetadata.MaxTokens == nil || *node.Data.ContextMetadata.MaxTokens != 1000 {
		t.Error("MaxTokens should be 1000")
	}

	if node.Data.ContextMetadata.Temperature == nil || *node.Data.ContextMetadata.Temperature != 0.7 {
		t.Error("Temperature should be 0.7")
	}

	if node.Data.ContextMetadata.TopP == nil || *node.Data.ContextMetadata.TopP != 0.9 {
		t.Error("TopP should be 0.9")
	}

	if len(log.Nodes) != 1 {
		t.Errorf("Expected 1 node, got %d", len(log.Nodes))
	}
}

func TestToContextWithSystemMessage(t *testing.T) {
	log := NewAIMessageLog()

	// Add system message, tool definition, context metadata, then user message
	log.AddSystemMessage("You are helpful", RoleSystem, nil, "agent_instructions")

	tools := []ToolDefinition{
		{Name: "read", Description: "Read a file"},
	}
	log.AddToolDefinition(tools, nil, "available_tools")

	maxTokens := 2000
	temp := float32(0.5)
	log.AddContextMetadata(&maxTokens, &temp, nil, nil, nil, nil, nil)

	log.AddUserMessage("Hello", false)

	ctx := log.ToContext(nil, nil)

	if ctx == nil {
		t.Fatal("ToContext returned nil")
	}

	// Check that system message is first
	if len(ctx.Messages) < 2 {
		t.Fatalf("Expected at least 2 messages, got %d", len(ctx.Messages))
	}

	if ctx.Messages[0].Text == nil || ctx.Messages[0].Text.Role != RoleSystem {
		t.Error("First message should be system message")
	}

	if ctx.Messages[0].Text.Content != "You are helpful" {
		t.Errorf("System message content should be 'You are helpful', got %s", ctx.Messages[0].Text.Content)
	}

	// Check that tools were added from tool definition node
	if len(ctx.Tools) != 1 {
		t.Errorf("Expected 1 tool, got %d", len(ctx.Tools))
	}

	if ctx.Tools[0].Name != "read" {
		t.Errorf("Expected tool name 'read', got %s", ctx.Tools[0].Name)
	}

	// Check that context metadata was applied
	if ctx.MaxTokens == nil || *ctx.MaxTokens != 2000 {
		t.Error("MaxTokens should be 2000")
	}

	if ctx.Temperature == nil || *ctx.Temperature != 0.5 {
		t.Error("Temperature should be 0.5")
	}

	// Check user message is last
	lastMsg := ctx.Messages[len(ctx.Messages)-1]
	if lastMsg.Text == nil || lastMsg.Text.Role != RoleUser {
		t.Error("Last message should be user message")
	}
}

func TestCompleteConversationFlow(t *testing.T) {
	log := NewAIMessageLog()

	// 1. System message
	log.AddSystemMessage("System prompt", RoleSystem, nil, "instructions")

	// 2. Tool definitions
	tools := []ToolDefinition{
		{Name: "read", Description: "Read"},
		{Name: "write", Description: "Write"},
	}
	log.AddToolDefinition(tools, nil, "available_tools")

	// 3. Context metadata
	maxTokens := 1500
	temp := float32(0.8)
	log.AddContextMetadata(&maxTokens, &temp, nil, nil, nil, nil, nil)

	// 4. User message
	log.AddUserMessage("Read file.txt", false)

	// 5. AI response with tool call
	callID := "call_1"
	toolCalls := []ToolCallFull{
		{
			CallID:    &callID,
			Name:      ToolName("read"),
			Arguments: json.RawMessage(`{"file_path": "file.txt"}`),
		},
	}
	log.AddAIResponse("I'll read that file", toolCalls, nil, nil, nil)

	// 6. Tool execution result
	lastAINode := log.Nodes[log.HeadIDs[0]]
	result := ToolResult{
		Name:   ToolName("read"),
		CallID: &callID,
		Output: ToolOutput{
			Values: []ToolValue{
				{Text: stringPtr("File contents")},
			},
		},
	}
	log.AddToolExecResult(lastAINode.ID, result)

	// 7. Final AI response
	log.AddAIResponse("The file contains: File contents", nil, nil, nil, nil)

	// Verify the log structure
	nodes := log.GetNodesInOrder()
	if len(nodes) != 7 {
		t.Fatalf("Expected 7 nodes, got %d", len(nodes))
	}

	// Verify node types in order
	expectedTypes := []NodeType{
		NodeTypeSystemMessage,
		NodeTypeToolDefinition,
		NodeTypeContextMetadata,
		NodeTypeUserMessage,
		NodeTypeAIResponse,
		NodeTypeToolExecResult,
		NodeTypeAIResponse,
	}

	for i, node := range nodes {
		if node.Type != expectedTypes[i] {
			t.Errorf("Node %d: expected type %s, got %s", i, expectedTypes[i], node.Type)
		}
	}

	// Convert to context and verify
	ctx := log.ToContext(nil, nil)

	// System message + user message + AI response + tool result + AI response = 5 messages
	if len(ctx.Messages) != 5 {
		t.Errorf("Expected 5 messages in context, got %d", len(ctx.Messages))
	}

	// Verify tools from tool definition node
	if len(ctx.Tools) != 2 {
		t.Errorf("Expected 2 tools, got %d", len(ctx.Tools))
	}

	// Verify context metadata
	if ctx.MaxTokens == nil || *ctx.MaxTokens != 1500 {
		t.Error("MaxTokens should be 1500")
	}

	if ctx.Temperature == nil || *ctx.Temperature != 0.8 {
		t.Error("Temperature should be 0.8")
	}
}
