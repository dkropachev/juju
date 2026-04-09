package toolproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
	runtimefs "github.com/dkropachev/juju/pkg/runtime/fs"
)

type fakeAdapter struct {
	source       Area
	capabilities []CapabilityDoc
	payload      interface{}
	err          error
}

func (a *fakeAdapter) Name() Area { return a.source }

func (a *fakeAdapter) Capabilities() []CapabilityDoc { return a.capabilities }

func (a *fakeAdapter) Execute(ctx context.Context, capability CapabilityDoc, req *Request) (*AdapterResult, error) {
	if a.err != nil {
		return nil, a.err
	}
	return &AdapterResult{Payload: a.payload}, nil
}

type fakeArtifactStore struct {
	ref domain.ArtifactRef
	got string
}

type fakeEmbedder struct{}

func (f *fakeEmbedder) ModelID() string { return "fake-e5" }

func (f *fakeEmbedder) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for _, text := range texts {
		switch {
		case strings.Contains(text, `"capability":"one"`):
			out = append(out, []float32{1, 0})
		case strings.Contains(text, `"capability":"two"`):
			out = append(out, []float32{0, 1})
		default:
			out = append(out, []float32{0.5, 0.5})
		}
	}
	return out, nil
}

func (f *fakeEmbedder) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	if strings.Contains(text, "needle") {
		return []float32{0, 1}, nil
	}
	return []float32{1, 0}, nil
}

type fakeVectorStore struct {
	results []VectorSearchResult
}

type conditionalFakeAdapter struct {
	source       Area
	capabilities []CapabilityDoc
	payload      interface{}
	failWhere    string
}

func (a *conditionalFakeAdapter) Name() Area { return a.source }

func (a *conditionalFakeAdapter) Capabilities() []CapabilityDoc { return a.capabilities }

func (a *conditionalFakeAdapter) Execute(ctx context.Context, capability CapabilityDoc, req *Request) (*AdapterResult, error) {
	if strings.TrimSpace(req.Where) == a.failWhere {
		return nil, fmt.Errorf("boom on %s", req.Where)
	}
	return &AdapterResult{Payload: a.payload}, nil
}

func (f *fakeVectorStore) SyncDocuments(ctx context.Context, modelID string, dimension int, docs []VectorDocument, embeddings [][]float32) (bool, error) {
	return true, nil
}

func (f *fakeVectorStore) Search(ctx context.Context, modelID string, query []float32, limit int) ([]VectorSearchResult, error) {
	return append([]VectorSearchResult(nil), f.results...), nil
}

func (s *fakeArtifactStore) PutText(conversationID domain.ConversationID, kind string, metadata map[string]string, content string) (domain.ArtifactRef, error) {
	s.got = content
	if s.ref.Handle == "" {
		s.ref = domain.ArtifactRef{
			Handle:  "artifact://toolproxy-test",
			Kind:    kind,
			Summary: "stored payload",
		}
	}
	return s.ref, nil
}

func TestNormalizeInputQuery(t *testing.T) {
	req, err := normalizeInput(&Input{
		Query: "get file ./README.md action:read what:read file contents return:content",
	})
	if err != nil {
		t.Fatalf("normalizeInput error: %v", err)
	}
	if req.Area != AreaFile || req.Action != ActionRead || req.Where != "./README.md" || req.What != "read file contents" || req.ReturnType != ReturnContent {
		t.Fatalf("unexpected request: %#v", req)
	}
}

func TestNormalizeInputStructuredQueryFallsBackToWhat(t *testing.T) {
	req, err := normalizeInput(&Input{
		Area:   "code",
		Action: "read",
		Query:  "AlternatorClient interface",
		Return: "summary",
	})
	if err != nil {
		t.Fatalf("normalizeInput error: %v", err)
	}
	if req.Area != AreaCode || req.Action != ActionRead || req.What != "AlternatorClient interface" || req.ReturnType != ReturnSummary {
		t.Fatalf("unexpected request: %#v", req)
	}
}

func TestNormalizeInputDefaultsReturnStatusForWrites(t *testing.T) {
	req, err := normalizeInput(&Input{
		Area:   "file",
		Action: "write",
		Where:  "sample.txt",
		What:   "hello",
	})
	if err != nil {
		t.Fatalf("normalizeInput error: %v", err)
	}
	if req.ReturnType != ReturnStatus {
		t.Fatalf("return type = %q, want %q", req.ReturnType, ReturnStatus)
	}
}

func TestNormalizeInputDefaultsWhatForFileReads(t *testing.T) {
	req, err := normalizeInput(&Input{
		Area:   "file",
		Action: "read",
		Where:  "sample.txt",
		Return: "content",
	})
	if err != nil {
		t.Fatalf("normalizeInput error: %v", err)
	}
	if req.What != "content" {
		t.Fatalf("what = %q, want content", req.What)
	}
}

func TestNormalizeInputAllowsConditionalWriteWithoutWhatWhenConstraintsPresent(t *testing.T) {
	req, err := normalizeInput(&Input{
		Area:   "file",
		Action: "conditional-write",
		Where:  "sample.txt",
		Return: "status",
		Constraints: map[string]interface{}{
			"old_string": "old",
			"new_string": "new",
		},
	})
	if err != nil {
		t.Fatalf("normalizeInput error: %v", err)
	}
	if req.What != "patch file" {
		t.Fatalf("what = %q, want patch file", req.What)
	}
}

func TestInputUnmarshalSupportsDottedConstraintKeys(t *testing.T) {
	var input Input
	raw := []byte(`{
		"area": "file",
		"action": "conditional-write",
		"where": "sample.txt",
		"what": "replace import",
		"constraints.old_string": "old",
		"constraints.new_string": "new"
	}`)
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if got := firstConstraintString(input.Constraints, "old_string"); got != "old" {
		t.Fatalf("old_string = %q, want old", got)
	}
	if got := firstConstraintString(input.Constraints, "new_string"); got != "new" {
		t.Fatalf("new_string = %q, want new", got)
	}
}

func TestInputUnmarshalCopiesHeadLinesIntoConstraints(t *testing.T) {
	var input Input
	raw := []byte(`{
		"area": "file",
		"action": "read",
		"where": "sample.txt",
		"return": "slice",
		"head_lines": 40
	}`)
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if got := firstConstraintInt(input.Constraints, "head_lines", 0); got != 40 {
		t.Fatalf("head_lines = %d, want 40", got)
	}
}

func TestNormalizeInputAcceptsHeadReturnAlias(t *testing.T) {
	req, err := normalizeInput(&Input{
		Area:   "file",
		Action: "read",
		Where:  "sample.txt",
		Return: "head",
	})
	if err != nil {
		t.Fatalf("normalizeInput error: %v", err)
	}
	if req.ReturnType != ReturnContent {
		t.Fatalf("return type = %q, want %q", req.ReturnType, ReturnContent)
	}
	if req.ReturnDetail != "head" {
		t.Fatalf("return detail = %q, want head", req.ReturnDetail)
	}
}

func TestServiceReturnsAmbiguousWhenScoresTie(t *testing.T) {
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaFile,
		capabilities: []CapabilityDoc{
			{ID: "one", Actions: []Action{ActionRead}, Description: "read file text", Keywords: []string{"read file"}},
			{ID: "two", Actions: []Action{ActionRead}, Description: "read file text", Keywords: []string{"read file"}},
		},
	}}, nil)

	resp, err := service.Execute(context.Background(), &Input{
		Area:   "file",
		Action: "read",
		Where:  "sample.txt",
		What:   "read file",
		Return: "content",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "ambiguous" {
		t.Fatalf("status = %q, want ambiguous", resp.Status)
	}
	if len(resp.Candidates) != 2 {
		t.Fatalf("expected 2 candidates, got %#v", resp.Candidates)
	}
	if resp.Diagnostics == nil {
		t.Fatal("expected diagnostics")
	}
	if resp.Diagnostics.Failure == nil || resp.Diagnostics.Failure.Kind != "ambiguous" || resp.Diagnostics.Failure.LikelyGapKind != "routing_heuristic" {
		t.Fatalf("unexpected failure diagnostics: %#v", resp.Diagnostics.Failure)
	}
	if len(resp.Diagnostics.CandidateAnalyses) != 2 {
		t.Fatalf("expected candidate analyses, got %#v", resp.Diagnostics.CandidateAnalyses)
	}
}

func TestServiceNoMatchDiagnosticsExplainRejectedCapabilities(t *testing.T) {
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaFile,
		capabilities: []CapabilityDoc{
			{
				ID:          "write_only",
				Actions:     []Action{ActionWrite},
				TargetKinds: []TargetKind{TargetKindFile},
				Returns:     []ReturnType{ReturnStatus},
				Description: "write file content",
				Keywords:    []string{"write file"},
			},
		},
	}}, nil)

	resp, err := service.Execute(context.Background(), &Input{
		Area:   "file",
		Action: "read",
		Where:  "sample.txt",
		What:   "read file",
		Return: "content",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "no_match" {
		t.Fatalf("status = %q, want no_match", resp.Status)
	}
	if resp.Diagnostics == nil {
		t.Fatal("expected diagnostics")
	}
	if got := resp.Diagnostics.Failure.LikelyGapKind; got != "missing_capability" {
		t.Fatalf("likely gap kind = %q, want missing_capability", got)
	}
	if len(resp.Diagnostics.Failure.MissingSupport) == 0 || resp.Diagnostics.Failure.MissingSupport[0] != "action=read" {
		t.Fatalf("unexpected missing support: %#v", resp.Diagnostics.Failure.MissingSupport)
	}
	if len(resp.Diagnostics.AreaCapabilities) != 1 || resp.Diagnostics.AreaCapabilities[0].ID != "write_only" {
		t.Fatalf("unexpected area capability snapshot: %#v", resp.Diagnostics.AreaCapabilities)
	}
	if len(resp.Diagnostics.CandidateAnalyses) != 1 {
		t.Fatalf("expected one candidate analysis, got %#v", resp.Diagnostics.CandidateAnalyses)
	}
	if resp.Diagnostics.CandidateAnalyses[0].Eligible {
		t.Fatalf("expected ineligible candidate analysis, got %#v", resp.Diagnostics.CandidateAnalyses[0])
	}
	if len(resp.Diagnostics.CandidateAnalyses[0].RejectionReasons) == 0 {
		t.Fatalf("expected rejection reasons, got %#v", resp.Diagnostics.CandidateAnalyses[0])
	}
}

func TestServiceRouterFallbackRetriesWithRepairedInput(t *testing.T) {
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaFile,
		capabilities: []CapabilityDoc{
			{ID: "file_read", Actions: []Action{ActionRead}, TargetKinds: []TargetKind{TargetKindFile}, Returns: []ReturnType{ReturnContent}, Description: "read file text", Keywords: []string{"read file"}},
		},
		payload: map[string]interface{}{"content": "ok"},
	}}, nil, WithFallback(ToolProxyFallbackHandlerFunc(func(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error) {
		if req.Layer != domain.FallbackLayerRouter || req.Trigger != domain.FallbackTriggerNoMatch {
			t.Fatalf("unexpected fallback request: %#v", req)
		}
		return &domain.FallbackDecision{
			Outcome:   domain.FallbackOutcomeRetrySameLayer,
			Summary:   "repair request",
			ToolName:  "tool_proxy",
			Arguments: json.RawMessage(`{"area":"file","action":"read","where":"sample.txt","what":"read file","return":"content"}`),
		}, nil
	})))

	resp, err := service.Execute(context.Background(), &Input{
		Area:   "file",
		Action: "read",
		Where:  "README.md",
		What:   "summarize issue",
		Return: "status",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "completed" {
		t.Fatalf("status = %q, want completed", resp.Status)
	}
	if resp.Diagnostics == nil || len(resp.Diagnostics.FallbackAttempts) != 1 {
		t.Fatalf("expected one fallback attempt, got %#v", resp.Diagnostics)
	}
	if got := resp.Diagnostics.FallbackAttempts[0].Layer; got != domain.FallbackLayerRouter {
		t.Fatalf("fallback layer = %q, want router", got)
	}
}

func TestServiceProgramFallbackCompletesNoMatch(t *testing.T) {
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaFile,
		capabilities: []CapabilityDoc{
			{
				ID:          "write_only",
				Actions:     []Action{ActionWrite},
				TargetKinds: []TargetKind{TargetKindFile},
				Returns:     []ReturnType{ReturnStatus},
				Description: "write file content",
				Keywords:    []string{"write file"},
			},
		},
	}}, nil, WithProgramFallback(ProgramFallbackHandlerFunc(func(ctx context.Context, req ProgramFallbackRequest) (*ProgramFallbackResult, error) {
		if req.Request == nil || req.Request.Area != AreaFile {
			t.Fatalf("unexpected program request: %#v", req.Request)
		}
		return &ProgramFallbackResult{
			Summary: "resolved by program",
			Payload: map[string]interface{}{
				"summary": "resolved by program",
				"result":  map[string]interface{}{"content": "synthesized"},
			},
		}, nil
	})))

	resp, err := service.Execute(context.Background(), &Input{
		Area:   "file",
		Action: "read",
		Where:  "sample.txt",
		What:   "read file",
		Return: "content",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "completed" || resp.Adapter != "program" || resp.CapabilityID != "program_fallback" {
		t.Fatalf("unexpected program fallback response: %#v", resp)
	}
	if resp.Diagnostics == nil || len(resp.Diagnostics.FallbackAttempts) == 0 {
		t.Fatalf("expected fallback attempts in diagnostics, got %#v", resp.Diagnostics)
	}
	if got := resp.Diagnostics.FallbackAttempts[len(resp.Diagnostics.FallbackAttempts)-1].Outcome; got != domain.FallbackOutcomeSwitchTool {
		t.Fatalf("fallback outcome = %q, want %q", got, domain.FallbackOutcomeSwitchTool)
	}
}

func TestServiceAdapterFallbackRetriesAfterExecutionFailure(t *testing.T) {
	service := NewService([]Adapter{&conditionalFakeAdapter{
		source: AreaFile,
		capabilities: []CapabilityDoc{
			{ID: "file_read", Actions: []Action{ActionRead}, TargetKinds: []TargetKind{TargetKindFile}, Returns: []ReturnType{ReturnContent}, Description: "read file text", Keywords: []string{"read file"}},
		},
		payload:   map[string]interface{}{"content": "ok"},
		failWhere: "broken.txt",
	}}, nil, WithFallback(ToolProxyFallbackHandlerFunc(func(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error) {
		if req.Layer != domain.FallbackLayerAdapter || req.Trigger != domain.FallbackTriggerAdapterFailure {
			t.Fatalf("unexpected fallback request: %#v", req)
		}
		return &domain.FallbackDecision{
			Outcome:   domain.FallbackOutcomeRetrySameLayer,
			Summary:   "repair adapter execution",
			ToolName:  "tool_proxy",
			Arguments: json.RawMessage(`{"area":"file","action":"read","where":"fixed.txt","what":"read file","return":"content"}`),
		}, nil
	})))

	resp, err := service.Execute(context.Background(), &Input{
		Area:   "file",
		Action: "read",
		Where:  "broken.txt",
		What:   "read file",
		Return: "content",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "completed" {
		t.Fatalf("status = %q, want completed", resp.Status)
	}
	if resp.Diagnostics == nil || len(resp.Diagnostics.FallbackAttempts) != 1 {
		t.Fatalf("expected one adapter fallback attempt, got %#v", resp.Diagnostics)
	}
	if got := resp.Diagnostics.FallbackAttempts[0].Layer; got != domain.FallbackLayerAdapter {
		t.Fatalf("fallback layer = %q, want adapter", got)
	}
}

func TestServiceStoresLargePayloadAsArtifact(t *testing.T) {
	store := &fakeArtifactStore{}
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaFile,
		capabilities: []CapabilityDoc{
			{ID: "read", Actions: []Action{ActionRead}, Description: "read file", Keywords: []string{"read file"}},
		},
		payload: map[string]interface{}{
			"content": strings.Repeat("x", 5000),
		},
	}}, store)

	resp, err := service.Execute(context.Background(), &Input{
		Area:   "file",
		Action: "read",
		Where:  "sample.txt",
		What:   "read file",
		Return: "json",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "completed" {
		t.Fatalf("status = %q, want completed", resp.Status)
	}
	result, ok := resp.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("result type = %T, want map", resp.Result)
	}
	if result["artifact_handle"] != "artifact://toolproxy-test" {
		t.Fatalf("artifact handle = %#v", result["artifact_handle"])
	}
	if len(resp.Evidence) == 0 || resp.Evidence[0].Artifact == nil {
		t.Fatalf("expected artifact evidence, got %#v", resp.Evidence)
	}
	if store.got == "" {
		t.Fatal("expected payload to be stored")
	}
}

func TestFileWriteAcceptsWhatAsContentFallback(t *testing.T) {
	dir := t.TempDir()
	adapter := NewFileAdapter(dir, nil, func(input *runtimefs.WriteInput) domain.ToolOutput {
		if input == nil || input.Content != "hello" {
			t.Fatalf("unexpected write input: %#v", input)
		}
		return domain.NewTextToolOutput("ok")
	}, nil, nil, StageBaseline)

	result, err := adapter.Execute(context.Background(), CapabilityDoc{ID: "file_write"}, &Request{
		Area:        AreaFile,
		Action:      ActionWrite,
		TargetKind:  TargetKindFile,
		Where:       "sample.txt",
		What:        "hello",
		ReturnType:  ReturnStatus,
		Constraints: map[string]interface{}{},
		Guard:       map[string]interface{}{},
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
}

func TestServiceUsesRAGRetrieval(t *testing.T) {
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaFile,
		capabilities: []CapabilityDoc{
			{ID: "one", Actions: []Action{ActionRead}, Returns: []ReturnType{ReturnContent}, Description: "needle capability alpha", Keywords: []string{"needle"}},
			{ID: "two", Actions: []Action{ActionRead}, Returns: []ReturnType{ReturnContent}, Description: "needle capability beta", Keywords: []string{"needle"}},
		},
	}}, nil,
		WithRAG(&fakeEmbedder{}, &fakeVectorStore{results: []VectorSearchResult{{Key: "file:two", Distance: 0.01}}}),
		WithRAGTopK(1),
	)

	resp, err := service.Execute(context.Background(), &Input{
		Area:   "file",
		Action: "read",
		Where:  "sample.txt",
		What:   "needle",
		Return: "content",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "completed" {
		t.Fatalf("status = %q, want completed", resp.Status)
	}
	if resp.CapabilityID != "two" {
		t.Fatalf("capability_id = %q, want two", resp.CapabilityID)
	}
	if resp.Retrieval == nil || resp.Retrieval.Mode != "rag" {
		t.Fatalf("expected rag retrieval metadata, got %#v", resp.Retrieval)
	}
}

func TestServiceSupportsGitArea(t *testing.T) {
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaGit,
		capabilities: []CapabilityDoc{
			{ID: "git_changed_files", Actions: []Action{ActionRead}, Returns: []ReturnType{ReturnMatches}, Description: "git changed files", Keywords: []string{"git changed files"}},
		},
		payload: map[string]interface{}{"ok": true},
	}}, nil)

	resp, err := service.Execute(context.Background(), &Input{
		Area:   "git",
		Action: "read",
		Where:  ".",
		What:   "list changed files",
		Return: "matches",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "completed" || resp.Adapter != "git" {
		t.Fatalf("unexpected response: %#v", resp)
	}
}

func TestServiceSupportsGitHubIssueWithSplitRepoAndNumber(t *testing.T) {
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaGitHub,
		capabilities: []CapabilityDoc{
			{
				ID:          "github_issue",
				Actions:     []Action{ActionRead},
				TargetKinds: []TargetKind{TargetKindIssue},
				Returns:     []ReturnType{ReturnSummary, ReturnContent, ReturnJSON},
				Description: "Fetch a GitHub issue",
				Keywords:    []string{"issue github"},
				WhereHints:  []string{"owner/repo#123"},
			},
		},
		payload: map[string]interface{}{"ok": true},
	}}, nil)

	resp, err := service.Execute(context.Background(), &Input{
		Area:       "github",
		Action:     "read",
		TargetKind: "issue",
		Where:      "scylladb/alternator-client-java",
		What:       "35",
		Return:     "content",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "completed" || resp.Adapter != "github" {
		t.Fatalf("unexpected response: %#v", resp)
	}
	if got := resp.Request.Where; got != "scylladb/alternator-client-java#35" {
		t.Fatalf("request.where = %q, want scylladb/alternator-client-java#35", got)
	}
}

func TestServiceRewritesGitHubIssueURLFromWebRequest(t *testing.T) {
	service := NewService([]Adapter{&fakeAdapter{
		source: AreaGitHub,
		capabilities: []CapabilityDoc{
			{
				ID:          "github_issue",
				Actions:     []Action{ActionRead},
				TargetKinds: []TargetKind{TargetKindIssue},
				Returns:     []ReturnType{ReturnSummary, ReturnContent, ReturnJSON},
				Description: "Fetch a GitHub issue",
				Keywords:    []string{"issue github"},
				WhereHints:  []string{"owner/repo#123 https://github.com/owner/repo/issues/123"},
			},
		},
		payload: map[string]interface{}{"ok": true},
	}}, nil)

	resp, err := service.Execute(context.Background(), &Input{
		Area:       "web",
		Action:     "read",
		TargetKind: "url",
		Where:      "https://github.com/scylladb/alternator-client-java/issues/35",
		Return:     "content",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if resp.Status != "completed" || resp.Adapter != "github" {
		t.Fatalf("unexpected response: %#v", resp)
	}
	if got := resp.Request.Where; got != "scylladb/alternator-client-java#35" {
		t.Fatalf("request.where = %q, want scylladb/alternator-client-java#35", got)
	}
}

func TestBuildGitHubRequestSupportsIssueURL(t *testing.T) {
	req := &Request{
		Area:       AreaGitHub,
		Action:     ActionRead,
		TargetKind: TargetKindIssue,
		Where:      "https://github.com/scylladb/alternator-client-java/issues/35",
		What:       "issue details",
		ReturnType: ReturnContent,
	}
	input, evidence, err := buildGitHubRequest("github_issue", req)
	if err != nil {
		t.Fatalf("buildGitHubRequest error: %v", err)
	}
	if input.Operation != "issue_get" || input.Repo != "scylladb/alternator-client-java" || input.Number != 35 {
		t.Fatalf("unexpected request: %#v", input)
	}
	if evidence != "scylladb/alternator-client-java#35" {
		t.Fatalf("evidence = %q, want scylladb/alternator-client-java#35", evidence)
	}
}
