package domain

// ReasoningDetail represents reasoning/thinking content from the LLM.
type ReasoningDetail struct {
	Text      *string `json:"text,omitempty"`
	Signature *string `json:"signature,omitempty"`
	Data      *string `json:"data,omitempty"`
	ID        *string `json:"id,omitempty"`
	Format    *string `json:"format,omitempty"`
	Index     *int    `json:"index,omitempty"`
	TypeOf    *string `json:"type_of,omitempty"`
}

// ReasoningConfig configures reasoning behavior for an agent.
type ReasoningConfig struct {
	Effort    *string `json:"effort,omitempty"` // "high", "medium", "low"
	MaxTokens *int    `json:"max_tokens,omitempty"`
	Exclude   *bool   `json:"exclude,omitempty"`
	Enabled   *bool   `json:"enabled,omitempty"`
}
