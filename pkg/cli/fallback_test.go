package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestResolveFallbackRetriesWithoutResponseFormatWhenUnsupported(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "\"response_format\"") {
			http.Error(w, "response_format json_schema unsupported", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"outcome\\\":\\\"noop\\\",\\\"summary\\\":\\\"fallback noop\\\"}\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	cfg := testConfig(t)
	app := NewApp(cfg)
	app.prov = newTestProvider(server.URL, "test-key", "test-model")

	decision, err := app.resolveFallback(context.Background(), domain.FallbackRequest{
		Layer:   domain.FallbackLayerRouter,
		Trigger: domain.FallbackTriggerNoMatch,
		Attempt: 1,
	})
	if err != nil {
		t.Fatalf("resolveFallback error: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 fallback requests, got %d", requests)
	}
	if decision == nil || decision.Outcome != domain.FallbackOutcomeNoop {
		t.Fatalf("unexpected fallback decision: %#v", decision)
	}
}
