package introspect

type IntrospectInput struct {
	Focus *string `json:"focus,omitempty"`
	TopN  *int    `json:"top_n,omitempty"`
}

type SessionsListInput struct {
	From           *string `json:"from,omitempty"`
	To             *string `json:"to,omitempty"`
	Provider       *string `json:"provider,omitempty"`
	Model          *string `json:"model,omitempty"`
	CwdContains    *string `json:"cwd_contains,omitempty"`
	MinTotalTokens *int    `json:"min_total_tokens,omitempty"`
	Limit          *int    `json:"limit,omitempty"`
}

type SessionMetricsReadInput struct {
	ConversationIDs []string `json:"conversation_ids"`
}

type ConversationReplayReadInput struct {
	ConversationID string  `json:"conversation_id"`
	SortBy         *string `json:"sort_by,omitempty"`
	TopN           *int    `json:"top_n,omitempty"`
}

type UsageTimeseriesReadInput struct {
	Bucket      *string `json:"bucket,omitempty"`
	Days        *int    `json:"days,omitempty"`
	Provider    *string `json:"provider,omitempty"`
	Model       *string `json:"model,omitempty"`
	CwdContains *string `json:"cwd_contains,omitempty"`
}

type AuditWindowInput struct {
	Days        *int    `json:"days,omitempty"`
	OffsetDays  *int    `json:"offset_days,omitempty"`
	From        *string `json:"from,omitempty"`
	To          *string `json:"to,omitempty"`
	Provider    *string `json:"provider,omitempty"`
	Model       *string `json:"model,omitempty"`
	CwdContains *string `json:"cwd_contains,omitempty"`
}

type IntrospectCompareInput struct {
	Left  AuditWindowInput `json:"left"`
	Right AuditWindowInput `json:"right"`
}

type SessionTraceReadInput struct {
	ConversationID string `json:"conversation_id"`
	MaxTurns       *int   `json:"max_turns,omitempty"`
}

type ToolProxyRequestsReadInput struct {
	Scope      *string `json:"scope,omitempty"`
	ScopeValue *string `json:"scope_value,omitempty"`
	Limit      *int    `json:"limit,omitempty"`
	Status     *string `json:"status,omitempty"`
	Area       *string `json:"area,omitempty"`
}

type ToolProxyStatsReadInput struct {
	Scope      *string `json:"scope,omitempty"`
	ScopeValue *string `json:"scope_value,omitempty"`
	Status     *string `json:"status,omitempty"`
	Area       *string `json:"area,omitempty"`
}

type FallbackAttemptsReadInput struct {
	Scope      *string `json:"scope,omitempty"`
	ScopeValue *string `json:"scope_value,omitempty"`
	Limit      *int    `json:"limit,omitempty"`
	Layer      *string `json:"layer,omitempty"`
	Trigger    *string `json:"trigger,omitempty"`
	Outcome    *string `json:"outcome,omitempty"`
}
