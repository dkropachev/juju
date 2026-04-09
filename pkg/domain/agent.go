package domain

// Agent represents a configured agent with its system prompt and capabilities.
type Agent struct {
	ID                    string           `json:"id"`
	Title                 string           `json:"title,omitempty"`
	Description           string           `json:"description,omitempty"`
	Model                 string           `json:"model,omitempty"`
	Provider              string           `json:"provider,omitempty"`
	SystemPrompt          string           `json:"system_prompt,omitempty"`
	UserPrompt            string           `json:"user_prompt,omitempty"`
	Tools                 []string         `json:"tools,omitempty"`
	MaxTurns              *int             `json:"max_turns,omitempty"`
	Temperature           *float32         `json:"temperature,omitempty"`
	TopP                  *float32         `json:"top_p,omitempty"`
	TopK                  *int             `json:"top_k,omitempty"`
	MaxTokens             *int             `json:"max_tokens,omitempty"`
	Reasoning             *ReasoningConfig `json:"reasoning,omitempty"`
	ToolSupported         *bool            `json:"tool_supported,omitempty"`
	MaxToolFailurePerTurn *int             `json:"max_tool_failure_per_turn,omitempty"`
	MaxRequestsPerTurn    *int             `json:"max_requests_per_turn,omitempty"`
}

// GetMaxToolFailurePerTurn returns the max tool failures per turn, defaulting to 3.
func (a *Agent) GetMaxToolFailurePerTurn() int {
	if a.MaxToolFailurePerTurn != nil {
		return *a.MaxToolFailurePerTurn
	}
	return 3
}

// GetMaxRequestsPerTurn returns the max requests per turn, defaulting to 100.
func (a *Agent) GetMaxRequestsPerTurn() int {
	if a.MaxRequestsPerTurn != nil {
		return *a.MaxRequestsPerTurn
	}
	return 100
}

// Model represents an LLM model configuration.
type Model struct {
	ID                        string   `json:"id"`
	Name                      *string  `json:"name,omitempty"`
	Description               *string  `json:"description,omitempty"`
	ContextLength             *int     `json:"context_length,omitempty"`
	ToolsSupported            *bool    `json:"tools_supported,omitempty"`
	SupportsParallelToolCalls *bool    `json:"supports_parallel_tool_calls,omitempty"`
	SupportsReasoning         *bool    `json:"supports_reasoning,omitempty"`
	InputModalities           []string `json:"input_modalities,omitempty"`
}
