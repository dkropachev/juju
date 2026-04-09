package domain

type ArtifactRef struct {
	Handle    string            `json:"handle"`
	Kind      string            `json:"kind"`
	MimeType  string            `json:"mime_type,omitempty"`
	ByteCount int               `json:"byte_count,omitempty"`
	Summary   string            `json:"summary,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

type CompositeFinding struct {
	Title           string   `json:"title"`
	Detail          string   `json:"detail"`
	Confidence      string   `json:"confidence,omitempty"`
	Passed          *bool    `json:"passed,omitempty"`
	EvidenceHandles []string `json:"evidence_handles,omitempty"`
}

type CompositeCheck struct {
	Name            string   `json:"name"`
	Status          string   `json:"status"`
	Detail          string   `json:"detail,omitempty"`
	ArtifactHandles []string `json:"artifact_handles,omitempty"`
}

type CompositePlanStep struct {
	Title     string `json:"title"`
	Objective string `json:"objective"`
	Kind      string `json:"kind,omitempty"`
}

type CompositeResult struct {
	Status              string              `json:"status"`
	Tool                string              `json:"tool"`
	ConversationID      ConversationID      `json:"conversation_id"`
	Summary             string              `json:"summary"`
	TotalTokens         int                 `json:"total_tokens,omitempty"`
	ToolCalls           int                 `json:"tool_calls,omitempty"`
	Turns               int                 `json:"turns,omitempty"`
	Plan                []CompositePlanStep `json:"plan,omitempty"`
	CandidateFiles      []string            `json:"candidate_files,omitempty"`
	TargetFile          string              `json:"target_file,omitempty"`
	VerificationTargets []string            `json:"verification_targets,omitempty"`
	FallbackReason      string              `json:"fallback_reason,omitempty"`
	Checks              []CompositeCheck    `json:"checks,omitempty"`
	Findings            []CompositeFinding  `json:"findings,omitempty"`
	Artifacts           []ArtifactRef       `json:"artifacts,omitempty"`
	RecommendedNextStep string              `json:"recommended_next_step,omitempty"`
}
