package review

import (
	"encoding/json"
	"time"
)

type Status string

const (
	StatusPass                 Status = "pass"
	StatusFail                 Status = "fail"
	StatusWarning              Status = "warning"
	StatusNotApplicable        Status = "not_applicable"
	StatusInsufficientEvidence Status = "insufficient_evidence"
)

type Scope string

const (
	ScopeFile    Scope = "file"
	ScopePackage Scope = "package"
	ScopeRepo    Scope = "repo"
)

type EvaluatorKind string

const (
	EvaluatorAIFileReview          EvaluatorKind = "ai_file_review"
	EvaluatorPatternScan           EvaluatorKind = "pattern_scan"
	EvaluatorSecretScan            EvaluatorKind = "secret_scan"
	EvaluatorInsecureTransportScan EvaluatorKind = "insecure_transport_scan"
	EvaluatorGoFmt                 EvaluatorKind = "gofmt"
	EvaluatorGoTest                EvaluatorKind = "go_test"
)

type RuleSpec struct {
	ID              string
	ShortName       string
	LongName        string
	Description     string
	ReviewTypeID    string
	Evaluator       EvaluatorKind
	Version         string
	PrepareGuidance string
	CodeGuidance    string
}

type ReviewTypeSpec struct {
	ID              string
	Name            string
	Description     string
	DefaultActive   bool
	RuleIDs         []string
	PrepareGuidance string
	CodeGuidance    string
}

type ReviewTypeOverride struct {
	ID           string   `toml:"id"`
	Active       *bool    `toml:"active"`
	EnableRules  []string `toml:"enable_rules"`
	DisableRules []string `toml:"disable_rules"`
	Guidance     struct {
		Prepare string `toml:"prepare"`
		Code    string `toml:"code"`
	} `toml:"guidance"`
}

type EffectiveReviewType struct {
	ID              string
	Name            string
	Description     string
	Active          bool
	Rules           []RuleSpec
	PrepareGuidance string
	CodeGuidance    string
}

type ActiveSet struct {
	Types      []EffectiveReviewType
	ConfigHash string
}

type Finding struct {
	ReviewTypeID string `json:"review_type_id"`
	RuleID       string `json:"rule_id"`
	Status       Status `json:"status"`
	Scope        Scope  `json:"scope"`
	Subject      string `json:"subject"`
	Title        string `json:"title"`
	Detail       string `json:"detail"`
	Confidence   string `json:"confidence,omitempty"`
}

type EvidenceArtifact struct {
	Key             string            `json:"key"`
	Kind            string            `json:"kind"`
	Scope           Scope             `json:"scope"`
	Subject         string            `json:"subject"`
	SourceHash      string            `json:"source_hash,omitempty"`
	DependencyKeys  []string          `json:"dependency_keys,omitempty"`
	ReviewTypeID    string            `json:"review_type_id,omitempty"`
	RuleIDs         []string          `json:"rule_ids,omitempty"`
	Summary         string            `json:"summary"`
	Findings        []Finding         `json:"findings,omitempty"`
	Payload         json.RawMessage   `json:"payload,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	AnalyzerVersion string            `json:"analyzer_version"`
	CreatedAt       time.Time         `json:"created_at"`
}

type ValidationArtifact struct {
	Key            string    `json:"key"`
	ReviewTypeID   string    `json:"review_type_id"`
	RuleID         string    `json:"rule_id"`
	Scope          Scope     `json:"scope"`
	Subject        string    `json:"subject"`
	Status         Status    `json:"status"`
	Summary        string    `json:"summary"`
	Findings       []Finding `json:"findings,omitempty"`
	EvidenceKeys   []string  `json:"evidence_keys,omitempty"`
	ValidatorKey   string    `json:"validator_key"`
	DependencyKeys []string  `json:"dependency_keys,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type RuleResult struct {
	RuleID       string
	Status       Status
	Summary      string
	Findings     []Finding
	EvidenceKeys []string
}

type ReviewTypeResult struct {
	ID          string
	Status      Status
	Summary     string
	RuleResults []RuleResult
}

type RunResult struct {
	ChangedFiles     []string
	Status           Status
	Summary          string
	ReviewTypes      []ReviewTypeResult
	Findings         []Finding
	DetectedDialects map[string]DetectedDialect
	SQLSummaries     map[string]SQLSummary
	ModuleSummaries  map[string]ModuleSummary
	RepoPatterns     []string
	Metrics          RunMetrics
}

type PatchVerificationResult struct {
	ChangedFiles  []string
	VerifiedFiles []string
	MissingFiles  []string
	Advisories    []string
	Result        *RunResult
}

type DetectedDialect struct {
	Dialect    string `json:"dialect"`
	Confidence string `json:"confidence,omitempty"`
	Source     string `json:"source,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type SQLSummary struct {
	Dialect             string   `json:"dialect,omitempty"`
	StatementKinds      []string `json:"statement_kinds,omitempty"`
	Objects             []string `json:"objects,omitempty"`
	SelectedColumns     []string `json:"selected_columns,omitempty"`
	MutatedColumns      []string `json:"mutated_columns,omitempty"`
	PredicateColumns    []string `json:"predicate_columns,omitempty"`
	CQLPartitionKeys    []string `json:"cql_partition_keys,omitempty"`
	CQLClusteringKeys   []string `json:"cql_clustering_keys,omitempty"`
	ReadOnly            bool     `json:"read_only,omitempty"`
	HasDDL              bool     `json:"has_ddl,omitempty"`
	HasDML              bool     `json:"has_dml,omitempty"`
	HasWhere            bool     `json:"has_where,omitempty"`
	UsesCTE             bool     `json:"uses_cte,omitempty"`
	UsesWindowFunctions bool     `json:"uses_window_functions,omitempty"`
	JoinCount           int      `json:"join_count,omitempty"`
	HasAllowFiltering   bool     `json:"has_allow_filtering,omitempty"`
}

type ModuleSummary struct {
	PackagePath       string   `json:"package_path,omitempty"`
	PackageName       string   `json:"package_name,omitempty"`
	Files             []string `json:"files,omitempty"`
	ExportedSymbols   []string `json:"exported_symbols,omitempty"`
	LocalDeps         []string `json:"local_deps,omitempty"`
	CalledPackages    []string `json:"called_packages,omitempty"`
	Patterns          []string `json:"patterns,omitempty"`
	ApprovedWrappers  []string `json:"approved_wrappers,omitempty"`
	TestHelpers       []string `json:"test_helpers,omitempty"`
	Examples          []string `json:"examples,omitempty"`
	Advisories        []string `json:"advisories,omitempty"`
	RiskScore         int      `json:"risk_score,omitempty"`
	HasTests          bool     `json:"has_tests,omitempty"`
	HasExternalIO     bool     `json:"has_external_io,omitempty"`
	HasRetry          bool     `json:"has_retry,omitempty"`
	HasLocks          bool     `json:"has_locks,omitempty"`
	Layer             string   `json:"layer,omitempty"`
	UtilityLike       bool     `json:"utility_like,omitempty"`
	HasContext        bool     `json:"has_context,omitempty"`
	HasConcurrency    bool     `json:"has_concurrency,omitempty"`
	HasMetrics        bool     `json:"has_metrics,omitempty"`
	HasTracing        bool     `json:"has_tracing,omitempty"`
	HasValidation     bool     `json:"has_validation,omitempty"`
	HasAuth           bool     `json:"has_auth,omitempty"`
	HasMutations      bool     `json:"has_mutations,omitempty"`
	ExternalCallCount int      `json:"external_call_count,omitempty"`
}

type RunMetrics struct {
	CacheHits           int
	CacheMisses         int
	AnalyzedFiles       int
	EvidenceArtifacts   int
	ValidationArtifacts int
	StageHits           map[string]int
	StageMisses         map[string]int
	StageSpend          map[string]SpendTotals
	PathSpend           map[string]SpendTotals
	ComponentSpend      map[string]SpendTotals
	LogicSpend          map[string]SpendTotals
	ReasonSpend         map[string]SpendTotals
	TotalSpend          SpendTotals
}

type SpendTotals struct {
	Requests         int       `json:"requests"`
	Runs             int       `json:"runs,omitempty"`
	Failures         int       `json:"failures,omitempty"`
	Retries          int       `json:"retries,omitempty"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	TotalTokens      int       `json:"total_tokens"`
	CostUSD          float64   `json:"cost_usd"`
	UnknownCostRuns  int       `json:"unknown_cost_runs,omitempty"`
	LatencyMS        int64     `json:"latency_ms,omitempty"`
	MaxLatencyMS     int64     `json:"max_latency_ms,omitempty"`
	P50LatencyMS     int64     `json:"p50_latency_ms,omitempty"`
	P95LatencyMS     int64     `json:"p95_latency_ms,omitempty"`
	LastModel        string    `json:"last_model,omitempty"`
	LastUpdatedAt    time.Time `json:"last_updated_at,omitempty"`
}

type SpendSummary struct {
	LastRun  SpendReport
	Session  SpendReport
	Branch   SpendReport
	Repo     SpendReport
	User     SpendReport
	Combined SpendReport
}

type SpendReport struct {
	Total       SpendTotals            `json:"total"`
	ByStage     map[string]SpendTotals `json:"by_stage,omitempty"`
	ByPath      map[string]SpendTotals `json:"by_path,omitempty"`
	ByComponent map[string]SpendTotals `json:"by_component,omitempty"`
	ByLogic     map[string]SpendTotals `json:"by_logic,omitempty"`
	ByReason    map[string]SpendTotals `json:"by_reason,omitempty"`
}
