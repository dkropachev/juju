package introspect

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestAuditServiceToolProxyReads(t *testing.T) {
	dir := t.TempDir()
	store, err := domain.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore failed: %v", err)
	}
	defer store.Close()

	convID := domain.ConversationID(uuid.New())
	recorder := domain.NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("JUJU", "test-model", "https://api.example.com", "/tmp/project", nil)
	callID := "tp-audit"
	recorder.RecordToolCallStart(domain.ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"area":"file","action":"read","where":"README.md","what":"content","return":"content"}`),
	})
	resultText := `{"status":"ambiguous","adapter":"file","confidence":42,"request":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"diagnostics":{"raw_input":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"normalized_request":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"decision_reason":"top candidates \"one\" and \"two\" tied at score 42","failure":{"kind":"ambiguous","likely_gap_kind":"routing_heuristic","message":"multiple capabilities matched with the same score"}},"error":{"message":"multiple capabilities matched with the same score"}}`
	recorder.RecordToolCallEnd(domain.ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"area":"file","action":"read","where":"README.md","what":"content","return":"content"}`),
	}, domain.ToolResult{
		Name:   "tool_proxy",
		Output: domain.NewTextToolOutput(resultText),
	}, 11*time.Millisecond)
	recorder.RecordSessionEnd(1, nil, "completed")
	if err := store.SaveWithAnalytics(recorder.Recording(), &domain.SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	svc := NewAuditService(store)
	scope := "session"
	scopeValue := convID.String()
	limit := 5

	rowsOut := svc.ToolProxyRequestsRead(&ToolProxyRequestsReadInput{
		Scope:      &scope,
		ScopeValue: &scopeValue,
		Limit:      &limit,
	})
	if rowsOut.IsError {
		t.Fatalf("ToolProxyRequestsRead returned error: %#v", rowsOut)
	}
	if len(rowsOut.Values) == 0 || rowsOut.Values[0].Text == nil {
		t.Fatal("expected request rows text output")
	}
	var rows []domain.ToolProxyRequestRecord
	if err := json.Unmarshal([]byte(*rowsOut.Values[0].Text), &rows); err != nil {
		t.Fatalf("unmarshal request rows: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != "ambiguous" || rows[0].Error == "" || len(rows[0].Analysis) == 0 {
		t.Fatalf("unexpected request rows: %#v", rows)
	}

	statsOut := svc.ToolProxyStatsRead(&ToolProxyStatsReadInput{
		Scope:      &scope,
		ScopeValue: &scopeValue,
	})
	if statsOut.IsError {
		t.Fatalf("ToolProxyStatsRead returned error: %#v", statsOut)
	}
	if len(statsOut.Values) == 0 || statsOut.Values[0].Text == nil {
		t.Fatal("expected stats text output")
	}
	var stats domain.ToolProxyStats
	if err := json.Unmarshal([]byte(*statsOut.Values[0].Text), &stats); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	if stats.TotalRequests != 1 || stats.AmbiguousRequests != 1 || stats.FailedRequests != 0 {
		t.Fatalf("unexpected tool proxy stats: %#v", stats)
	}
}

func TestToolProxyReadFiltersRejectMissingScopeValue(t *testing.T) {
	svc := NewAuditService(nil)
	scope := "session"
	out := svc.ToolProxyRequestsRead(&ToolProxyRequestsReadInput{Scope: &scope})
	if !out.IsError {
		t.Fatal("expected missing scope_value error")
	}
}

func TestAuditServiceFallbackAttemptsRead(t *testing.T) {
	dir := t.TempDir()
	store, err := domain.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore failed: %v", err)
	}
	defer store.Close()

	convID := domain.ConversationID(uuid.New())
	recorder := domain.NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("JUJU", "test-model", "https://api.example.com", "/tmp/project", nil)
	recorder.RecordFallbackAttempt(domain.FallbackAttempt{
		Layer:    domain.FallbackLayerAgent,
		Trigger:  domain.FallbackTriggerToolFailure,
		Attempt:  1,
		ToolName: "implement",
		Outcome:  domain.FallbackOutcomeRetrySameLayer,
		Summary:  "append recovery guidance",
		Details:  json.RawMessage(`{"guidance":"narrow the request"}`),
	})
	recorder.RecordSessionEnd(1, nil, "completed")
	if err := store.SaveWithAnalytics(recorder.Recording(), &domain.SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	svc := NewAuditService(store)
	scope := "session"
	scopeValue := convID.String()
	layer := "agent"
	out := svc.FallbackAttemptsRead(&FallbackAttemptsReadInput{
		Scope:      &scope,
		ScopeValue: &scopeValue,
		Layer:      &layer,
	})
	if out.IsError {
		t.Fatalf("FallbackAttemptsRead returned error: %#v", out)
	}
	if len(out.Values) == 0 || out.Values[0].Text == nil {
		t.Fatal("expected fallback attempt text output")
	}
	var attempts []domain.FallbackAttempt
	if err := json.Unmarshal([]byte(*out.Values[0].Text), &attempts); err != nil {
		t.Fatalf("unmarshal fallback attempts: %v", err)
	}
	if len(attempts) != 1 || attempts[0].Layer != domain.FallbackLayerAgent || attempts[0].Outcome != domain.FallbackOutcomeRetrySameLayer {
		t.Fatalf("unexpected fallback attempts: %#v", attempts)
	}
}
