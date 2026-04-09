package domain

import (
	"encoding/json"
	"time"
)

type SessionAnalytics struct {
	ReplayItems       []ReplayAnalyticsItem `json:"replay_items,omitempty"`
	CompactionCount   int                   `json:"compaction_count"`
	AuthRecoveryCount int                   `json:"auth_recovery_count"`
}

type ToolProxyScope string

const (
	ToolProxyScopeSession ToolProxyScope = "session"
	ToolProxyScopeRepo    ToolProxyScope = "repo"
	ToolProxyScopeGlobal  ToolProxyScope = "global"
)

type ToolProxyRequestFilter struct {
	Scope      ToolProxyScope `json:"scope"`
	ScopeValue string         `json:"scope_value,omitempty"`
	Limit      int            `json:"limit,omitempty"`
	Status     string         `json:"status,omitempty"`
	Area       string         `json:"area,omitempty"`
}

type ToolProxyRequestRecord struct {
	ConversationID ConversationID  `json:"conversation_id"`
	Sequence       int             `json:"sequence"`
	CreatedAt      time.Time       `json:"created_at"`
	CWD            string          `json:"cwd,omitempty"`
	Area           string          `json:"area,omitempty"`
	Action         string          `json:"action,omitempty"`
	Where          string          `json:"where,omitempty"`
	What           string          `json:"what,omitempty"`
	Return         string          `json:"return,omitempty"`
	Query          string          `json:"query,omitempty"`
	Constraints    string          `json:"constraints,omitempty"`
	Analysis       json.RawMessage `json:"analysis,omitempty"`
	Status         string          `json:"status,omitempty"`
	Adapter        string          `json:"adapter,omitempty"`
	CapabilityID   string          `json:"capability_id,omitempty"`
	Confidence     int             `json:"confidence,omitempty"`
	DurationMs     int             `json:"duration_ms,omitempty"`
	Error          string          `json:"error,omitempty"`
}

type ToolProxyStats struct {
	Scope             ToolProxyScope `json:"scope"`
	ScopeValue        string         `json:"scope_value,omitempty"`
	TotalRequests     int            `json:"total_requests"`
	CompletedRequests int            `json:"completed_requests"`
	FailedRequests    int            `json:"failed_requests"`
	NoMatchRequests   int            `json:"no_match_requests"`
	AmbiguousRequests int            `json:"ambiguous_requests"`
	AverageConfidence int            `json:"average_confidence"`
	AverageDurationMs int            `json:"average_duration_ms"`
	ByArea            map[string]int `json:"by_area,omitempty"`
	ByAction          map[string]int `json:"by_action,omitempty"`
	ByAdapter         map[string]int `json:"by_adapter,omitempty"`
	ByCapability      map[string]int `json:"by_capability,omitempty"`
}

type ReplayAnalyticsItem struct {
	MessageID              string `json:"message_id"`
	Kind                   string `json:"kind"`
	Category               string `json:"category"`
	Role                   string `json:"role,omitempty"`
	Source                 string `json:"source,omitempty"`
	Preview                string `json:"preview"`
	EstimatedTokens        int    `json:"estimated_tokens"`
	ReplayCount            int    `json:"replay_count"`
	CumulativeReplayTokens int    `json:"cumulative_replay_tokens"`
	LastReplayTurn         int    `json:"last_replay_turn"`
}

type AnalyticsFilter struct {
	From           *time.Time
	To             *time.Time
	Provider       string
	Model          string
	CWDContains    string
	MinTotalTokens int
	Limit          int
}

type SessionAnalyticsSummary struct {
	ConversationID             ConversationID `json:"conversation_id"`
	CreatedAt                  time.Time      `json:"created_at"`
	EndedAt                    *time.Time     `json:"ended_at,omitempty"`
	CWD                        string         `json:"cwd"`
	Provider                   string         `json:"provider"`
	Model                      string         `json:"model"`
	FirstUserMsg               string         `json:"first_user_msg,omitempty"`
	TotalPromptTokens          int            `json:"total_prompt_tokens"`
	TotalCompletionTokens      int            `json:"total_completion_tokens"`
	TotalTokens                int            `json:"total_tokens"`
	TotalReplayEstimatedTokens int            `json:"total_replay_estimated_tokens"`
	CompactionCount            int            `json:"compaction_count"`
	AuthRecoveryCount          int            `json:"auth_recovery_count"`
	ToolCallCount              int            `json:"tool_call_count"`
	UserMessageCount           int            `json:"user_message_count"`
	AssistantMessageCount      int            `json:"assistant_message_count"`
	ToolResultCount            int            `json:"tool_result_count"`
}

type SessionTurnMetric struct {
	ConversationID   ConversationID `json:"conversation_id"`
	TurnIndex        int            `json:"turn_index"`
	RequestIndex     int            `json:"request_index"`
	StartedAt        *time.Time     `json:"started_at,omitempty"`
	PromptTokens     int            `json:"prompt_tokens"`
	CompletionTokens int            `json:"completion_tokens"`
	TotalTokens      int            `json:"total_tokens"`
	MessageCount     int            `json:"message_count"`
	ToolCalls        int            `json:"tool_calls"`
	Retries          int            `json:"retries"`
	Failed           bool           `json:"failed"`
	FailureKind      string         `json:"failure_kind,omitempty"`
}

type ToolMetricAggregate struct {
	ConversationID        ConversationID `json:"conversation_id"`
	ToolName              string         `json:"tool_name"`
	Calls                 int            `json:"calls"`
	Errors                int            `json:"errors"`
	TotalDurationMs       int            `json:"total_duration_ms"`
	OutputEstimatedTokens int            `json:"output_estimated_tokens"`
}

type UsageTimeseriesBucket struct {
	BucketDate                 string `json:"bucket_date"`
	Provider                   string `json:"provider,omitempty"`
	Model                      string `json:"model,omitempty"`
	Sessions                   int    `json:"sessions"`
	TotalPromptTokens          int    `json:"total_prompt_tokens"`
	TotalCompletionTokens      int    `json:"total_completion_tokens"`
	TotalTokens                int    `json:"total_tokens"`
	TotalReplayEstimatedTokens int    `json:"total_replay_estimated_tokens"`
	CompactionCount            int    `json:"compaction_count"`
	AuthRecoveryCount          int    `json:"auth_recovery_count"`
}

type UsageAggregate struct {
	Sessions                   int `json:"sessions"`
	TotalPromptTokens          int `json:"total_prompt_tokens"`
	TotalCompletionTokens      int `json:"total_completion_tokens"`
	TotalTokens                int `json:"total_tokens"`
	TotalReplayEstimatedTokens int `json:"total_replay_estimated_tokens"`
	CompactionCount            int `json:"compaction_count"`
	AuthRecoveryCount          int `json:"auth_recovery_count"`
	ToolCallCount              int `json:"tool_call_count"`
}

type SessionTrace struct {
	ConversationID ConversationID      `json:"conversation_id"`
	CreatedAt      time.Time           `json:"created_at"`
	Events         []SessionTraceEvent `json:"events"`
}

type SessionTraceEvent struct {
	Sequence  int       `json:"seq"`
	Timestamp time.Time `json:"ts"`
	Type      string    `json:"type"`
	Preview   string    `json:"preview"`
}

type AnalyticsBenchmarkFilter struct {
	Repo     string
	Provider string
	Model    string
	Limit    int
}

type AnalyticsBenchmarkSummary struct {
	ID             string    `json:"id"`
	CreatedAt      time.Time `json:"created_at"`
	Repo           string    `json:"repo"`
	Mode           string    `json:"mode"`
	LeftProvider   string    `json:"left_provider"`
	LeftModel      string    `json:"left_model"`
	RightProvider  string    `json:"right_provider"`
	RightModel     string    `json:"right_model"`
	JudgeProvider  string    `json:"judge_provider,omitempty"`
	JudgeModel     string    `json:"judge_model,omitempty"`
	CaseCount      int       `json:"case_count"`
	LeftSuccesses  int       `json:"left_successes"`
	RightSuccesses int       `json:"right_successes"`
	LeftFailures   int       `json:"left_failures"`
	RightFailures  int       `json:"right_failures"`
	LeftWins       int       `json:"left_wins"`
	RightWins      int       `json:"right_wins"`
	Ties           int       `json:"ties"`
}

type AnalyticsBenchmarkRun struct {
	Summary   AnalyticsBenchmarkSummary `json:"summary"`
	Cases     []AnalyticsBenchmarkCase  `json:"cases,omitempty"`
	ToolProxy *ToolProxyBenchmarkRun    `json:"tool_proxy,omitempty"`
}

type AnalyticsBenchmarkCase struct {
	Index      int                         `json:"index"`
	Kind       string                      `json:"kind"`
	Target     string                      `json:"target"`
	Language   string                      `json:"language,omitempty"`
	SizeBucket string                      `json:"size_bucket,omitempty"`
	Module     string                      `json:"module,omitempty"`
	Request    map[string]interface{}      `json:"request,omitempty"`
	Left       AnalyticsBenchmarkResult    `json:"left"`
	Right      AnalyticsBenchmarkResult    `json:"right"`
	Judgment   *AnalyticsBenchmarkJudgment `json:"judgment,omitempty"`
}

type AnalyticsBenchmarkResult struct {
	Provider         string          `json:"provider"`
	Model            string          `json:"model"`
	Success          bool            `json:"success"`
	Error            string          `json:"error,omitempty"`
	LatencyMS        int64           `json:"latency_ms"`
	PromptTokens     int             `json:"prompt_tokens,omitempty"`
	CompletionTokens int             `json:"completion_tokens,omitempty"`
	TotalTokens      int             `json:"total_tokens,omitempty"`
	Output           json.RawMessage `json:"output,omitempty"`
}

type AnalyticsBenchmarkJudgment struct {
	Winner     string `json:"winner"`
	Confidence string `json:"confidence,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Raw        string `json:"raw,omitempty"`
}

type ToolProxyBenchmarkRun struct {
	Stages []ToolProxyBenchmarkStage `json:"stages,omitempty"`
}

type ToolProxyBenchmarkStage struct {
	Stage     string                   `json:"stage"`
	Aggregate ToolProxyBenchmarkTotals `json:"aggregate"`
	Cases     []ToolProxyBenchmarkCase `json:"cases,omitempty"`
}

type ToolProxyBenchmarkCase struct {
	Index                    int      `json:"index"`
	Name                     string   `json:"name,omitempty"`
	Prompt                   string   `json:"prompt"`
	Success                  bool     `json:"success"`
	ExitCode                 int      `json:"exit_code"`
	Error                    string   `json:"error,omitempty"`
	LastStatus               string   `json:"last_status,omitempty"`
	LastAdapter              string   `json:"last_adapter,omitempty"`
	LastCapability           string   `json:"last_capability,omitempty"`
	NormalizationSteps       []string `json:"normalization_steps,omitempty"`
	AgentTokens              int      `json:"agent_tokens"`
	ToolTokens               int      `json:"tool_tokens"`
	WeightedEffectiveCost    int      `json:"weighted_effective_cost"`
	ToolCalls                int      `json:"tool_calls"`
	ToolProxyRequests        int      `json:"tool_proxy_requests"`
	FileRequests             int      `json:"file_requests"`
	ReadRequests             int      `json:"read_requests"`
	WriteRequests            int      `json:"write_requests"`
	ConditionalWriteRequests int      `json:"conditional_write_requests"`
	CompletedRequests        int      `json:"completed_requests"`
	FailedRequests           int      `json:"failed_requests"`
	NoMatchRequests          int      `json:"no_match_requests"`
	AmbiguousRequests        int      `json:"ambiguous_requests"`
	SamePathRereads          int      `json:"same_path_rereads"`
	MultiPathReadTransitions int      `json:"multi_path_read_transitions"`
	Conversations            int      `json:"conversations"`
	SessionIDs               []string `json:"session_ids,omitempty"`
}

type ToolProxyBenchmarkTotals struct {
	Cases                    int `json:"cases"`
	Successes                int `json:"successes"`
	Failures                 int `json:"failures"`
	AgentTokens              int `json:"agent_tokens"`
	ToolTokens               int `json:"tool_tokens"`
	WeightedEffectiveCost    int `json:"weighted_effective_cost"`
	ToolCalls                int `json:"tool_calls"`
	ToolProxyRequests        int `json:"tool_proxy_requests"`
	FileRequests             int `json:"file_requests"`
	ReadRequests             int `json:"read_requests"`
	WriteRequests            int `json:"write_requests"`
	ConditionalWriteRequests int `json:"conditional_write_requests"`
	CompletedRequests        int `json:"completed_requests"`
	FailedRequests           int `json:"failed_requests"`
	NoMatchRequests          int `json:"no_match_requests"`
	AmbiguousRequests        int `json:"ambiguous_requests"`
	SamePathRereads          int `json:"same_path_rereads"`
	MultiPathReadTransitions int `json:"multi_path_read_transitions"`
}
