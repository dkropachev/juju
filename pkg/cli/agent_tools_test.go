package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/runtime/artifacts"
	"github.com/dkropachev/juju/pkg/runtime/composite"
	"github.com/google/uuid"
)

type toolRequest struct {
	Messages []struct {
		Role    string `json:"role"`
		Name    string `json:"name,omitempty"`
		Content string `json:"content,omitempty"`
	} `json:"messages"`
	ToolChoice any `json:"tool_choice,omitempty"`
	Tools      []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

func TestAgentToolModeInvestigateUsesInnerIDEToolsetAndSeparateSession(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()
	defer readOutput()

	tmpFile := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(tmpFile, []byte("needle\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var (
		mu           sync.Mutex
		requestIndex int
		toolSets     [][]string
		sawInner     bool
		sawOuterDone bool
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()

		var req toolRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		names := toolNames(req.Tools)

		mu.Lock()
		requestIndex++
		idx := requestIndex
		toolSets = append(toolSets, append([]string(nil), names...))
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")

		switch idx {
		case 1:
			assertExactToolSet(t, names, "investigate", "implement")
			assertDelegatingSystemPrompt(t, req.Messages)
			assertSpecificToolChoice(t, req.ToolChoice, "investigate")
			writeToolCallSSE(w, "call-investigate", "investigate", fmt.Sprintf(`{"prompt":"inspect %s"}`, tmpFile))
		default:
			if slices.Equal(sortedToolNames(names), []string{"artifact", "ide", "tool_proxy", "verify"}) {
				sawInner = true
				writeTextSSE(w, fmt.Sprintf("Found the relevant content in `%s:1`.", tmpFile), 120)
				return
			}
			if slices.Equal(sortedToolNames(names), []string{"implement", "investigate"}) {
				sawOuterDone = true
				assertContainsToolMessage(t, req.Messages, "investigate")
				writeTextSSE(w, "Investigation complete.", 90)
				return
			}
			t.Fatalf("unexpected tool set for request %d: %v", idx, names)
		}
	}))
	defer server.Close()

	app.config.BaseURL = server.URL
	app.config.ModelID = "test-model"
	app.config.AgentToolsOnly = true
	app.prov = newTestProvider(server.URL, "test-key", "test-model")

	if err := app.handlePrompt(context.Background(), "find the bug"); err != nil {
		t.Fatalf("handlePrompt: %v", err)
	}

	if requestIndex < 3 {
		t.Fatalf("expected at least 3 provider requests, got %d", requestIndex)
	}
	if !sawInner || !sawOuterDone {
		t.Fatalf("expected to observe both inner and outer follow-up requests, got tool sets %#v", toolSets)
	}

	mainRec, nestedRec := loadMainAndNestedRecordings(t, app)
	assertToolDefinitions(t, mainRec, "investigate", "implement")
	assertToolDefinitionsExclude(t, nestedRec, "investigate", "implement")
	assertToolDefinitions(t, nestedRec, "artifact", "ide", "tool_proxy", "verify")

	mainCalls := recordedToolCalls(t, mainRec)
	if !slices.Contains(mainCalls, "investigate") {
		t.Fatalf("expected outer session to include investigate, got %v", mainCalls)
	}
	if slices.Contains(mainCalls, "read") {
		t.Fatalf("outer session leaked nested read call: %v", mainCalls)
	}

	nestedCalls := recordedToolCalls(t, nestedRec)
	if len(nestedCalls) != 0 {
		t.Fatalf("expected nested session to avoid non-tool-interface calls, got %v", nestedCalls)
	}
	if slices.Contains(nestedCalls, "investigate") {
		t.Fatalf("nested session should not recurse into investigate: %v", nestedCalls)
	}
}

func TestAgentToolModeImplementUsesInnerIDEToolsetAndSeparateSession(t *testing.T) {
	app, readOutput, cleanup := createTestApp(t, false)
	defer cleanup()
	defer readOutput()

	var (
		requestIndex int
		sawInner     bool
		sawOuterDone bool
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()

		var req toolRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		names := toolNames(req.Tools)

		requestIndex++
		w.Header().Set("Content-Type", "text/event-stream")

		switch requestIndex {
		case 1:
			assertExactToolSet(t, names, "investigate", "implement")
			assertDelegatingSystemPrompt(t, req.Messages)
			assertSpecificToolChoice(t, req.ToolChoice, "implement")
			writeToolCallSSE(w, "call-implement", "implement", `{"prompt":"change sample.txt from old value to new value"}`)
		default:
			if slices.Equal(sortedToolNames(names), []string{"artifact", "ide", "tool_proxy", "verify"}) {
				sawInner = true
				writeTextSSE(w, "Prepared implementation plan within the nested run.", 140)
				return
			}
			if slices.Equal(sortedToolNames(names), []string{"implement", "investigate"}) {
				sawOuterDone = true
				assertContainsToolMessage(t, req.Messages, "implement")
				writeTextSSE(w, "Implementation complete.", 100)
				return
			}
			t.Fatalf("unexpected tool set for request %d: %v", requestIndex, names)
		}
	}))
	defer server.Close()

	app.config.BaseURL = server.URL
	app.config.ModelID = "test-model"
	app.config.AgentToolsOnly = true
	app.prov = newTestProvider(server.URL, "test-key", "test-model")

	if err := app.handlePrompt(context.Background(), "make the change"); err != nil {
		t.Fatalf("handlePrompt: %v", err)
	}
	if requestIndex < 3 {
		t.Fatalf("expected at least 3 provider requests, got %d", requestIndex)
	}
	if !sawInner || !sawOuterDone {
		t.Fatalf("expected to observe both inner and outer follow-up requests")
	}

	mainRec, nestedRec := loadMainAndNestedRecordings(t, app)
	mainCalls := recordedToolCalls(t, mainRec)
	if !slices.Contains(mainCalls, "implement") {
		t.Fatalf("expected outer session to include implement, got %v", mainCalls)
	}
	if slices.Contains(mainCalls, "ide") {
		t.Fatalf("outer session leaked nested ide call: %v", mainCalls)
	}

	nestedCalls := recordedToolCalls(t, nestedRec)
	if len(nestedCalls) != 0 {
		t.Fatalf("expected nested session to avoid non-tool-interface calls, got %v", nestedCalls)
	}
}

func TestCompressDelegatedToolResultAddsArtifactHandle(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	storeDir := filepath.Join(t.TempDir(), "artifacts")
	store, err := artifacts.NewStore(storeDir)
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	app.artifactStore = store

	call := domain.ToolCallFull{Name: "read"}
	large := "<file path=\"/tmp/x\" display_lines=\"1-200\" total_lines=\"200\">\n" + strings.Repeat("1:xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n", 120) + "\n</file>"
	result := domain.NewToolResult("read", nil, domain.NewTextToolOutput(large))
	collector := &delegatedArtifactCollector{}
	got := app.compressDelegatedToolResult(domain.NewConversationID(), call, result, collector)
	if len(got.Output.Values) != 1 || got.Output.Values[0].Text == nil {
		t.Fatalf("unexpected result: %#v", got)
	}
	if !strings.Contains(*got.Output.Values[0].Text, "artifact://") {
		t.Fatalf("expected summarized tool output to contain artifact handle, got:\n%s", *got.Output.Values[0].Text)
	}
	if len(collector.Items()) != 1 {
		t.Fatalf("expected artifact collector to record one item, got %#v", collector.Items())
	}
}

func TestInvestigateUsesGeneratedAnalyzerFastPath(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	root := t.TempDir()
	src := filepath.Join(root, "Leak.java")
	if err := os.WriteFile(src, []byte(`class Leak { void run() { FileInputStream in = new FileInputStream("x"); } }`), 0600); err != nil {
		t.Fatal(err)
	}
	app.env.CWD = root

	plan := composite.BuildPlan("investigate", root, "find where instance of FileInputStream is not closed properly")
	if plan.Analyzer.Kind == composite.AnalyzerKindNone {
		t.Fatal("expected analyzer plan")
	}
	result, handled, err := app.tryExecuteCompositePlan(context.Background(), plan)
	if err != nil {
		t.Fatalf("tryExecuteCompositePlan: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("expected handled result, got handled=%v result=%#v", handled, result)
	}
	if len(result.Findings) == 0 {
		t.Fatalf("expected analyzer findings, got %#v", result)
	}
}

func TestImplementUsesIssueSliceAnalyzerAndAppliesBoundedEdit(t *testing.T) {
	cfg := testConfig(t)
	cfg.Fallback.Enabled = false
	app := NewApp(cfg)
	root := t.TempDir()
	app.env.CWD = root
	target := filepath.Join(root, "src", "main", "java", "com", "example", "Foo.java")
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("class Foo {\n  String name = \"old\";\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"summary\\\":\\\"Rename field literal to new\\\",\\\"edits\\\":[{\\\"old_string\\\":\\\"\\\\\\\"old\\\\\\\"\\\",\\\"new_string\\\":\\\"\\\\\\\"new\\\\\\\"\\\"}],\\\"verification_expectations\\\":[\\\"\\\\\\\"new\\\\\\\"\\\"]}\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	app.prov = newTestProvider(server.URL, "test-key", "gpt-4o")
	plan := composite.BuildPlan("implement", root, "Implement issue slice only in src/main/java/com/example/Foo.java and add focused tests. Do not commit.")
	result, handled, err := app.tryExecuteCompositePlan(context.Background(), plan)
	if err != nil {
		t.Fatalf("tryExecuteCompositePlan: %v", err)
	}
	if !handled || result == nil {
		t.Fatalf("expected handled composite result, got handled=%v result=%#v", handled, result)
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "\"new\"") {
		t.Fatalf("expected bounded implement to patch file, got %q", string(content))
	}
	if result.TargetFile != target {
		t.Fatalf("expected result target file %q, got %#v", target, result)
	}
	if len(result.Artifacts) == 0 {
		t.Fatalf("expected analyzer artifact in result, got %#v", result)
	}
}

func toolNames(tools []struct {
	Function struct {
		Name string `json:"name"`
	} `json:"function"`
}) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Function.Name)
	}
	return names
}

func sortedToolNames(names []string) []string {
	out := append([]string(nil), names...)
	slices.Sort(out)
	return out
}

func writeToolCallSSE(w http.ResponseWriter, callID, name, args string) {
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", callID, name, args)
	fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n")
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func writeTextSSE(w http.ResponseWriter, content string, totalTokens int) {
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", content)
	fmt.Fprintf(w, "data: {\"usage\":{\"prompt_tokens\":%d,\"completion_tokens\":10,\"total_tokens\":%d}}\n\n", totalTokens-10, totalTokens)
	fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func assertExactToolSet(t *testing.T, names []string, expected ...string) {
	t.Helper()
	got := append([]string(nil), names...)
	want := append([]string(nil), expected...)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("unexpected tool set: got %v want %v", got, want)
	}
}

func assertContainsTools(t *testing.T, names []string, expected ...string) {
	t.Helper()
	for _, name := range expected {
		if !slices.Contains(names, name) {
			t.Fatalf("expected tool set %v to contain %q", names, name)
		}
	}
}

func assertNotContainsTools(t *testing.T, names []string, banned ...string) {
	t.Helper()
	for _, name := range banned {
		if slices.Contains(names, name) {
			t.Fatalf("expected tool set %v to exclude %q", names, name)
		}
	}
}

func assertContainsToolMessage(t *testing.T, messages []struct {
	Role    string `json:"role"`
	Name    string `json:"name,omitempty"`
	Content string `json:"content,omitempty"`
}, toolName string) {
	t.Helper()
	for _, msg := range messages {
		if msg.Role == "tool" && msg.Name == toolName {
			return
		}
	}
	t.Fatalf("expected tool message for %q, got %#v", toolName, messages)
}

func assertSpecificToolChoice(t *testing.T, toolChoice any, expected string) {
	t.Helper()
	tc, ok := toolChoice.(map[string]any)
	if !ok {
		t.Fatalf("expected specific tool_choice for %q, got %#v", expected, toolChoice)
	}
	fn, ok := tc["function"].(map[string]any)
	if !ok {
		t.Fatalf("expected tool_choice.function for %q, got %#v", expected, toolChoice)
	}
	name, _ := fn["name"].(string)
	if name != expected {
		t.Fatalf("expected tool_choice %q, got %#v", expected, toolChoice)
	}
}

func assertDelegatingSystemPrompt(t *testing.T, messages []struct {
	Role    string `json:"role"`
	Name    string `json:"name,omitempty"`
	Content string `json:"content,omitempty"`
}) {
	t.Helper()

	var combined strings.Builder
	for _, msg := range messages {
		if msg.Role == "system" {
			combined.WriteString(msg.Content)
			combined.WriteByte('\n')
		}
	}

	systemText := combined.String()
	if !strings.Contains(systemText, "investigate") || !strings.Contains(systemText, "implement") {
		t.Fatalf("expected delegating system prompt, got:\n%s", systemText)
	}
	if strings.Contains(systemText, "todo_write tool") || strings.Contains(systemText, "IDE Tool") {
		t.Fatalf("expected outer system prompt to omit direct-tool guidance, got:\n%s", systemText)
	}
	if !strings.Contains(systemText, "call implement first") && !strings.Contains(systemText, "start with `implement`") {
		t.Fatalf("expected delegating system prompt to prefer implement-first routing, got:\n%s", systemText)
	}
}

func loadMainAndNestedRecordings(t *testing.T, app *App) (*domain.SessionRecording, *domain.SessionRecording) {
	t.Helper()

	summaries, err := app.sessionStore.List()
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(summaries) < 2 {
		t.Fatalf("expected at least 2 sessions, got %d", len(summaries))
	}

	mainRec, err := app.sessionStore.Load(app.conversation.ID)
	if err != nil {
		t.Fatalf("load main session: %v", err)
	}

	var nestedID uuid.UUID
	for _, summary := range summaries {
		if summary.ConversationID != app.conversation.ID {
			nestedID = summary.ConversationID
			break
		}
	}
	if nestedID == uuid.Nil {
		t.Fatal("missing nested delegated session")
	}

	nestedRec, err := app.sessionStore.Load(nestedID)
	if err != nil {
		t.Fatalf("load nested session: %v", err)
	}

	return mainRec, nestedRec
}

func recordedToolCalls(t *testing.T, rec *domain.SessionRecording) []string {
	t.Helper()

	var names []string
	for _, event := range rec.Events {
		if event.Type != domain.EventToolCallStart {
			continue
		}
		var data domain.ToolCallStartData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			t.Fatalf("unmarshal tool call start: %v", err)
		}
		names = append(names, string(data.ToolCall.Name))
	}
	return names
}

func assertToolDefinitions(t *testing.T, rec *domain.SessionRecording, expected ...string) {
	t.Helper()
	names := toolDefinitionsFromRecording(t, rec)
	assertExactToolSet(t, names, expected...)
}

func assertToolDefinitionsContain(t *testing.T, rec *domain.SessionRecording, expected ...string) {
	t.Helper()
	names := toolDefinitionsFromRecording(t, rec)
	assertContainsTools(t, names, expected...)
}

func assertToolDefinitionsExclude(t *testing.T, rec *domain.SessionRecording, banned ...string) {
	t.Helper()
	names := toolDefinitionsFromRecording(t, rec)
	assertNotContainsTools(t, names, banned...)
}

func toolDefinitionsFromRecording(t *testing.T, rec *domain.SessionRecording) []string {
	t.Helper()
	for _, event := range rec.Events {
		if event.Type != domain.EventToolDefinitions {
			continue
		}
		var data domain.ToolDefinitionsData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			t.Fatalf("unmarshal tool definitions: %v", err)
		}
		names := make([]string, 0, len(data.Tools))
		for _, tool := range data.Tools {
			names = append(names, string(tool.Name))
		}
		return names
	}
	t.Fatal("missing tool definitions event")
	return nil
}
