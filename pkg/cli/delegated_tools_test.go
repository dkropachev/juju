package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/runtime/artifacts"
	"github.com/dkropachev/juju/pkg/runtime/composite"
	artifacttool "github.com/dkropachev/juju/pkg/tools/artifact"
	"github.com/dkropachev/juju/pkg/tools/delegate"
	findunclosed "github.com/dkropachev/juju/pkg/tools/find_unclosed_instances"
	tracelifecycle "github.com/dkropachev/juju/pkg/tools/trace_symbol_lifecycle"
	verifytool "github.com/dkropachev/juju/pkg/tools/verify"
)

func TestSummarizeDelegatedToolTextRead(t *testing.T) {
	app := NewApp(testConfig(t))
	var lines []string
	for i := 1; i <= 220; i++ {
		text := strings.Repeat("x", 40)
		switch i {
		case 1:
			text = "package com.example;"
		case 2:
			text = "import java.util.List;"
		case 120:
			text = "public class ExampleService {"
		case 155:
			text = "public URI nextAsURI() {"
		case 156:
			text = "return liveNodes.get(index);"
		}
		lines = append(lines, strconv.Itoa(i)+":"+text)
	}
	text := "<file\n  path=\"/tmp/example.go\"\n  display_lines=\"1-220\"\n  total_lines=\"220\"\n>\n" +
		strings.Join(lines, "\n") +
		"\n</file>"

	got, _, changed := app.summarizeDelegatedToolText(domain.NewConversationID(), "read", text)
	if !changed {
		t.Fatal("expected read output to be summarized")
	}
	if !strings.Contains(got, "<delegated_tool_result_summary tool=\"read\"") {
		t.Fatalf("expected read summary wrapper, got:\n%s", got)
	}
	if !strings.Contains(got, "path=\"/tmp/example.go\"") {
		t.Fatalf("expected read summary to preserve path, got:\n%s", got)
	}
	if !strings.Contains(got, "... [") {
		t.Fatalf("expected omitted-lines marker, got:\n%s", got)
	}
	if strings.Contains(got, lines[80]) {
		t.Fatalf("expected middle lines to be dropped, got:\n%s", got)
	}
	if !strings.Contains(got, "120:public class ExampleService {") || !strings.Contains(got, "155:public URI nextAsURI() {") {
		t.Fatalf("expected structural middle lines to survive in outline, got:\n%s", got)
	}
}

func TestSummarizeDelegatedToolTextShell(t *testing.T) {
	app := NewApp(testConfig(t))
	var stdoutLines []string
	for i := 0; i < 260; i++ {
		stdoutLines = append(stdoutLines, "line-"+strings.Repeat("s", 40))
	}
	text := "<shell_output\n  command=\"find /tmp -name note.txt\"\n  exit_code=\"0\"\n>\n<stdout>\n" +
		strings.Join(stdoutLines, "\n") +
		"\n</stdout>\n</shell_output>"

	got, _, changed := app.summarizeDelegatedToolText(domain.NewConversationID(), "shell", text)
	if !changed {
		t.Fatal("expected shell output to be summarized")
	}
	if !strings.Contains(got, "<delegated_tool_result_summary tool=\"shell\"") {
		t.Fatalf("expected shell summary wrapper, got:\n%s", got)
	}
	if !strings.Contains(got, "command=\"find /tmp -name note.txt\"") {
		t.Fatalf("expected shell summary to preserve command, got:\n%s", got)
	}
	if !strings.Contains(got, "pipe to grep/head/tail") {
		t.Fatalf("expected shell guidance, got:\n%s", got)
	}
}

func TestSummarizeDelegatedToolTextSearchPreservesCandidatePaths(t *testing.T) {
	app := NewApp(testConfig(t))
	var lines []string
	for i := 0; i < 120; i++ {
		lines = append(lines, "/tmp/project/src/File"+strconv.Itoa(i)+".java:"+strconv.Itoa(i+1)+":"+strings.Repeat("matching context ", 12))
	}
	got, _, changed := app.summarizeDelegatedToolText(domain.NewConversationID(), "fs_search", strings.Join(lines, "\n"))
	if !changed {
		t.Fatal("expected fs_search output to be summarized")
	}
	if !strings.Contains(got, "<matches>") {
		t.Fatalf("expected grouped matches section, got:\n%s", got)
	}
	if !strings.Contains(got, "/tmp/project/src/File0.java") {
		t.Fatalf("expected first candidate path to be preserved, got:\n%s", got)
	}
	if !strings.Contains(got, "additional candidate files omitted") {
		t.Fatalf("expected omitted-candidates marker, got:\n%s", got)
	}
}

func TestSummarizeDelegatedToolTextLeavesSmallOutputUntouched(t *testing.T) {
	app := NewApp(testConfig(t))
	text := "<file\n  path=\"/tmp/note.txt\"\n  display_lines=\"1-1\"\n  total_lines=\"1\"\n>\n1:before\n</file>"
	got, _, changed := app.summarizeDelegatedToolText(domain.NewConversationID(), "read", text)
	if changed {
		t.Fatal("expected small output to stay unchanged")
	}
	if got != text {
		t.Fatalf("expected exact small output, got:\n%s", got)
	}
}

func TestDelegateToolExecuteReturnsJSONEnvelope(t *testing.T) {
	tool := delegate.NewInvestigateTool(func(ctx context.Context, toolName domain.ToolName, prompt string) (*delegate.RunResult, error) {
		return &delegate.RunResult{
			ConversationID: domain.NewConversationID(),
			Summary:        "done",
			TotalTokens:    12,
			ToolCalls:      1,
			Turns:          2,
			Artifacts: []domain.ArtifactRef{{
				Handle:  "artifact://abc",
				Kind:    "read",
				Summary: "snippet",
			}},
		}, nil
	})
	out := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      delegate.InvestigateToolName,
		Arguments: json.RawMessage(`{"prompt":"inspect"}`),
	})
	if len(out.Output.Values) != 1 || out.Output.Values[0].Text == nil {
		t.Fatalf("unexpected tool result: %#v", out)
	}
	var parsed domain.CompositeResult
	if err := json.Unmarshal([]byte(*out.Output.Values[0].Text), &parsed); err != nil {
		t.Fatalf("expected JSON result, got error: %v\n%s", err, *out.Output.Values[0].Text)
	}
	if parsed.Tool != "investigate" || parsed.Summary != "done" {
		t.Fatalf("unexpected parsed result: %#v", parsed)
	}
	if len(parsed.Artifacts) != 1 || parsed.Artifacts[0].Handle != "artifact://abc" {
		t.Fatalf("expected artifact refs in result, got %#v", parsed.Artifacts)
	}
}

func TestNormalizeDelegatedPromptAddsCurrentFileHints(t *testing.T) {
	root := t.TempDir()
	mainFile := filepath.Join(root, "src", "main", "java", "com", "example", "queryplan", "AffinityQueryPlanInterceptor.java")
	if err := os.MkdirAll(filepath.Dir(mainFile), 0755); err != nil {
		t.Fatal(err)
	}
	content := `package com.example.queryplan;
import com.example.keyrouting.KeyRouteAffinityConfig;
import com.example.keyrouting.PartitionKeyResolver;
public class AffinityQueryPlanInterceptor {}`
	if err := os.WriteFile(mainFile, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(root, "src", "main", "java", "com", "example", "keyrouting", "KeyRouteAffinityConfig.java")
	if err := os.MkdirAll(filepath.Dir(cfgFile), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgFile, []byte("class KeyRouteAffinityConfig {}"), 0600); err != nil {
		t.Fatal(err)
	}
	resolverFile := filepath.Join(root, "src", "main", "java", "com", "example", "keyrouting", "PartitionKeyResolver.java")
	if err := os.WriteFile(resolverFile, []byte("class PartitionKeyResolver {}"), 0600); err != nil {
		t.Fatal(err)
	}

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWD)
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}

	prompt := "Implement issue text that mentions KeyRouteAffinityInterceptor together with KeyRouteAffinityConfig and PartitionKeyResolver."
	app := NewApp(testConfig(t))
	got := app.normalizeDelegatedPrompt(prompt)
	if !strings.Contains(got, "<normalized_file_hints>") {
		t.Fatalf("expected normalized hints block, got:\n%s", got)
	}
	if !strings.Contains(got, "KeyRouteAffinityInterceptor -> likely current file "+mainFile) {
		t.Fatalf("expected replacement hint for stale class name, got:\n%s", got)
	}
}

func TestRenderDelegatedToolPromptExpandsArtifactHandles(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	storeDir := filepath.Join(t.TempDir(), "artifacts")
	store, err := artifacts.NewStore(storeDir)
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	app.artifactStore = store

	ref, err := store.PutText(domain.NewConversationID(), "read", map[string]string{"tool": "read"}, "line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8")
	if err != nil {
		t.Fatalf("put artifact: %v", err)
	}

	rendered := app.renderDelegatedToolPrompt(delegate.InvestigateToolName, "reuse "+ref.Handle, buildDelegatedPlan(delegate.InvestigateToolName, "reuse "+ref.Handle))
	if !strings.Contains(rendered, "<artifact_context>") {
		t.Fatalf("expected artifact context block, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, ref.Handle) || !strings.Contains(rendered, "line1") {
		t.Fatalf("expected rendered prompt to contain artifact expansion, got:\n%s", rendered)
	}
}

func TestArtifactToolCanReadSummaryAndSlice(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	storeDir := filepath.Join(t.TempDir(), "artifacts")
	store, err := artifacts.NewStore(storeDir)
	if err != nil {
		t.Fatalf("artifact store: %v", err)
	}
	app.artifactStore = store
	ref, err := store.PutText(domain.NewConversationID(), "read", map[string]string{"tool": "read"}, "a\nb\nc\nd\ne\nf\ng\nh\ni\n")
	if err != nil {
		t.Fatalf("put artifact: %v", err)
	}

	summaryOut, err := app.readArtifactTool(&artifacttool.Input{Handle: ref.Handle, Mode: "summary"})
	if err != nil {
		t.Fatalf("summary read: %v", err)
	}
	if len(summaryOut.Values) != 1 || summaryOut.Values[0].Text == nil || !strings.Contains(*summaryOut.Values[0].Text, ref.Handle) {
		t.Fatalf("unexpected summary output: %#v", summaryOut)
	}

	sliceOut, err := app.readArtifactTool(&artifacttool.Input{Handle: ref.Handle, Mode: "slice"})
	if err != nil {
		t.Fatalf("slice read: %v", err)
	}
	if len(sliceOut.Values) != 1 || sliceOut.Values[0].Text == nil || !strings.Contains(*sliceOut.Values[0].Text, "\"excerpt\"") {
		t.Fatalf("unexpected slice output: %#v", sliceOut)
	}
}

func TestFindUnclosedInstancesToolRunsCompositeAnalyzer(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	root := t.TempDir()
	app.env.CWD = root
	src := filepath.Join(root, "Leak.java")
	if err := os.WriteFile(src, []byte(`class Leak { void run() { FileInputStream in = new FileInputStream("x"); } }`), 0600); err != nil {
		t.Fatal(err)
	}

	tool, ok := app.toolRegistry.Get(findunclosed.ToolName)
	if !ok {
		t.Fatal("find_unclosed_instances tool not registered")
	}
	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      findunclosed.ToolName,
		Arguments: json.RawMessage(`{"class_name":"FileInputStream"}`),
	})
	if len(result.Output.Values) != 1 || result.Output.Values[0].Text == nil {
		t.Fatalf("unexpected tool result: %#v", result)
	}
	var parsed domain.CompositeResult
	if err := json.Unmarshal([]byte(*result.Output.Values[0].Text), &parsed); err != nil {
		t.Fatalf("decode composite result: %v\n%s", err, *result.Output.Values[0].Text)
	}
	if parsed.Tool != string(findunclosed.ToolName) || len(parsed.Findings) == 0 {
		t.Fatalf("unexpected parsed result: %#v", parsed)
	}
}

func TestTraceSymbolLifecycleToolRunsCompositeAnalyzer(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	root := t.TempDir()
	app.env.CWD = root
	src := filepath.Join(root, "Life.java")
	if err := os.WriteFile(src, []byte(`class Life { void run() { Foo f = new Foo(); f.close(); } }`), 0600); err != nil {
		t.Fatal(err)
	}

	tool, ok := app.toolRegistry.Get(tracelifecycle.ToolName)
	if !ok {
		t.Fatal("trace_symbol_lifecycle tool not registered")
	}
	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      tracelifecycle.ToolName,
		Arguments: json.RawMessage(`{"symbol":"Foo"}`),
	})
	if len(result.Output.Values) != 1 || result.Output.Values[0].Text == nil {
		t.Fatalf("unexpected tool result: %#v", result)
	}
	var parsed domain.CompositeResult
	if err := json.Unmarshal([]byte(*result.Output.Values[0].Text), &parsed); err != nil {
		t.Fatalf("decode composite result: %v\n%s", err, *result.Output.Values[0].Text)
	}
	if parsed.Tool != string(tracelifecycle.ToolName) || len(parsed.Findings) == 0 {
		t.Fatalf("unexpected parsed result: %#v", parsed)
	}
}

func TestVerifyToolRunsCompositeVerification(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	root := t.TempDir()
	app.env.CWD = root
	target := filepath.Join(root, "src", "main", "java", "com", "example", "Foo.java")
	testFile := filepath.Join(root, "src", "test", "java", "com", "example", "FooTest.java")
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(testFile), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("class Foo {}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(testFile, []byte("class FooTest {}"), 0600); err != nil {
		t.Fatal(err)
	}

	tool, ok := app.toolRegistry.Get(verifytool.ToolName)
	if !ok {
		t.Fatal("verify tool not registered")
	}
	result := tool.Execute(context.Background(), domain.ToolCallFull{
		Name: verifytool.ToolName,
		Arguments: json.RawMessage(fmt.Sprintf(`{
			"target_file": %q,
			"verification_targets": [%q]
		}`, target, testFile)),
	})
	if len(result.Output.Values) != 1 || result.Output.Values[0].Text == nil {
		t.Fatalf("unexpected tool result: %#v", result)
	}
	var parsed domain.CompositeResult
	if err := json.Unmarshal([]byte(*result.Output.Values[0].Text), &parsed); err != nil {
		t.Fatalf("decode verify result: %v\n%s", err, *result.Output.Values[0].Text)
	}
	if parsed.Tool != string(verifytool.ToolName) || parsed.TargetFile != target {
		t.Fatalf("unexpected verify result: %#v", parsed)
	}
}

func TestRunBoundedImplementEditAppliesMultiEditPlan(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	root := t.TempDir()
	target := filepath.Join(root, "demo.go")
	original := "package demo\n\nfunc oldName() string {\n\treturn oldValue\n}\n"
	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	server := boundedEditServer(t, `{"summary":"rename symbol and return value","edits":[{"old_string":"oldName","new_string":"newName"},{"old_string":"oldValue","new_string":"newValue"}],"verification_expectations":["newName","newValue"]}`)
	defer server.Close()
	app.prov = newTestProvider(server.URL, "test-key", "test-model")

	plan := compositePlanForTest(root)
	analyzed := &domain.CompositeResult{
		Tool:                "implement",
		Plan:                plan.Steps,
		CandidateFiles:      []string{target},
		TargetFile:          target,
		VerificationTargets: []string{filepath.Join(root, "demo_test.go")},
	}

	result, err := app.runBoundedImplementEdit(context.Background(), plan, analyzed)
	if err != nil {
		t.Fatalf("runBoundedImplementEdit: %v", err)
	}
	if result == nil || result.FallbackReason != "" {
		t.Fatalf("expected successful bounded edit result, got %#v", result)
	}
	updated, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	text := string(updated)
	for _, expected := range []string{"newName", "newValue"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("expected file to contain %q, got:\n%s", expected, text)
		}
	}
	if len(result.Checks) == 0 || result.Checks[0].Status != "pass" {
		t.Fatalf("expected pass check, got %#v", result.Checks)
	}
}

func TestRunBoundedImplementEditRejectsOverlappingPlan(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	root := t.TempDir()
	target := filepath.Join(root, "demo.go")
	original := "package demo\n\nfunc oldName() string {\n\treturn oldValue\n}\n"
	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	server := boundedEditServer(t, `{"summary":"invalid overlapping edit","edits":[{"old_string":"func oldName() string {","new_string":"func newName() string {"},{"old_string":"oldName() string","new_string":"newName() string"}]}`)
	defer server.Close()
	app.prov = newTestProvider(server.URL, "test-key", "test-model")

	plan := compositePlanForTest(root)
	analyzed := &domain.CompositeResult{
		Tool:           "implement",
		Plan:           plan.Steps,
		CandidateFiles: []string{target},
		TargetFile:     target,
	}

	result, err := app.runBoundedImplementEdit(context.Background(), plan, analyzed)
	if err != nil {
		t.Fatalf("runBoundedImplementEdit: %v", err)
	}
	if result == nil || !strings.Contains(result.FallbackReason, "overlapping edits") {
		t.Fatalf("expected overlapping fallback, got %#v", result)
	}
	updated, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(updated) != original {
		t.Fatalf("expected file to remain unchanged, got:\n%s", string(updated))
	}
	if len(result.Checks) == 0 || result.Checks[0].Status != "fail" {
		t.Fatalf("expected fail check, got %#v", result.Checks)
	}
}

func compositePlanForTest(root string) *composite.Plan {
	plan := composite.BuildPlan("implement", root, "Implement issue slice only in demo.go and add focused tests.")
	plan.Tool = "implement"
	return plan
}

func boundedEditServer(t *testing.T, response string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		writeTextSSE(w, response, 120)
	}))
}
