package toolproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/debuglog"
	"github.com/dkropachev/juju/pkg/domain"
)

var queryPattern = regexp.MustCompile(`(?is)^get\s+(?:area:)?([a-z]+)\s+(?:where:)?(.*?)\s+action:(read|write|conditional-write)\s+what:(.*?)\s+return:(.*)$`)
var splitterPattern = regexp.MustCompile(`[^a-z0-9_./#:@-]+`)

type ArtifactStore interface {
	PutText(conversationID domain.ConversationID, kind string, metadata map[string]string, content string) (domain.ArtifactRef, error)
}

type ToolProxyFallbackHandler interface {
	Handle(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error)
}

type ToolProxyFallbackHandlerFunc func(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error)

func (f ToolProxyFallbackHandlerFunc) Handle(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error) {
	return f(ctx, req)
}

type ProgramFallbackRequest struct {
	Input       *Input
	Request     *Request
	Diagnostics *Diagnostics
	AllowWrite  bool
}

type ProgramFallbackResult struct {
	Payload  interface{}
	Evidence []Evidence
	Summary  string
}

type ProgramFallbackHandler interface {
	Handle(ctx context.Context, req ProgramFallbackRequest) (*ProgramFallbackResult, error)
}

type ProgramFallbackHandlerFunc func(ctx context.Context, req ProgramFallbackRequest) (*ProgramFallbackResult, error)

func (f ProgramFallbackHandlerFunc) Handle(ctx context.Context, req ProgramFallbackRequest) (*ProgramFallbackResult, error) {
	return f(ctx, req)
}

type Service struct {
	adapters                   map[Area]Adapter
	artifactStore              ArtifactStore
	artifactCutoff             int
	rag                        *ragState
	stage                      OptimizationStage
	fallback                   ToolProxyFallbackHandler
	programFallback            ProgramFallbackHandler
	routerFallbackMaxAttempts  int
	adapterFallbackMaxAttempts int
	debugLog                   *debuglog.Logger
}

func NewService(adapters []Adapter, artifactStore ArtifactStore, opts ...Option) *Service {
	options := serviceOptions{topK: 6}
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	bySource := make(map[Area]Adapter, len(adapters))
	for _, adapter := range adapters {
		if adapter == nil {
			continue
		}
		bySource[adapter.Name()] = adapter
	}
	return &Service{
		adapters:                   bySource,
		artifactStore:              artifactStore,
		artifactCutoff:             4000,
		rag:                        newRAGState(bySource, options.embedder, options.store, options.topK),
		stage:                      NormalizeStage(string(options.stage)),
		fallback:                   options.fallback,
		programFallback:            options.programFallback,
		routerFallbackMaxAttempts:  max(1, options.routerFallbackMaxAttempts),
		adapterFallbackMaxAttempts: max(1, options.adapterFallbackMaxAttempts),
	}
}

func (s *Service) SetDebugLogger(logger *debuglog.Logger) {
	if s == nil {
		return
	}
	s.debugLog = logger
}

func (s *Service) Execute(ctx context.Context, input *Input) (*Response, error) {
	return s.execute(ctx, input, 0, nil)
}

func (s *Service) execute(ctx context.Context, input *Input, fallbackAttempt int, fallbackTraces []domain.FallbackAttempt) (*Response, error) {
	req, normalizationSteps, err := normalizeInputForStage(input, s.stage)
	if len(normalizationSteps) > 0 {
		if req.Constraints == nil {
			req.Constraints = map[string]interface{}{}
		}
		req.Constraints["_normalization_steps"] = append([]string(nil), normalizationSteps...)
	}
	if s.debugLog != nil {
		s.debugLog.Log("tool_proxy_request", map[string]interface{}{
			"stage":      s.stage,
			"raw_input":  input,
			"normalized": buildRequestView(req),
		})
		if len(normalizationSteps) > 0 {
			s.debugLog.Log("tool_proxy_normalization", map[string]interface{}{
				"stage":   s.stage,
				"steps":   normalizationSteps,
				"request": buildRequestView(req),
			})
		}
	}
	if err != nil {
		resp := errorResponse(req, err.Error())
		resp.Diagnostics = buildDiagnostics(input, req, normalizationSteps, nil, nil, selectionOutcome{}, resp.Status, err.Error())
		resp.Diagnostics.FallbackAttempts = append([]domain.FallbackAttempt(nil), fallbackTraces...)
		if repaired, traces := s.tryFallback(ctx, input, req, resp.Diagnostics, domain.FallbackLayerRouter, domain.FallbackTriggerInputInvalid, err.Error(), fallbackAttempt, fallbackTraces); repaired != nil {
			return s.execute(ctx, repaired, fallbackAttempt+1, traces)
		}
		if s.debugLog != nil {
			s.debugLog.Log("tool_proxy_response", map[string]interface{}{
				"stage":   s.stage,
				"status":  resp.Status,
				"error":   resp.Error,
				"request": resp.Request,
			})
		}
		return resp, nil
	}

	adapter, ok := s.adapters[req.Area]
	if !ok {
		resp := errorResponse(req, fmt.Sprintf("adapter %q is not configured", req.Area))
		resp.Diagnostics = buildDiagnostics(input, req, normalizationSteps, nil, nil, selectionOutcome{}, resp.Status, resp.Error.Message)
		resp.Diagnostics.FallbackAttempts = append([]domain.FallbackAttempt(nil), fallbackTraces...)
		return resp, nil
	}

	selection, retrieval := s.selectCapability(ctx, adapter, req)
	if s.debugLog != nil {
		s.debugLog.Log("tool_proxy_selection", map[string]interface{}{
			"stage":      s.stage,
			"adapter":    req.Area,
			"capability": selection.capability.ID,
			"confidence": selection.confidence,
			"status":     selection.status,
			"candidates": selection.publicCandidates,
			"retrieval":  retrieval,
			"request":    buildRequestView(req),
		})
	}
	if selection.status == "no_match" {
		resp := &Response{
			Status:     selection.status,
			Adapter:    string(req.Area),
			Retrieval:  retrieval,
			Request:    buildRequestView(req),
			Candidates: selection.publicCandidates,
			Error:      &ErrorInfo{Message: "no capability matched the request"},
		}
		resp.Diagnostics = buildDiagnostics(input, req, normalizationSteps, adapter, retrieval, selection, resp.Status, resp.Error.Message)
		resp.Diagnostics.FallbackAttempts = append([]domain.FallbackAttempt(nil), fallbackTraces...)
		if repaired, traces := s.tryFallback(ctx, input, req, resp.Diagnostics, domain.FallbackLayerRouter, domain.FallbackTriggerNoMatch, resp.Error.Message, fallbackAttempt, fallbackTraces); repaired != nil {
			return s.execute(ctx, repaired, fallbackAttempt+1, traces)
		}
		if completed, ok := s.tryProgramFallback(ctx, input, req, adapter, retrieval, selection, normalizationSteps, fallbackTraces, resp.Error.Message); ok {
			return completed, nil
		}
		if s.debugLog != nil {
			s.debugLog.Log("tool_proxy_response", resp)
		}
		return resp, nil
	}
	if selection.status == "ambiguous" {
		resp := &Response{
			Status:     selection.status,
			Adapter:    string(req.Area),
			Retrieval:  retrieval,
			Request:    buildRequestView(req),
			Candidates: selection.publicCandidates,
			Error:      &ErrorInfo{Message: "multiple capabilities matched with the same score"},
		}
		resp.Diagnostics = buildDiagnostics(input, req, normalizationSteps, adapter, retrieval, selection, resp.Status, resp.Error.Message)
		resp.Diagnostics.FallbackAttempts = append([]domain.FallbackAttempt(nil), fallbackTraces...)
		if repaired, traces := s.tryFallback(ctx, input, req, resp.Diagnostics, domain.FallbackLayerRouter, domain.FallbackTriggerAmbiguous, resp.Error.Message, fallbackAttempt, fallbackTraces); repaired != nil {
			return s.execute(ctx, repaired, fallbackAttempt+1, traces)
		}
		if s.debugLog != nil {
			s.debugLog.Log("tool_proxy_response", resp)
		}
		return resp, nil
	}

	result, err := adapter.Execute(ctx, selection.capability, req)
	if err != nil {
		resp := &Response{
			Status:       "failed",
			Adapter:      string(req.Area),
			CapabilityID: selection.capability.ID,
			Confidence:   selection.confidence,
			Retrieval:    retrieval,
			Request:      buildRequestView(req),
			Candidates:   selection.publicCandidates,
			Error:        &ErrorInfo{Message: err.Error()},
		}
		resp.Diagnostics = buildDiagnostics(input, req, normalizationSteps, adapter, retrieval, selection, resp.Status, err.Error())
		resp.Diagnostics.FallbackAttempts = append([]domain.FallbackAttempt(nil), fallbackTraces...)
		if repaired, traces := s.tryFallback(ctx, input, req, resp.Diagnostics, domain.FallbackLayerAdapter, domain.FallbackTriggerAdapterFailure, err.Error(), fallbackAttempt, fallbackTraces); repaired != nil {
			return s.execute(ctx, repaired, fallbackAttempt+1, traces)
		}
		if s.debugLog != nil {
			s.debugLog.Log("tool_proxy_response", resp)
		}
		return resp, nil
	}

	payload, extraEvidence := s.inlineOrArtifact(result.Payload, req, selection.capability.ID)
	evidence := append([]Evidence(nil), result.Evidence...)
	evidence = append(evidence, extraEvidence...)
	resp := &Response{
		Status:       "completed",
		Adapter:      string(req.Area),
		CapabilityID: selection.capability.ID,
		Confidence:   selection.confidence,
		Retrieval:    retrieval,
		Request:      buildRequestView(req),
		Result:       payload,
		Evidence:     evidence,
		Candidates:   selection.publicCandidates[:1],
	}
	resp.Diagnostics = buildDiagnostics(input, req, normalizationSteps, adapter, retrieval, selection, resp.Status, "")
	resp.Diagnostics.FallbackAttempts = append([]domain.FallbackAttempt(nil), fallbackTraces...)
	if s.debugLog != nil {
		s.debugLog.Log("tool_proxy_response", resp)
	}
	return resp, nil
}

func (s *Service) tryProgramFallback(ctx context.Context, input *Input, req *Request, adapter Adapter, retrieval *RetrievalInfo, selection selectionOutcome, normalizationSteps []string, traces []domain.FallbackAttempt, message string) (*Response, bool) {
	if s == nil || s.programFallback == nil || req == nil {
		return nil, false
	}
	diagnostics := buildDiagnostics(input, req, normalizationSteps, adapter, retrieval, selection, "no_match", message)
	diagnostics.FallbackAttempts = append([]domain.FallbackAttempt(nil), traces...)
	result, err := s.programFallback.Handle(ctx, ProgramFallbackRequest{
		Input:       input,
		Request:     req,
		Diagnostics: diagnostics,
		AllowWrite:  req.Action == ActionWrite || req.Action == ActionConditionalWrite,
	})
	attempt := domain.FallbackAttempt{
		Layer:    domain.FallbackLayerRouter,
		Trigger:  domain.FallbackTriggerNoMatch,
		Attempt:  len(traces) + 1,
		ToolName: domain.ToolName("tool_api_program"),
	}
	if err != nil {
		attempt.Outcome = domain.FallbackOutcomeError
		attempt.Summary = err.Error()
		attempt.Details = mustJSON(map[string]string{"error": err.Error(), "message": message})
		diagnostics.FallbackAttempts = append(diagnostics.FallbackAttempts, attempt)
		return nil, false
	}
	if result == nil {
		attempt.Outcome = domain.FallbackOutcomeNoop
		attempt.Summary = "program fallback returned no result"
		diagnostics.FallbackAttempts = append(diagnostics.FallbackAttempts, attempt)
		return nil, false
	}
	attempt.Outcome = domain.FallbackOutcomeSwitchTool
	attempt.Summary = firstNonEmptyProgramSummary(result.Summary, "resolved by synthesized go program")
	diagnostics.FallbackAttempts = append(diagnostics.FallbackAttempts, attempt)
	return &Response{
		Status:       "completed",
		Adapter:      "program",
		CapabilityID: "program_fallback",
		Request:      buildRequestView(req),
		Result:       result.Payload,
		Evidence:     append([]Evidence(nil), result.Evidence...),
		Diagnostics:  diagnostics,
	}, true
}

func firstNonEmptyProgramSummary(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (s *Service) tryFallback(ctx context.Context, input *Input, req *Request, diagnostics *Diagnostics, layer domain.FallbackLayer, trigger domain.FallbackTrigger, message string, attempt int, traces []domain.FallbackAttempt) (*Input, []domain.FallbackAttempt) {
	if s == nil || s.fallback == nil {
		return nil, traces
	}
	limit := s.routerFallbackMaxAttempts
	if layer == domain.FallbackLayerAdapter {
		limit = s.adapterFallbackMaxAttempts
	}
	if attempt >= limit {
		return nil, traces
	}
	detailBytes, _ := jsonMarshal(diagnostics)
	decision, err := s.fallback.Handle(ctx, domain.FallbackRequest{
		Layer:      layer,
		Trigger:    trigger,
		Attempt:    attempt + 1,
		ToolName:   domain.ToolName("tool_proxy"),
		Context:    string(detailBytes),
		AllowWrite: req != nil && (req.Action == ActionWrite || req.Action == ActionConditionalWrite),
	})
	trace := domain.FallbackAttempt{
		Layer:    layer,
		Trigger:  trigger,
		Attempt:  attempt + 1,
		ToolName: domain.ToolName("tool_proxy"),
	}
	if err != nil {
		trace.Outcome = domain.FallbackOutcomeError
		trace.Summary = err.Error()
		trace.Details = mustJSON(map[string]string{"error": err.Error(), "message": message})
		return nil, append(traces, trace)
	}
	if decision == nil {
		trace.Outcome = domain.FallbackOutcomeNoop
		trace.Summary = "fallback returned no decision"
		trace.Details = mustJSON(map[string]string{"message": message})
		return nil, append(traces, trace)
	}
	trace.Outcome = decision.Outcome
	trace.Summary = decision.Summary
	trace.Details = mustJSON(decision)
	out := append(traces, trace)
	if (decision.Outcome == domain.FallbackOutcomeRetrySameLayer || decision.Outcome == domain.FallbackOutcomeReroute) && len(decision.Arguments) > 0 {
		var repaired Input
		if err := json.Unmarshal(decision.Arguments, &repaired); err == nil {
			currentRaw, _ := json.Marshal(input)
			repairedRaw, _ := json.Marshal(repaired)
			if strings.TrimSpace(string(currentRaw)) == strings.TrimSpace(string(repairedRaw)) {
				trace.Outcome = domain.FallbackOutcomeNoop
				trace.Summary = strings.TrimSpace(decision.Summary)
				if trace.Summary == "" {
					trace.Summary = "repaired request matched the original request"
				}
				trace.Details = mustJSON(map[string]interface{}{
					"decision": decision,
					"reason":   "identical_repaired_request",
				})
				return nil, append(traces, trace)
			}
			return &repaired, out
		}
	}
	return nil, out
}

func (s *Service) selectCapability(ctx context.Context, adapter Adapter, req *Request) (selectionOutcome, *RetrievalInfo) {
	if s.rag != nil {
		entries, candidates, retrieval, err := s.rag.search(ctx, req)
		if err == nil && len(entries) > 0 {
			capabilities := make([]CapabilityDoc, 0, len(entries))
			for _, entry := range entries {
				if entry.Area != req.Area {
					continue
				}
				capabilities = append(capabilities, entry.Capability)
			}
			if len(capabilities) > 0 {
				return selectCapabilityDetailed(capabilities, req, candidates), &retrieval
			}
		}
	}
	selection := selectCapabilityDetailed(adapter.Capabilities(), req, nil)
	retrieval := &RetrievalInfo{Mode: "lexical"}
	if s.rag != nil {
		s.rag.recordQuery("lexical", "")
	}
	return selection, retrieval
}

func (s *Service) RAGStatus() RAGStatus {
	if s == nil || s.rag == nil {
		return RAGStatus{Enabled: false}
	}
	return s.rag.status()
}

func (s *Service) StatusString() string {
	status := s.RAGStatus()
	if !status.Enabled {
		return "Tool Proxy RAG\n  enabled        false\n  stage          " + string(s.stage)
	}
	var b strings.Builder
	b.WriteString("Tool Proxy RAG\n")
	b.WriteString("  enabled        true\n")
	b.WriteString(fmt.Sprintf("  stage          %s\n", s.stage))
	if status.Mode != "" {
		b.WriteString(fmt.Sprintf("  mode           %s\n", status.Mode))
	}
	if status.EmbeddingModel != "" {
		b.WriteString(fmt.Sprintf("  model          %s\n", status.EmbeddingModel))
	}
	if status.ModelRepo != "" {
		b.WriteString(fmt.Sprintf("  repo           %s\n", status.ModelRepo))
	}
	if status.Backend != "" {
		b.WriteString(fmt.Sprintf("  backend        %s\n", status.Backend))
	}
	if status.BackendPreference != "" {
		b.WriteString(fmt.Sprintf("  backend pref   %s\n", status.BackendPreference))
	}
	if status.TopK > 0 {
		b.WriteString(fmt.Sprintf("  top k          %d\n", status.TopK))
	}
	b.WriteString(fmt.Sprintf("  indexed        %t\n", status.Indexed))
	b.WriteString(fmt.Sprintf("  docs           %d\n", status.IndexedDocs))
	if status.CacheDir != "" {
		b.WriteString(fmt.Sprintf("  cache dir      %s\n", status.CacheDir))
	}
	if status.LastSyncAt != nil {
		b.WriteString(fmt.Sprintf("  last sync      %s\n", status.LastSyncAt.Format(time.RFC3339)))
	}
	if status.LastQueryAt != nil {
		b.WriteString(fmt.Sprintf("  last query     %s\n", status.LastQueryAt.Format(time.RFC3339)))
	}
	if status.LastQueryMode != "" {
		b.WriteString(fmt.Sprintf("  query mode     %s\n", status.LastQueryMode))
	}
	if status.LastQueryError != "" {
		b.WriteString(fmt.Sprintf("  query error    %s\n", status.LastQueryError))
	} else if status.LastError != "" {
		b.WriteString(fmt.Sprintf("  last error     %s\n", status.LastError))
	}
	return strings.TrimRight(b.String(), "\n")
}

func normalizeInput(input *Input) (*Request, error) {
	req, _, err := normalizeInputForStage(input, StageBaseline)
	return req, err
}

func normalizeInputForStage(input *Input, stage OptimizationStage) (*Request, []string, error) {
	if input == nil {
		return nil, nil, fmt.Errorf("tool proxy input is required")
	}
	stage = NormalizeStage(string(stage))
	var steps []string

	req := &Request{
		Action:       Action(strings.ToLower(strings.TrimSpace(input.Action))),
		TargetKind:   TargetKind(strings.ToLower(strings.TrimSpace(input.TargetKind))),
		Where:        strings.TrimSpace(input.Where),
		What:         strings.TrimSpace(input.What),
		ReturnType:   ReturnType(strings.ToLower(strings.TrimSpace(input.Return))),
		ReturnDetail: strings.TrimSpace(input.ReturnDetail),
		Query:        strings.TrimSpace(input.Query),
		Constraints:  input.Constraints,
		Guard:        input.Guard,
	}
	if req.Constraints == nil {
		req.Constraints = map[string]interface{}{}
	}
	if req.Guard == nil {
		req.Guard = map[string]interface{}{}
	}

	if req.Query != "" {
		if queryPattern.MatchString(req.Query) {
			if err := applyQuery(req); err != nil {
				return req, steps, err
			}
			steps = append(steps, "parsed_query_string")
		} else if hasStructuredInput(input) {
			if req.What == "" {
				req.What = req.Query
				steps = append(steps, "promoted_query_to_what")
			}
		} else {
			return req, steps, fmt.Errorf("query must match: get <area> <where> action:<read|write|conditional-write> what:<...> return:<...>")
		}
	}
	if strings.TrimSpace(input.Area) != "" {
		req.Area = Area(strings.ToLower(strings.TrimSpace(input.Area)))
	}
	if stage.AtLeast(StageBatch) {
		steps = append(steps, normalizeBatchHints(req)...)
	}
	normalizeCompatibility(req)
	if req.Area == "" {
		return req, steps, fmt.Errorf("area is required")
	}
	if req.Action == "" {
		return req, steps, fmt.Errorf("action is required")
	}
	if req.ReturnType == "" {
		if inferred, detail := inferReturnType(input.Return); inferred != "" {
			req.ReturnType = inferred
			if req.ReturnDetail == "" {
				req.ReturnDetail = detail
			}
		}
	}
	if req.ReturnType == "" && (req.Action == ActionWrite || req.Action == ActionConditionalWrite) {
		req.ReturnType = ReturnStatus
		steps = append(steps, "defaulted_write_return_status")
	}
	if req.ReturnType == "" && req.Area == AreaFile && req.Action == ActionRead && stage.AtLeast(StageNormalize) {
		req.ReturnType = ReturnContent
		steps = append(steps, "defaulted_file_read_return_content")
	}
	if req.What == "" && req.Area == AreaFile && req.Action == ActionRead {
		req.What = "content"
		steps = append(steps, "defaulted_file_read_what_content")
	}
	if req.What == "" && req.Area == AreaFile && req.Action == ActionConditionalWrite {
		if firstConstraintString(req.Constraints, "old_string") != "" && firstConstraintString(req.Constraints, "new_string") != "" {
			req.What = "patch file"
			steps = append(steps, "inferred_conditional_write_what")
		}
	}
	if req.What == "" && req.Area == AreaFile && req.Action == ActionWrite {
		if firstConstraintString(req.Constraints, "content") != "" {
			req.What = "write file"
			steps = append(steps, "inferred_file_write_what")
		}
	}
	if stage.AtLeast(StageNormalize) {
		steps = append(steps, normalizeFileRequest(req)...)
	}
	if req.What == "" {
		return req, steps, fmt.Errorf("what is required")
	}
	if req.ReturnType == "" {
		return req, steps, fmt.Errorf("return is required")
	}
	switch req.Area {
	case AreaCode, AreaFile, AreaGit, AreaGitHub, AreaWeb:
	default:
		return req, steps, fmt.Errorf("unsupported area value %q", req.Area)
	}
	switch req.Action {
	case ActionRead, ActionWrite, ActionConditionalWrite:
	default:
		return req, steps, fmt.Errorf("unsupported action value %q", req.Action)
	}
	switch req.ReturnType {
	case ReturnSummary, ReturnContent, ReturnMatches, ReturnStatus, ReturnJSON:
	default:
		if inferred, detail := inferReturnType(input.Return); inferred != "" {
			req.ReturnType = inferred
			if req.ReturnDetail == "" {
				req.ReturnDetail = detail
			}
			steps = append(steps, "inferred_return_alias")
		} else {
			return req, steps, fmt.Errorf("unsupported return value %q", req.ReturnType)
		}
	}
	if req.TargetKind != "" {
		switch req.TargetKind {
		case TargetKindFile, TargetKindDirectory, TargetKindSymbol, TargetKindIssue, TargetKindPullRequest, TargetKindRepository, TargetKindURL, TargetKindQuery:
		default:
			return req, steps, fmt.Errorf("unsupported target_kind value %q", req.TargetKind)
		}
	}
	return req, uniqueStrings(steps), nil
}

func normalizeBatchHints(req *Request) []string {
	var steps []string
	if req == nil || req.Area != AreaFile || req.Action != ActionRead {
		return nil
	}
	if len(constraintStringList(req.Constraints, "paths")) > 1 {
		if req.What == "" {
			req.What = "batch file content"
			steps = append(steps, "defaulted_batch_read_what")
		}
		return steps
	}
	parts := splitMultiPathWhere(req.Where)
	if len(parts) <= 1 {
		return nil
	}
	req.Constraints["paths"] = parts
	req.Where = ""
	if req.What == "" {
		req.What = "batch file content"
	}
	steps = append(steps, "promoted_multi_path_where_to_constraints_paths")
	return steps
}

func normalizeFileRequest(req *Request) []string {
	var steps []string
	if req == nil || req.Area != AreaFile || req.Action != ActionRead {
		return nil
	}
	if repairFileReadPathFromWhat(req) {
		req.TargetKind = TargetKindFile
		steps = append(steps, "repaired_file_read_path_from_where_and_what")
		return steps
	}
	if req.ReturnType == "" {
		req.ReturnType = ReturnContent
		steps = append(steps, "defaulted_file_read_return_content")
	}
	if len(constraintStringList(req.Constraints, "paths")) > 1 {
		if req.What == "" {
			req.What = "batch file content"
			steps = append(steps, "defaulted_batch_read_what")
		}
		return steps
	}
	where := strings.TrimSpace(req.Where)
	if where == "" {
		return steps
	}
	if isLikelyDirectory(where) {
		req.TargetKind = TargetKindDirectory
		if req.What == "" || req.What == "content" {
			req.What = "tree directory"
			steps = append(steps, "converted_directory_read_to_tree")
		}
		if req.ReturnType == "" {
			req.ReturnType = ReturnContent
		}
		return steps
	}
	if !looksLikePath(where) {
		if pattern := deriveSearchPattern(req); pattern != "" {
			req.TargetKind = TargetKindQuery
			req.Constraints["pattern"] = pattern
			if req.What == "" || req.What == "content" {
				req.What = "search files"
			}
			if req.ReturnType == ReturnContent {
				req.ReturnType = ReturnMatches
			}
			steps = append(steps, "converted_non_path_file_read_to_search")
		}
	}
	return steps
}

func repairFileReadPathFromWhat(req *Request) bool {
	if req == nil || req.Area != AreaFile || req.Action != ActionRead {
		return false
	}
	where := strings.TrimSpace(req.Where)
	what := strings.TrimSpace(req.What)
	if where == "" || what == "" {
		return false
	}
	if !isLikelyDirectory(where) {
		return false
	}
	if (!looksLikePath(what) && !looksLikeFileBasename(what)) || strings.Contains(what, " ") {
		return false
	}
	req.Where = filepath.ToSlash(filepath.Join(where, what))
	req.What = "content"
	return true
}

func looksLikeFileBasename(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.Contains(value, " ") || strings.Contains(value, "/") {
		return false
	}
	return strings.HasPrefix(value, ".") || strings.Contains(value, ".")
}

func splitMultiPathWhere(where string) []string {
	where = strings.TrimSpace(where)
	if where == "" {
		return nil
	}
	sep := "\n"
	if !strings.Contains(where, "\n") && strings.Contains(where, ",") {
		sep = ","
	}
	parts := strings.Split(where, sep)
	var out []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || !looksLikePath(part) {
			return nil
		}
		out = append(out, part)
	}
	if len(out) <= 1 {
		return nil
	}
	return out
}

func isLikelyDirectory(where string) bool {
	where = strings.TrimSpace(where)
	if where == "" {
		return false
	}
	if strings.HasSuffix(where, "/") || where == "." || where == ".." {
		return true
	}
	info, err := os.Stat(where)
	return err == nil && info.IsDir()
}

func hasStructuredInput(input *Input) bool {
	if input == nil {
		return false
	}
	return strings.TrimSpace(input.Area) != "" ||
		strings.TrimSpace(input.Action) != "" ||
		strings.TrimSpace(input.Where) != "" ||
		strings.TrimSpace(input.What) != "" ||
		strings.TrimSpace(input.Return) != ""
}

func normalizeCompatibility(req *Request) {
	if req == nil {
		return
	}
	if req.Area == AreaWeb && req.TargetKind == TargetKindURL {
		if repo, number, ok := parseGitHubIssueURL(req.Where); ok {
			req.Area = AreaGitHub
			req.TargetKind = TargetKindIssue
			req.Where = fmt.Sprintf("%s#%d", repo, number)
			if req.What == "" {
				req.What = "issue details"
			}
			if req.ReturnType == "" {
				req.ReturnType = ReturnContent
			}
		}
		if req.What == "" && (strings.HasPrefix(req.Where, "http://") || strings.HasPrefix(req.Where, "https://")) {
			req.What = "fetch page"
		}
	}
	if req.Area == AreaGitHub && (req.TargetKind == TargetKindIssue || req.TargetKind == TargetKindPullRequest) {
		if repo, number, ok := parseGitHubIssueURL(req.Where); ok {
			req.Where = fmt.Sprintf("%s#%d", repo, number)
		} else if repo := parseRepoOnly(req.Where); repo != "" {
			numberText := strings.TrimSpace(strings.TrimPrefix(req.What, "#"))
			if numberText != "" {
				if number, err := strconv.Atoi(numberText); err == nil && number > 0 {
					req.Where = fmt.Sprintf("%s#%d", repo, number)
				}
			}
		}
		if req.What == "" {
			req.What = "issue details"
		}
		if req.ReturnType == "" {
			req.ReturnType = ReturnContent
		}
	}
}

func applyQuery(req *Request) error {
	match := queryPattern.FindStringSubmatch(req.Query)
	if len(match) != 6 {
		return fmt.Errorf("query must match: get <area> <where> action:<read|write|conditional-write> what:<...> return:<...>")
	}
	req.Area = Area(strings.ToLower(strings.TrimSpace(match[1])))
	if req.Where == "" {
		req.Where = strings.TrimSpace(match[2])
	}
	if req.Action == "" {
		req.Action = Action(strings.ToLower(strings.TrimSpace(match[3])))
	}
	if req.What == "" {
		req.What = strings.TrimSpace(match[4])
	}
	if req.ReturnType == "" {
		req.ReturnType = ReturnType(strings.ToLower(strings.TrimSpace(match[5])))
	}
	return nil
}

func selectCapability(capabilities []CapabilityDoc, req *Request) (CapabilityDoc, int, []CapabilityCandidate, string) {
	type scored struct {
		doc   CapabilityDoc
		score int
	}
	scoredDocs := make([]scored, 0, len(capabilities))
	for _, capability := range capabilities {
		if len(capability.Actions) > 0 && !capabilitySupportsAction(capability, req.Action) {
			scoredDocs = append(scoredDocs, scored{doc: capability, score: 0})
			continue
		}
		if req.TargetKind != "" && len(capability.TargetKinds) > 0 && !capabilitySupportsTargetKind(capability, req.TargetKind) {
			scoredDocs = append(scoredDocs, scored{doc: capability, score: 0})
			continue
		}
		if len(capability.Returns) > 0 && !capabilitySupportsReturn(capability, req.ReturnType) {
			scoredDocs = append(scoredDocs, scored{doc: capability, score: 0})
			continue
		}
		score := capabilityScore(capability, req)
		scoredDocs = append(scoredDocs, scored{doc: capability, score: score})
	}
	sort.Slice(scoredDocs, func(i, j int) bool {
		if scoredDocs[i].score == scoredDocs[j].score {
			return scoredDocs[i].doc.ID < scoredDocs[j].doc.ID
		}
		return scoredDocs[i].score > scoredDocs[j].score
	})

	candidates := make([]CapabilityCandidate, 0, len(scoredDocs))
	for _, item := range scoredDocs {
		candidates = append(candidates, CapabilityCandidate{ID: item.doc.ID, Score: item.score})
	}
	if len(scoredDocs) == 0 || scoredDocs[0].score <= 0 {
		return CapabilityDoc{}, 0, candidates, "no_match"
	}
	if len(scoredDocs) > 1 && scoredDocs[1].score == scoredDocs[0].score {
		return scoredDocs[0].doc, scoredDocs[0].score, candidates[:2], "ambiguous"
	}
	return scoredDocs[0].doc, scoredDocs[0].score, candidates, "completed"
}

func capabilityScore(capability CapabilityDoc, req *Request) int {
	queryTokens := tokenSet(strings.Join([]string{string(req.Action), string(req.TargetKind), string(req.ReturnType), req.Where, req.What, req.ReturnDetail, req.Query}, " "))
	if len(queryTokens) == 0 {
		return 0
	}
	score := 0
	for token := range queryTokens {
		if containsToken(capability.Description, token) {
			score += 3
		}
		for _, keyword := range capability.Keywords {
			if containsToken(keyword, token) {
				score += 4
			}
		}
		for _, hint := range capability.WhereHints {
			if containsToken(hint, token) {
				score += 2
			}
		}
		for _, hint := range capability.ReturnHints {
			if containsToken(hint, token) {
				score += 2
			}
		}
	}
	switch detectWhereKind(req.Where) {
	case "file":
		if hasHint(capability.WhereHints, "file") {
			score += 5
		}
	case "dir":
		if hasHint(capability.WhereHints, "dir") || hasHint(capability.WhereHints, "directory") {
			score += 5
		}
	case "url":
		if hasHint(capability.WhereHints, "url") {
			score += 5
		}
	case "repo":
		if hasHint(capability.WhereHints, "repo") {
			score += 5
		}
	}
	if capability.ID == "file_batch_read" {
		if len(constraintStringList(req.Constraints, "paths")) <= 1 {
			return 0
		}
		score += 100
	}
	return score
}

func (s *Service) inlineOrArtifact(payload interface{}, req *Request, capabilityID string) (interface{}, []Evidence) {
	data, err := jsonMarshal(payload)
	if err != nil || s.artifactStore == nil || len(data) <= s.artifactCutoff {
		return payload, nil
	}
	ref, err := s.artifactStore.PutText(domain.NewConversationID(), "tool_proxy", map[string]string{
		"adapter":    string(req.Area),
		"action":     string(req.Action),
		"return":     string(req.ReturnType),
		"capability": capabilityID,
	}, string(data))
	if err != nil {
		return payload, nil
	}
	return map[string]interface{}{
			"artifact_handle": ref.Handle,
			"summary":         ref.Summary,
		}, []Evidence{{
			Kind:     "artifact",
			Location: ref.Handle,
			Label:    "Large proxy result",
			Artifact: &ref,
		}}
}

func buildRequestView(req *Request) RequestView {
	view := RequestView{
		Area:         string(req.Area),
		Action:       string(req.Action),
		TargetKind:   string(req.TargetKind),
		Where:        req.Where,
		What:         req.What,
		Return:       string(req.ReturnType),
		ReturnDetail: req.ReturnDetail,
		Query:        req.Query,
		Constraints:  req.Constraints,
		Guard:        req.Guard,
	}
	if len(view.Constraints) == 0 {
		view.Constraints = nil
	}
	if len(view.Guard) == 0 {
		view.Guard = nil
	}
	return view
}

func errorResponse(req *Request, message string) *Response {
	view := RequestView{}
	if req != nil {
		view = buildRequestView(req)
	}
	return &Response{
		Status:  "failed",
		Request: view,
		Error:   &ErrorInfo{Message: message},
	}
}

func capabilitySupportsAction(capability CapabilityDoc, action Action) bool {
	for _, candidate := range capability.Actions {
		if candidate == action {
			return true
		}
	}
	return false
}

func capabilitySupportsTargetKind(capability CapabilityDoc, kind TargetKind) bool {
	for _, candidate := range capability.TargetKinds {
		if candidate == kind {
			return true
		}
	}
	return false
}

func capabilitySupportsReturn(capability CapabilityDoc, rt ReturnType) bool {
	for _, candidate := range capability.Returns {
		if candidate == rt {
			return true
		}
	}
	return false
}

func inferReturnType(raw string) (ReturnType, string) {
	value := strings.TrimSpace(strings.ToLower(raw))
	switch {
	case value == "":
		return "", ""
	case value == string(ReturnSummary), value == string(ReturnContent), value == string(ReturnMatches), value == string(ReturnStatus), value == string(ReturnJSON):
		return ReturnType(value), ""
	case value == "head", value == "slice":
		return ReturnContent, raw
	case strings.Contains(value, "match"):
		return ReturnMatches, raw
	case strings.Contains(value, "status"):
		return ReturnStatus, raw
	case strings.Contains(value, "json"):
		return ReturnJSON, raw
	case strings.Contains(value, "content"), strings.Contains(value, "text"):
		return ReturnContent, raw
	default:
		return ReturnSummary, raw
	}
}

func tokenSet(text string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, token := range splitterPattern.Split(strings.ToLower(text), -1) {
		if token == "" {
			continue
		}
		out[token] = struct{}{}
	}
	return out
}

func containsToken(haystack, token string) bool {
	_, ok := tokenSet(haystack)[token]
	return ok
}

func detectWhereKind(where string) string {
	where = strings.TrimSpace(strings.ToLower(where))
	switch {
	case strings.HasPrefix(where, "http://"), strings.HasPrefix(where, "https://"):
		return "url"
	case strings.Contains(where, "/") && strings.Contains(where, "#"):
		return "repo"
	case strings.Contains(where, "/") && strings.Contains(where, ":"):
		return "repo"
	case strings.HasSuffix(where, "/"), strings.HasPrefix(where, "./"), strings.HasPrefix(where, "../"):
		return "dir"
	case strings.Contains(where, "/"), strings.Contains(where, "."):
		return "file"
	default:
		return ""
	}
}

func hasHint(hints []string, token string) bool {
	for _, hint := range hints {
		if containsToken(hint, token) {
			return true
		}
	}
	return false
}

func jsonMarshal(value interface{}) ([]byte, error) {
	type jsonMarshaler interface {
		MarshalJSON() ([]byte, error)
	}
	if marshaler, ok := value.(jsonMarshaler); ok {
		return marshaler.MarshalJSON()
	}
	return json.MarshalIndent(value, "", "  ")
}
