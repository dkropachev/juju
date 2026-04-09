package benchmark

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/tools/ide"
)

// ToolCall records a single tool invocation and its result.
type ToolCall struct {
	Tool       string        `json:"tool"`
	Args       interface{}   `json:"args"`
	ResultSize int           `json:"result_size_bytes"`
	Duration   time.Duration `json:"duration_ns"`
}

// BenchmarkResult captures the outcome of one approach on one case.
type BenchmarkResult struct {
	CaseName     string        `json:"case_name"`
	Approach     string        `json:"approach"` // "investigate" or "grep+read"
	ToolCalls    []ToolCall    `json:"tool_calls"`
	TotalCalls   int           `json:"total_calls"`
	TotalBytes   int           `json:"total_bytes_returned"`
	TotalTime    time.Duration `json:"total_time_ns"`
	AnswerFound  bool          `json:"answer_found"`
	AnswerDetail string        `json:"answer_detail"`
}

func requireBenchmarkSuite(t *testing.T) {
	t.Helper()
	if os.Getenv("JUJU_RUN_IDE_BENCHMARK_TESTS") != "1" {
		t.Skip("set JUJU_RUN_IDE_BENCHMARK_TESTS=1 to run the IDE benchmark test suite")
	}
}

// grepSearch simulates what a model would do with fs_search: search for a pattern,
// get matching file:line results, then read files to understand context.
type grepSearch struct {
	dir   string
	calls []ToolCall
}

func newGrepSearch(dir string) *grepSearch {
	return &grepSearch{dir: dir}
}

func (g *grepSearch) search(pattern string) []string {
	start := time.Now()
	var matches []string

	err := filepath.Walk(g.dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if strings.Contains(line, pattern) {
				rel, _ := filepath.Rel(g.dir, path)
				matches = append(matches, fmt.Sprintf("%s:%d: %s", rel, i+1, strings.TrimSpace(line)))
			}
		}
		return nil
	})
	if err != nil {
		return nil
	}

	result := strings.Join(matches, "\n")
	g.calls = append(g.calls, ToolCall{
		Tool:       "fs_search",
		Args:       map[string]string{"pattern": pattern},
		ResultSize: len(result),
		Duration:   time.Since(start),
	})
	return matches
}

func (g *grepSearch) readFile(file string, startLine, endLine int) string {
	start := time.Now()
	absPath := filepath.Join(g.dir, file)
	data, err := os.ReadFile(absPath)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if startLine < 1 {
		startLine = 1
	}
	if endLine > len(lines) {
		endLine = len(lines)
	}
	if endLine < startLine {
		return ""
	}
	result := strings.Join(lines[startLine-1:endLine], "\n")
	g.calls = append(g.calls, ToolCall{
		Tool:       "read",
		Args:       map[string]interface{}{"file": file, "start": startLine, "end": endLine},
		ResultSize: len(result),
		Duration:   time.Since(start),
	})
	return result
}

// investigateSearch wraps the investigate tool for benchmarking.
type investigateSearch struct {
	dir   string
	tool  *ide.IDETool
	calls []ToolCall
}

func newInvestigateSearch(dir string) *investigateSearch {
	tool := ide.NewIDETool(dir)
	return &investigateSearch{dir: dir, tool: tool}
}

func (s *investigateSearch) query(mode, symbol, path string, depth int, includeBody bool) string {
	start := time.Now()
	input := map[string]interface{}{
		"mode":   mode,
		"symbol": symbol,
	}
	if path != "" {
		input["path"] = path
	}
	if depth > 0 {
		input["depth"] = depth
	}
	if includeBody {
		input["include_body"] = true
	}

	args, _ := json.Marshal(input)
	callID := fmt.Sprintf("bench-%d", len(s.calls))
	result := s.tool.Execute(context.Background(), domain.ToolCallFull{
		Name:      "investigate",
		CallID:    strPtr(callID),
		Arguments: args,
	})
	resultStr := toolResultText(result)

	s.calls = append(s.calls, ToolCall{
		Tool:       "investigate",
		Args:       input,
		ResultSize: len(resultStr),
		Duration:   time.Since(start),
	})
	return resultStr
}

// ============================================================================
// BENCHMARK CASES
// ============================================================================

// Case 1: "Where is SecretStore.Mask() called and what is the full chain?"
//
// This tests the common investigation pattern: "I see this method exists, I need
// to understand who calls it and the entire call path from entry point."
//
// Without investigate: Model must grep for "Mask(", read each file to understand
// context, grep for callers of those functions, read more files, etc.
//
// With investigate: One reverse_chain call gets the full picture.
func TestCase1_TraceMethodCallChain(t *testing.T) {
	requireBenchmarkSuite(t)
	dir := projectRoot(t)

	// === Approach A: grep + read ===
	grep := newGrepSearch(dir)
	startA := time.Now()

	// Step 1: Find where Mask is defined
	grep.search("func.*SecretStore.*Mask")

	// Step 2: Find call sites of .Mask(
	maskCalls := grep.search(".Mask(")

	// Step 3: For each call site, read the surrounding function to understand context
	for _, match := range maskCalls {
		parts := strings.SplitN(match, ":", 3)
		if len(parts) >= 2 {
			line := 0
			fmt.Sscanf(parts[1], "%d", &line)
			if line > 0 {
				grep.readFile(parts[0], max(1, line-10), line+10)
			}
		}
	}

	// Step 4: Find who calls the enclosing functions (e.g., Append)
	grep.search("func.*Append")
	appendCalls := grep.search(".Append(")

	// Step 5: Read context around Append callers
	for _, match := range appendCalls {
		parts := strings.SplitN(match, ":", 3)
		if len(parts) >= 2 {
			line := 0
			fmt.Sscanf(parts[1], "%d", &line)
			if line > 0 {
				grep.readFile(parts[0], max(1, line-10), line+10)
			}
		}
	}

	// Step 6: Find who calls RecordUserMessage, RecordLLMResponseDone, etc.
	grep.search("RecordUserMessage")
	grep.search("RecordLLMResponseDone")
	grep.search("RecordToolCallEnd")

	durationA := time.Since(startA)

	resultA := BenchmarkResult{
		CaseName:     "trace_method_call_chain",
		Approach:     "grep+read",
		ToolCalls:    grep.calls,
		TotalCalls:   len(grep.calls),
		TotalTime:    durationA,
		AnswerFound:  len(maskCalls) > 0,
		AnswerDetail: fmt.Sprintf("Found %d Mask() calls, traced through %d files", len(maskCalls), len(grep.calls)),
	}
	for _, c := range grep.calls {
		resultA.TotalBytes += c.ResultSize
	}

	// === Approach B: investigate tool ===
	inv := newInvestigateSearch(dir)
	startB := time.Now()

	// Single call: reverse_chain from Mask, depth 3
	inv.query("reverse_chain", "domain.SecretStore.Mask", "", 3, false)

	durationB := time.Since(startB)

	resultB := BenchmarkResult{
		CaseName:     "trace_method_call_chain",
		Approach:     "investigate",
		ToolCalls:    inv.calls,
		TotalCalls:   len(inv.calls),
		TotalTime:    durationB,
		AnswerFound:  true,
		AnswerDetail: "Got full call chain in one query",
	}
	for _, c := range inv.calls {
		resultB.TotalBytes += c.ResultSize
	}

	printComparison(t, resultA, resultB)
}

// Case 2: "What implements the Tool interface?"
//
// This tests interface implementation discovery. In Go, implementations are
// implicit — there's no "implements" keyword to grep for.
//
// Without investigate: Must grep for the interface definition, read it,
// then grep for each method name, cross-reference to find types that
// implement ALL methods.
//
// With investigate: One implementors call resolves this precisely via the type system.
func TestCase2_FindInterfaceImplementors(t *testing.T) {
	requireBenchmarkSuite(t)
	dir := projectRoot(t)

	// === Approach A: grep + read ===
	grep := newGrepSearch(dir)
	startA := time.Now()

	// Step 1: Find the Tool interface definition
	grep.search("type Tool interface")
	// Step 2: Read the interface to see methods
	grep.readFile("pkg/tools/tool.go", 1, 40)
	// Step 3: Grep for each method signature — Name(), Definition(), Execute()
	grep.search("func.*Name().*ToolName")
	grep.search("func.*Definition().*ToolDefinition")
	grep.search("func.*Execute(.*ToolCallFull).*ToolResult")
	// Step 4: Cross-reference: which types appear in ALL three results?
	// This requires reading the files to verify
	grep.readFile("pkg/tools/investigate/implementation.go", 1, 50)
	grep.readFile("pkg/runtime/fs/service.go", 1, 80)

	durationA := time.Since(startA)
	resultA := BenchmarkResult{
		CaseName:     "find_interface_implementors",
		Approach:     "grep+read",
		ToolCalls:    grep.calls,
		TotalCalls:   len(grep.calls),
		TotalTime:    durationA,
		AnswerFound:  true,
		AnswerDetail: "Manual cross-reference of method signatures across files",
	}
	for _, c := range grep.calls {
		resultA.TotalBytes += c.ResultSize
	}

	// === Approach B: investigate tool ===
	inv := newInvestigateSearch(dir)
	startB := time.Now()

	// Single call: find implementors of Tool.Execute
	inv.query("implementors", "tools.Tool.Execute", "", 0, false)

	durationB := time.Since(startB)
	resultB := BenchmarkResult{
		CaseName:     "find_interface_implementors",
		Approach:     "investigate",
		ToolCalls:    inv.calls,
		TotalCalls:   len(inv.calls),
		TotalTime:    durationB,
		AnswerFound:  true,
		AnswerDetail: "Type-aware resolution of all implementations",
	}
	for _, c := range inv.calls {
		resultB.TotalBytes += c.ResultSize
	}

	printComparison(t, resultA, resultB)
}

// Case 3: "What happens when a user sends a message? Trace the full flow."
//
// This tests understanding a complex multi-package flow: user input -> CLI ->
// orchestrator -> provider -> tool execution -> response rendering.
//
// Without investigate: Model must grep for "handlePrompt", read the function,
// grep for each called function, read those, etc. — iterative manual traversal.
//
// With investigate: chain from handlePrompt gives the callee tree in one shot.
func TestCase3_TraceUserMessageFlow(t *testing.T) {
	requireBenchmarkSuite(t)
	dir := projectRoot(t)

	// === Approach A: grep + read ===
	grep := newGrepSearch(dir)
	startA := time.Now()

	// Step 1: Find entry point
	grep.search("func.*handlePrompt")
	grep.readFile("pkg/cli/app.go", 760, 850)

	// Step 2: Find runOrchestrator
	grep.search("func.*runOrchestrator")
	grep.readFile("pkg/cli/app.go", 780, 850)

	// Step 3: Find orchestrator.Run
	grep.search("func.*Orchestrator.*Run")
	grep.readFile("pkg/orchestrator/orchestrator.go", 60, 190)

	// Step 4: Find ChatStream (provider call)
	grep.search("func.*ChatStream")
	grep.readFile("pkg/provider/provider.go", 160, 230)

	// Step 5: Find executeToolCalls
	grep.search("func.*executeToolCalls")
	grep.readFile("pkg/orchestrator/orchestrator.go", 300, 390)

	// Step 6: Find ToolHandler callback
	grep.search("ToolHandler")
	grep.readFile("pkg/orchestrator/orchestrator.go", 10, 30)

	// Step 7: Find response handler
	grep.search("ResponseHandler")
	grep.readFile("pkg/cli/app.go", 900, 970)

	durationA := time.Since(startA)
	resultA := BenchmarkResult{
		CaseName:     "trace_user_message_flow",
		Approach:     "grep+read",
		ToolCalls:    grep.calls,
		TotalCalls:   len(grep.calls),
		TotalTime:    durationA,
		AnswerFound:  true,
		AnswerDetail: fmt.Sprintf("Traced through %d grep + read operations across 3 packages", len(grep.calls)),
	}
	for _, c := range grep.calls {
		resultA.TotalBytes += c.ResultSize
	}

	// === Approach B: investigate tool ===
	inv := newInvestigateSearch(dir)
	startB := time.Now()

	// Two calls: chain from handlePrompt + summary of key types
	inv.query("chain", "cli.App.handlePrompt", "", 3, false)
	inv.query("summary", "orchestrator.Orchestrator", "", 0, false)

	durationB := time.Since(startB)
	resultB := BenchmarkResult{
		CaseName:     "trace_user_message_flow",
		Approach:     "investigate",
		ToolCalls:    inv.calls,
		TotalCalls:   len(inv.calls),
		TotalTime:    durationB,
		AnswerFound:  true,
		AnswerDetail: "Got complete callee chain + orchestrator summary in 2 calls",
	}
	for _, c := range inv.calls {
		resultB.TotalBytes += c.ResultSize
	}

	printComparison(t, resultA, resultB)
}

// Case 4: "What would break if I change the ToolResult type?"
//
// This tests impact analysis — understanding all usages of a type to assess
// the blast radius of a change.
//
// Without investigate: grep for "ToolResult", but this matches comments, variable
// names, other types. Must read each match to determine if it's a real dependency.
//
// With investigate: references gives precise type-resolved usages.
func TestCase4_ImpactAnalysisTypeChange(t *testing.T) {
	requireBenchmarkSuite(t)
	dir := projectRoot(t)

	// === Approach A: grep + read ===
	grep := newGrepSearch(dir)
	startA := time.Now()

	// Step 1: Find definition
	grep.search("type ToolResult struct")
	grep.readFile("pkg/domain/tools.go", 1, 70)

	// Step 2: Find all textual references
	allRefs := grep.search("ToolResult")

	// Step 3: Filter — read context around each match to determine if real usage
	seen := map[string]bool{}
	for _, match := range allRefs {
		parts := strings.SplitN(match, ":", 3)
		if len(parts) >= 2 && !seen[parts[0]] {
			seen[parts[0]] = true
			line := 0
			fmt.Sscanf(parts[1], "%d", &line)
			if line > 0 {
				grep.readFile(parts[0], max(1, line-5), line+5)
			}
		}
	}

	// Step 4: Check dependencies — which packages import domain?
	grep.search(`"github.com/dkropachev/juju/pkg/domain"`)

	durationA := time.Since(startA)
	resultA := BenchmarkResult{
		CaseName:     "impact_analysis_type_change",
		Approach:     "grep+read",
		ToolCalls:    grep.calls,
		TotalCalls:   len(grep.calls),
		TotalTime:    durationA,
		AnswerFound:  true,
		AnswerDetail: fmt.Sprintf("Found %d text matches across %d files, read %d files for context", len(allRefs), len(seen), len(grep.calls)),
	}
	for _, c := range grep.calls {
		resultA.TotalBytes += c.ResultSize
	}

	// === Approach B: investigate tool ===
	inv := newInvestigateSearch(dir)
	startB := time.Now()

	// Two calls: type-resolved references + dependency graph
	inv.query("references", "domain.ToolResult", "", 0, false)
	inv.query("dependencies", "", "pkg/domain", 0, false)

	durationB := time.Since(startB)
	resultB := BenchmarkResult{
		CaseName:     "impact_analysis_type_change",
		Approach:     "investigate",
		ToolCalls:    inv.calls,
		TotalCalls:   len(inv.calls),
		TotalTime:    durationB,
		AnswerFound:  true,
		AnswerDetail: "Type-resolved references + package dependency graph in 2 calls",
	}
	for _, c := range inv.calls {
		resultB.TotalBytes += c.ResultSize
	}

	printComparison(t, resultA, resultB)
}

// Case 5: "How does session recording work end-to-end?"
//
// This tests understanding a feature that spans multiple types across files:
// SecretStore -> SessionRecorder -> SessionRecording -> SessionStore.
//
// Without investigate: Must discover the type chain manually, reading each file.
//
// With investigate: summary + references quickly maps the architecture.
func TestCase5_UnderstandFeatureArchitecture(t *testing.T) {
	requireBenchmarkSuite(t)
	dir := projectRoot(t)

	// === Approach A: grep + read ===
	grep := newGrepSearch(dir)
	startA := time.Now()

	// Step 1: Find SessionRecorder
	grep.search("type SessionRecorder struct")
	grep.readFile("pkg/domain/session_recording.go", 1, 50)

	// Step 2: Find SessionRecording
	grep.search("type SessionRecording struct")
	grep.readFile("pkg/domain/session_recording.go", 140, 200)

	// Step 3: Find SessionStore
	grep.search("type SessionStore struct")
	grep.readFile("pkg/domain/session_store.go", 1, 60)

	// Step 4: Find SecretStore usage in recorder
	grep.search("SecretStore")
	grep.readFile("pkg/domain/secret_store.go", 1, 50)

	// Step 5: Find all event types
	grep.search("EventType.*=")
	grep.readFile("pkg/domain/session_recording.go", 50, 140)

	// Step 6: Find where recorder is created
	grep.search("NewSessionRecorder")

	// Step 7: Find where store.Save is called
	grep.search("store.Save\\|sessionStore.Save")

	// Step 8: Understand the wiring in CLI
	grep.readFile("pkg/cli/app.go", 830, 880)

	durationA := time.Since(startA)
	resultA := BenchmarkResult{
		CaseName:     "understand_feature_architecture",
		Approach:     "grep+read",
		ToolCalls:    grep.calls,
		TotalCalls:   len(grep.calls),
		TotalTime:    durationA,
		AnswerFound:  true,
		AnswerDetail: fmt.Sprintf("Traced through %d operations to map 4 types + wiring", len(grep.calls)),
	}
	for _, c := range grep.calls {
		resultA.TotalBytes += c.ResultSize
	}

	// === Approach B: investigate tool ===
	inv := newInvestigateSearch(dir)
	startB := time.Now()

	// Three calls: summary of key types + references to see wiring
	inv.query("summary", "domain.SessionRecorder", "", 0, false)
	inv.query("summary", "domain.SessionStore", "", 0, false)
	inv.query("references", "domain.NewSessionRecorder", "", 0, false)

	durationB := time.Since(startB)
	resultB := BenchmarkResult{
		CaseName:     "understand_feature_architecture",
		Approach:     "investigate",
		ToolCalls:    inv.calls,
		TotalCalls:   len(inv.calls),
		TotalTime:    durationB,
		AnswerFound:  true,
		AnswerDetail: "2 summaries + 1 reference query to map the full feature",
	}
	for _, c := range inv.calls {
		resultB.TotalBytes += c.ResultSize
	}

	printComparison(t, resultA, resultB)
}

// Case 6: "Find all places where Context is mutated before being sent to the LLM"
//
// This tests a precision task: finding not just references to a type, but
// specifically the mutations. Grep finds ALL references; investigate can
// target specific methods.
//
// Without investigate: grep for Context returns hundreds of matches including
// stdlib context.Context, comments, etc.
//
// With investigate: target specific mutation methods (AddMessage, SetTools, etc.)
func TestCase6_FindContextMutations(t *testing.T) {
	requireBenchmarkSuite(t)
	dir := projectRoot(t)

	// === Approach A: grep + read ===
	grep := newGrepSearch(dir)
	startA := time.Now()

	// Step 1: Grep for Context — gets way too many matches
	allCtx := grep.search("domain.Context")

	// Step 2: Filter to mutations — need to identify which methods mutate
	grep.search("type Context struct")
	grep.readFile("pkg/domain/context.go", 1, 80)

	// Step 3: Grep for each mutation method
	grep.search("\\.Messages = ")
	grep.search("\\.Messages = append")
	grep.search("\\.Tools = ")
	grep.search("\\.MaxTokens = ")
	grep.search("\\.Temperature = ")
	grep.search("AddMessage")

	// Step 4: Read context around each mutation site
	mutations := grep.search("context.Messages")
	for _, match := range mutations {
		parts := strings.SplitN(match, ":", 3)
		if len(parts) >= 2 {
			line := 0
			fmt.Sscanf(parts[1], "%d", &line)
			if line > 0 {
				grep.readFile(parts[0], max(1, line-5), line+5)
			}
		}
	}

	durationA := time.Since(startA)
	resultA := BenchmarkResult{
		CaseName:     "find_context_mutations",
		Approach:     "grep+read",
		ToolCalls:    grep.calls,
		TotalCalls:   len(grep.calls),
		TotalTime:    durationA,
		AnswerFound:  true,
		AnswerDetail: fmt.Sprintf("Found %d 'domain.Context' matches, narrowed with %d additional searches", len(allCtx), len(grep.calls)-1),
	}
	for _, c := range grep.calls {
		resultA.TotalBytes += c.ResultSize
	}

	// === Approach B: investigate tool ===
	inv := newInvestigateSearch(dir)
	startB := time.Now()

	// Targeted queries for the struct and its usage pattern
	inv.query("summary", "domain.Context", "", 0, false)
	inv.query("references", "domain.Context", "", 0, false)

	durationB := time.Since(startB)
	resultB := BenchmarkResult{
		CaseName:     "find_context_mutations",
		Approach:     "investigate",
		ToolCalls:    inv.calls,
		TotalCalls:   len(inv.calls),
		TotalTime:    durationB,
		AnswerFound:  true,
		AnswerDetail: "Summary (shows all fields) + type-resolved references (no stdlib context.Context noise)",
	}
	for _, c := range inv.calls {
		resultB.TotalBytes += c.ResultSize
	}

	printComparison(t, resultA, resultB)
}

// ============================================================================
// Helpers
// ============================================================================

func projectRoot(t *testing.T) string {
	t.Helper()
	// Walk up from test directory to find go.mod
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find project root")
		}
		dir = parent
	}
}

func printComparison(t *testing.T, a, b BenchmarkResult) {
	t.Helper()

	t.Logf("\n")
	t.Logf("╔══════════════════════════════════════════════════════════════════╗")
	t.Logf("║  BENCHMARK: %-52s ║", a.CaseName)
	t.Logf("╠══════════════════════════════════════════════════════════════════╣")
	t.Logf("║                                                                ║")
	t.Logf("║  Metric              grep+read        investigate    Winner    ║")
	t.Logf("║  ─────────────────   ──────────────   ────────────   ──────    ║")

	callsWinner := "INVESTIGATE"
	if a.TotalCalls <= b.TotalCalls {
		callsWinner = "grep+read"
	}
	t.Logf("║  Tool calls          %-16d %-14d %-10s║", a.TotalCalls, b.TotalCalls, callsWinner)

	bytesWinner := "INVESTIGATE"
	if a.TotalBytes <= b.TotalBytes {
		bytesWinner = "grep+read"
	}
	t.Logf("║  Bytes returned      %-16d %-14d %-10s║", a.TotalBytes, b.TotalBytes, bytesWinner)

	timeWinner := "INVESTIGATE"
	if a.TotalTime <= b.TotalTime {
		timeWinner = "grep+read"
	}
	t.Logf("║  Wall time           %-16s %-14s %-10s║", a.TotalTime.Round(time.Millisecond), b.TotalTime.Round(time.Millisecond), timeWinner)

	t.Logf("║                                                                ║")
	t.Logf("║  grep+read detail:   %-44s║", truncStr(a.AnswerDetail, 44))
	t.Logf("║  investigate detail: %-44s║", truncStr(b.AnswerDetail, 44))

	callReduction := float64(a.TotalCalls-b.TotalCalls) / float64(a.TotalCalls) * 100
	bytesReduction := float64(a.TotalBytes-b.TotalBytes) / float64(a.TotalBytes) * 100
	t.Logf("║                                                                ║")
	t.Logf("║  REDUCTION: calls %+.0f%%  bytes %+.0f%%                            ║", -callReduction, -bytesReduction)
	t.Logf("║                                                                ║")
	t.Logf("╚══════════════════════════════════════════════════════════════════╝")

	// Detailed tool call breakdown
	t.Logf("\n  grep+read calls (%d):", a.TotalCalls)
	for i, c := range a.ToolCalls {
		argsJSON, _ := json.Marshal(c.Args)
		t.Logf("    %d. [%s] %s → %d bytes (%s)", i+1, c.Tool, truncStr(string(argsJSON), 60), c.ResultSize, c.Duration.Round(time.Microsecond))
	}

	t.Logf("\n  investigate calls (%d):", b.TotalCalls)
	for i, c := range b.ToolCalls {
		argsJSON, _ := json.Marshal(c.Args)
		t.Logf("    %d. [%s] %s → %d bytes (%s)", i+1, c.Tool, truncStr(string(argsJSON), 60), c.ResultSize, c.Duration.Round(time.Microsecond))
	}
}

func truncStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s + strings.Repeat(" ", maxLen-len(s))
	}
	return s[:maxLen-3] + "..."
}

func strPtr(s string) *string { return &s }

func toolResultText(r domain.ToolResult) string {
	var sb strings.Builder
	for _, v := range r.Output.Values {
		if v.Text != nil {
			sb.WriteString(*v.Text)
		}
	}
	return sb.String()
}
