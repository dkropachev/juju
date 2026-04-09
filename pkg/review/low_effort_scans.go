package review

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type patternRuleSpec struct {
	RuleID      string
	ReviewType  string
	Scope       Scope
	CacheGroup  string
	CacheDir    string
	Kind        string
	Title       string
	PassSummary string
	Analyzer    string
	Confidence  string
}

var filePatternRuleSpecs = map[string]patternRuleSpec{
	"arch_forbidden_imports": {
		RuleID:      "arch_forbidden_imports",
		ReviewType:  "architectural",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Forbidden import pattern",
		PassSummary: "No forbidden import patterns detected.",
		Analyzer:    "arch-forbidden-imports:v1",
		Confidence:  "medium",
	},
	"arch_layer_direction": {
		RuleID:      "arch_layer_direction",
		ReviewType:  "architectural",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Layer dependency direction issue",
		PassSummary: "No layer-direction violations detected.",
		Analyzer:    "arch-layer-direction:v1",
		Confidence:  "medium",
	},
	"arch_dto_leakage": {
		RuleID:      "arch_dto_leakage",
		ReviewType:  "architectural",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Possible DTO leakage",
		PassSummary: "No DTO or transport-type leakage patterns detected.",
		Analyzer:    "arch-dto-leakage:v1",
		Confidence:  "medium",
	},
	"arch_direct_infra_usage": {
		RuleID:      "arch_direct_infra_usage",
		ReviewType:  "architectural",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Direct infrastructure usage",
		PassSummary: "No direct DB or HTTP usage outside adapter-like paths detected.",
		Analyzer:    "arch-direct-infra:v1",
		Confidence:  "medium",
	},
	"arch_env_config_access": {
		RuleID:      "arch_env_config_access",
		ReviewType:  "architectural",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Environment access outside config boundary",
		PassSummary: "No environment variable access outside config-oriented paths detected.",
		Analyzer:    "arch-env-access:v1",
		Confidence:  "medium",
	},
	"arch_global_mutable_state": {
		RuleID:      "arch_global_mutable_state",
		ReviewType:  "architectural",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Global mutable state",
		PassSummary: "No obvious package-level mutable state detected.",
		Analyzer:    "arch-global-mutable:v1",
		Confidence:  "medium",
	},
	"security_raw_query_construction": {
		RuleID:      "security_raw_query_construction",
		ReviewType:  "security",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Possible raw SQL construction",
		PassSummary: "No obvious raw SQL construction patterns detected.",
		Analyzer:    "security-raw-sql:v1",
		Confidence:  "medium",
	},
	"security_insecure_crypto": {
		RuleID:      "security_insecure_crypto",
		ReviewType:  "security",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Possible insecure crypto usage",
		PassSummary: "No obvious insecure crypto usage detected.",
		Analyzer:    "security-insecure-crypto:v1",
		Confidence:  "medium",
	},
	"security_unsafe_secret_logging": {
		RuleID:      "security_unsafe_secret_logging",
		ReviewType:  "security",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Possible secret logging",
		PassSummary: "No obvious secret-bearing logging patterns detected.",
		Analyzer:    "security-secret-logging:v1",
		Confidence:  "medium",
	},
	"security_path_traversal": {
		RuleID:      "security_path_traversal",
		ReviewType:  "security",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Possible path traversal pattern",
		PassSummary: "No obvious path traversal patterns detected.",
		Analyzer:    "security-path-traversal:v1",
		Confidence:  "medium",
	},
	"qa_weak_assertions": {
		RuleID:      "qa_weak_assertions",
		ReviewType:  "qa",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Weak test assertion",
		PassSummary: "No obviously assertion-free tests detected.",
		Analyzer:    "qa-weak-assertions:v1",
		Confidence:  "medium",
	},
	"qa_sleep_based_tests": {
		RuleID:      "qa_sleep_based_tests",
		ReviewType:  "qa",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Sleep-based test coordination",
		PassSummary: "No sleep-based test coordination detected.",
		Analyzer:    "qa-sleep-tests:v1",
		Confidence:  "high",
	},
	"qa_skipped_tests": {
		RuleID:      "qa_skipped_tests",
		ReviewType:  "qa",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Skipped test",
		PassSummary: "No skipped tests detected.",
		Analyzer:    "qa-skipped-tests:v1",
		Confidence:  "high",
	},
	"performance_io_in_loops": {
		RuleID:      "performance_io_in_loops",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "I/O inside loop body",
		PassSummary: "No obvious I/O inside loop bodies detected.",
		Analyzer:    "perf-loop-io:v1",
		Confidence:  "medium",
	},
	"performance_blocking_async": {
		RuleID:      "performance_blocking_async",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Blocking call in async path",
		PassSummary: "No obvious blocking calls inside goroutine-based async paths detected.",
		Analyzer:    "perf-blocking-async:v1",
		Confidence:  "medium",
	},
	"performance_n_plus_one": {
		RuleID:      "performance_n_plus_one",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Likely N+1 query pattern",
		PassSummary: "No obvious DB-query-in-loop patterns detected.",
		Analyzer:    "perf-n-plus-one:v1",
		Confidence:  "medium",
	},
	"performance_excessive_allocations": {
		RuleID:      "performance_excessive_allocations",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Repeated allocation in loop",
		PassSummary: "No obvious repeated allocation hotspots detected.",
		Analyzer:    "perf-allocations:v1",
		Confidence:  "medium",
	},
	"performance_logging_hot_paths": {
		RuleID:      "performance_logging_hot_paths",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Logging in hot path",
		PassSummary: "No obvious logging in hot loop or handler paths detected.",
		Analyzer:    "perf-hot-logging:v1",
		Confidence:  "medium",
	},
	"performance_repeated_expensive_work": {
		RuleID:      "performance_repeated_expensive_work",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Repeated expensive work",
		PassSummary: "No obvious repeated expensive work inside loops detected.",
		Analyzer:    "perf-expensive-work:v1",
		Confidence:  "medium",
	},
	"reliability_missing_timeouts": {
		RuleID:      "reliability_missing_timeouts",
		ReviewType:  "reliability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Missing outbound timeout",
		PassSummary: "No obvious outbound timeout issues detected.",
		Analyzer:    "rel-timeouts:v1",
		Confidence:  "high",
	},
	"reliability_unbounded_retries": {
		RuleID:      "reliability_unbounded_retries",
		ReviewType:  "reliability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Unbounded retry loop",
		PassSummary: "No obvious unbounded retry loops detected.",
		Analyzer:    "rel-retries:v1",
		Confidence:  "medium",
	},
	"reliability_missing_cancellation": {
		RuleID:      "reliability_missing_cancellation",
		ReviewType:  "reliability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Missing cancellation propagation",
		PassSummary: "No obvious dropped-cancellation API usage detected.",
		Analyzer:    "rel-cancellation:v1",
		Confidence:  "medium",
	},
	"reliability_background_shutdown": {
		RuleID:      "reliability_background_shutdown",
		ReviewType:  "reliability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Background task without shutdown path",
		PassSummary: "No obvious unmanaged background tasks detected.",
		Analyzer:    "rel-background-shutdown:v1",
		Confidence:  "medium",
	},
	"observability_structured_logging": {
		RuleID:      "observability_structured_logging",
		ReviewType:  "observability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Unstructured logging pattern",
		PassSummary: "No obvious unstructured logging patterns detected.",
		Analyzer:    "obs-structured-logging:v1",
		Confidence:  "medium",
	},
	"observability_tracing_external_calls": {
		RuleID:      "observability_tracing_external_calls",
		ReviewType:  "observability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "External call without tracing signal",
		PassSummary: "No obvious missing tracing signal around external calls detected.",
		Analyzer:    "obs-tracing:v1",
		Confidence:  "medium",
	},
	"observability_missing_metrics": {
		RuleID:      "observability_missing_metrics",
		ReviewType:  "observability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Operational path without metrics signal",
		PassSummary: "No obvious missing metrics patterns detected.",
		Analyzer:    "obs-metrics:v1",
		Confidence:  "medium",
	},
	"maintainability_large_units": {
		RuleID:      "maintainability_large_units",
		ReviewType:  "maintainability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Large file or function",
		PassSummary: "No obvious large-file or large-function maintainability issues detected.",
		Analyzer:    "maint-large:v1",
		Confidence:  "medium",
	},
	"maintainability_duplicate_code": {
		RuleID:      "maintainability_duplicate_code",
		ReviewType:  "maintainability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Duplicate code candidate",
		PassSummary: "No obvious duplicate code candidates detected.",
		Analyzer:    "maint-duplicate:v1",
		Confidence:  "medium",
	},
	"maintainability_dead_code": {
		RuleID:      "maintainability_dead_code",
		ReviewType:  "maintainability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Dead code candidate",
		PassSummary: "No obvious dead code candidates detected.",
		Analyzer:    "maint-dead-code:v1",
		Confidence:  "medium",
	},
	"maintainability_naming": {
		RuleID:      "maintainability_naming",
		ReviewType:  "maintainability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Naming issue",
		PassSummary: "No obvious low-signal naming issues detected.",
		Analyzer:    "maint-naming:v1",
		Confidence:  "medium",
	},
	"maintainability_deep_nesting": {
		RuleID:      "maintainability_deep_nesting",
		ReviewType:  "maintainability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Deep nesting",
		PassSummary: "No obvious deep nesting issues detected.",
		Analyzer:    "maint-nesting:v1",
		Confidence:  "medium",
	},
}

type goFileScanFacts struct {
	FileLines          int
	PackageName        string
	Imports            []string
	LocalImports       []string
	RuleMatches        map[string][]string
	HasExternalCalls   bool
	HasTraceSignal     bool
	HasMetricSignal    bool
	HasBackgroundTasks bool
	HasRetryLoops      bool
}

type functionMetrics struct {
	Name           string
	IsTest         bool
	HasAssertion   bool
	HasNegativeTag bool
	BodyDigest     string
}

func collectGoFileScanFacts(modulePath, relPath, content string) (*goFileScanFacts, bool) {
	if filepath.Ext(relPath) != ".go" {
		return nil, false
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, content, parser.ParseComments)
	if err != nil {
		return nil, false
	}

	facts := &goFileScanFacts{
		FileLines:   strings.Count(content, "\n") + 1,
		PackageName: file.Name.Name,
		RuleMatches: map[string][]string{},
	}
	if facts.FileLines > 400 {
		facts.add("maintainability_large_units", fmt.Sprintf("file has %d lines", facts.FileLines))
	}
	facts.HasTraceSignal = fileHasTraceSignal(content)
	facts.HasMetricSignal = fileHasMetricSignal(content)

	currentLayer := inferredLayer(relPath)
	for _, imp := range file.Imports {
		importPath := strings.Trim(imp.Path.Value, `"`)
		facts.Imports = append(facts.Imports, importPath)
		if isLocalImport(modulePath, importPath) {
			facts.LocalImports = append(facts.LocalImports, importPath)
			targetRel := importPathToRel(modulePath, importPath)
			targetLayer := inferredLayer(targetRel)
			if currentLayer != "" && targetLayer != "" && !allowedLayerDependency(currentLayer, targetLayer) {
				detail := fmt.Sprintf("imports local package %s (%s -> %s)", importPath, currentLayer, targetLayer)
				facts.add("arch_forbidden_imports", detail)
				facts.add("arch_layer_direction", detail)
			}
			if !transportLikePath(relPath) && importLooksLikeDTO(importPath) {
				facts.add("arch_dto_leakage", fmt.Sprintf("imports transport-style package %s", importPath))
			}
		}
		if isDirectInfraImport(importPath) && !adapterLikePath(relPath) {
			facts.add("arch_direct_infra_usage", fmt.Sprintf("imports %s outside adapter-like path", importPath))
		}
		if insecureCryptoImport(importPath, content) {
			facts.add("security_insecure_crypto", fmt.Sprintf("imports insecure or security-sensitive crypto package %s", importPath))
		}
	}

	privateFuncs := map[string]int{}
	calledIdents := map[string]struct{}{}
	bodyDigests := map[string][]string{}

	for _, decl := range file.Decls {
		switch node := decl.(type) {
		case *ast.GenDecl:
			if node.Tok == token.VAR && !strings.HasSuffix(relPath, "_test.go") {
				for _, spec := range node.Specs {
					valueSpec, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					if globalMutableCandidate(valueSpec) {
						for _, name := range valueSpec.Names {
							facts.add("arch_global_mutable_state", fmt.Sprintf("package-level var %s at line %d", name.Name, fset.Position(name.Pos()).Line))
							if badTopLevelName(name.Name) {
								facts.add("maintainability_naming", fmt.Sprintf("package-level var %s has low-signal naming at line %d", name.Name, fset.Position(name.Pos()).Line))
							}
						}
					}
				}
			}
		case *ast.FuncDecl:
			if node.Name == nil || node.Body == nil {
				continue
			}
			if badTopLevelName(node.Name.Name) && !isTestLikeFuncName(node.Name.Name) {
				facts.add("maintainability_naming", fmt.Sprintf("function %s has low-signal naming at line %d", node.Name.Name, fset.Position(node.Pos()).Line))
			}
			if ast.IsExported(node.Name.Name) == false && !isSpecialPrivateFunc(node.Name.Name) {
				privateFuncs[node.Name.Name] = fset.Position(node.Name.Pos()).Line
			}

			metrics := scanGoFunction(fset, relPath, content, node)
			for ruleID, matches := range metrics.RuleMatches {
				for _, match := range matches {
					facts.add(ruleID, match)
				}
			}
			for ident := range metrics.CalledIdents {
				calledIdents[ident] = struct{}{}
			}
			if metrics.HasExternalCalls {
				facts.HasExternalCalls = true
			}
			if metrics.HasTraceSignal {
				facts.HasTraceSignal = true
			}
			if metrics.HasMetricSignal {
				facts.HasMetricSignal = true
			}
			if metrics.HasBackgroundTasks {
				facts.HasBackgroundTasks = true
			}
			if metrics.HasRetryLoops {
				facts.HasRetryLoops = true
			}

			if metrics.IsTest && !metrics.HasAssertion {
				facts.add("qa_weak_assertions", fmt.Sprintf("test %s has no obvious assertion signal", metrics.Name))
			}
			if metrics.BodyDigest != "" {
				bodyDigests[metrics.BodyDigest] = append(bodyDigests[metrics.BodyDigest], metrics.Name)
			}
		}
	}

	for _, names := range bodyDigests {
		if len(names) > 1 {
			sort.Strings(names)
			facts.add("maintainability_duplicate_code", fmt.Sprintf("functions %s have highly similar bodies", strings.Join(names, ", ")))
		}
	}
	for name, line := range privateFuncs {
		if _, ok := calledIdents[name]; ok {
			continue
		}
		facts.add("maintainability_dead_code", fmt.Sprintf("private helper %s at line %d is not referenced in the same file", name, line))
	}

	if !configLikePath(relPath) {
		for _, expr := range envAccessMatches(content) {
			facts.add("arch_env_config_access", expr)
		}
	}
	for _, match := range rawSQLMatches(content) {
		facts.add("security_raw_query_construction", match)
	}
	for _, match := range pathTraversalMatches(content) {
		facts.add("security_path_traversal", match)
	}

	if facts.HasExternalCalls && !facts.HasTraceSignal && !strings.HasSuffix(relPath, "_test.go") {
		facts.add("observability_tracing_external_calls", "external calls detected without trace or otel signal in the file")
	}
	if (facts.HasExternalCalls || facts.HasRetryLoops || facts.HasBackgroundTasks) && !facts.HasMetricSignal && !strings.HasSuffix(relPath, "_test.go") {
		facts.add("observability_missing_metrics", "external, retry, or background logic detected without obvious metrics signal")
	}
	if facts.HasBackgroundTasks && !hasShutdownSignal(content) && !strings.HasSuffix(relPath, "_test.go") {
		facts.add("reliability_background_shutdown", "goroutine or background task detected without obvious shutdown coordination")
	}

	for ruleID, matches := range facts.RuleMatches {
		facts.RuleMatches[ruleID] = uniqueStrings(matches)
	}
	return facts, true
}

type scannedFunction struct {
	Name               string
	IsTest             bool
	HasAssertion       bool
	HasNegativeTag     bool
	BodyDigest         string
	RuleMatches        map[string][]string
	CalledIdents       map[string]struct{}
	HasExternalCalls   bool
	HasTraceSignal     bool
	HasMetricSignal    bool
	HasBackgroundTasks bool
	HasRetryLoops      bool
}

func scanGoFunction(fset *token.FileSet, relPath, content string, fn *ast.FuncDecl) scannedFunction {
	out := scannedFunction{
		Name:           fn.Name.Name,
		IsTest:         strings.HasSuffix(relPath, "_test.go") && strings.HasPrefix(fn.Name.Name, "Test"),
		HasNegativeTag: looksNegativeTestName(fn.Name.Name),
		RuleMatches:    map[string][]string{},
		CalledIdents:   map[string]struct{}{},
	}
	startLine := fset.Position(fn.Pos()).Line
	endLine := fset.Position(fn.End()).Line
	if span := endLine - startLine + 1; span > 80 {
		out.add("maintainability_large_units", fmt.Sprintf("function %s spans %d lines", fn.Name.Name, span))
	}
	out.BodyDigest = normalizedBlockDigest(sourceText(content, fset, fn.Body))

	loopDepth := 0
	goroutineDepth := 0
	nesting := 0
	maxNesting := 0
	isHotPath := hotPathFuncName(fn.Name.Name)
	frameStack := make([]nodeFrame, 0, 128)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil {
			if len(frameStack) == 0 {
				return true
			}
			last := frameStack[len(frameStack)-1]
			frameStack = frameStack[:len(frameStack)-1]
			if last.loop {
				loopDepth--
			}
			if last.goroutine {
				goroutineDepth--
			}
			nesting -= last.nesting
			return true
		}

		frame := nodeFrame{}
		switch node := n.(type) {
		case *ast.ForStmt:
			frame.loop = true
			loopDepth++
			frame.nesting = 1
			nesting++
			if node.Cond == nil && infiniteRetryLike(node.Body, content, fset) {
				out.add("reliability_unbounded_retries", fmt.Sprintf("function %s has an infinite retry-like loop at line %d", fn.Name.Name, fset.Position(node.Pos()).Line))
				out.HasRetryLoops = true
			}
		case *ast.RangeStmt:
			frame.loop = true
			loopDepth++
			frame.nesting = 1
			nesting++
		case *ast.IfStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			frame.nesting = 1
			nesting++
		case *ast.GoStmt:
			frame.goroutine = true
			goroutineDepth++
			out.HasBackgroundTasks = true
		case *ast.CallExpr:
			line := fset.Position(node.Pos()).Line
			chain := selectorChain(node.Fun)
			if chain != "" && !strings.Contains(chain, ".") {
				out.CalledIdents[chain] = struct{}{}
			}
			snippet := sourceText(content, fset, node)
			if assertionLikeCall(chain) {
				out.HasAssertion = true
			}
			if fileHasTraceSignal(snippet) {
				out.HasTraceSignal = true
			}
			if fileHasMetricSignal(snippet) {
				out.HasMetricSignal = true
			}
			if isSkipCall(chain) {
				out.add("qa_skipped_tests", fmt.Sprintf("test helper %s used at line %d", chain, line))
			}
			if chain == "time.Sleep" && strings.HasSuffix(relPath, "_test.go") {
				out.add("qa_sleep_based_tests", fmt.Sprintf("time.Sleep used in test at line %d", line))
			}
			if missingTimeoutIssue(chain, line) != "" {
				out.add("reliability_missing_timeouts", missingTimeoutIssue(chain, line))
			}
			if missingCancellationIssue(chain, line) != "" {
				out.add("reliability_missing_cancellation", missingCancellationIssue(chain, line))
			}
			if isExternalCall(chain) {
				out.HasExternalCalls = true
			}
			if isTraceCall(chain) {
				out.HasTraceSignal = true
			}
			if isMetricCall(chain) {
				out.HasMetricSignal = true
			}
			if isUnstructuredLogCall(chain) && !cliLikePath(relPath) {
				out.add("observability_structured_logging", fmt.Sprintf("%s used at line %d", chain, line))
				if loopDepth > 0 || isHotPath {
					out.add("performance_logging_hot_paths", fmt.Sprintf("%s used in a hot path at line %d", chain, line))
				}
			}
			if secretLoggingCall(chain, snippet) {
				out.add("security_unsafe_secret_logging", fmt.Sprintf("secret-like value logged via %s at line %d", chain, line))
			}
			if isPathTraversalCall(chain, snippet) {
				out.add("security_path_traversal", fmt.Sprintf("%s uses path-like input at line %d", chain, line))
			}
			if goroutineDepth > 0 && isBlockingCall(chain) {
				out.add("performance_blocking_async", fmt.Sprintf("%s blocks inside a goroutine at line %d", chain, line))
			}
			if loopDepth > 0 {
				if isIOCall(chain) {
					out.add("performance_io_in_loops", fmt.Sprintf("%s performs I/O inside a loop at line %d", chain, line))
				}
				if isDBCall(chain) {
					out.add("performance_n_plus_one", fmt.Sprintf("%s issues DB work inside a loop at line %d", chain, line))
				}
				if isExpensiveCall(chain) {
					out.add("performance_repeated_expensive_work", fmt.Sprintf("%s repeats expensive work inside a loop at line %d", chain, line))
				}
			}
		case *ast.CompositeLit:
			line := fset.Position(node.Pos()).Line
			if selectorChain(node.Type) == "http.Client" && !httpClientLiteralHasTimeout(node) {
				out.add("reliability_missing_timeouts", fmt.Sprintf("http.Client literal without Timeout at line %d", line))
			}
			if loopDepth > 0 && allocatingComposite(node.Type) {
				out.add("performance_excessive_allocations", fmt.Sprintf("allocation-heavy composite literal inside a loop at line %d", line))
			}
		}

		if call, ok := n.(*ast.CallExpr); ok {
			line := fset.Position(call.Pos()).Line
			if loopDepth > 0 && allocatingCall(call) {
				out.add("performance_excessive_allocations", fmt.Sprintf("%s allocates inside a loop at line %d", selectorChain(call.Fun), line))
			}
		}
		if nesting > maxNesting {
			maxNesting = nesting
		}
		frameStack = append(frameStack, frame)
		return true
	})

	if maxNesting > 4 {
		out.add("maintainability_deep_nesting", fmt.Sprintf("function %s reaches nesting depth %d", fn.Name.Name, maxNesting))
	}
	for ruleID, matches := range out.RuleMatches {
		out.RuleMatches[ruleID] = uniqueStrings(matches)
	}
	return out
}

type nodeFrame struct {
	loop      bool
	goroutine bool
	nesting   int
}

func (f *goFileScanFacts) add(ruleID, detail string) {
	if detail == "" {
		return
	}
	f.RuleMatches[ruleID] = append(f.RuleMatches[ruleID], detail)
}

func (f *scannedFunction) add(ruleID, detail string) {
	if detail == "" {
		return
	}
	f.RuleMatches[ruleID] = append(f.RuleMatches[ruleID], detail)
}

func (r *Runtime) lowEffortFileArtifacts(state *runState, relPath, content, sourceHash, folderHash string) ([]EvidenceArtifact, error) {
	role := ""
	if info, ok := r.repoOnboardingFileInfo(relPath); ok && isSupportRole(info.Role) {
		return nil, nil
	} else if ok {
		role = info.Role
	}
	facts, ok := collectGoFileScanFacts(r.modulePath, relPath, content)
	if !ok {
		return nil, nil
	}
	var out []EvidenceArtifact
	for ruleID, spec := range filePatternRuleSpecs {
		artifact, ok, err := r.patternArtifact(state, spec, relPath, sourceHash, folderHash, facts.RuleMatches[ruleID])
		if err != nil {
			return nil, err
		}
		if ok {
			if shouldSkipLowEffortRuleForRole(role, artifact.RuleIDs) {
				continue
			}
			out = append(out, artifact)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RuleIDs[0] < out[j].RuleIDs[0] })
	return out, nil
}

func shouldSkipLowEffortRuleForRole(role string, ruleIDs []string) bool {
	if !isTestLikeRole(role) || len(ruleIDs) == 0 {
		return false
	}
	switch ruleIDs[0] {
	case "arch_env_config_access", "observability_tracing_external_calls", "observability_missing_metrics", "reliability_background_shutdown":
		return true
	default:
		return false
	}
}

func (r *Runtime) patternArtifact(state *runState, spec patternRuleSpec, subject, sourceHash, hash string, matches []string) (EvidenceArtifact, bool, error) {
	if spec.RuleID == "" {
		return EvidenceArtifact{}, false, nil
	}
	key := hashStrings("pattern", spec.RuleID, subject, sourceHash, hash)
	cachePath := artifactCachePath(spec, key)
	var cached EvidenceArtifact
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, true, nil
	}

	status := StatusPass
	summary := spec.PassSummary
	findings := []Finding(nil)
	if len(matches) > 0 {
		status = StatusWarning
		summary = fmt.Sprintf("Detected %d %s pattern(s).", len(matches), strings.ReplaceAll(spec.Title, " ", "_"))
		for _, match := range matches {
			findings = append(findings, Finding{
				ReviewTypeID: spec.ReviewType,
				RuleID:       spec.RuleID,
				Status:       StatusWarning,
				Scope:        spec.Scope,
				Subject:      subject,
				Title:        spec.Title,
				Detail:       match,
				Confidence:   spec.Confidence,
			})
		}
	}

	artifact := EvidenceArtifact{
		Key:             key,
		Kind:            spec.Kind,
		Scope:           spec.Scope,
		Subject:         subject,
		SourceHash:      sourceHash,
		ReviewTypeID:    spec.ReviewType,
		RuleIDs:         []string{spec.RuleID},
		Summary:         summary,
		Findings:        findings,
		Metadata:        map[string]string{"status": string(status), "content_hash": hash},
		AnalyzerVersion: spec.Analyzer,
		CreatedAt:       time.Now(),
	}
	if err := r.saveJSON(state, cachePath, &artifact); err != nil {
		return EvidenceArtifact{}, false, err
	}
	return artifact, true, nil
}

func artifactCachePath(spec patternRuleSpec, key string) string {
	scopeDir := string(spec.Scope) + "s"
	if spec.Scope == ScopeRepo {
		scopeDir = "repo"
	}
	base := filepath.Join("artifacts", scopeDir)
	if spec.CacheDir != "" {
		return filepath.ToSlash(filepath.Join(base, spec.CacheDir, key+".json"))
	}
	return filepath.ToSlash(filepath.Join(base, spec.CacheGroup, spec.RuleID, key+".json"))
}

func selectorChain(expr ast.Expr) string {
	switch node := expr.(type) {
	case *ast.Ident:
		return node.Name
	case *ast.SelectorExpr:
		left := selectorChain(node.X)
		if left == "" {
			return node.Sel.Name
		}
		return left + "." + node.Sel.Name
	case *ast.ParenExpr:
		return selectorChain(node.X)
	case *ast.StarExpr:
		return selectorChain(node.X)
	default:
		return ""
	}
}

func sourceText(content string, fset *token.FileSet, node ast.Node) string {
	if node == nil {
		return ""
	}
	start := fset.Position(node.Pos()).Offset
	end := fset.Position(node.End()).Offset
	if start < 0 || end < start || end > len(content) {
		return ""
	}
	return content[start:end]
}

func normalizedBlockDigest(s string) string {
	lines := strings.Split(s, "\n")
	normalized := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		normalized = append(normalized, line)
	}
	if len(normalized) < 4 {
		return ""
	}
	return strings.Join(normalized, "\n")
}

func envAccessMatches(content string) []string {
	var matches []string
	re := regexpMustCompile(`os\.(Getenv|LookupEnv|Environ)\([^\n]*\)`)
	for _, match := range re.FindAllString(content, -1) {
		matches = append(matches, truncate(strings.TrimSpace(match), 120))
	}
	return uniqueStrings(matches)
}

var rawSQLPatternList = []string{
	`(?is)fmt\.Sprintf\(\s*"(?:SELECT|INSERT|UPDATE|DELETE)\b[^"]*%[a-z]`,
	"(?is)fmt\\.Sprintf\\(\\s*`(?:SELECT|INSERT|UPDATE|DELETE)\\b[^`]*%[a-z]",
	`(?is)"(?:SELECT|INSERT|UPDATE|DELETE)\b[^"]*"\s*\+`,
	"(?is)`(?:SELECT|INSERT|UPDATE|DELETE)\\b[^`]*`\\s*\\+",
}

func rawSQLMatches(content string) []string {
	var matches []string
	for _, expr := range rawSQLPatternList {
		re := regexpMustCompile(expr)
		for _, match := range re.FindAllString(content, -1) {
			matches = append(matches, truncate(strings.TrimSpace(match), 120))
		}
	}
	return uniqueStrings(matches)
}

func pathTraversalMatches(content string) []string {
	re := regexpMustCompile(`(?i)(os\.(Open|ReadFile|WriteFile|Create)|filepath\.Join)\([^\n]*(req\.|request|input|user|param|query|body|filename|path)[^\n]*\)`)
	var matches []string
	for _, match := range re.FindAllString(content, -1) {
		matches = append(matches, truncate(strings.TrimSpace(match), 140))
	}
	return uniqueStrings(matches)
}

func configLikePath(relPath string) bool {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	if strings.HasPrefix(lower, "cmd/") {
		return true
	}
	for _, marker := range []string{"/config/", "/configs/", "/settings/", "/env/"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	base := filepath.Base(lower)
	for _, marker := range []string{"config", "settings", "env", "environment"} {
		if strings.Contains(base, marker) {
			return true
		}
	}
	return false
}

func adapterLikePath(relPath string) bool {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	for _, marker := range []string{"/provider/", "/runtime/", "/transport/", "/client/", "/server/", "/repo/", "/repository/", "/store/", "/persistence/", "/infra/"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	base := filepath.Base(lower)
	for _, marker := range []string{"provider", "client", "server", "repo", "repository", "store", "transport"} {
		if strings.Contains(base, marker) {
			return true
		}
	}
	return strings.HasPrefix(lower, "cmd/")
}

func transportLikePath(relPath string) bool {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	for _, marker := range []string{"/transport/", "/api/", "/handler/", "/proto/", "/pb/"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func cliLikePath(relPath string) bool {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	return strings.HasPrefix(lower, "cmd/") || strings.Contains(lower, "/cli/") || strings.Contains(lower, "/config/setup")
}

func inferredLayer(relPath string) string {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	base := filepath.Base(lower)
	switch {
	case strings.HasPrefix(lower, "cmd/"):
		return "entrypoint"
	case strings.Contains(lower, "/config/"), strings.Contains(lower, "/settings/"), base == "config", base == "settings":
		return "config"
	case strings.Contains(lower, "/domain/"), base == "domain":
		return "domain"
	case strings.Contains(lower, "/service/"), strings.Contains(lower, "/app/"), strings.Contains(lower, "/orchestrator/"), strings.Contains(lower, "/usecase/"),
		base == "service", base == "app", base == "orchestrator", base == "usecase":
		return "application"
	case adapterLikePath(relPath):
		return "adapter"
	default:
		return ""
	}
}

func allowedLayerDependency(from, to string) bool {
	allowed := map[string]map[string]bool{
		"domain":      {"domain": true},
		"application": {"application": true, "domain": true},
		"adapter":     {"adapter": true, "application": true, "domain": true, "config": true},
		"config":      {"config": true, "domain": true, "application": true, "adapter": true},
		"entrypoint":  {"entrypoint": true, "config": true, "adapter": true, "application": true, "domain": true},
	}
	return allowed[from][to]
}

func isLocalImport(modulePath, importPath string) bool {
	return modulePath != "" && strings.HasPrefix(importPath, modulePath+"/")
}

func importPathToRel(modulePath, importPath string) string {
	rel := strings.TrimPrefix(importPath, modulePath+"/")
	return filepath.ToSlash(rel)
}

func importLooksLikeDTO(importPath string) bool {
	lower := strings.ToLower(importPath)
	for _, marker := range []string{"/dto", "/dto/", "/pb", "/pb/", "/proto", "/proto/", "/api", "/api/"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isDirectInfraImport(importPath string) bool {
	switch importPath {
	case "database/sql", "net/http", "modernc.org/sqlite":
		return true
	default:
		return false
	}
}

func insecureCryptoImport(importPath, content string) bool {
	switch importPath {
	case "crypto/md5", "crypto/des", "crypto/rc4":
		return true
	case "crypto/sha1":
		lower := strings.ToLower(content)
		for _, marker := range []string{"password", "secret", "token", "signature", "hmac"} {
			if strings.Contains(lower, marker) {
				return true
			}
		}
	}
	return false
}

func globalMutableCandidate(spec *ast.ValueSpec) bool {
	if spec == nil || len(spec.Names) == 0 {
		return false
	}
	if len(spec.Values) == 0 {
		return true
	}
	for _, value := range spec.Values {
		switch node := value.(type) {
		case *ast.CompositeLit, *ast.UnaryExpr, *ast.MapType, *ast.ArrayType:
			return true
		case *ast.CallExpr:
			switch selectorChain(node.Fun) {
			case "make", "new":
				return true
			}
		}
	}
	return false
}

func badTopLevelName(name string) bool {
	if name == "" || isTestLikeFuncName(name) {
		return false
	}
	if strings.Contains(name, "_") {
		return true
	}
	if len(name) == 1 {
		return true
	}
	switch strings.ToLower(name) {
	case "data", "info", "obj", "tmp", "temp", "val", "misc", "util":
		return true
	default:
		return false
	}
}

func isSpecialPrivateFunc(name string) bool {
	switch name {
	case "init", "main":
		return true
	default:
		return isTestLikeFuncName(name)
	}
}

func isTestLikeFuncName(name string) bool {
	return strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Benchmark") || strings.HasPrefix(name, "Example")
}

func looksNegativeTestName(name string) bool {
	lower := strings.ToLower(name)
	for _, marker := range []string{"error", "invalid", "fail", "reject", "missing", "timeout", "cancel", "denied", "exhaust"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func assertionLikeCall(chain string) bool {
	switch {
	case strings.HasPrefix(chain, "t.Fatal"), strings.HasPrefix(chain, "t.Error"), chain == "t.Fail", chain == "t.FailNow":
		return true
	case strings.HasPrefix(chain, "require."), strings.HasPrefix(chain, "assert."):
		return true
	default:
		return false
	}
}

func isSkipCall(chain string) bool {
	return chain == "t.Skip" || chain == "t.Skipf" || chain == "t.SkipNow"
}

func missingTimeoutIssue(chain string, line int) string {
	switch chain {
	case "http.Get", "http.Head", "http.Post", "http.PostForm":
		return fmt.Sprintf("%s at line %d issues an outbound request without an explicit client timeout", chain, line)
	case "http.DefaultClient.Do":
		return fmt.Sprintf("%s at line %d relies on the default client without an explicit timeout", chain, line)
	default:
		return ""
	}
}

func missingCancellationIssue(chain string, line int) string {
	switch chain {
	case "http.Get", "http.Head", "http.Post", "http.PostForm", "exec.Command", "http.NewRequest", "context.Background", "context.TODO":
		return fmt.Sprintf("%s at line %d drops explicit cancellation propagation", chain, line)
	default:
		return ""
	}
}

func isExternalCall(chain string) bool {
	return isIOCall(chain) || isDBCall(chain) || strings.HasPrefix(chain, "exec.")
}

func isIOCall(chain string) bool {
	switch chain {
	case "os.Open", "os.OpenFile", "os.Create", "os.ReadFile", "os.ReadDir", "os.Stat", "os.WriteFile",
		"http.Get", "http.Head", "http.Post", "http.PostForm", "http.DefaultClient.Do":
		return true
	default:
		return strings.HasPrefix(chain, "exec.")
	}
}

func isDBCall(chain string) bool {
	if strings.HasPrefix(chain, "http.") {
		return false
	}
	switch {
	case strings.HasSuffix(chain, ".Query"),
		strings.HasSuffix(chain, ".QueryContext"),
		strings.HasSuffix(chain, ".Exec"),
		strings.HasSuffix(chain, ".ExecContext"),
		strings.HasSuffix(chain, ".Select"):
		return true
	case strings.HasSuffix(chain, ".Get"):
		return strings.HasPrefix(chain, "db.") || strings.HasPrefix(chain, "tx.") || strings.HasPrefix(chain, "repo.") || strings.HasPrefix(chain, "store.")
	default:
		return false
	}
}

func isExpensiveCall(chain string) bool {
	switch chain {
	case "regexp.MustCompile", "regexp.Compile", "template.Parse", "template.ParseFiles", "template.ParseFS", "time.Parse", "json.Marshal", "json.Unmarshal":
		return true
	default:
		return false
	}
}

func isBlockingCall(chain string) bool {
	return isIOCall(chain) || chain == "time.Sleep"
}

func isUnstructuredLogCall(chain string) bool {
	switch {
	case strings.HasPrefix(chain, "fmt.Print"), strings.HasPrefix(chain, "log.Print"):
		return true
	default:
		return false
	}
}

func secretLoggingCall(chain, snippet string) bool {
	if !isUnstructuredLogCall(chain) && !strings.HasPrefix(chain, "slog.") && !strings.Contains(chain, "Logger") {
		return false
	}
	lower := strings.ToLower(snippet)
	for _, marker := range []string{"password", "secret", "token", "apikey", "api_key", "authorization", "bearer"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isPathTraversalCall(chain, snippet string) bool {
	if chain != "os.Open" && chain != "os.ReadFile" && chain != "os.WriteFile" && chain != "os.Create" && chain != "filepath.Join" {
		return false
	}
	lower := strings.ToLower(snippet)
	for _, marker := range []string{"req.", "request", "input", "user", "param", "query", "body", "filename", "filepath", "path"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isTraceCall(chain string) bool {
	return strings.Contains(chain, "trace.") || strings.Contains(chain, "otel.")
}

func isMetricCall(chain string) bool {
	switch {
	case strings.Contains(chain, "metric."), strings.Contains(chain, "prometheus."), strings.Contains(chain, "stats."):
		return true
	case strings.HasSuffix(chain, ".Observe"), strings.HasSuffix(chain, ".Inc"), strings.HasSuffix(chain, ".Add"), strings.HasSuffix(chain, ".Record"):
		return true
	default:
		return false
	}
}

func fileHasTraceSignal(content string) bool {
	lower := strings.ToLower(content)
	return strings.Contains(lower, "otel") || strings.Contains(lower, "trace.")
}

func fileHasMetricSignal(content string) bool {
	lower := strings.ToLower(content)
	for _, marker := range []string{"metric.", "prometheus", "stats.record", ".observe(", ".inc(", ".add(", ".record("} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func allocatingComposite(expr ast.Expr) bool {
	switch selectorChain(expr) {
	case "bytes.Buffer", "strings.Builder":
		return true
	default:
		return false
	}
}

func allocatingCall(call *ast.CallExpr) bool {
	switch selectorChain(call.Fun) {
	case "make", "new":
		return true
	default:
		return false
	}
}

func httpClientLiteralHasTimeout(lit *ast.CompositeLit) bool {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Timeout" {
			return true
		}
	}
	return false
}

func hotPathFuncName(name string) bool {
	lower := strings.ToLower(name)
	for _, marker := range []string{"handle", "serve", "loop", "process", "run"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func infiniteRetryLike(body *ast.BlockStmt, content string, fset *token.FileSet) bool {
	if body == nil {
		return false
	}
	text := strings.ToLower(sourceText(content, fset, body))
	if strings.Contains(text, "retry") {
		return true
	}
	return strings.Contains(text, "time.sleep") || strings.Contains(text, "http.") || strings.Contains(text, ".query(") || strings.Contains(text, ".exec(")
}

func hasShutdownSignal(content string) bool {
	lower := strings.ToLower(content)
	for _, marker := range []string{"ctx.done", "shutdown", "cancel", "waitgroup", ".wait()", ".close()", "stopch", "stop <-", "done <-"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
