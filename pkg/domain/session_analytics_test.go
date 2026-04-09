package domain

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSessionStoreSaveWithAnalyticsAndQueries(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("JUJU", "test-model", "https://api.example.com", "/tmp/project", nil)
	recorder.RecordUserMessage("analyze usage", "analyze usage")
	recorder.RecordLLMRequestStart(1, 3)
	fr := FinishReasonStop
	recorder.RecordLLMResponseDone("answer", []ToolCallFull{{Name: "read"}}, nil, &Usage{
		PromptTokens:     NewActualTokenCount(100),
		CompletionTokens: NewActualTokenCount(40),
		TotalTokens:      NewActualTokenCount(140),
	}, &fr)
	recorder.RecordToolCallStart(ToolCallFull{Name: "read"})
	callID := "c1"
	toolText := "tool output"
	recorder.RecordToolCallEnd(ToolCallFull{Name: "read", CallID: &callID}, ToolResult{
		Name: "read",
		Output: ToolOutput{
			Values: []ToolValue{{Text: &toolText}},
		},
	}, 25*time.Millisecond)
	recorder.RecordTurnComplete(1, true, 1, 0)
	recorder.RecordSessionEnd(1, nil, "completed")

	analytics := &SessionAnalytics{
		CompactionCount:   1,
		AuthRecoveryCount: 2,
		ReplayItems: []ReplayAnalyticsItem{{
			MessageID:              "m1",
			Kind:                   "message",
			Category:               "assistant_response",
			Role:                   "Assistant",
			Preview:                "answer",
			EstimatedTokens:        10,
			ReplayCount:            3,
			CumulativeReplayTokens: 30,
			LastReplayTurn:         2,
		}},
	}

	if err := store.SaveWithAnalytics(recorder.Recording(), analytics); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	sessions, err := store.ListAnalyticsSessions(AnalyticsFilter{})
	if err != nil {
		t.Fatalf("ListAnalyticsSessions failed: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 analytics session, got %d", len(sessions))
	}
	if sessions[0].TotalTokens != 140 || sessions[0].TotalReplayEstimatedTokens != 30 {
		t.Fatalf("unexpected session analytics: %#v", sessions[0])
	}

	replay, err := store.GetReplayItems(convID, "cumulative_replay_tokens", 10)
	if err != nil {
		t.Fatalf("GetReplayItems failed: %v", err)
	}
	if len(replay) != 1 || replay[0].Category != "assistant_response" {
		t.Fatalf("unexpected replay rows: %#v", replay)
	}

	turns, err := store.GetSessionTurns(convID, 10)
	if err != nil {
		t.Fatalf("GetSessionTurns failed: %v", err)
	}
	if len(turns) != 1 || turns[0].TotalTokens != 140 || turns[0].ToolCalls != 1 {
		t.Fatalf("unexpected turn rows: %#v", turns)
	}

	tools, err := store.GetToolMetrics(convID)
	if err != nil {
		t.Fatalf("GetToolMetrics failed: %v", err)
	}
	if len(tools) != 1 || tools[0].ToolName != "read" || tools[0].Calls != 1 {
		t.Fatalf("unexpected tool metrics: %#v", tools)
	}

	agg, err := store.GetUsageAggregate(AnalyticsFilter{})
	if err != nil {
		t.Fatalf("GetUsageAggregate failed: %v", err)
	}
	if agg.TotalTokens != 140 || agg.AuthRecoveryCount != 2 {
		t.Fatalf("unexpected aggregate: %#v", agg)
	}

	series, err := store.GetUsageTimeseries("day", 30, "", "", "")
	if err != nil {
		t.Fatalf("GetUsageTimeseries failed: %v", err)
	}
	if len(series) == 0 {
		t.Fatal("expected usage timeseries rows")
	}

	trace, err := store.GetSessionTrace(convID, 10)
	if err != nil {
		t.Fatalf("GetSessionTrace failed: %v", err)
	}
	if trace == nil || len(trace.Events) == 0 {
		t.Fatalf("unexpected trace: %#v", trace)
	}
}

func TestSessionStoreToolProxyRequestsAndStats(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("JUJU", "test-model", "https://api.example.com", "/tmp/project", nil)
	callID := "tp1"
	recorder.RecordToolCallStart(ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"area":"file","action":"read","target_kind":"file","where":"README.md","what":"read file contents","return":"content"}`),
	})
	resultText := `{"status":"completed","adapter":"file","capability_id":"file_read","confidence":91,"request":{"area":"file","action":"read","target_kind":"file","where":"README.md","what":"read file contents","return":"content"},"diagnostics":{"raw_input":{"area":"file","action":"read","where":"README.md","what":"read file contents","return":"content"},"normalized_request":{"area":"file","action":"read","target_kind":"file","where":"README.md","what":"read file contents","return":"content"},"selected_capability":"file_read","decision_reason":"selected \"file_read\" with highest score 91"}}`
	recorder.RecordToolCallEnd(ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"area":"file","action":"read","target_kind":"file","where":"README.md","what":"read file contents","return":"content"}`),
	}, ToolResult{
		Name: "tool_proxy",
		Output: ToolOutput{
			Values: []ToolValue{{Text: &resultText}},
		},
	}, 12*time.Millisecond)
	recorder.RecordSessionEnd(1, nil, "completed")

	if err := store.SaveWithAnalytics(recorder.Recording(), &SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	rows, err := store.GetToolProxyRequests(ToolProxyRequestFilter{
		Scope:      ToolProxyScopeSession,
		ScopeValue: convID.String(),
		Limit:      10,
	})
	if err != nil {
		t.Fatalf("GetToolProxyRequests failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 tool proxy request, got %#v", rows)
	}
	if rows[0].Area != "file" || rows[0].Action != "read" || rows[0].CapabilityID != "file_read" || rows[0].Status != "completed" {
		t.Fatalf("unexpected tool proxy row: %#v", rows[0])
	}
	if len(rows[0].Analysis) == 0 {
		t.Fatalf("expected persisted analysis payload, got %#v", rows[0])
	}

	stats, err := store.GetToolProxyStats(ToolProxyRequestFilter{
		Scope:      ToolProxyScopeSession,
		ScopeValue: convID.String(),
	})
	if err != nil {
		t.Fatalf("GetToolProxyStats failed: %v", err)
	}
	if stats.TotalRequests != 1 || stats.CompletedRequests != 1 || stats.ByArea["file"] != 1 || stats.ByAction["read"] != 1 {
		t.Fatalf("unexpected tool proxy stats: %#v", stats)
	}
}

func TestSessionStoreToolProxyStatsKeepStatusesSeparate(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("JUJU", "test-model", "https://api.example.com", "/tmp/project", nil)

	type caseSpec struct {
		callID string
		args   string
		result string
	}
	cases := []caseSpec{
		{
			callID: "tp-ambiguous",
			args:   `{"area":"file","action":"read","where":"README.md","what":"content","return":"content"}`,
			result: `{"status":"ambiguous","adapter":"file","confidence":42,"request":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"diagnostics":{"raw_input":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"normalized_request":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"decision_reason":"top candidates \"one\" and \"two\" tied at score 42","failure":{"kind":"ambiguous","likely_gap_kind":"routing_heuristic","message":"multiple capabilities matched with the same score"}},"error":{"message":"multiple capabilities matched with the same score"}}`,
		},
		{
			callID: "tp-nomatch",
			args:   `{"query":"get github golang/go#1 action:read what:summarize issue return:summary"}`,
			result: `{"status":"no_match","adapter":"github","confidence":0,"request":{"area":"github","action":"read","query":"get github golang/go#1 action:read what:summarize issue return:summary"},"diagnostics":{"raw_input":{"query":"get github golang/go#1 action:read what:summarize issue return:summary"},"normalized_request":{"area":"github","action":"read","query":"get github golang/go#1 action:read what:summarize issue return:summary"},"decision_reason":"no candidate scored above zero","failure":{"kind":"no_match","likely_gap_kind":"missing_capability","message":"no capability matched the request"}},"error":{"message":"no capability matched the request"}}`,
		},
		{
			callID: "tp-failed",
			args:   `{"area":"file","action":"read","where":"README.md","what":"content","return":"content"}`,
			result: `{"status":"failed","adapter":"file","capability_id":"file_read","confidence":80,"request":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"diagnostics":{"raw_input":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"normalized_request":{"area":"file","action":"read","where":"README.md","what":"content","return":"content"},"selected_capability":"file_read","decision_reason":"selected \"file_read\" with highest score 80","failure":{"kind":"adapter_execution","likely_gap_kind":"adapter_execution","message":"open README.md: no such file or directory"}},"error":{"message":"open README.md: no such file or directory"}}`,
		},
	}
	for _, tc := range cases {
		recorder.RecordToolCallStart(ToolCallFull{
			Name:      "tool_proxy",
			CallID:    &tc.callID,
			Arguments: json.RawMessage(tc.args),
		})
		recorder.RecordToolCallEnd(ToolCallFull{
			Name:      "tool_proxy",
			CallID:    &tc.callID,
			Arguments: json.RawMessage(tc.args),
		}, ToolResult{
			Name:   "tool_proxy",
			Output: NewTextToolOutput(tc.result),
		}, 10*time.Millisecond)
	}
	recorder.RecordSessionEnd(1, nil, "completed")

	if err := store.SaveWithAnalytics(recorder.Recording(), &SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	stats, err := store.GetToolProxyStats(ToolProxyRequestFilter{
		Scope:      ToolProxyScopeSession,
		ScopeValue: convID.String(),
	})
	if err != nil {
		t.Fatalf("GetToolProxyStats failed: %v", err)
	}
	if stats.TotalRequests != 3 || stats.FailedRequests != 1 || stats.NoMatchRequests != 1 || stats.AmbiguousRequests != 1 {
		t.Fatalf("unexpected separated tool proxy stats: %#v", stats)
	}

	rows, err := store.GetToolProxyRequests(ToolProxyRequestFilter{
		Scope:      ToolProxyScopeSession,
		ScopeValue: convID.String(),
		Limit:      10,
		Status:     "ambiguous",
	})
	if err != nil {
		t.Fatalf("GetToolProxyRequests failed: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != "ambiguous" || len(rows[0].Analysis) == 0 {
		t.Fatalf("unexpected filtered rows with analysis: %#v", rows)
	}
}

func TestSessionStoreFallbackAttempts(t *testing.T) {
	store := newTestStore(t)

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)
	recorder.RecordSessionStart("JUJU", "test-model", "https://api.example.com", "/tmp/project", nil)
	recorder.RecordFallbackAttempt(FallbackAttempt{
		Layer:    FallbackLayerRouter,
		Trigger:  FallbackTriggerNoMatch,
		Attempt:  1,
		ToolName: "tool_proxy",
		Outcome:  FallbackOutcomeRetrySameLayer,
		Summary:  "repaired tool_proxy input",
		Details:  json.RawMessage(`{"arguments":{"area":"file"}}`),
	})
	recorder.RecordSessionEnd(1, nil, "completed")

	if err := store.SaveWithAnalytics(recorder.Recording(), &SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	rows, err := store.GetFallbackAttempts(FallbackAttemptFilter{
		Scope:      ToolProxyScopeSession,
		ScopeValue: convID.String(),
		Limit:      10,
		Layer:      string(FallbackLayerRouter),
	})
	if err != nil {
		t.Fatalf("GetFallbackAttempts failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected one fallback attempt, got %#v", rows)
	}
	if rows[0].Layer != FallbackLayerRouter || rows[0].Trigger != FallbackTriggerNoMatch || rows[0].Outcome != FallbackOutcomeRetrySameLayer || len(rows[0].Details) == 0 {
		t.Fatalf("unexpected fallback attempt row: %#v", rows[0])
	}
}
