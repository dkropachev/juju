package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/config"
	"github.com/dkropachev/juju/pkg/domain"
)

func TestToolProxyIntegrationDeepSeekFileRead(t *testing.T) {
	cfg := liveDeepSeekConfig(t)

	repo := t.TempDir()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(prev) }()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(repo, "note.txt")
	if err := os.WriteFile(target, []byte("ALPHA BETA GAMMA\nsecond line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	app := NewApp(cfg)
	prompt := "Use exactly one tool call to tool_proxy and no other tools. " +
		"Read the file at " + target + " using area=file action=read target_kind=file return=content. " +
		"Then answer with exactly the first line of the file and nothing else."
	if err := app.handlePrompt(context.Background(), prompt); err != nil {
		t.Fatal(err)
	}

	rec, err := app.sessionStore.Load(app.conversation.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	assertRecordedTool(t, rec, "tool_proxy")
	content := lastAssistantContent(t, rec)
	if !strings.Contains(content, "ALPHA BETA GAMMA") {
		t.Fatalf("expected assistant to return file content, got:\n%s", content)
	}
}

func TestToolProxyIntegrationDeepSeekConditionalWrite(t *testing.T) {
	cfg := liveDeepSeekConfig(t)

	repo := t.TempDir()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(prev) }()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(repo, "edit.txt")
	if err := os.WriteFile(target, []byte("old value\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	app := NewApp(cfg)
	prompt := "Use exactly one tool call to tool_proxy and no other tools. " +
		"Perform a conditional-write on file " + target + " changing 'old value' to 'new value'. " +
		"Use area=file action=conditional-write target_kind=file return=status with exact constraints. " +
		"Then answer with DONE and nothing else."
	if err := app.handlePrompt(context.Background(), prompt); err != nil {
		t.Fatal(err)
	}

	rec, err := app.sessionStore.Load(app.conversation.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	assertRecordedTool(t, rec, "tool_proxy")

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "new value") {
		t.Fatalf("expected file to be updated, got: %q", string(data))
	}
	content := lastAssistantContent(t, rec)
	if !strings.Contains(content, "DONE") {
		t.Fatalf("expected assistant confirmation, got:\n%s", content)
	}
}

func liveDeepSeekConfig(t *testing.T) Config {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping live DeepSeek integration test in short mode")
	}
	if os.Getenv("JUJU_RUN_LIVE_INTEGRATION") == "" {
		t.Skip("set JUJU_RUN_LIVE_INTEGRATION=1 to run live provider integration tests")
	}

	apiKey := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	if apiKey == "" {
		apiKey = config.ResolveAPIKey("deepseek")
	}
	if apiKey == "" {
		t.Skip("no DeepSeek API key configured")
	}

	modelID := strings.TrimSpace(os.Getenv("JUJU_LIVE_DEEPSEEK_MODEL"))
	if modelID == "" {
		modelID = "deepseek-chat"
	}

	cfg := DefaultConfig()
	cfg.ProviderID = "deepseek"
	cfg.APIKey = apiKey
	cfg.BaseURL = config.ResolveBaseURL("deepseek")
	cfg.ModelID = modelID
	cfg.SessionDir = t.TempDir()
	cfg.ToolProxyRAG.Enabled = false
	return cfg
}

func assertRecordedTool(t *testing.T, rec *domain.SessionRecording, toolName string) {
	t.Helper()
	for _, event := range rec.Events {
		if event.Type != domain.EventToolCallStart {
			continue
		}
		var data domain.ToolCallStartData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			t.Fatalf("unmarshal tool call start: %v", err)
		}
		if string(data.ToolCall.Name) == toolName {
			return
		}
	}
	t.Fatalf("expected tool %q in recording", toolName)
}

func lastAssistantContent(t *testing.T, rec *domain.SessionRecording) string {
	t.Helper()
	for i := len(rec.Events) - 1; i >= 0; i-- {
		if rec.Events[i].Type != domain.EventLLMResponseDone {
			continue
		}
		var data domain.LLMResponseDoneData
		if err := json.Unmarshal(rec.Events[i].Data, &data); err != nil {
			t.Fatalf("unmarshal llm response: %v", err)
		}
		return data.Content
	}
	t.Fatal("missing assistant response")
	return ""
}
