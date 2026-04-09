package domain

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSessionStoreAnalyticsBenchmarkRoundTrip(t *testing.T) {
	store := newTestStore(t)

	run := &AnalyticsBenchmarkRun{
		Summary: AnalyticsBenchmarkSummary{
			ID:             "bench-1",
			CreatedAt:      time.Now().UTC().Truncate(time.Second),
			Repo:           "/tmp/repo",
			Mode:           "repo",
			LeftProvider:   "openai",
			LeftModel:      "gpt-5.4-mini",
			RightProvider:  "anthropic",
			RightModel:     "claude-haiku-4-5-20251001",
			JudgeProvider:  "openai",
			JudgeModel:     "gpt-5.4",
			CaseCount:      2,
			LeftSuccesses:  2,
			RightSuccesses: 1,
			LeftFailures:   0,
			RightFailures:  1,
			LeftWins:       1,
			RightWins:      0,
			Ties:           1,
		},
		Cases: []AnalyticsBenchmarkCase{
			{
				Index:      0,
				Kind:       "analyze_file",
				Target:     "pkg/service/service.go",
				Language:   "go",
				SizeBucket: "small",
				Module:     "pkg/service",
				Request:    map[string]interface{}{"language": "go"},
				Left: AnalyticsBenchmarkResult{
					Provider: "openai",
					Model:    "gpt-5.4-mini",
					Success:  true,
					Output:   json.RawMessage(`{"result":"left"}`),
				},
				Right: AnalyticsBenchmarkResult{
					Provider: "anthropic",
					Model:    "claude-haiku-4-5-20251001",
					Success:  false,
					Error:    "timeout",
				},
				Judgment: &AnalyticsBenchmarkJudgment{Winner: "left", Confidence: "high"},
			},
		},
	}

	if err := store.SaveAnalyticsBenchmark(run); err != nil {
		t.Fatalf("SaveAnalyticsBenchmark failed: %v", err)
	}

	listed, err := store.ListAnalyticsBenchmarks(AnalyticsBenchmarkFilter{Repo: "/tmp/repo", Limit: 10})
	if err != nil {
		t.Fatalf("ListAnalyticsBenchmarks failed: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("expected 1 benchmark row, got %d", len(listed))
	}
	if listed[0].LeftWins != 1 || listed[0].RightFailures != 1 {
		t.Fatalf("unexpected benchmark summary: %#v", listed[0])
	}

	got, err := store.GetAnalyticsBenchmark("bench-1")
	if err != nil {
		t.Fatalf("GetAnalyticsBenchmark failed: %v", err)
	}
	if got == nil || len(got.Cases) != 1 {
		t.Fatalf("unexpected benchmark run: %#v", got)
	}
	if got.Cases[0].Judgment == nil || got.Cases[0].Judgment.Winner != "left" {
		t.Fatalf("unexpected benchmark judgment: %#v", got.Cases[0].Judgment)
	}
}
