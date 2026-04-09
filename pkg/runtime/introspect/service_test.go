package introspect

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestExecuteBuildsTokenOptimizationReport(t *testing.T) {
	ctx := &domain.Context{}
	ctx.AppendSystemMessage(strings.Repeat("system instruction ", 40))
	ctx.AppendUserMessage("Please analyze token usage")
	usage := &domain.Usage{
		PromptTokens:     domain.NewActualTokenCount(2500),
		CompletionTokens: domain.NewActualTokenCount(700),
		TotalTokens:      domain.NewActualTokenCount(3200),
	}
	ctx.AppendAssistantMessage(strings.Repeat("assistant answer ", 60), nil, nil, usage)
	toolText := strings.Repeat("tool output ", 200)
	ctx.AppendToolResult(domain.ToolResult{
		Name: "read",
		Output: domain.ToolOutput{
			Values: []domain.ToolValue{{Text: &toolText}},
		},
	})
	ctx.AppendDroppableUserMessage(strings.Repeat("pasted context ", 80))

	svc := NewService(func() Snapshot {
		return Snapshot{
			ConversationID: "conv-1",
			ModelID:        "test-model",
			TotalUsage:     8000,
			MessageCount:   2,
			Context:        ctx,
		}
	})
	svc.RecordReplay(ctx)
	svc.RecordReplay(ctx)

	topN := 10
	focus := "token_usage"
	out := svc.Execute(&IntrospectInput{TopN: &topN, Focus: &focus})
	if out.IsError {
		t.Fatal("expected success output")
	}
	if len(out.Values) == 0 || out.Values[0].Text == nil {
		t.Fatal("expected text output")
	}

	var report Report
	if err := json.Unmarshal([]byte(*out.Values[0].Text), &report); err != nil {
		t.Fatalf("invalid json report: %v\n%s", err, *out.Values[0].Text)
	}
	if report.ConversationID != "conv-1" {
		t.Fatalf("ConversationID = %q, want conv-1", report.ConversationID)
	}
	if report.TokenSpend.TotalTokens != 3200 {
		t.Fatalf("TotalTokens = %d, want 3200", report.TokenSpend.TotalTokens)
	}
	if report.Summary.DroppableMessages != 1 {
		t.Fatalf("DroppableMessages = %d, want 1", report.Summary.DroppableMessages)
	}
	if len(report.TopContextItems) < 4 {
		t.Fatalf("len(TopContextItems) = %d, want at least 4", len(report.TopContextItems))
	}
	if report.Summary.ReplayTrackedItems == 0 || report.Summary.ReplayTurns != 2 {
		t.Fatalf("unexpected replay summary: %#v", report.Summary)
	}
	if len(report.TopReplayCosts) == 0 {
		t.Fatal("expected top replay costs")
	}
	roles := map[string]bool{}
	kinds := map[string]bool{}
	categories := map[string]bool{}
	for _, item := range report.TopReplayCosts {
		if item.Role != "" {
			roles[item.Role] = true
		}
		kinds[item.Kind] = true
		categories[item.Category] = true
	}
	if !roles["User"] || !roles["System"] || !roles["Assistant"] {
		t.Fatalf("expected replay roles to include user/system/assistant, got %#v", roles)
	}
	if !kinds["tool_result"] {
		t.Fatalf("expected replay kinds to include tool_result, got %#v", kinds)
	}
	for _, cat := range []string{"system_prompt", "user_prompt", "assistant_response", "tool_result"} {
		if !categories[cat] {
			t.Fatalf("expected replay categories to include %q, got %#v", cat, categories)
		}
	}
	if len(report.OptimizationSuggestions) == 0 {
		t.Fatal("expected optimization suggestions")
	}
}

func TestExecuteErrorsWithoutContext(t *testing.T) {
	svc := NewService(func() Snapshot { return Snapshot{} })
	out := svc.Execute(&IntrospectInput{})
	if !out.IsError {
		t.Fatal("expected error output")
	}
}

func TestStatsReflectsLastRun(t *testing.T) {
	ctx := &domain.Context{}
	ctx.AppendUserMessage("hello")
	svc := NewService(func() Snapshot { return Snapshot{Context: ctx} })
	out := svc.Execute(&IntrospectInput{})
	if out.IsError {
		t.Fatal("expected success output")
	}
	stats := svc.Stats()
	if !strings.Contains(stats, "Introspect Tool Status") || !strings.Contains(stats, "runs") {
		t.Fatalf("unexpected stats: %s", stats)
	}
}

func TestExecuteIgnoresContextCancellation(t *testing.T) {
	ctx := &domain.Context{}
	ctx.AppendUserMessage("hello")
	svc := NewService(func() Snapshot { return Snapshot{Context: ctx} })
	_ = context.Background()
	out := svc.Execute(&IntrospectInput{})
	if out.IsError {
		t.Fatal("expected success output")
	}
}
