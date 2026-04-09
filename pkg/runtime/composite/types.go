package composite

import (
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

type AnalyzerKind string

const (
	AnalyzerKindNone              AnalyzerKind = ""
	AnalyzerKindTargetResolution  AnalyzerKind = "target_resolution"
	AnalyzerKindUnclosedInstances AnalyzerKind = "unclosed_instances"
	AnalyzerKindIssueSlice        AnalyzerKind = "issue_slice"
	AnalyzerKindVerifyTargets     AnalyzerKind = "verify_targets"
	AnalyzerKindSymbolLifecycle   AnalyzerKind = "symbol_lifecycle"
)

type AnalyzerSpec struct {
	Kind       AnalyzerKind               `json:"kind"`
	Parameters map[string]string          `json:"parameters,omitempty"`
	Steps      []domain.CompositePlanStep `json:"steps,omitempty"`
}

type Plan struct {
	ID                  string                     `json:"id"`
	Tool                string                     `json:"tool"`
	Cwd                 string                     `json:"cwd"`
	Prompt              string                     `json:"prompt"`
	NormalizedPrompt    string                     `json:"normalized_prompt"`
	RepoFingerprint     string                     `json:"repo_fingerprint"`
	CreatedAt           time.Time                  `json:"created_at"`
	Steps               []domain.CompositePlanStep `json:"steps"`
	Analyzer            AnalyzerSpec               `json:"analyzer,omitempty"`
	CandidateFiles      []string                   `json:"candidate_files,omitempty"`
	TargetFile          string                     `json:"target_file,omitempty"`
	VerificationTargets []string                   `json:"verification_targets,omitempty"`
	FallbackReason      string                     `json:"fallback_reason,omitempty"`
}

type SymbolCheck struct {
	Symbol     string
	Found      bool
	Detail     string
	Confidence string
}
