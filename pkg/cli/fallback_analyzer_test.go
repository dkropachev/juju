package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
	fallbackanalyzertool "github.com/dkropachev/juju/pkg/tools/fallback_analyzer"
)

func TestAnalyzeToolProxyFailuresTool(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)

	recorder := domain.NewSessionRecorder(app.conversation.ID, nil)
	recorder.RecordSessionStart("JUJU", "test-model", "https://api.example.com", app.env.CWD, nil)
	callID := "tp-analyze"
	recorder.RecordToolCallStart(domain.ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"query":"get github golang/go#1 action:read what:summarize issue return:summary"}`),
	})
	resultText := `{"status":"no_match","adapter":"github","confidence":0,"request":{"area":"github","action":"read","query":"get github golang/go#1 action:read what:summarize issue return:summary"},"diagnostics":{"raw_input":{"query":"get github golang/go#1 action:read what:summarize issue return:summary"},"normalized_request":{"area":"github","action":"read","query":"get github golang/go#1 action:read what:summarize issue return:summary"},"failure":{"kind":"no_match","likely_gap_kind":"missing_capability","closest_capabilities":["github_issue_get"],"message":"no capability matched the request"}},"error":{"message":"no capability matched the request"}}`
	recorder.RecordToolCallEnd(domain.ToolCallFull{
		Name:      "tool_proxy",
		CallID:    &callID,
		Arguments: json.RawMessage(`{"query":"get github golang/go#1 action:read what:summarize issue return:summary"}`),
	}, domain.ToolResult{
		Name:   "tool_proxy",
		Output: domain.NewTextToolOutput(resultText),
	}, 9)
	recorder.RecordFallbackAttempt(domain.FallbackAttempt{
		Layer:    domain.FallbackLayerRouter,
		Trigger:  domain.FallbackTriggerNoMatch,
		Attempt:  1,
		ToolName: "tool_proxy",
		Outcome:  domain.FallbackOutcomeDeclareMissingGap,
		Summary:  "declare missing capability",
	})
	if err := app.sessionStore.SaveWithAnalytics(recorder.Recording(), &domain.SessionAnalytics{}); err != nil {
		t.Fatalf("SaveWithAnalytics failed: %v", err)
	}

	out, err := app.analyzeToolProxyFailuresTool(context.Background(), &fallbackanalyzertool.Input{
		Scope: "session",
	})
	if err != nil {
		t.Fatalf("analyzeToolProxyFailuresTool error: %v", err)
	}
	if out.IsError || len(out.Values) == 0 || out.Values[0].Text == nil {
		t.Fatalf("expected analyzer text output, got %#v", out)
	}
	text := *out.Values[0].Text
	for _, expected := range []string{
		"missing_capability",
		"github",
		"declare missing capability",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("expected analyzer output to contain %q, got:\n%s", expected, text)
		}
	}
}
