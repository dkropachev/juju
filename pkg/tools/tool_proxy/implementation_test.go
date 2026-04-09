package toolproxy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
	runtimetoolproxy "github.com/dkropachev/juju/pkg/runtime/toolproxy"
)

func TestToolStatsTrackOutcomeBucketsSeparately(t *testing.T) {
	responses := []*runtimetoolproxy.Response{
		{Status: "no_match", Adapter: "github"},
		{Status: "ambiguous", Adapter: "file"},
		{Status: "failed", Adapter: "file"},
		{Status: "completed", Adapter: "file", CapabilityID: "file_read", Confidence: 91},
	}
	idx := 0
	tool := New(func(ctx context.Context, input *runtimetoolproxy.Input) (*runtimetoolproxy.Response, error) {
		resp := responses[idx]
		idx++
		return resp, nil
	})

	callID := "tp-stats"
	args := json.RawMessage(`{"area":"file","action":"read","where":"README.md","what":"content","return":"content"}`)
	for range responses {
		result := tool.Execute(context.Background(), domain.ToolCallFull{
			Name:      ToolName,
			CallID:    &callID,
			Arguments: args,
		})
		if result.Output.IsError {
			t.Fatalf("expected text tool output, got error: %#v", result.Output)
		}
	}

	stats := tool.Stats()
	for _, expected := range []string{
		"calls          4",
		"errors         1",
		"completed      1",
		"failed         1",
		"no match       1",
		"ambiguous      1",
		"last adapter   file",
		"last cap       file_read",
		"last status    completed",
		"confidence     91",
	} {
		if !strings.Contains(stats, expected) {
			t.Fatalf("expected stats to contain %q, got:\n%s", expected, stats)
		}
	}
}
