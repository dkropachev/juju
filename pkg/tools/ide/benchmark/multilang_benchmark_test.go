package benchmark

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/tools/ide"
)

// multiLangBenchmarkCase defines a cross-language benchmark scenario.
type multiLangBenchmarkCase struct {
	Name        string
	Language    string
	ProjectDir  string // relative to fixtures/
	Description string

	// investigateQueries are the tool calls the investigate tool would make.
	investigateQueries []investigateQuery

	// grepQueries are the simulated grep+read calls an AI model would make.
	grepQueries []grepQuery
}

type investigateQuery struct {
	mode         string
	symbol       string
	path         string
	depth        *int
	includeTests bool
}

type grepQuery struct {
	pattern string
	path    string
	// The number of "read" calls that would follow to inspect matched files.
	followUpReads int
}

func fixtureDir(t *testing.T, lang string) string {
	t.Helper()
	base, err := filepath.Abs(filepath.Join("fixtures", lang+"_project"))
	if err != nil {
		t.Fatalf("fixture path: %v", err)
	}
	if _, err := os.Stat(base); os.IsNotExist(err) {
		t.Skipf("fixture directory %s does not exist", base)
	}
	return base
}

func requireDocker(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "docker", "info").Run(); err != nil {
		t.Skip("Docker not available, skipping container-based benchmark")
	}
}

// --- Rust Benchmarks ---

func TestBenchmarkRustFindTraitImplementors(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "rust")

	bc := multiLangBenchmarkCase{
		Name:        "Rust: Find trait implementors",
		Language:    "rust",
		ProjectDir:  dir,
		Description: "Find all types that implement the Repository trait",
		investigateQueries: []investigateQuery{
			{mode: "implementors", symbol: "Repository"},
		},
		grepQueries: []grepQuery{
			{pattern: "impl Repository for", path: dir, followUpReads: 3},
			{pattern: "trait Repository", path: dir, followUpReads: 1},
		},
	}

	runMultiLangBenchmark(t, bc)
}

func TestBenchmarkRustTraceMethodChain(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "rust")

	depth := 2
	bc := multiLangBenchmarkCase{
		Name:        "Rust: Trace method call chain",
		Language:    "rust",
		ProjectDir:  dir,
		Description: "Trace what register_user calls (save, log_action)",
		investigateQueries: []investigateQuery{
			{mode: "chain", symbol: "UserService.register_user", depth: &depth},
		},
		grepQueries: []grepQuery{
			{pattern: "fn register_user", path: dir, followUpReads: 1},
			{pattern: "self\\.repo\\.save", path: dir, followUpReads: 1},
			{pattern: "self\\.log_action", path: dir, followUpReads: 1},
			{pattern: "fn save", path: dir, followUpReads: 2},
			{pattern: "fn log_action", path: dir, followUpReads: 1},
		},
	}

	runMultiLangBenchmark(t, bc)
}

func TestBenchmarkRustFindReferences(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "rust")

	bc := multiLangBenchmarkCase{
		Name:        "Rust: Find all references to find_by_id",
		Language:    "rust",
		ProjectDir:  dir,
		Description: "Find all call sites and definitions of find_by_id",
		investigateQueries: []investigateQuery{
			{mode: "references", symbol: "Repository.find_by_id"},
		},
		grepQueries: []grepQuery{
			{pattern: "find_by_id", path: dir, followUpReads: 4},
		},
	}

	runMultiLangBenchmark(t, bc)
}

// --- Python Benchmarks ---

func TestBenchmarkPythonFindImplementors(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "python")

	bc := multiLangBenchmarkCase{
		Name:        "Python: Find class implementors",
		Language:    "python",
		ProjectDir:  dir,
		Description: "Find all classes that inherit from Repository",
		investigateQueries: []investigateQuery{
			{mode: "implementors", symbol: "Repository"},
		},
		grepQueries: []grepQuery{
			{pattern: "class.*Repository", path: dir, followUpReads: 2},
			{pattern: "class.*\\(Repository\\)", path: dir, followUpReads: 1},
		},
	}

	runMultiLangBenchmark(t, bc)
}

func TestBenchmarkPythonTraceMethodChain(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "python")

	depth := 2
	bc := multiLangBenchmarkCase{
		Name:        "Python: Trace method call chain",
		Language:    "python",
		ProjectDir:  dir,
		Description: "Trace what register_user calls",
		investigateQueries: []investigateQuery{
			{mode: "chain", symbol: "UserService.register_user", depth: &depth},
		},
		grepQueries: []grepQuery{
			{pattern: "def register_user", path: dir, followUpReads: 1},
			{pattern: "self\\._repo\\.save", path: dir, followUpReads: 1},
			{pattern: "self\\._log_action", path: dir, followUpReads: 1},
			{pattern: "def save", path: dir, followUpReads: 2},
			{pattern: "def _log_action", path: dir, followUpReads: 1},
		},
	}

	runMultiLangBenchmark(t, bc)
}

func TestBenchmarkPythonFindReferences(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "python")

	bc := multiLangBenchmarkCase{
		Name:        "Python: Find all references to find_by_id",
		Language:    "python",
		ProjectDir:  dir,
		Description: "Find all call sites and definitions of find_by_id",
		investigateQueries: []investigateQuery{
			{mode: "references", symbol: "Repository.find_by_id"},
		},
		grepQueries: []grepQuery{
			{pattern: "find_by_id", path: dir, followUpReads: 3},
		},
	}

	runMultiLangBenchmark(t, bc)
}

// --- TypeScript Benchmarks ---

func TestBenchmarkTypeScriptFindImplementors(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "ts")

	bc := multiLangBenchmarkCase{
		Name:        "TypeScript: Find interface implementors",
		Language:    "typescript",
		ProjectDir:  dir,
		Description: "Find all classes that implement the Repository interface",
		investigateQueries: []investigateQuery{
			{mode: "implementors", symbol: "Repository"},
		},
		grepQueries: []grepQuery{
			{pattern: "implements Repository", path: dir, followUpReads: 2},
			{pattern: "interface Repository", path: dir, followUpReads: 1},
		},
	}

	runMultiLangBenchmark(t, bc)
}

func TestBenchmarkTypeScriptTraceMethodChain(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "ts")

	depth := 2
	bc := multiLangBenchmarkCase{
		Name:        "TypeScript: Trace method call chain",
		Language:    "typescript",
		ProjectDir:  dir,
		Description: "Trace what registerUser calls (save, logAction)",
		investigateQueries: []investigateQuery{
			{mode: "chain", symbol: "UserService.registerUser", depth: &depth},
		},
		grepQueries: []grepQuery{
			{pattern: "registerUser", path: dir, followUpReads: 2},
			{pattern: "this\\.repo\\.save", path: dir, followUpReads: 1},
			{pattern: "this\\.logAction", path: dir, followUpReads: 1},
			{pattern: "save\\(", path: dir, followUpReads: 2},
			{pattern: "logAction\\(", path: dir, followUpReads: 1},
		},
	}

	runMultiLangBenchmark(t, bc)
}

func TestBenchmarkTypeScriptFindReferences(t *testing.T) {
	requireDocker(t)
	dir := fixtureDir(t, "ts")

	bc := multiLangBenchmarkCase{
		Name:        "TypeScript: Find all references to findById",
		Language:    "typescript",
		ProjectDir:  dir,
		Description: "Find all call sites and definitions of findById",
		investigateQueries: []investigateQuery{
			{mode: "references", symbol: "Repository.findById"},
		},
		grepQueries: []grepQuery{
			{pattern: "findById", path: dir, followUpReads: 4},
		},
	}

	runMultiLangBenchmark(t, bc)
}

// --- Benchmark Runner ---

func runMultiLangBenchmark(t *testing.T, bc multiLangBenchmarkCase) {
	t.Helper()

	fmt.Printf("\n=== BENCHMARK: %s ===\n", bc.Name)
	fmt.Printf("Description: %s\n", bc.Description)
	fmt.Printf("Language: %s\n", bc.Language)
	fmt.Printf("Project: %s\n\n", bc.ProjectDir)

	// --- Grep+Read Approach ---
	grepCalls := 0
	grepBytes := 0
	grepStart := time.Now()

	for _, q := range bc.grepQueries {
		grepCalls++ // The grep call itself
		cmd := exec.Command("grep", "-rn", q.pattern, q.path,
			"--include=*.rs", "--include=*.py", "--include=*.ts", "--include=*.go")
		output, _ := cmd.CombinedOutput()
		grepBytes += len(output)
		grepCalls += q.followUpReads       // Simulated read calls
		grepBytes += q.followUpReads * 500 // Estimated read output
	}

	grepDuration := time.Since(grepStart)

	fmt.Printf("grep+read approach:\n")
	fmt.Printf("  Tool calls:    %d\n", grepCalls)
	fmt.Printf("  Bytes returned: %d\n", grepBytes)
	fmt.Printf("  Wall time:     %v\n\n", grepDuration)

	// --- Investigate Approach (via Docker container) ---
	invCalls := 0
	invBytes := 0
	invStart := time.Now()

	tool := ide.NewIDETool(bc.ProjectDir)
	defer tool.Close()

	for _, q := range bc.investigateQueries {
		invCalls++

		inputMap := map[string]interface{}{
			"mode":     q.mode,
			"symbol":   q.symbol,
			"language": bc.Language,
		}
		if q.path != "" {
			inputMap["path"] = q.path
		}
		if q.depth != nil {
			inputMap["depth"] = *q.depth
		}
		if q.includeTests {
			inputMap["include_tests"] = true
		}

		args, _ := json.Marshal(inputMap)
		callID := strPtr("bench-" + q.mode)
		result := tool.Execute(context.Background(), domain.ToolCallFull{
			Name:      "investigate",
			CallID:    callID,
			Arguments: args,
		})

		var output string
		for _, v := range result.Output.Values {
			if v.Text != nil {
				output = *v.Text
			}
		}
		invBytes += len(output)

		// Check if it was a fallback (AI text search) vs real LSP
		if strings.Contains(output, "ai_text_search") || strings.Contains(output, "search_commands") {
			fmt.Printf("  [!] Mode %s used AI fallback (no container LSP)\n", q.mode)
		}
	}

	invDuration := time.Since(invStart)

	fmt.Printf("investigate approach (Docker container):\n")
	fmt.Printf("  Tool calls:    %d\n", invCalls)
	fmt.Printf("  Bytes returned: %d\n", invBytes)
	fmt.Printf("  Wall time:     %v\n\n", invDuration)

	// --- Comparison ---
	callReduction := 0.0
	if grepCalls > 0 {
		callReduction = (1.0 - float64(invCalls)/float64(grepCalls)) * 100
	}
	byteReduction := 0.0
	if grepBytes > 0 {
		byteReduction = (1.0 - float64(invBytes)/float64(grepBytes)) * 100
	}

	fmt.Printf("Comparison:\n")
	fmt.Printf("  Call reduction: %.0f%%\n", callReduction)
	fmt.Printf("  Byte reduction: %.0f%%\n", byteReduction)
	fmt.Printf("  grep time: %v vs investigate time: %v\n\n", grepDuration, invDuration)
}

// strPtr is in benchmark_test.go
