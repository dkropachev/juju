package orchestrator

import (
	"context"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestBuildAgentFallbackRequestForToolProxyNoMatch(t *testing.T) {
	orch := &Orchestrator{
		fallbackHandler: func(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error) {
			return nil, nil
		},
	}
	callID := "tp"
	resultText := `{"status":"no_match","error":{"message":"no capability matched the request"}}`
	req, ok := orch.buildAgentFallbackRequest("", []domain.ToolCallRecord{{
		Call: domain.ToolCallFull{Name: "tool_proxy", CallID: &callID},
		Result: domain.ToolResult{
			Name: "tool_proxy",
			Output: domain.ToolOutput{
				Values: []domain.ToolValue{{Text: &resultText}},
			},
		},
	}})
	if !ok {
		t.Fatal("expected fallback request")
	}
	if req.Layer != domain.FallbackLayerAgent || req.Trigger != domain.FallbackTriggerNoMatch {
		t.Fatalf("unexpected fallback request: %#v", req)
	}
}

func TestBuildAgentFallbackRequestSkipsSuccessfulTurn(t *testing.T) {
	orch := &Orchestrator{
		fallbackHandler: func(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error) {
			return nil, nil
		},
	}
	callID := "read"
	resultText := `{"status":"completed"}`
	_, ok := orch.buildAgentFallbackRequest("", []domain.ToolCallRecord{{
		Call: domain.ToolCallFull{Name: "tool_proxy", CallID: &callID},
		Result: domain.ToolResult{
			Name: "tool_proxy",
			Output: domain.ToolOutput{
				Values: []domain.ToolValue{{Text: &resultText}},
			},
		},
	}})
	if ok {
		t.Fatal("did not expect fallback request for successful tool_proxy result")
	}
}

func TestToolProxyStatusParsesResult(t *testing.T) {
	callID := "tp"
	resultText := `{"status":"ambiguous"}`
	got := toolProxyStatus(domain.ToolResult{
		Name:   "tool_proxy",
		CallID: &callID,
		Output: domain.ToolOutput{
			Values: []domain.ToolValue{{Text: &resultText}},
		},
	})
	if got != "ambiguous" {
		t.Fatalf("toolProxyStatus = %q, want ambiguous", got)
	}
}

func TestToolProxyStatusIgnoresMalformedJSON(t *testing.T) {
	callID := "tp"
	got := toolProxyStatus(domain.ToolResult{
		Name:   "tool_proxy",
		CallID: &callID,
		Output: domain.ToolOutput{
			Values: []domain.ToolValue{{Text: strPtr("{not-json}")}},
		},
	})
	if got != "" {
		t.Fatalf("toolProxyStatus = %q, want empty", got)
	}
}

func strPtr(v string) *string { return &v }
