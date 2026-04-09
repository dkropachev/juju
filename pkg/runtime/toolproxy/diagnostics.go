package toolproxy

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type selectionOutcome struct {
	capability          CapabilityDoc
	confidence          int
	publicCandidates    []CapabilityCandidate
	status              string
	decisionReason      string
	retrievalCandidates []CapabilityCandidate
	candidateAnalyses   []CandidateAnalysis
}

func buildInputView(input *Input) InputView {
	if input == nil {
		return InputView{}
	}
	return InputView{
		Query:        strings.TrimSpace(input.Query),
		Area:         strings.TrimSpace(input.Area),
		Action:       strings.TrimSpace(input.Action),
		TargetKind:   strings.TrimSpace(input.TargetKind),
		Where:        strings.TrimSpace(input.Where),
		What:         strings.TrimSpace(input.What),
		Return:       strings.TrimSpace(input.Return),
		ReturnDetail: strings.TrimSpace(input.ReturnDetail),
		Constraints:  input.Constraints,
		Guard:        input.Guard,
	}
}

func snapshotCapability(capability CapabilityDoc) CapabilitySnapshot {
	return CapabilitySnapshot{
		ID:          capability.ID,
		Description: capability.Description,
		Actions:     append([]Action(nil), capability.Actions...),
		TargetKinds: append([]TargetKind(nil), capability.TargetKinds...),
		Returns:     append([]ReturnType(nil), capability.Returns...),
		Keywords:    append([]string(nil), capability.Keywords...),
		WhereHints:  append([]string(nil), capability.WhereHints...),
		ReturnHints: append([]string(nil), capability.ReturnHints...),
	}
}

func snapshotCapabilities(capabilities []CapabilityDoc) []CapabilitySnapshot {
	out := make([]CapabilitySnapshot, 0, len(capabilities))
	for _, capability := range capabilities {
		out = append(out, snapshotCapability(capability))
	}
	return out
}

func cloneCapabilityCandidates(candidates []CapabilityCandidate) []CapabilityCandidate {
	out := make([]CapabilityCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		item := candidate
		if candidate.Distance != nil {
			distance := *candidate.Distance
			item.Distance = &distance
		}
		out = append(out, item)
	}
	return out
}

func cloneCandidateAnalyses(in []CandidateAnalysis) []CandidateAnalysis {
	out := make([]CandidateAnalysis, 0, len(in))
	for _, analysis := range in {
		item := analysis
		if analysis.Distance != nil {
			distance := *analysis.Distance
			item.Distance = &distance
		}
		item.Capability = snapshotCapabilityDoc(analysis.Capability)
		item.MatchedTokens = append([]string(nil), analysis.MatchedTokens...)
		item.RejectionReasons = append([]string(nil), analysis.RejectionReasons...)
		item.ScoreBreakdown = append([]ScoreBreakdown(nil), analysis.ScoreBreakdown...)
		out = append(out, item)
	}
	return out
}

func snapshotCapabilityDoc(snapshot CapabilitySnapshot) CapabilitySnapshot {
	return CapabilitySnapshot{
		ID:          snapshot.ID,
		Description: snapshot.Description,
		Actions:     append([]Action(nil), snapshot.Actions...),
		TargetKinds: append([]TargetKind(nil), snapshot.TargetKinds...),
		Returns:     append([]ReturnType(nil), snapshot.Returns...),
		Keywords:    append([]string(nil), snapshot.Keywords...),
		WhereHints:  append([]string(nil), snapshot.WhereHints...),
		ReturnHints: append([]string(nil), snapshot.ReturnHints...),
	}
}

func selectCapabilityDetailed(capabilities []CapabilityDoc, req *Request, retrievalCandidates []CapabilityCandidate) selectionOutcome {
	type scored struct {
		doc      CapabilityDoc
		analysis CandidateAnalysis
	}
	distances := map[string]float64{}
	for _, candidate := range retrievalCandidates {
		if candidate.Distance != nil {
			distances[candidate.ID] = *candidate.Distance
		}
	}

	scoredDocs := make([]scored, 0, len(capabilities))
	for _, capability := range capabilities {
		analysis := CandidateAnalysis{
			Capability: snapshotCapability(capability),
			Eligible:   true,
		}
		if distance, ok := distances[capability.ID]; ok {
			analysis.Distance = &distance
		}
		if len(capability.Actions) > 0 && !capabilitySupportsAction(capability, req.Action) {
			analysis.Eligible = false
			analysis.RejectionReasons = append(analysis.RejectionReasons, fmt.Sprintf("unsupported action %q", req.Action))
		}
		if req.TargetKind != "" && len(capability.TargetKinds) > 0 && !capabilitySupportsTargetKind(capability, req.TargetKind) {
			analysis.Eligible = false
			analysis.RejectionReasons = append(analysis.RejectionReasons, fmt.Sprintf("unsupported target kind %q", req.TargetKind))
		}
		if len(capability.Returns) > 0 && !capabilitySupportsReturn(capability, req.ReturnType) {
			analysis.Eligible = false
			analysis.RejectionReasons = append(analysis.RejectionReasons, fmt.Sprintf("unsupported return %q", req.ReturnType))
		}
		if analysis.Eligible {
			score, breakdown, matched := capabilityScoreDetailed(capability, req)
			analysis.Score = score
			analysis.ScoreBreakdown = breakdown
			analysis.MatchedTokens = matched
			if capability.ID == "file_batch_read" && len(constraintStringList(req.Constraints, "paths")) <= 1 {
				analysis.Eligible = false
				analysis.Score = 0
				analysis.ScoreBreakdown = nil
				analysis.MatchedTokens = nil
				analysis.RejectionReasons = append(analysis.RejectionReasons, "requires multiple constraints.paths entries")
			}
		}
		scoredDocs = append(scoredDocs, scored{doc: capability, analysis: analysis})
	}

	sort.Slice(scoredDocs, func(i, j int) bool {
		if scoredDocs[i].analysis.Score == scoredDocs[j].analysis.Score {
			return scoredDocs[i].doc.ID < scoredDocs[j].doc.ID
		}
		return scoredDocs[i].analysis.Score > scoredDocs[j].analysis.Score
	})

	out := selectionOutcome{
		retrievalCandidates: cloneCapabilityCandidates(retrievalCandidates),
		candidateAnalyses:   make([]CandidateAnalysis, 0, len(scoredDocs)),
		publicCandidates:    make([]CapabilityCandidate, 0, len(scoredDocs)),
	}
	for _, item := range scoredDocs {
		out.candidateAnalyses = append(out.candidateAnalyses, item.analysis)
		candidate := CapabilityCandidate{ID: item.doc.ID, Score: item.analysis.Score}
		if item.analysis.Distance != nil {
			distance := *item.analysis.Distance
			candidate.Distance = &distance
		}
		out.publicCandidates = append(out.publicCandidates, candidate)
	}
	if len(scoredDocs) == 0 {
		out.status = "no_match"
		out.decisionReason = "adapter exposes no capabilities for this area"
		return out
	}
	if scoredDocs[0].analysis.Score <= 0 {
		out.status = "no_match"
		out.decisionReason = "no candidate scored above zero"
		return out
	}
	if len(scoredDocs) > 1 && scoredDocs[1].analysis.Score == scoredDocs[0].analysis.Score {
		out.status = "ambiguous"
		out.capability = scoredDocs[0].doc
		out.confidence = scoredDocs[0].analysis.Score
		out.publicCandidates = out.publicCandidates[:2]
		out.decisionReason = fmt.Sprintf("top candidates %q and %q tied at score %d", scoredDocs[0].doc.ID, scoredDocs[1].doc.ID, scoredDocs[0].analysis.Score)
		return out
	}
	out.status = "completed"
	out.capability = scoredDocs[0].doc
	out.confidence = scoredDocs[0].analysis.Score
	out.decisionReason = fmt.Sprintf("selected %q with highest score %d", scoredDocs[0].doc.ID, scoredDocs[0].analysis.Score)
	return out
}

func capabilityScoreDetailed(capability CapabilityDoc, req *Request) (int, []ScoreBreakdown, []string) {
	queryTokens := tokenSet(strings.Join([]string{string(req.Action), string(req.TargetKind), string(req.ReturnType), req.Where, req.What, req.ReturnDetail, req.Query}, " "))
	if len(queryTokens) == 0 {
		return 0, nil, nil
	}

	tokens := make([]string, 0, len(queryTokens))
	for token := range queryTokens {
		tokens = append(tokens, token)
	}
	sort.Strings(tokens)

	score := 0
	var breakdown []ScoreBreakdown
	matched := map[string]struct{}{}
	for _, token := range tokens {
		if containsToken(capability.Description, token) {
			score += 3
			breakdown = append(breakdown, ScoreBreakdown{
				Kind:   "description_token",
				Token:  token,
				Value:  3,
				Reason: "matched capability description",
			})
			matched[token] = struct{}{}
		}
		for _, keyword := range capability.Keywords {
			if containsToken(keyword, token) {
				score += 4
				breakdown = append(breakdown, ScoreBreakdown{
					Kind:   "keyword_token",
					Token:  token,
					Value:  4,
					Reason: fmt.Sprintf("matched keyword %q", keyword),
				})
				matched[token] = struct{}{}
			}
		}
		for _, hint := range capability.WhereHints {
			if containsToken(hint, token) {
				score += 2
				breakdown = append(breakdown, ScoreBreakdown{
					Kind:   "where_hint_token",
					Token:  token,
					Value:  2,
					Reason: fmt.Sprintf("matched where hint %q", hint),
				})
				matched[token] = struct{}{}
			}
		}
		for _, hint := range capability.ReturnHints {
			if containsToken(hint, token) {
				score += 2
				breakdown = append(breakdown, ScoreBreakdown{
					Kind:   "return_hint_token",
					Token:  token,
					Value:  2,
					Reason: fmt.Sprintf("matched return hint %q", hint),
				})
				matched[token] = struct{}{}
			}
		}
	}

	switch detectWhereKind(req.Where) {
	case "file":
		if hasHint(capability.WhereHints, "file") {
			score += 5
			breakdown = append(breakdown, ScoreBreakdown{
				Kind:   "where_kind_boost",
				Token:  "file",
				Value:  5,
				Reason: "where value looks like a file path",
			})
		}
	case "dir":
		if hasHint(capability.WhereHints, "dir") || hasHint(capability.WhereHints, "directory") {
			score += 5
			breakdown = append(breakdown, ScoreBreakdown{
				Kind:   "where_kind_boost",
				Token:  "directory",
				Value:  5,
				Reason: "where value looks like a directory path",
			})
		}
	case "url":
		if hasHint(capability.WhereHints, "url") {
			score += 5
			breakdown = append(breakdown, ScoreBreakdown{
				Kind:   "where_kind_boost",
				Token:  "url",
				Value:  5,
				Reason: "where value looks like a URL",
			})
		}
	case "repo":
		if hasHint(capability.WhereHints, "repo") {
			score += 5
			breakdown = append(breakdown, ScoreBreakdown{
				Kind:   "where_kind_boost",
				Token:  "repo",
				Value:  5,
				Reason: "where value looks like a repository reference",
			})
		}
	}
	if capability.ID == "file_batch_read" && len(constraintStringList(req.Constraints, "paths")) > 1 {
		score += 100
		breakdown = append(breakdown, ScoreBreakdown{
			Kind:   "batch_paths_boost",
			Value:  100,
			Reason: "multiple constraints.paths entries prefer the batch reader",
		})
	}

	matchedTokens := make([]string, 0, len(matched))
	for token := range matched {
		matchedTokens = append(matchedTokens, token)
	}
	sort.Strings(matchedTokens)
	return score, breakdown, matchedTokens
}

func buildDiagnostics(rawInput *Input, req *Request, normalizationSteps []string, adapter Adapter, retrieval *RetrievalInfo, selection selectionOutcome, status, message string) *Diagnostics {
	diagnostics := &Diagnostics{
		RawInput: buildInputView(rawInput),
	}
	if req != nil {
		diagnostics.NormalizedRequest = buildRequestView(req)
	}
	if len(normalizationSteps) > 0 {
		diagnostics.NormalizationSteps = append([]string(nil), normalizationSteps...)
	}
	if retrieval != nil {
		copyRetrieval := *retrieval
		diagnostics.Retrieval = &copyRetrieval
	}
	if adapter != nil {
		diagnostics.AreaCapabilities = snapshotCapabilities(adapter.Capabilities())
	}
	if len(selection.retrievalCandidates) > 0 {
		diagnostics.RetrievalCandidates = cloneCapabilityCandidates(selection.retrievalCandidates)
	}
	if len(selection.candidateAnalyses) > 0 {
		diagnostics.CandidateAnalyses = cloneCandidateAnalyses(selection.candidateAnalyses)
	}
	if selection.capability.ID != "" {
		diagnostics.SelectedCapability = selection.capability.ID
	}
	if selection.decisionReason != "" {
		diagnostics.DecisionReason = selection.decisionReason
	}
	if failure := buildFailureAnalysis(status, req, selection, message); failure != nil {
		diagnostics.Failure = failure
	}
	return diagnostics
}

func buildFailureAnalysis(status string, req *Request, selection selectionOutcome, message string) *FailureAnalysis {
	if status == "" || status == "completed" {
		return nil
	}
	failure := &FailureAnalysis{
		Message:             message,
		ClosestCapabilities: closestCapabilityIDs(selection.candidateAnalyses, 3),
	}
	switch status {
	case "no_match":
		failure.Kind = "no_match"
		failure.LikelyGapKind = "missing_capability"
		failure.MissingSupport = detectMissingSupport(req, selection.candidateAnalyses)
		if len(selection.candidateAnalyses) == 0 {
			failure.LikelyGapKind = "missing_area_tool"
		}
	case "ambiguous":
		failure.Kind = "ambiguous"
		failure.LikelyGapKind = "routing_heuristic"
	case "failed":
		failure.Kind = classifyFailedKind(req, selection, message)
		switch failure.Kind {
		case "adapter_execution":
			failure.LikelyGapKind = "adapter_execution"
		case "missing_area_tool":
			failure.LikelyGapKind = "missing_area_tool"
		default:
			failure.LikelyGapKind = "prompt_shape"
		}
	default:
		failure.Kind = status
		failure.LikelyGapKind = status
	}
	return failure
}

func classifyFailedKind(req *Request, selection selectionOutcome, message string) string {
	lower := strings.ToLower(strings.TrimSpace(message))
	switch {
	case strings.Contains(lower, "adapter") && strings.Contains(lower, "not configured"):
		return "missing_area_tool"
	case strings.Contains(lower, "unsupported area"), strings.Contains(lower, "area is required"), strings.Contains(lower, "action is required"), strings.Contains(lower, "what is required"), strings.Contains(lower, "return is required"), strings.Contains(lower, "query must match"):
		return "input_invalid"
	case selection.capability.ID != "":
		return "adapter_execution"
	case req != nil && req.Area == "":
		return "input_invalid"
	default:
		return "failed"
	}
}

func detectMissingSupport(req *Request, analyses []CandidateAnalysis) []string {
	if req == nil || len(analyses) == 0 {
		return nil
	}
	var missing []string
	if requestedSupportRejected(analyses, "unsupported action ") {
		missing = append(missing, fmt.Sprintf("action=%s", req.Action))
	}
	if req.TargetKind != "" && requestedSupportRejected(analyses, "unsupported target kind ") {
		missing = append(missing, fmt.Sprintf("target_kind=%s", req.TargetKind))
	}
	if req.ReturnType != "" && requestedSupportRejected(analyses, "unsupported return ") {
		missing = append(missing, fmt.Sprintf("return=%s", req.ReturnType))
	}
	return missing
}

func requestedSupportRejected(analyses []CandidateAnalysis, prefix string) bool {
	seen := false
	for _, analysis := range analyses {
		if analysis.Eligible {
			continue
		}
		for _, reason := range analysis.RejectionReasons {
			if strings.HasPrefix(reason, prefix) {
				seen = true
				break
			}
		}
	}
	return seen
}

func closestCapabilityIDs(analyses []CandidateAnalysis, limit int) []string {
	if limit <= 0 {
		return nil
	}
	out := make([]string, 0, limit)
	for _, analysis := range analyses {
		if analysis.Capability.ID == "" {
			continue
		}
		out = append(out, analysis.Capability.ID)
		if len(out) == limit {
			break
		}
	}
	return out
}

func mustJSON(value interface{}) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return data
}
