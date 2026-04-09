package domain

// TokenCount represents either an actual or approximate token count.
type TokenCount struct {
	Actual *int `json:"actual,omitempty"`
	Approx *int `json:"approx,omitempty"`
}

// Value returns the token count value regardless of whether it's actual or approximate.
func (tc TokenCount) Value() int {
	if tc.Actual != nil {
		return *tc.Actual
	}
	if tc.Approx != nil {
		return *tc.Approx
	}
	return 0
}

// NewActualTokenCount creates a TokenCount with an actual value.
func NewActualTokenCount(n int) TokenCount {
	return TokenCount{Actual: &n}
}

// NewApproxTokenCount creates a TokenCount with an approximate value.
func NewApproxTokenCount(n int) TokenCount {
	return TokenCount{Approx: &n}
}

// Usage represents token usage statistics from an LLM call.
type Usage struct {
	PromptTokens     TokenCount `json:"prompt_tokens"`
	CompletionTokens TokenCount `json:"completion_tokens"`
	TotalTokens      TokenCount `json:"total_tokens"`
	CachedTokens     TokenCount `json:"cached_tokens"`
	Cost             *float64   `json:"cost,omitempty"`
}

// TotalTokenCount returns the total tokens used (prompt + completion).
func (u Usage) TotalTokenCount() int {
	return u.TotalTokens.Value()
}
