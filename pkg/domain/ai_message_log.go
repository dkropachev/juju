package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// NodeID is a unique identifier for a conversation node.
type NodeID = uuid.UUID

// NewNodeID creates a new random node ID.
func NewNodeID() NodeID {
	return uuid.New()
}

// NodeType represents the type of a conversation node.
type NodeType string

const (
	NodeTypeSystemMessage   NodeType = "system_message"    // System prompt/instructions
	NodeTypeToolDefinition  NodeType = "tool_definition"   // Tool availability declaration
	NodeTypeUserMessage     NodeType = "user_message"      // User input
	NodeTypeAIResponse      NodeType = "ai_response"       // AI response with requests
	NodeTypeToolExecResult  NodeType = "tool_exec_result"  // Tool execution result
	NodeTypeAgentExecResult NodeType = "agent_exec_result" // Agent execution result
	NodeTypeContextMetadata NodeType = "context_metadata"  // Context configuration (temp, max_tokens, etc)
)

// ConversationNode represents a node in the conversation graph.
// Each node can have multiple children, forming a true graph structure.
type ConversationNode struct {
	ID        NodeID               `json:"id"`
	Type      NodeType             `json:"type"`
	Timestamp time.Time            `json:"timestamp"`
	ParentID  *NodeID              `json:"parent_id,omitempty"` // Previous node in conversation flow
	ChildIDs  []NodeID             `json:"child_ids,omitempty"` // Next nodes (for branching)
	Data      ConversationNodeData `json:"data"`
}

// ConversationNodeData is a union type for different node data.
type ConversationNodeData struct {
	SystemMessage   *SystemMessageData   `json:"system_message,omitempty"`
	ToolDefinition  *ToolDefinitionData  `json:"tool_definition,omitempty"`
	UserMessage     *UserMessageData     `json:"user_message,omitempty"`
	AIResponse      *AIResponseData      `json:"ai_response,omitempty"`
	ToolExecResult  *ToolExecResultData  `json:"tool_exec_result,omitempty"`
	AgentExecResult *AgentExecResultData `json:"agent_exec_result,omitempty"`
	ContextMetadata *ContextMetadataData `json:"context_metadata,omitempty"`
}

// SystemMessageData contains data for a system message node.
type SystemMessageData struct {
	Content string        `json:"content"`
	Role    Role          `json:"role"`              // RoleSystem, RoleDeveloper, etc.
	Phase   *MessagePhase `json:"phase,omitempty"`   // e.g., "initialization", "task"
	Purpose string        `json:"purpose,omitempty"` // e.g., "agent_instructions", "rules", "context"
}

// ToolDefinitionData contains data for a tool definition node.
type ToolDefinitionData struct {
	Tools      []ToolDefinition `json:"tools"`
	ToolChoice *ToolChoice      `json:"tool_choice,omitempty"`
	Purpose    string           `json:"purpose,omitempty"` // e.g., "available_tools", "required_tool"
}

// ContextMetadataData contains context configuration metadata.
type ContextMetadataData struct {
	MaxTokens      *int             `json:"max_tokens,omitempty"`
	Temperature    *float32         `json:"temperature,omitempty"`
	TopP           *float32         `json:"top_p,omitempty"`
	TopK           *int             `json:"top_k,omitempty"`
	Reasoning      *ReasoningConfig `json:"reasoning,omitempty"`
	Stream         *bool            `json:"stream,omitempty"`
	ResponseFormat *ResponseFormat  `json:"response_format,omitempty"`
}

// UserMessageData contains data for a user message node.
type UserMessageData struct {
	Content   string `json:"content"`
	Droppable bool   `json:"droppable,omitempty"`
}

// AIResponseData contains data for an AI response node.
type AIResponseData struct {
	Content          string             `json:"content"`
	ToolRequests     []ToolExecRequest  `json:"tool_requests,omitempty"`
	AgentRequests    []AgentExecRequest `json:"agent_requests,omitempty"`
	ReasoningDetails []ReasoningDetail  `json:"reasoning_details,omitempty"`
	Model            *string            `json:"model,omitempty"`
	Usage            *Usage             `json:"usage,omitempty"`
}

// ToolExecRequest represents a request to execute a tool.
type ToolExecRequest struct {
	RequestID uuid.UUID     `json:"request_id"`
	ToolCall  ToolCallFull  `json:"tool_call"`
	Status    RequestStatus `json:"status"`
}

// AgentExecRequest represents a request to execute an agent.
type AgentExecRequest struct {
	RequestID uuid.UUID     `json:"request_id"`
	AgentID   string        `json:"agent_id"`
	Input     string        `json:"input"`
	Status    RequestStatus `json:"status"`
}

// RequestStatus represents the status of an execution request.
type RequestStatus string

const (
	RequestStatusPending   RequestStatus = "pending"
	RequestStatusExecuting RequestStatus = "executing"
	RequestStatusCompleted RequestStatus = "completed"
	RequestStatusFailed    RequestStatus = "failed"
)

// ToolExecResultData contains the result of a tool execution.
type ToolExecResultData struct {
	RequestID NodeID     `json:"request_id"` // ID of the AI response node that requested this
	Result    ToolResult `json:"result"`
}

// AgentExecResultData contains the result of an agent execution.
type AgentExecResultData struct {
	RequestID NodeID  `json:"request_id"` // ID of the AI response node that requested this
	AgentID   string  `json:"agent_id"`
	Output    string  `json:"output"`
	Error     *string `json:"error,omitempty"`
}

// AIMessageLog represents the complete technical log of all AI interactions.
// This is a true graph structure where nodes can have multiple children (branching).
// Examples of branching:
//   - Parallel tool executions from a single AI response
//   - Alternative conversation paths (editing/retry scenarios)
//   - Multiple agents responding to the same context
type AIMessageLog struct {
	ID       ConversationID               `json:"id"`
	Title    *string                      `json:"title,omitempty"`
	Nodes    map[NodeID]*ConversationNode `json:"nodes"`
	RootIDs  []NodeID                     `json:"root_ids,omitempty"` // Entry points (can have multiple)
	HeadIDs  []NodeID                     `json:"head_ids,omitempty"` // Current leaf nodes (active branches)
	Metrics  Metrics                      `json:"metrics"`
	Metadata MetaData                     `json:"metadata"`
}

// NewAIMessageLog creates a new empty AI message log.
func NewAIMessageLog() *AIMessageLog {
	now := time.Now()
	return &AIMessageLog{
		ID:       NewConversationID(),
		Nodes:    make(map[NodeID]*ConversationNode),
		RootIDs:  []NodeID{},
		HeadIDs:  []NodeID{},
		Metrics:  Metrics{},
		Metadata: MetaData{CreatedAt: now},
	}
}

// addNode is a helper that adds a node to the graph and maintains parent-child relationships.
// If parentID is nil, the node becomes a root. If parentID is provided, it's added as a child
// of that parent, and the parent is removed from HeadIDs (no longer a leaf).
func (g *AIMessageLog) addNode(node *ConversationNode) {
	g.Nodes[node.ID] = node

	if node.ParentID == nil {
		// No parent - this is a root node
		g.RootIDs = append(g.RootIDs, node.ID)
		g.HeadIDs = append(g.HeadIDs, node.ID)
	} else {
		// Has parent - update parent's children and remove parent from heads
		parent := g.Nodes[*node.ParentID]
		if parent != nil {
			parent.ChildIDs = append(parent.ChildIDs, node.ID)
		}

		// Remove parent from HeadIDs (it's no longer a leaf)
		g.removeFromHeads(*node.ParentID)

		// Add this node as a new head
		g.HeadIDs = append(g.HeadIDs, node.ID)
	}
}

// removeFromHeads removes a node ID from the HeadIDs list.
func (g *AIMessageLog) removeFromHeads(id NodeID) {
	for i, headID := range g.HeadIDs {
		if headID == id {
			g.HeadIDs = append(g.HeadIDs[:i], g.HeadIDs[i+1:]...)
			return
		}
	}
}

// getDefaultParent returns the parent node ID to use for new nodes.
// By default, uses the first head node. Returns nil if no heads exist.
func (g *AIMessageLog) getDefaultParent() *NodeID {
	if len(g.HeadIDs) == 0 {
		return nil
	}
	// Make a copy of the ID to avoid pointer issues when slice changes
	id := g.HeadIDs[0]
	return &id
}

// AddSystemMessage adds a system message node to the graph.
func (g *AIMessageLog) AddSystemMessage(content string, role Role, phase *MessagePhase, purpose string) *ConversationNode {
	node := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeSystemMessage,
		Timestamp: time.Now(),
		ParentID:  g.getDefaultParent(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			SystemMessage: &SystemMessageData{
				Content: content,
				Role:    role,
				Phase:   phase,
				Purpose: purpose,
			},
		},
	}

	g.addNode(node)
	return node
}

// AddToolDefinition adds a tool definition node to the graph.
func (g *AIMessageLog) AddToolDefinition(tools []ToolDefinition, toolChoice *ToolChoice, purpose string) *ConversationNode {
	node := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeToolDefinition,
		Timestamp: time.Now(),
		ParentID:  g.getDefaultParent(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			ToolDefinition: &ToolDefinitionData{
				Tools:      tools,
				ToolChoice: toolChoice,
				Purpose:    purpose,
			},
		},
	}

	g.addNode(node)
	return node
}

// AddContextMetadata adds a context metadata node to the graph.
func (g *AIMessageLog) AddContextMetadata(maxTokens *int, temperature *float32, topP *float32, topK *int, reasoning *ReasoningConfig, stream *bool, responseFormat *ResponseFormat) *ConversationNode {
	node := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeContextMetadata,
		Timestamp: time.Now(),
		ParentID:  g.getDefaultParent(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			ContextMetadata: &ContextMetadataData{
				MaxTokens:      maxTokens,
				Temperature:    temperature,
				TopP:           topP,
				TopK:           topK,
				Reasoning:      reasoning,
				Stream:         stream,
				ResponseFormat: responseFormat,
			},
		},
	}

	g.addNode(node)
	return node
}

// AddUserMessage adds a user message node to the graph.
func (g *AIMessageLog) AddUserMessage(content string, droppable bool) *ConversationNode {
	node := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeUserMessage,
		Timestamp: time.Now(),
		ParentID:  g.getDefaultParent(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			UserMessage: &UserMessageData{
				Content:   content,
				Droppable: droppable,
			},
		},
	}

	g.addNode(node)
	return node
}

// AddAIResponse adds an AI response node to the graph.
func (g *AIMessageLog) AddAIResponse(content string, toolCalls []ToolCallFull, reasoning []ReasoningDetail, model *string, usage *Usage) *ConversationNode {
	// Convert tool calls to tool requests with UUIDs
	var toolRequests []ToolExecRequest
	for _, tc := range toolCalls {
		toolRequests = append(toolRequests, ToolExecRequest{
			RequestID: uuid.New(),
			ToolCall:  tc,
			Status:    RequestStatusPending,
		})
	}

	node := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeAIResponse,
		Timestamp: time.Now(),
		ParentID:  g.getDefaultParent(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			AIResponse: &AIResponseData{
				Content:          content,
				ToolRequests:     toolRequests,
				ReasoningDetails: reasoning,
				Model:            model,
				Usage:            usage,
			},
		},
	}

	g.addNode(node)
	return node
}

// AddToolExecResult adds a tool execution result node to the graph.
// The result is linked to the AI response node that made the request via requestID.
func (g *AIMessageLog) AddToolExecResult(requestID NodeID, result ToolResult) *ConversationNode {
	node := &ConversationNode{
		ID:        NewNodeID(),
		Type:      NodeTypeToolExecResult,
		Timestamp: time.Now(),
		ParentID:  g.getDefaultParent(),
		ChildIDs:  []NodeID{},
		Data: ConversationNodeData{
			ToolExecResult: &ToolExecResultData{
				RequestID: requestID,
				Result:    result,
			},
		},
	}

	g.addNode(node)
	return node
}

// GetNode retrieves a node by ID.
func (g *AIMessageLog) GetNode(id NodeID) *ConversationNode {
	return g.Nodes[id]
}

// AddChildToParent adds a new node as a child of a specific parent node.
// This allows explicit branching in the graph. If parentID is nil, the node becomes a root.
func (g *AIMessageLog) AddChildToParent(node *ConversationNode, parentID *NodeID) {
	node.ParentID = parentID
	if node.ChildIDs == nil {
		node.ChildIDs = []NodeID{}
	}
	g.addNode(node)
}

// GetChildren returns all direct children of a node.
func (g *AIMessageLog) GetChildren(nodeID NodeID) []*ConversationNode {
	node := g.Nodes[nodeID]
	if node == nil {
		return nil
	}

	children := make([]*ConversationNode, 0, len(node.ChildIDs))
	for _, childID := range node.ChildIDs {
		if child := g.Nodes[childID]; child != nil {
			children = append(children, child)
		}
	}
	return children
}

// GetParent returns the parent node of a given node, or nil if it's a root.
func (g *AIMessageLog) GetParent(nodeID NodeID) *ConversationNode {
	node := g.Nodes[nodeID]
	if node == nil || node.ParentID == nil {
		return nil
	}
	return g.Nodes[*node.ParentID]
}

// GetPath returns all nodes from a root to a specific node.
func (g *AIMessageLog) GetPath(nodeID NodeID) []*ConversationNode {
	var path []*ConversationNode
	currentID := &nodeID

	// Walk backwards from node to root
	for currentID != nil {
		node := g.Nodes[*currentID]
		if node == nil {
			break
		}
		// Prepend to maintain root -> leaf order
		path = append([]*ConversationNode{node}, path...)
		currentID = node.ParentID
	}

	return path
}

// GetBranches returns all leaf nodes (current conversation endpoints).
func (g *AIMessageLog) GetBranches() []*ConversationNode {
	branches := make([]*ConversationNode, 0, len(g.HeadIDs))
	for _, headID := range g.HeadIDs {
		if node := g.Nodes[headID]; node != nil {
			branches = append(branches, node)
		}
	}
	return branches
}

// GetNodesInOrder returns all nodes in chronological order.
// For graphs with multiple branches, it performs a breadth-first traversal.
func (g *AIMessageLog) GetNodesInOrder() []*ConversationNode {
	if len(g.RootIDs) == 0 {
		return nil
	}

	var nodes []*ConversationNode
	visited := make(map[NodeID]bool)
	queue := make([]NodeID, len(g.RootIDs))
	copy(queue, g.RootIDs)

	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]

		if visited[currentID] {
			continue
		}

		node := g.Nodes[currentID]
		if node == nil {
			continue
		}

		visited[currentID] = true
		nodes = append(nodes, node)

		// Add children to queue
		queue = append(queue, node.ChildIDs...)
	}

	return nodes
}

// ToContext converts the conversation graph to a Context for LLM API calls.
// It processes all node types and builds a complete context including system messages,
// tool definitions, and context metadata.
// For branched graphs, this includes all nodes via breadth-first traversal.
func (g *AIMessageLog) ToContext(tools []ToolDefinition, temperature *float32) *Context {
	return g.ToContextForBranch(nil, tools, temperature)
}

// ToContextForBranch converts a specific branch path to a Context.
// If branchHeadID is nil, uses breadth-first traversal of all nodes (same as ToContext).
// If branchHeadID is specified, only includes nodes in the path from root to that head.
func (g *AIMessageLog) ToContextForBranch(branchHeadID *NodeID, tools []ToolDefinition, temperature *float32) *Context {
	ctx := &Context{
		ConversationID: &g.ID,
		Tools:          tools,
		Temperature:    temperature,
		Messages:       []MessageEntry{},
	}

	var nodes []*ConversationNode
	if branchHeadID != nil {
		// Get specific branch path
		nodes = g.GetPath(*branchHeadID)
	} else {
		// Get all nodes via breadth-first traversal
		nodes = g.GetNodesInOrder()
	}
	for _, node := range nodes {
		switch node.Type {
		case NodeTypeSystemMessage:
			if data := node.Data.SystemMessage; data != nil {
				ctx.Messages = append(ctx.Messages, MessageEntry{
					ID: node.ID.String(),
					ContextMessage: ContextMessage{
						Text: &TextMessage{
							Role:    data.Role,
							Content: data.Content,
							Phase:   data.Phase,
						},
					},
				})
			}

		case NodeTypeToolDefinition:
			if data := node.Data.ToolDefinition; data != nil {
				// Merge tools from this node with existing tools
				ctx.Tools = append(ctx.Tools, data.Tools...)
				if data.ToolChoice != nil {
					ctx.ToolChoice = data.ToolChoice
				}
			}

		case NodeTypeContextMetadata:
			if data := node.Data.ContextMetadata; data != nil {
				// Apply context metadata settings
				if data.MaxTokens != nil {
					ctx.MaxTokens = data.MaxTokens
				}
				if data.Temperature != nil {
					ctx.Temperature = data.Temperature
				}
				if data.TopP != nil {
					ctx.TopP = data.TopP
				}
				if data.TopK != nil {
					ctx.TopK = data.TopK
				}
				if data.Reasoning != nil {
					ctx.Reasoning = data.Reasoning
				}
				if data.Stream != nil {
					ctx.Stream = data.Stream
				}
				if data.ResponseFormat != nil {
					ctx.ResponseFormat = data.ResponseFormat
				}
			}

		case NodeTypeUserMessage:
			if data := node.Data.UserMessage; data != nil {
				ctx.Messages = append(ctx.Messages, MessageEntry{
					ID: node.ID.String(),
					ContextMessage: ContextMessage{
						Text: &TextMessage{
							Role:      RoleUser,
							Content:   data.Content,
							Droppable: data.Droppable,
						},
					},
				})
			}

		case NodeTypeAIResponse:
			if data := node.Data.AIResponse; data != nil {
				// Convert tool requests back to tool calls
				var toolCalls []ToolCallFull
				for _, req := range data.ToolRequests {
					toolCalls = append(toolCalls, req.ToolCall)
				}

				ctx.Messages = append(ctx.Messages, MessageEntry{
					ID: node.ID.String(),
					ContextMessage: ContextMessage{
						Text: &TextMessage{
							Role:             RoleAssistant,
							Content:          data.Content,
							ToolCalls:        toolCalls,
							ReasoningDetails: data.ReasoningDetails,
							Model:            data.Model,
						},
					},
					Usage: data.Usage,
				})
			}

		case NodeTypeToolExecResult:
			if data := node.Data.ToolExecResult; data != nil {
				ctx.Messages = append(ctx.Messages, MessageEntry{
					ID: node.ID.String(),
					ContextMessage: ContextMessage{
						Tool: &data.Result,
					},
				})
			}
		}
	}

	return ctx
}

// MarshalJSON implements custom JSON marshaling for AIMessageLog.
func (g *AIMessageLog) MarshalJSON() ([]byte, error) {
	type Alias AIMessageLog
	return json.Marshal(&struct {
		*Alias
	}{
		Alias: (*Alias)(g),
	})
}

// UnmarshalJSON implements custom JSON unmarshaling for AIMessageLog.
func (g *AIMessageLog) UnmarshalJSON(data []byte) error {
	type Alias AIMessageLog
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(g),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	// Ensure Nodes map is initialized
	if g.Nodes == nil {
		g.Nodes = make(map[NodeID]*ConversationNode)
	}
	return nil
}
