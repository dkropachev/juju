package toolproxy

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/dkropachev/juju/pkg/domain"
)

type Area string

type Action string

type TargetKind string

type ReturnType string

const (
	AreaCode   Area = "code"
	AreaFile   Area = "file"
	AreaGit    Area = "git"
	AreaGitHub Area = "github"
	AreaWeb    Area = "web"
)

const (
	ActionRead             Action = "read"
	ActionWrite            Action = "write"
	ActionConditionalWrite Action = "conditional-write"
)

const (
	TargetKindFile        TargetKind = "file"
	TargetKindDirectory   TargetKind = "directory"
	TargetKindSymbol      TargetKind = "symbol"
	TargetKindIssue       TargetKind = "issue"
	TargetKindPullRequest TargetKind = "pull_request"
	TargetKindRepository  TargetKind = "repository"
	TargetKindURL         TargetKind = "url"
	TargetKindQuery       TargetKind = "query"
)

const (
	ReturnSummary ReturnType = "summary"
	ReturnContent ReturnType = "content"
	ReturnMatches ReturnType = "matches"
	ReturnStatus  ReturnType = "status"
	ReturnJSON    ReturnType = "json"
)

type Input struct {
	Query        string                 `json:"query,omitempty"`
	Area         string                 `json:"area,omitempty"`
	Action       string                 `json:"action,omitempty"`
	TargetKind   string                 `json:"target_kind,omitempty"`
	Where        string                 `json:"where,omitempty"`
	What         string                 `json:"what,omitempty"`
	Return       string                 `json:"return,omitempty"`
	ReturnDetail string                 `json:"return_detail,omitempty"`
	HeadLines    *int                   `json:"head_lines,omitempty"`
	TailLines    *int                   `json:"tail_lines,omitempty"`
	Constraints  map[string]interface{} `json:"constraints,omitempty"`
	Guard        map[string]interface{} `json:"guard,omitempty"`
}

func (i *Input) UnmarshalJSON(data []byte) error {
	type alias Input
	var base alias
	if err := json.Unmarshal(data, &base); err != nil {
		return err
	}
	*i = Input(base)
	if i.Constraints == nil {
		i.Constraints = map[string]interface{}{}
	}
	if i.Guard == nil {
		i.Guard = map[string]interface{}{}
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for key, value := range raw {
		switch {
		case strings.HasPrefix(key, "constraints."):
			var decoded interface{}
			if err := json.Unmarshal(value, &decoded); err != nil {
				return err
			}
			i.Constraints[strings.TrimPrefix(key, "constraints.")] = decoded
		case strings.HasPrefix(key, "guard."):
			var decoded interface{}
			if err := json.Unmarshal(value, &decoded); err != nil {
				return err
			}
			i.Guard[strings.TrimPrefix(key, "guard.")] = decoded
		}
	}
	if i.HeadLines != nil {
		i.Constraints["head_lines"] = *i.HeadLines
	}
	if i.TailLines != nil {
		i.Constraints["tail_lines"] = *i.TailLines
	}
	return nil
}

type Request struct {
	Area         Area
	Action       Action
	TargetKind   TargetKind
	Where        string
	What         string
	ReturnType   ReturnType
	ReturnDetail string
	Query        string
	Constraints  map[string]interface{}
	Guard        map[string]interface{}
}

type Response struct {
	Status       string                `json:"status"`
	Adapter      string                `json:"adapter,omitempty"`
	CapabilityID string                `json:"capability_id,omitempty"`
	Confidence   int                   `json:"confidence,omitempty"`
	Retrieval    *RetrievalInfo        `json:"retrieval,omitempty"`
	Request      RequestView           `json:"request"`
	Result       interface{}           `json:"result,omitempty"`
	Evidence     []Evidence            `json:"evidence,omitempty"`
	Candidates   []CapabilityCandidate `json:"candidates,omitempty"`
	Diagnostics  *Diagnostics          `json:"diagnostics,omitempty"`
	Error        *ErrorInfo            `json:"error,omitempty"`
}

type InputView struct {
	Query        string                 `json:"query,omitempty"`
	Area         string                 `json:"area,omitempty"`
	Action       string                 `json:"action,omitempty"`
	TargetKind   string                 `json:"target_kind,omitempty"`
	Where        string                 `json:"where,omitempty"`
	What         string                 `json:"what,omitempty"`
	Return       string                 `json:"return,omitempty"`
	ReturnDetail string                 `json:"return_detail,omitempty"`
	Constraints  map[string]interface{} `json:"constraints,omitempty"`
	Guard        map[string]interface{} `json:"guard,omitempty"`
}

type RequestView struct {
	Area         string                 `json:"area"`
	Action       string                 `json:"action"`
	TargetKind   string                 `json:"target_kind,omitempty"`
	Where        string                 `json:"where,omitempty"`
	What         string                 `json:"what,omitempty"`
	Return       string                 `json:"return,omitempty"`
	ReturnDetail string                 `json:"return_detail,omitempty"`
	Query        string                 `json:"query,omitempty"`
	Constraints  map[string]interface{} `json:"constraints,omitempty"`
	Guard        map[string]interface{} `json:"guard,omitempty"`
}

type Evidence struct {
	Kind     string              `json:"kind"`
	Location string              `json:"location,omitempty"`
	Label    string              `json:"label,omitempty"`
	Artifact *domain.ArtifactRef `json:"artifact,omitempty"`
}

type ErrorInfo struct {
	Message string `json:"message"`
}

type Diagnostics struct {
	RawInput            InputView                `json:"raw_input"`
	NormalizedRequest   RequestView              `json:"normalized_request"`
	NormalizationSteps  []string                 `json:"normalization_steps,omitempty"`
	Retrieval           *RetrievalInfo           `json:"retrieval,omitempty"`
	RetrievalCandidates []CapabilityCandidate    `json:"retrieval_candidates,omitempty"`
	AreaCapabilities    []CapabilitySnapshot     `json:"area_capabilities,omitempty"`
	CandidateAnalyses   []CandidateAnalysis      `json:"candidate_analyses,omitempty"`
	SelectedCapability  string                   `json:"selected_capability,omitempty"`
	DecisionReason      string                   `json:"decision_reason,omitempty"`
	FallbackAttempts    []domain.FallbackAttempt `json:"fallback_attempts,omitempty"`
	Failure             *FailureAnalysis         `json:"failure,omitempty"`
}

type CapabilitySnapshot struct {
	ID          string       `json:"id"`
	Description string       `json:"description,omitempty"`
	Actions     []Action     `json:"actions,omitempty"`
	TargetKinds []TargetKind `json:"target_kinds,omitempty"`
	Returns     []ReturnType `json:"returns,omitempty"`
	Keywords    []string     `json:"keywords,omitempty"`
	WhereHints  []string     `json:"where_hints,omitempty"`
	ReturnHints []string     `json:"return_hints,omitempty"`
}

type CandidateAnalysis struct {
	Capability       CapabilitySnapshot `json:"capability"`
	Eligible         bool               `json:"eligible"`
	Score            int                `json:"score"`
	Distance         *float64           `json:"distance,omitempty"`
	MatchedTokens    []string           `json:"matched_tokens,omitempty"`
	RejectionReasons []string           `json:"rejection_reasons,omitempty"`
	ScoreBreakdown   []ScoreBreakdown   `json:"score_breakdown,omitempty"`
}

type ScoreBreakdown struct {
	Kind   string `json:"kind"`
	Token  string `json:"token,omitempty"`
	Value  int    `json:"value"`
	Reason string `json:"reason,omitempty"`
}

type FailureAnalysis struct {
	Kind                string   `json:"kind,omitempty"`
	LikelyGapKind       string   `json:"likely_gap_kind,omitempty"`
	MissingSupport      []string `json:"missing_support,omitempty"`
	ClosestCapabilities []string `json:"closest_capabilities,omitempty"`
	Message             string   `json:"message,omitempty"`
}

type CapabilityCandidate struct {
	ID       string   `json:"id"`
	Score    int      `json:"score"`
	Distance *float64 `json:"distance,omitempty"`
}

type CapabilityDoc struct {
	ID          string
	Description string
	Actions     []Action
	TargetKinds []TargetKind
	Returns     []ReturnType
	Keywords    []string
	WhereHints  []string
	ReturnHints []string
}

type AdapterResult struct {
	Payload  interface{}
	Evidence []Evidence
}

type Adapter interface {
	Name() Area
	Capabilities() []CapabilityDoc
	Execute(ctx context.Context, capability CapabilityDoc, req *Request) (*AdapterResult, error)
}
