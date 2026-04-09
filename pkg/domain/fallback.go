package domain

import (
	"encoding/json"
	"time"
)

type FallbackLayer string

const (
	FallbackLayerAgent   FallbackLayer = "agent"
	FallbackLayerRouter  FallbackLayer = "router"
	FallbackLayerTool    FallbackLayer = "tool"
	FallbackLayerAdapter FallbackLayer = "adapter"
)

type FallbackTrigger string

const (
	FallbackTriggerNoMatch         FallbackTrigger = "no_match"
	FallbackTriggerAmbiguous       FallbackTrigger = "ambiguous"
	FallbackTriggerInputInvalid    FallbackTrigger = "input_invalid"
	FallbackTriggerAdapterFailure  FallbackTrigger = "adapter_execution"
	FallbackTriggerPlanningStall   FallbackTrigger = "planning_stall"
	FallbackTriggerToolFailure     FallbackTrigger = "tool_failure"
	FallbackTriggerMissingProgress FallbackTrigger = "missing_progress"
)

type FallbackOutcome string

const (
	FallbackOutcomeRetrySameLayer    FallbackOutcome = "retry_same_layer"
	FallbackOutcomeReroute           FallbackOutcome = "reroute"
	FallbackOutcomeDecompose         FallbackOutcome = "decompose"
	FallbackOutcomeSwitchTool        FallbackOutcome = "switch_tool"
	FallbackOutcomeDeclareMissingGap FallbackOutcome = "declare_missing_capability"
	FallbackOutcomeStop              FallbackOutcome = "stop"
	FallbackOutcomeNoop              FallbackOutcome = "noop"
	FallbackOutcomeError             FallbackOutcome = "error"
)

type FallbackRequest struct {
	Layer      FallbackLayer   `json:"layer"`
	Trigger    FallbackTrigger `json:"trigger"`
	Attempt    int             `json:"attempt"`
	ToolName   ToolName        `json:"tool_name,omitempty"`
	Prompt     string          `json:"prompt,omitempty"`
	Context    string          `json:"context,omitempty"`
	AllowWrite bool            `json:"allow_write,omitempty"`
}

type FallbackDecision struct {
	Outcome    FallbackOutcome `json:"outcome"`
	Summary    string          `json:"summary,omitempty"`
	Guidance   string          `json:"guidance,omitempty"`
	ToolName   ToolName        `json:"tool_name,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
	Prompt     string          `json:"prompt,omitempty"`
	StopReason string          `json:"stop_reason,omitempty"`
}

type FallbackAttempt struct {
	ConversationID ConversationID  `json:"conversation_id,omitempty"`
	Sequence       int             `json:"sequence,omitempty"`
	CreatedAt      time.Time       `json:"created_at,omitempty"`
	CWD            string          `json:"cwd,omitempty"`
	Layer          FallbackLayer   `json:"layer"`
	Trigger        FallbackTrigger `json:"trigger"`
	Attempt        int             `json:"attempt"`
	ToolName       ToolName        `json:"tool_name,omitempty"`
	Outcome        FallbackOutcome `json:"outcome"`
	Summary        string          `json:"summary,omitempty"`
	Details        json.RawMessage `json:"details,omitempty"`
}

type FallbackAttemptFilter struct {
	Scope      ToolProxyScope `json:"scope"`
	ScopeValue string         `json:"scope_value,omitempty"`
	Limit      int            `json:"limit,omitempty"`
	Layer      string         `json:"layer,omitempty"`
	Trigger    string         `json:"trigger,omitempty"`
	Outcome    string         `json:"outcome,omitempty"`
}
