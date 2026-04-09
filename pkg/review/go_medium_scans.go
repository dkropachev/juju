package review

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func mediumFileRule(ruleID, reviewType, title, analyzer string) patternRuleSpec {
	return patternRuleSpec{
		RuleID:      ruleID,
		ReviewType:  reviewType,
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		CacheDir:    filepath.ToSlash(filepath.Join("go_medium", ruleID)),
		Kind:        "pattern_scan",
		Title:       title,
		PassSummary: "No obvious " + strings.ToLower(title) + " patterns detected.",
		Analyzer:    analyzer,
		Confidence:  "medium",
	}
}

func mediumPackageRule(ruleID, reviewType, title, analyzer string) patternRuleSpec {
	return patternRuleSpec{
		RuleID:      ruleID,
		ReviewType:  reviewType,
		Scope:       ScopePackage,
		CacheGroup:  "pattern",
		CacheDir:    filepath.ToSlash(filepath.Join("go_medium", ruleID)),
		Kind:        "pattern_scan",
		Title:       title,
		PassSummary: "No obvious " + strings.ToLower(title) + " patterns detected.",
		Analyzer:    analyzer,
		Confidence:  "medium",
	}
}

var goMediumFileRuleSpecs = map[string]patternRuleSpec{
	"arch_boundary_leakage":                     mediumFileRule("arch_boundary_leakage", "architectural", "Boundary leakage", "go-boundary-leakage:v2"),
	"arch_context_propagation":                  mediumFileRule("arch_context_propagation", "architectural", "Context propagation", "go-context-propagation:v1"),
	"arch_resource_lifecycle":                   mediumFileRule("arch_resource_lifecycle", "architectural", "Resource lifecycle", "go-resource-lifecycle:v1"),
	"performance_lock_plus_io":                  mediumFileRule("performance_lock_plus_io", "performance", "Lock held during IO", "go-lock-io:v2"),
	"performance_missing_batching":              mediumFileRule("performance_missing_batching", "performance", "Missing batching", "go-missing-batching:v1"),
	"performance_cache_inefficiency":            mediumFileRule("performance_cache_inefficiency", "performance", "Cache inefficiency", "go-cache-inefficiency:v1"),
	"performance_memory_growth":                 mediumFileRule("performance_memory_growth", "performance", "Memory growth risk", "go-memory-growth:v1"),
	"security_input_to_sink":                    mediumFileRule("security_input_to_sink", "security", "Input to sink heuristic", "go-input-sink:v2"),
	"security_missing_validation":               mediumFileRule("security_missing_validation", "security", "Missing validation", "go-missing-validation:v1"),
	"security_missing_authorization":            mediumFileRule("security_missing_authorization", "security", "Missing authorization", "go-missing-auth:v1"),
	"security_ssrf_patterns":                    mediumFileRule("security_ssrf_patterns", "security", "SSRF patterns", "go-ssrf:v1"),
	"security_unsafe_deserialization":           mediumFileRule("security_unsafe_deserialization", "security", "Unsafe deserialization", "go-unsafe-deser:v1"),
	"security_secret_propagation":               mediumFileRule("security_secret_propagation", "security", "Secret propagation", "go-secret-propagation:v1"),
	"reliability_retry_cancellation_obligation": mediumFileRule("reliability_retry_cancellation_obligation", "reliability", "Retry/cancellation obligation", "go-retry-cancel:v2"),
	"reliability_retry_non_idempotent":          mediumFileRule("reliability_retry_non_idempotent", "reliability", "Retry on non-idempotent operation", "go-retry-nonidempotent:v1"),
	"reliability_partial_failure":               mediumFileRule("reliability_partial_failure", "reliability", "Partial failure handling", "go-partial-failure:v1"),
	"reliability_resource_leaks":                mediumFileRule("reliability_resource_leaks", "reliability", "Resource leak risk", "go-resource-leaks:v1"),
	"observability_trace_propagation":           mediumFileRule("observability_trace_propagation", "observability", "Broken trace propagation", "go-trace-propagation:v1"),
	"observability_high_cardinality_metrics":    mediumFileRule("observability_high_cardinality_metrics", "observability", "High cardinality metrics", "go-high-cardinality-metrics:v1"),
	"maintainability_poor_cohesion":             mediumFileRule("maintainability_poor_cohesion", "maintainability", "Poor cohesion", "go-poor-cohesion:v1"),
	"maintainability_concept_leakage":           mediumFileRule("maintainability_concept_leakage", "maintainability", "Concept leakage", "go-concept-leakage:v1"),
	"maintainability_over_abstraction":          mediumFileRule("maintainability_over_abstraction", "maintainability", "Over-abstraction", "go-over-abstraction:v1"),
}

var goMediumPackageRuleSpecs = map[string]patternRuleSpec{
	"arch_cross_layer_utils":          mediumPackageRule("arch_cross_layer_utils", "architectural", "Cross-layer utils", "go-cross-layer-utils:v1"),
	"arch_dependency_explosion":       mediumPackageRule("arch_dependency_explosion", "architectural", "Dependency explosion", "go-dependency-explosion:v1"),
	"qa_precise_test_obligations":     mediumPackageRule("qa_precise_test_obligations", "qa", "Precise test obligation", "go-precise-tests:v2"),
	"qa_edge_case_obligations":        mediumPackageRule("qa_edge_case_obligations", "qa", "Edge-case obligations", "go-edge-case-tests:v1"),
	"qa_retry_logic_untested":         mediumPackageRule("qa_retry_logic_untested", "qa", "Retry logic untested", "go-retry-tests:v1"),
	"qa_concurrency_gaps":             mediumPackageRule("qa_concurrency_gaps", "qa", "Concurrency gaps", "go-concurrency-tests:v1"),
	"qa_mock_only_integration":        mediumPackageRule("qa_mock_only_integration", "qa", "Mock-only integration coverage", "go-mock-only-integration:v1"),
	"qa_regression_obligations":       mediumPackageRule("qa_regression_obligations", "qa", "Regression test obligations", "go-regression-tests:v1"),
	"performance_lock_contention":     mediumPackageRule("performance_lock_contention", "performance", "Lock contention", "go-lock-contention:v1"),
	"performance_retry_amplification": mediumPackageRule("performance_retry_amplification", "performance", "Retry amplification", "go-retry-amplification:v1"),
	"reliability_failover_poison_gap": mediumPackageRule("reliability_failover_poison_gap", "reliability", "Failover or poison handling gap", "go-failover-poison:v1"),
	"observability_business_metrics":  mediumPackageRule("observability_business_metrics", "observability", "Missing business metrics", "go-business-metrics:v1"),
	"maintainability_poor_cohesion":   mediumPackageRule("maintainability_poor_cohesion", "maintainability", "Poor cohesion", "go-poor-cohesion-package:v1"),
}

var goMediumRepoRuleSpecs = map[string]patternRuleSpec{
	"arch_dependency_explosion": {
		RuleID:      "arch_dependency_explosion",
		ReviewType:  "architectural",
		Scope:       ScopeRepo,
		CacheGroup:  "medium",
		CacheDir:    filepath.ToSlash(filepath.Join("medium", "arch_dependency_explosion")),
		Kind:        "pattern_scan",
		Title:       "Dependency explosion",
		PassSummary: "No repo-wide dependency explosion trends detected.",
		Analyzer:    "go-dependency-explosion-repo:v1",
		Confidence:  "medium",
	},
	"performance_retry_amplification": {
		RuleID:      "performance_retry_amplification",
		ReviewType:  "performance",
		Scope:       ScopeRepo,
		CacheGroup:  "medium",
		CacheDir:    filepath.ToSlash(filepath.Join("medium", "performance_retry_amplification")),
		Kind:        "pattern_scan",
		Title:       "Retry amplification",
		PassSummary: "No repo-wide retry amplification clusters detected.",
		Analyzer:    "go-retry-amplification-repo:v1",
		Confidence:  "medium",
	},
	"qa_regression_obligations": {
		RuleID:      "qa_regression_obligations",
		ReviewType:  "qa",
		Scope:       ScopeRepo,
		CacheGroup:  "medium",
		CacheDir:    filepath.ToSlash(filepath.Join("medium", "qa_regression_obligations")),
		Kind:        "pattern_scan",
		Title:       "Regression test obligations",
		PassSummary: "No repo-wide regression obligations detected.",
		Analyzer:    "go-regression-repo:v1",
		Confidence:  "medium",
	},
}

type resourceUse struct {
	Name        string
	Chain       string
	Release     string
	ReleaseKind string
	Line        int
	Conditional bool
}

type fileScanState struct {
	rules               map[string][]string
	tainted             map[string]struct{}
	validated           map[string]int
	authLine            int
	lockDepth           int
	hasRetry            bool
	hasRetryCall        bool
	hasMutation         bool
	hasNonIdempotent    bool
	retryScopedExternal bool
	retryScopedMutation bool
	hasMetrics          bool
	hasTrace            bool
	sawErrorReturn      bool
	resources           []resourceUse
	released            map[string]resourceRelease
	sideEffects         []sideEffectUse
	compensations       []compensationUse
	callCounts          map[string]int
	responsibilities    map[string]struct{}
	metrics             []goMetricFact
}

type sideEffectUse struct {
	Chain string
	Kind  string
	Line  int
}

type compensationUse struct {
	Chain string
	Kind  string
	Line  int
}

type resourceRelease struct {
	Kind        string
	Line        int
	Conditional bool
}

type packageTestInfo struct {
	hasRetryTests       bool
	hasConcurrencyTests bool
	hasRegressionTests  bool
	mockOnly            bool
}

func (r *Runtime) goMediumArtifacts(state *runState, before, snapshot *WorkspaceSnapshot, index *goRepoIndex, sqlSummaries map[string]SQLSummary, changedPaths []string) ([]EvidenceArtifact, error) {
	if snapshot == nil {
		return nil, nil
	}
	var out []EvidenceArtifact
	for _, rel := range sortedFilePaths(snapshot) {
		if filepath.Ext(rel) != ".go" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.cwd, filepath.FromSlash(rel)))
		if err != nil || !isTextFile(data) {
			continue
		}
		matches, err := r.scanGoMediumFile(rel, string(data), index)
		if err != nil {
			return nil, err
		}
		for ruleID, spec := range goMediumFileRuleSpecs {
			artifact, ok, err := r.patternArtifact(state, spec, rel, snapshot.Files[rel], snapshot.FolderHashes[folderKeyForFile(rel)], matches[ruleID])
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, artifact)
			}
		}
	}
	packageMatches := r.scanGoMediumPackages(before, snapshot, index, sqlSummaries, changedPaths)
	for dir, matches := range packageMatches {
		hash := snapshot.FolderHashes[dir]
		for ruleID, spec := range goMediumPackageRuleSpecs {
			artifact, ok, err := r.patternArtifact(state, spec, dir, hash, hash, matches[ruleID])
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, artifact)
			}
		}
	}
	repoMatches := r.scanGoMediumRepo(before, snapshot, index, sqlSummaries, packageMatches, changedPaths)
	for ruleID, spec := range goMediumRepoRuleSpecs {
		artifact, ok, err := r.patternArtifact(state, spec, ".", snapshot.RepoHash, snapshot.RepoHash, repoMatches[ruleID])
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, artifact)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Subject == out[j].Subject {
			return strings.Join(out[i].RuleIDs, ",") < strings.Join(out[j].RuleIDs, ",")
		}
		return out[i].Subject < out[j].Subject
	})
	return out, nil
}

func (r *Runtime) scanGoMediumFile(relPath, content string, index *goRepoIndex) (map[string][]string, error) {
	out := map[string][]string{}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, content, parser.ParseComments)
	if err != nil {
		return out, err
	}
	importAliases := map[string]string{}
	fileResponsibilities := map[string]struct{}{}
	for _, imp := range file.Imports {
		path := strings.Trim(imp.Path.Value, `"`)
		alias := filepath.Base(path)
		if imp.Name != nil && imp.Name.Name != "" && imp.Name.Name != "." && imp.Name.Name != "_" {
			alias = imp.Name.Name
		}
		importAliases[alias] = path
		if strings.Contains(path, "http") || strings.Contains(path, "sql") {
			fileResponsibilities["external_io"] = struct{}{}
		}
	}
	for _, decl := range file.Decls {
		switch node := decl.(type) {
		case *ast.FuncDecl:
			out["arch_boundary_leakage"] = append(out["arch_boundary_leakage"], boundaryLeakageMatches(relPath, node, importAliases)...)
			r.scanMediumFunction(relPath, content, node, fset, out, fileResponsibilities, index)
			if isPassThroughFunc(node) {
				out["maintainability_over_abstraction"] = append(out["maintainability_over_abstraction"], fmt.Sprintf("%s is a one-hop pass-through wrapper with little local policy", node.Name.Name))
			}
		case *ast.GenDecl:
			for _, spec := range node.Specs {
				switch typeSpec := spec.(type) {
				case *ast.TypeSpec:
					if !transportLikePath(relPath) && ast.IsExported(typeSpec.Name.Name) && conceptLeakageName(typeSpec.Name.Name) {
						out["maintainability_concept_leakage"] = append(out["maintainability_concept_leakage"], fmt.Sprintf("exported type %s leaks transport/storage vocabulary from %s", typeSpec.Name.Name, firstNonEmpty(inferredLayer(relPath), "package")))
					}
					if iface, ok := typeSpec.Type.(*ast.InterfaceType); ok && len(iface.Methods.List) == 1 {
						out["maintainability_over_abstraction"] = append(out["maintainability_over_abstraction"], fmt.Sprintf("interface %s is a single-method indirection candidate", typeSpec.Name.Name))
					}
				}
			}
		}
	}
	if len(fileResponsibilities) >= 4 {
		out["maintainability_poor_cohesion"] = append(out["maintainability_poor_cohesion"], fmt.Sprintf("%s mixes %d responsibility tags in one file", relPath, len(fileResponsibilities)))
	}
	for ruleID, matches := range out {
		out[ruleID] = uniqueStrings(matches)
	}
	return out, nil
}

func boundaryLeakageMatches(relPath string, fn *ast.FuncDecl, importAliases map[string]string) []string {
	if transportLikePath(relPath) || fn.Type == nil {
		return nil
	}
	var out []string
	checkFieldList := func(fields *ast.FieldList, position string) {
		if fields == nil {
			return
		}
		for _, field := range fields.List {
			chain := selectorChain(field.Type)
			if chain == "" {
				continue
			}
			parts := strings.Split(chain, ".")
			if len(parts) < 2 {
				continue
			}
			if importPath := importAliases[parts[0]]; importLooksLikeDTO(importPath) || transportLikePath(importPathToRel("", importPath)) {
				out = append(out, fmt.Sprintf("%s signature uses transport-like type %s in %s", fn.Name.Name, chain, position))
			}
		}
	}
	checkFieldList(fn.Type.Params, "params")
	checkFieldList(fn.Type.Results, "results")
	return uniqueStrings(out)
}

func (r *Runtime) scanMediumFunction(relPath, content string, fn *ast.FuncDecl, fset *token.FileSet, out map[string][]string, fileResponsibilities map[string]struct{}, index *goRepoIndex) {
	if fn.Body == nil || fn.Name == nil || fn.Type == nil {
		return
	}
	state := &fileScanState{
		rules:            out,
		tainted:          map[string]struct{}{},
		validated:        map[string]int{},
		released:         map[string]resourceRelease{},
		callCounts:       map[string]int{},
		responsibilities: map[string]struct{}{},
	}
	if strings.Contains(strings.ToLower(fn.Name.Name), "retry") {
		state.hasRetry = true
	}
	pkgDir := folderKeyForFile(relPath)
	hasCtx := functionHasContextParam(fn)
	handlerLike := ast.IsExported(fn.Name.Name) || looksHandlerLike(relPath, fn.Name.Name)
	validationBoundary := handlerLike || transportLikePath(relPath)
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			if suspiciousInputName(name.Name) || r.secretLikeName(name.Name) {
				state.tainted[name.Name] = struct{}{}
			}
		}
		if selectorChain(field.Type) == "context.Context" {
			state.responsibilities["context"] = struct{}{}
		}
	}
	var stack []ast.Node
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return true
		}
		stack = append(stack, n)
		switch node := n.(type) {
		case *ast.AssignStmt:
			r.propagateAssignments(pkgDir, node, state, index)
		case *ast.IfStmt:
			if validationBoundary && referencesTainted(node.Cond, state.tainted) && !referencesValidatedBefore(node.Cond, state.validated, fset.Position(node.If).Line) && !ifStmtProvidesValidation(node, pkgDir, index, state.validated, fset.Position(node.If).Line) {
				out["security_missing_validation"] = append(out["security_missing_validation"], fmt.Sprintf("%s branches on request-derived data before validation at line %d", fn.Name.Name, fset.Position(node.If).Line))
			}
		case *ast.ForStmt:
			if node.Cond == nil {
				state.hasRetry = true
			}
			if node.Cond == nil && infiniteRetryLike(node.Body, content, fset) {
				state.hasRetry = true
			}
		case *ast.ReturnStmt:
			if r.returnCarriesSecret(node, state.tainted) {
				out["security_secret_propagation"] = append(out["security_secret_propagation"], fmt.Sprintf("%s returns a secret-like value at line %d", fn.Name.Name, fset.Position(node.Return).Line))
			}
			if returnCarriesError(node) {
				state.sawErrorReturn = true
			}
		case *ast.GoStmt:
			state.responsibilities["concurrency"] = struct{}{}
		case *ast.RangeStmt:
			if growth := growthRiskInLoop(node, state.tainted); growth != "" {
				out["performance_memory_growth"] = append(out["performance_memory_growth"], fmt.Sprintf("%s %s", fn.Name.Name, growth))
			}
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		chain := selectorChain(call.Fun)
		line := fset.Position(call.Pos()).Line
		state.callCounts[chain]++
		tagCallResponsibilities(chain, state.responsibilities)
		for tag := range state.responsibilities {
			fileResponsibilities[tag] = struct{}{}
		}
		if parentIsDefer(stack) && (strings.HasSuffix(chain, ".Unlock") || strings.HasSuffix(chain, ".RUnlock")) {
			return true
		}
		if strings.HasSuffix(chain, ".Lock") || strings.HasSuffix(chain, ".RLock") {
			state.lockDepth++
		}
		if strings.HasSuffix(chain, ".Unlock") || strings.HasSuffix(chain, ".RUnlock") {
			if state.lockDepth > 0 {
				state.lockDepth--
			}
		}
		if state.lockDepth > 0 && isIOCall(chain) {
			out["performance_lock_plus_io"] = append(out["performance_lock_plus_io"], fmt.Sprintf("%s holds a lock across %s at line %d", fn.Name.Name, chain, line))
		}
		if builtinValidationLikeCall(chain) || r.policyValidationLikeCall(chain) {
			markValidatedAt(call.Args, state.validated, line)
		}
		if builtinAuthLikeCall(chain) || r.policyAuthLikeCall(chain) {
			if state.authLine == 0 || line < state.authLine {
				state.authLine = line
			}
		}
		if summary, ok := resolvedPackageFunctionSummary(index, pkgDir, chain, 2, nil); ok {
			if summary.Authorizes && (state.authLine == 0 || line < state.authLine) {
				state.authLine = line
			}
			markValidatedFromSummary(call.Args, summary, state.validated, line)
			r.applySummaryTaintEffects(summary, call, line, fn.Name.Name, out, state)
		}
		if metricsLikeCall(chain) {
			state.hasMetrics = true
			if fact, ok := extractMetricFact(call, chain); ok {
				state.metrics = append(state.metrics, fact)
			}
		}
		if traceLikeCall(chain) || r.policyTraceLikeCall(chain) {
			state.hasTrace = true
		}
		if retryCallOrLoop(chain) {
			state.hasRetry = true
			state.hasRetryCall = true
		}
		retryScoped := insideRetryScope(stack, content, fset)
		if kind := sideEffectKind(chain); kind != "" {
			state.sideEffects = append(state.sideEffects, sideEffectUse{Chain: chain, Kind: kind, Line: line})
		}
		if kind := compensationKind(chain); kind != "" {
			state.compensations = append(state.compensations, compensationUse{
				Chain: chain,
				Kind:  kind,
				Line:  line,
			})
		}
		if mutationSinkLikeChain(chain) {
			state.hasMutation = true
			if nonIdempotentMutationChain(chain) {
				state.hasNonIdempotent = true
				if retryScoped {
					state.retryScopedMutation = true
				}
			}
			if handlerLike && (state.authLine == 0 || state.authLine > line) && !enclosingGuardsProvideAuth(stack, pkgDir, index) {
				out["security_missing_authorization"] = append(out["security_missing_authorization"], fmt.Sprintf("%s mutates state via %s before an auth/authz guard at line %d", fn.Name.Name, chain, line))
			}
		}
		if sink := dangerousSink(chain, call, state.tainted); sink != "" {
			out["security_input_to_sink"] = append(out["security_input_to_sink"], fmt.Sprintf("%s %s at line %d", fn.Name.Name, sink, line))
			if validationBoundary && ((!hasAnyValidatedBefore(state.validated, line) || !allReferencedTaintedValidatedBefore(call.Args, state.tainted, state.validated, line)) && !enclosingGuardsProvideValidation(stack, call.Args, pkgDir, index, state.validated, line)) {
				out["security_missing_validation"] = append(out["security_missing_validation"], fmt.Sprintf("%s uses request-derived data in %s before validation at line %d", fn.Name.Name, chain, line))
			}
		}
		if isSSRFSink(chain) && referencesTaintedArgs(call.Args, state.tainted) {
			out["security_ssrf_patterns"] = append(out["security_ssrf_patterns"], fmt.Sprintf("%s builds an outbound request from request-derived input via %s at line %d", fn.Name.Name, chain, line))
		}
		if retryScoped && isExternalCall(chain) {
			state.retryScopedExternal = true
		}
		if validationBoundary && isDeserializationCall(chain) && referencesTaintedArgs(call.Args, state.tainted) && !allReferencedTaintedValidatedBefore(call.Args, state.tainted, state.validated, line) && !enclosingGuardsProvideValidation(stack, call.Args, pkgDir, index, state.validated, line) {
			out["security_unsafe_deserialization"] = append(out["security_unsafe_deserialization"], fmt.Sprintf("%s decodes untrusted data via %s at line %d without visible validation", fn.Name.Name, chain, line))
		}
		if r.secretPropagationIssue(chain, call, state.tainted) {
			out["security_secret_propagation"] = append(out["security_secret_propagation"], fmt.Sprintf("%s propagates a secret-like value into %s at line %d", fn.Name.Name, chain, line))
		}
		if metricsLikeCall(chain) {
			if fact, ok := extractMetricFact(call, chain); ok && metricFactHasHighCardinality(fact) {
				out["observability_high_cardinality_metrics"] = append(out["observability_high_cardinality_metrics"], fmt.Sprintf("%s emits a suspiciously high-cardinality %s metric via %s at line %d", fn.Name.Name, firstNonEmpty(fact.Name, "unnamed"), chain, line))
			}
		}
		if hasCtx && isNonContextOutbound(chain) {
			out["arch_context_propagation"] = append(out["arch_context_propagation"], fmt.Sprintf("%s has context but calls non-context outbound API %s at line %d", fn.Name.Name, chain, line))
			out["observability_trace_propagation"] = append(out["observability_trace_propagation"], fmt.Sprintf("%s drops context/tracing propagation through %s at line %d", fn.Name.Name, chain, line))
		}
		if hasCtx && packageHasContextWrapperVariant(index, folderKeyForFile(relPath), chain, r.policy.Architecture.ContextWrappers) {
			out["arch_context_propagation"] = append(out["arch_context_propagation"], fmt.Sprintf("%s uses non-context wrapper %s while a context-aware variant exists", fn.Name.Name, chain))
		}
		if !hasCtx && handlerLike && isOutboundOrResourceCall(chain) {
			out["arch_context_propagation"] = append(out["arch_context_propagation"], fmt.Sprintf("%s performs outbound or resource work via %s without context.Context at line %d", fn.Name.Name, chain, line))
		}
		if resource := r.resourceAcquisitionForCall(stack, call, chain, line); resource != nil {
			state.resources = append(state.resources, *resource)
		}
		if releaseKey, releaseKind := releaseKeyForCall(call, chain, r.policy.Architecture.ResourceClosers); releaseKey != "" {
			state.released[releaseKey] = resourceRelease{
				Kind:        releaseKind,
				Line:        line,
				Conditional: insideConditional(stack),
			}
		}
		if insideLoop(stack) && isIOCall(chain) && repoHasBatchHelper(index, r.policy.Performance.BatchHelpers) {
			out["performance_missing_batching"] = append(out["performance_missing_batching"], fmt.Sprintf("%s performs per-item external work via %s inside a loop at line %d while batch helpers exist elsewhere", fn.Name.Name, chain, line))
		}
		return true
	})
	for _, resource := range state.resources {
		release, ok := state.released[resource.Name]
		if ok && !release.Conditional && compatibleRelease(resource.ReleaseKind, release.Kind) {
			continue
		}
		if ok && release.Conditional && compatibleRelease(resource.ReleaseKind, release.Kind) {
			out["arch_resource_lifecycle"] = append(out["arch_resource_lifecycle"], fmt.Sprintf("%s acquires %s via %s at line %d and only conditionally finalizes it via %s", fn.Name.Name, resource.Name, resource.Chain, resource.Line, resource.Release))
			out["reliability_resource_leaks"] = append(out["reliability_resource_leaks"], fmt.Sprintf("%s acquires %s via %s at line %d and only conditionally finalizes it via %s", fn.Name.Name, resource.Name, resource.Chain, resource.Line, resource.Release))
			continue
		}
		out["arch_resource_lifecycle"] = append(out["arch_resource_lifecycle"], fmt.Sprintf("%s acquires %s via %s at line %d without %s", fn.Name.Name, resource.Name, resource.Chain, resource.Line, resource.Release))
		out["reliability_resource_leaks"] = append(out["reliability_resource_leaks"], fmt.Sprintf("%s acquires %s via %s at line %d without %s", fn.Name.Name, resource.Name, resource.Chain, resource.Line, resource.Release))
	}
	if state.hasRetry && (state.retryScopedExternal || state.retryScopedMutation || !state.hasRetryCall) {
		out["reliability_retry_cancellation_obligation"] = append(out["reliability_retry_cancellation_obligation"], fmt.Sprintf("%s has retry/cancellation-sensitive work; add retry exhaustion and cancellation tests", fn.Name.Name))
		if state.retryScopedMutation {
			out["reliability_retry_non_idempotent"] = append(out["reliability_retry_non_idempotent"], fmt.Sprintf("%s retries non-idempotent behavior without visible idempotency protection", fn.Name.Name))
		}
	}
	if orderedSideEffectsWithoutCompensation(state.sideEffects, state.compensations) && state.sawErrorReturn && !hasCompensationCall(fn.Body) {
		out["reliability_partial_failure"] = append(out["reliability_partial_failure"], fmt.Sprintf("%s performs multiple side effects without obvious rollback or compensation", fn.Name.Name))
	}
	for chain, count := range state.callCounts {
		if count >= 2 && expensiveCall(chain) {
			if repoHasCacheHelper(index, r.policy.Performance.CacheHelpers) {
				out["performance_cache_inefficiency"] = append(out["performance_cache_inefficiency"], fmt.Sprintf("%s repeats %s %d times without visible reuse while cache helpers exist elsewhere", fn.Name.Name, chain, count))
			} else if count >= 3 {
				out["performance_cache_inefficiency"] = append(out["performance_cache_inefficiency"], fmt.Sprintf("%s repeats %s %d times without visible reuse", fn.Name.Name, chain, count))
			}
		}
	}
	if len(state.responsibilities) >= 4 {
		out["maintainability_poor_cohesion"] = append(out["maintainability_poor_cohesion"], fmt.Sprintf("%s mixes %d responsibility tags in one function", fn.Name.Name, len(state.responsibilities)))
	}
	if !transportLikePath(relPath) && ast.IsExported(fn.Name.Name) && conceptLeakageName(fn.Name.Name) {
		out["maintainability_concept_leakage"] = append(out["maintainability_concept_leakage"], fmt.Sprintf("exported symbol %s leaks transport/storage vocabulary from %s", fn.Name.Name, firstNonEmpty(inferredLayer(relPath), "package")))
	}
}

func (r *Runtime) scanGoMediumPackages(before, snapshot *WorkspaceSnapshot, index *goRepoIndex, sqlSummaries map[string]SQLSummary, changedPaths []string) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	if snapshot == nil || index == nil {
		return out
	}
	importers := reverseLocalDeps(index)
	depThreshold := r.policy.Performance.DependencyFanoutThreshold
	if depThreshold <= 0 {
		depThreshold = 6
	}
	layerThreshold := r.policy.Performance.LayerSpanThreshold
	if layerThreshold <= 0 {
		layerThreshold = 3
	}
	for dir, pkg := range index.Packages {
		if shouldSkipPackageMediumObligations(snapshot, dir) {
			continue
		}
		matches := map[string][]string{}
		add := func(ruleID, detail string) {
			matches[ruleID] = append(matches[ruleID], detail)
		}
		tests := packageTestsInfo(r.cwd, pkg)
		exportedFuncs := countExportedFunctions(pkg)
		if pkg.HasRetry {
			add("qa_precise_test_obligations", "package has retry paths; add retry exhaustion and cancellation tests")
		}
		if pkg.HasExternalIO {
			add("qa_precise_test_obligations", "package performs external IO; add integration-style verification around outbound behavior")
		}
		if pkg.HasLocks && pkg.HasExternalIO {
			add("qa_precise_test_obligations", "package mixes locks and external IO; add contention/regression coverage")
		}
		if pkg.HasRetry || pkg.HasContext || pkg.HasMutations {
			add("qa_edge_case_obligations", "package has retry, context, or mutation-sensitive behavior; add nil/empty/cancel/error edge-case coverage")
		}
		if pkg.HasRetry && !tests.hasRetryTests {
			add("qa_retry_logic_untested", "package contains retry-sensitive logic but nearby tests do not mention retry, cancel, or exhaustion behavior")
		}
		if pkg.HasConcurrency && !tests.hasConcurrencyTests {
			add("qa_concurrency_gaps", "package uses goroutines, channels, waitgroups, or locks without concurrency-oriented tests")
		}
		if pkg.HasExternalIO && tests.mockOnly {
			add("qa_mock_only_integration", "package performs external IO but nearby tests look mock-only or fake-only")
		}
		if exportedFuncs > 0 && !tests.hasRegressionTests {
			add("qa_regression_obligations", "package exports public behavior without visible regression-oriented tests")
		}
		if utilityLikePackageWithPolicy(r.policy, dir, pkg.Name) {
			importerLayers := map[string]struct{}{}
			for _, importer := range importers[dir] {
				layer := inferredLayer(importer)
				if layer != "" {
					importerLayers[layer] = struct{}{}
				}
			}
			if len(importerLayers) >= 2 && utilityPackageLeaksAcrossLayers(pkg) {
				add("arch_cross_layer_utils", fmt.Sprintf("utility-style package is imported across %d inferred layers while exposing adapter/service-sensitive behavior", len(importerLayers)))
				if before != nil && snapshot != nil && !snapshotUtilityLeak(before.GoPackages[dir]) && snapshotUtilityLeak(snapshot.GoPackages[dir]) {
					add("arch_cross_layer_utils", fmt.Sprintf("utility-style package newly exposes cross-layer shortcut behavior across %d inferred layers", len(importerLayers)))
				}
			}
		}
		depLayers := layerSpan(pkg.LocalDeps)
		if len(pkg.LocalDeps) > depThreshold && depLayers >= layerThreshold && packageDependencyExplosionRisk(pkg, depLayers, depThreshold, layerThreshold) {
			add("arch_dependency_explosion", fmt.Sprintf("package depends on %d local packages across %d inferred layers", len(pkg.LocalDeps), depLayers))
			if before != nil && snapshot != nil {
				beforePkg := before.GoPackages[dir]
				afterPkg := snapshot.GoPackages[dir]
				if dependencySpreadGrew(beforePkg, afterPkg) {
					add("arch_dependency_explosion", fmt.Sprintf("package dependency spread grew from %d deps/%d layers to %d deps/%d layers", len(beforePkg.LocalDeps), layerSpan(beforePkg.LocalDeps), len(afterPkg.LocalDeps), layerSpan(afterPkg.LocalDeps)))
				}
			}
		}
		if pkg.HasLocks && exportedFuncs >= 2 {
			add("performance_lock_contention", fmt.Sprintf("package uses locks across %d exported functions", exportedFuncs))
		}
		if (pkg.RetryScopedExternal || (pkg.RetryScopedMutation && pkg.HasExternalIO)) && (pkg.ExternalCalls > 1 || len(pkg.LocalDeps) > 2) {
			add("performance_retry_amplification", fmt.Sprintf("package combines retry, external IO, and %d local dependencies", len(pkg.LocalDeps)))
		}
		if workerLikePackage(dir, pkg.Name) && pkg.HasRetry && !packageHasPoisonHandling(r.cwd, pkg) {
			add("reliability_failover_poison_gap", "worker or queue-style package retries work without visible poison/dead-letter handling")
		}
		if (pkg.HasMutations || pkg.HasExternalIO || exportedFuncs > 0) && !packageHasBusinessMetric(pkg, r.policy.Observability.BusinessMetricPrefixes) {
			add("observability_business_metrics", "package performs business-relevant work without visible domain metrics")
		}
		if packageHasCohesionRisk(pkg) {
			add("maintainability_poor_cohesion", fmt.Sprintf("package mixes %d responsibility tags across %d local dependencies", len(pkg.ResponsibilityTags), len(pkg.LocalDeps)))
			if before != nil && snapshot != nil && cohesionSpreadGrew(before.GoPackages[dir], snapshot.GoPackages[dir]) {
				add("maintainability_poor_cohesion", fmt.Sprintf("package responsibility spread grew from %d tags to %d tags", len(before.GoPackages[dir].ResponsibilityTags), len(snapshot.GoPackages[dir].ResponsibilityTags)))
			}
		}
		for ruleID, details := range matches {
			matches[ruleID] = uniqueStrings(details)
		}
		out[dir] = matches
	}
	sqlMatches := sqlSummaryPackageMatches(sqlSummaries, changedPaths)
	for dir, matches := range sqlMatches {
		if out[dir] == nil {
			out[dir] = map[string][]string{}
		}
		for ruleID, details := range matches {
			out[dir][ruleID] = uniqueStrings(append(out[dir][ruleID], details...))
		}
	}
	changeMatches := changedPathPackageMatches(before, snapshot, changedPaths)
	for dir, matches := range changeMatches {
		if out[dir] == nil {
			out[dir] = map[string][]string{}
		}
		for ruleID, details := range matches {
			out[dir][ruleID] = uniqueStrings(append(out[dir][ruleID], details...))
		}
	}
	return out
}

func (r *Runtime) scanGoMediumRepo(before, snapshot *WorkspaceSnapshot, index *goRepoIndex, sqlSummaries map[string]SQLSummary, packageMatches map[string]map[string][]string, changedPaths []string) map[string][]string {
	out := map[string][]string{}
	var exploding, amplifying []string
	for dir, matches := range packageMatches {
		if len(matches["arch_dependency_explosion"]) > 0 {
			exploding = append(exploding, dir)
		}
		if len(matches["performance_retry_amplification"]) > 0 {
			amplifying = append(amplifying, dir)
		}
	}
	sort.Strings(exploding)
	sort.Strings(amplifying)
	if len(exploding) > 1 {
		out["arch_dependency_explosion"] = append(out["arch_dependency_explosion"], fmt.Sprintf("repo has %d packages with elevated local dependency fan-out: %s", len(exploding), strings.Join(exploding, ", ")))
	}
	if len(amplifying) > 1 {
		out["performance_retry_amplification"] = append(out["performance_retry_amplification"], fmt.Sprintf("repo has %d packages combining retry, fan-out, and external IO: %s", len(amplifying), strings.Join(amplifying, ", ")))
	}
	for _, detail := range sqlSummaryRepoMatches(sqlSummaries, changedPaths) {
		out["qa_regression_obligations"] = append(out["qa_regression_obligations"], detail)
	}
	for _, detail := range changedPathRepoMatches(before, snapshot, changedPaths) {
		out["qa_regression_obligations"] = append(out["qa_regression_obligations"], detail)
	}
	for ruleID, details := range out {
		out[ruleID] = uniqueStrings(details)
	}
	return out
}

func (r *Runtime) propagateAssignments(pkgDir string, assign *ast.AssignStmt, state *fileScanState, index *goRepoIndex) {
	for idx, lhs := range assign.Lhs {
		name := identName(lhs)
		if name == "" {
			continue
		}
		var rhs ast.Expr
		if idx < len(assign.Rhs) {
			rhs = assign.Rhs[idx]
		} else if len(assign.Rhs) == 1 {
			rhs = assign.Rhs[0]
		}
		if suspiciousInputName(name) || referencesTainted(rhs, state.tainted) {
			state.tainted[name] = struct{}{}
		}
		if call, ok := rhs.(*ast.CallExpr); ok {
			chain := selectorChain(call.Fun)
			if builtinValidationLikeCall(chain) || r.policyValidationLikeCall(chain) {
				state.validated[name] = 1
				delete(state.tainted, name)
			} else if summary, ok := resolvedPackageFunctionSummary(index, pkgDir, chain, 2, nil); ok && summary.ReturnsTaintedParam && callReturnsTainted(call, summary, state.tainted) {
				state.tainted[name] = struct{}{}
				if validatedLine, ok := earliestValidationLineForArgs(call.Args, state.validated); ok {
					state.validated[name] = validatedLine
				}
			}
		}
	}
}

func packageFunctionSummary(index *goRepoIndex, pkgDir, chain string) (goFunctionSummary, bool) {
	if strings.Contains(chain, ".") {
		return goFunctionSummary{}, false
	}
	if index == nil || index.Packages[pkgDir] == nil {
		return goFunctionSummary{}, false
	}
	name := lastSelectorPart(chain)
	for _, summary := range index.Packages[pkgDir].Functions {
		if summary.Name == name {
			return summary, true
		}
	}
	return goFunctionSummary{}, false
}

func resolvedPackageFunctionSummary(index *goRepoIndex, pkgDir, chain string, depth int, seen map[string]struct{}) (goFunctionSummary, bool) {
	base, ok := packageFunctionSummary(index, pkgDir, chain)
	if !ok {
		return goFunctionSummary{}, false
	}
	if depth <= 0 {
		return base, true
	}
	if seen == nil {
		seen = map[string]struct{}{}
	}
	if _, exists := seen[base.Name]; exists {
		return base, true
	}
	seen[base.Name] = struct{}{}
	for _, localCall := range base.LocalCalls {
		child, ok := resolvedPackageFunctionSummary(index, pkgDir, localCall.Callee, depth-1, seen)
		if !ok {
			continue
		}
		if child.Authorizes {
			base.Authorizes = true
		}
		if child.MutatesState {
			base.MutatesState = true
		}
		for _, validatedIdx := range child.ValidatesParamIndexes {
			if mapped, ok := mapParamIndex(localCall.ArgParamIndexes, validatedIdx); ok {
				base.ValidatesParamIndexes = append(base.ValidatesParamIndexes, mapped)
			}
		}
		for _, sinkUse := range child.SinkParamUses {
			if mapped, ok := mapParamIndex(localCall.ArgParamIndexes, sinkUse.ParamIndex); ok {
				base.SinkParamUses = append(base.SinkParamUses, goSinkParamUse{
					Kind:       sinkUse.Kind,
					ParamIndex: mapped,
					Chain:      sinkUse.Chain,
				})
			}
		}
	}
	for _, returnedCall := range base.ReturnedCalls {
		child, ok := resolvedPackageFunctionSummary(index, pkgDir, returnedCall.Callee, depth-1, seen)
		if !ok {
			continue
		}
		for _, returnedIdx := range child.ReturnsParamIndexes {
			if mapped, ok := mapParamIndex(returnedCall.ArgParamIndexes, returnedIdx); ok {
				base.ReturnsParamIndexes = append(base.ReturnsParamIndexes, mapped)
				base.ReturnsTaintedParam = true
			}
		}
	}
	base.ValidatesParamIndexes = uniqueInts(base.ValidatesParamIndexes)
	base.ReturnsParamIndexes = uniqueInts(base.ReturnsParamIndexes)
	return base, true
}

func mapParamIndex(argIndexes []int, calleeParamIndex int) (int, bool) {
	if calleeParamIndex < 0 || calleeParamIndex >= len(argIndexes) {
		return 0, false
	}
	mapped := argIndexes[calleeParamIndex]
	if mapped < 0 {
		return 0, false
	}
	return mapped, true
}

func callReturnsTainted(call *ast.CallExpr, summary goFunctionSummary, tainted map[string]struct{}) bool {
	if !summary.ReturnsTaintedParam {
		return false
	}
	for _, arg := range call.Args {
		if referencesTainted(arg, tainted) {
			return true
		}
	}
	return false
}

func earliestValidationLineForArgs(args []ast.Expr, validated map[string]int) (int, bool) {
	best := 0
	for _, arg := range args {
		if line, ok := earliestValidationLineForExpr(arg, validated); ok {
			if best == 0 || line < best {
				best = line
			}
		}
	}
	if best == 0 {
		return 0, false
	}
	return best, true
}

func earliestValidationLineForExpr(expr ast.Expr, validated map[string]int) (int, bool) {
	best := 0
	ast.Inspect(expr, func(n ast.Node) bool {
		if ident, ok := n.(*ast.Ident); ok {
			if line, exists := validated[ident.Name]; exists {
				if best == 0 || line < best {
					best = line
				}
			}
		}
		return true
	})
	if best == 0 {
		return 0, false
	}
	return best, true
}

func markValidatedFromSummary(args []ast.Expr, summary goFunctionSummary, validated map[string]int, line int) {
	if len(summary.ValidatesParamIndexes) == 0 {
		return
	}
	for _, idx := range summary.ValidatesParamIndexes {
		if idx >= 0 && idx < len(args) {
			markValidatedAt([]ast.Expr{args[idx]}, validated, line)
		}
	}
}

func (r *Runtime) applySummaryTaintEffects(summary goFunctionSummary, call *ast.CallExpr, line int, fnName string, out map[string][]string, state *fileScanState) {
	for _, sinkUse := range summary.SinkParamUses {
		if sinkUse.ParamIndex < 0 || sinkUse.ParamIndex >= len(call.Args) {
			continue
		}
		arg := call.Args[sinkUse.ParamIndex]
		if !referencesTainted(arg, state.tainted) {
			continue
		}
		switch sinkUse.Kind {
		case "sink":
			out["security_input_to_sink"] = append(out["security_input_to_sink"], fmt.Sprintf("%s routes untrusted-looking input into %s via helper %s at line %d", fnName, sinkUse.Chain, summary.Name, line))
			if !referencesValidatedBefore(arg, state.validated, line) {
				out["security_missing_validation"] = append(out["security_missing_validation"], fmt.Sprintf("%s uses request-derived data in helper %s before validation at line %d", fnName, summary.Name, line))
			}
		case "ssrf":
			out["security_ssrf_patterns"] = append(out["security_ssrf_patterns"], fmt.Sprintf("%s builds an outbound request from request-derived input via helper %s at line %d", fnName, summary.Name, line))
		case "deserialization":
			if !referencesValidatedBefore(arg, state.validated, line) {
				out["security_unsafe_deserialization"] = append(out["security_unsafe_deserialization"], fmt.Sprintf("%s decodes untrusted data via helper %s at line %d without visible validation", fnName, summary.Name, line))
			}
		}
	}
}

func (r *Runtime) resourceAcquisitionForCall(stack []ast.Node, call *ast.CallExpr, chain string, line int) *resourceUse {
	assign := parentAssignForCall(stack)
	base := lastSelectorPart(chain)
	switch chain {
	case "os.Open", "os.OpenFile", "os.Create":
		if assign != nil && len(assign.Lhs) > 0 {
			if name := identName(assign.Lhs[0]); name != "" {
				return &resourceUse{Name: name, Chain: chain, Release: "Close", ReleaseKind: "close", Line: line}
			}
		}
	case "http.Get", "http.Post", "http.DefaultClient.Do":
		if assign != nil && len(assign.Lhs) > 0 {
			if name := identName(assign.Lhs[0]); name != "" {
				return &resourceUse{Name: name + ".Body", Chain: chain, Release: "Body.Close", ReleaseKind: "close", Line: line}
			}
		}
	case "context.WithCancel", "context.WithTimeout", "context.WithDeadline":
		if assign != nil && len(assign.Lhs) >= 2 {
			if name := identName(assign.Lhs[1]); name != "" {
				return &resourceUse{Name: name, Chain: chain, Release: "cancel()", ReleaseKind: "cancel", Line: line}
			}
		}
	}
	if strings.HasSuffix(chain, ".Begin") || strings.HasSuffix(chain, ".BeginTx") {
		if assign != nil && len(assign.Lhs) > 0 {
			if name := identName(assign.Lhs[0]); name != "" {
				return &resourceUse{Name: name, Chain: chain, Release: "Commit/Rollback", ReleaseKind: "transaction", Line: line}
			}
		}
	}
	if policyResourceOpener(chain, r.policy.Architecture.ResourceOpeners) {
		if assign != nil && len(assign.Lhs) > 0 {
			if name := identName(assign.Lhs[0]); name != "" {
				release := "configured closer"
				if len(r.policy.Architecture.ResourceClosers) > 0 {
					release = strings.Join(r.policy.Architecture.ResourceClosers, "/")
				}
				return &resourceUse{Name: name, Chain: chain, Release: release, ReleaseKind: "configured", Line: line}
			}
		}
	}
	if assign != nil && len(assign.Lhs) > 0 && genericResourceAcquisition(base, identName(assign.Lhs[0])) {
		if name := identName(assign.Lhs[0]); name != "" {
			release, kind := expectedReleaseForAcquisition(base)
			return &resourceUse{Name: name, Chain: chain, Release: release, ReleaseKind: kind, Line: line}
		}
	}
	return nil
}

func dangerousSink(chain string, call *ast.CallExpr, tainted map[string]struct{}) string {
	if !isDangerousSinkChain(chain) {
		return ""
	}
	for _, arg := range call.Args {
		if referencesTainted(arg, tainted) {
			return fmt.Sprintf("routes untrusted-looking input into %s", chain)
		}
	}
	return ""
}

func isDangerousSinkChain(chain string) bool {
	switch chain {
	case "os.Open", "os.OpenFile", "os.ReadFile", "os.WriteFile", "filepath.Join", "exec.Command", "http.NewRequest", "http.Get", "http.Post", "fmt.Sprintf", "db.Exec", "db.Query":
		return true
	default:
		return strings.HasSuffix(chain, ".Exec") || strings.HasSuffix(chain, ".Query")
	}
}

func isSSRFSink(chain string) bool {
	switch chain {
	case "http.Get", "http.Post", "http.NewRequest", "url.Parse", "url.JoinPath":
		return true
	default:
		return strings.HasSuffix(chain, ".Do") || strings.HasSuffix(chain, ".NewRequest")
	}
}

func isDeserializationCall(chain string) bool {
	switch chain {
	case "json.Unmarshal", "yaml.Unmarshal", "xml.Unmarshal", "gob.NewDecoder.Decode":
		return true
	default:
		return strings.HasSuffix(chain, ".Decode") || strings.HasSuffix(chain, ".Unmarshal")
	}
}

func (r *Runtime) secretPropagationIssue(chain string, call *ast.CallExpr, tainted map[string]struct{}) bool {
	if !secretSinkChain(chain) {
		return false
	}
	for _, arg := range call.Args {
		if r.referencesSecret(arg, tainted) {
			return true
		}
	}
	return false
}

func secretSinkChain(chain string) bool {
	switch {
	case strings.HasPrefix(chain, "log."), strings.Contains(strings.ToLower(chain), "logger"):
		return true
	case strings.HasSuffix(chain, ".Set"), strings.HasSuffix(chain, ".Add"):
		return true
	case strings.HasPrefix(chain, "fmt.Sprintf"), strings.HasPrefix(chain, "fmt.Fprintf"):
		return true
	case strings.HasPrefix(chain, "http.NewRequest"):
		return true
	default:
		return false
	}
}

func referencesTainted(expr ast.Expr, tainted map[string]struct{}) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
			if _, exists := tainted[node.Name]; exists {
				found = true
				return false
			}
			if suspiciousInputName(node.Name) {
				found = true
				return false
			}
		case *ast.SelectorExpr:
			if referencesTainted(node.X, tainted) {
				found = true
				return false
			}
			if secretLikeName(node.Sel.Name) || suspiciousInputName(node.Sel.Name) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func referencesValidatedBefore(expr ast.Expr, validated map[string]int, line int) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if ident, ok := n.(*ast.Ident); ok {
			if validatedLine, exists := validated[ident.Name]; exists && validatedLine <= line {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func referencesSecret(expr ast.Expr, tainted map[string]struct{}) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
			if secretLikeName(node.Name) {
				found = true
				return false
			}
			if _, ok := tainted[node.Name]; ok && secretLikeName(node.Name) {
				found = true
				return false
			}
		case *ast.SelectorExpr:
			if secretLikeName(node.Sel.Name) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func (r *Runtime) referencesSecret(expr ast.Expr, tainted map[string]struct{}) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
			if r.secretLikeName(node.Name) {
				found = true
				return false
			}
			if _, ok := tainted[node.Name]; ok && r.secretLikeName(node.Name) {
				found = true
				return false
			}
		case *ast.SelectorExpr:
			if r.secretLikeName(node.Sel.Name) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func referencesTaintedArgs(args []ast.Expr, tainted map[string]struct{}) bool {
	for _, arg := range args {
		if referencesTainted(arg, tainted) {
			return true
		}
	}
	return false
}

func allReferencedTaintedValidatedBefore(args []ast.Expr, tainted map[string]struct{}, validated map[string]int, line int) bool {
	for _, arg := range args {
		if referencesTainted(arg, tainted) && !referencesValidatedBefore(arg, validated, line) {
			return false
		}
	}
	return true
}

func markValidatedAt(args []ast.Expr, validated map[string]int, line int) {
	for _, arg := range args {
		ast.Inspect(arg, func(n ast.Node) bool {
			if ident, ok := n.(*ast.Ident); ok {
				validated[ident.Name] = line
			}
			return true
		})
	}
}

func hasAnyValidatedBefore(validated map[string]int, line int) bool {
	for _, validatedLine := range validated {
		if validatedLine <= line {
			return true
		}
	}
	return false
}

func retryCallOrLoop(chain string) bool {
	return strings.Contains(strings.ToLower(chain), "retry") || strings.Contains(strings.ToLower(chain), "backoff")
}

func suspiciousInputName(name string) bool {
	lower := strings.ToLower(name)
	for _, marker := range []string{"req", "request", "input", "body", "path", "file", "user", "query", "param", "payload", "url", "host", "header"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func secretLikeName(name string) bool {
	lower := strings.ToLower(name)
	for _, marker := range []string{"token", "secret", "password", "passwd", "apikey", "api_key", "auth", "session", "cookie"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func (r *Runtime) secretLikeName(name string) bool {
	if secretLikeName(name) {
		return true
	}
	lower := strings.ToLower(name)
	for _, pattern := range r.policy.Security.SecretFieldPatterns {
		if pattern != "" && strings.Contains(lower, strings.ToLower(pattern)) {
			return true
		}
	}
	return false
}

func functionHasContextParam(fn *ast.FuncDecl) bool {
	if fn == nil || fn.Type == nil || fn.Type.Params == nil {
		return false
	}
	for _, field := range fn.Type.Params.List {
		if selectorChain(field.Type) == "context.Context" {
			return true
		}
	}
	return false
}

func looksHandlerLike(relPath, name string) bool {
	lower := strings.ToLower(filepath.ToSlash(relPath) + ":" + name)
	for _, marker := range []string{"handler", "serve", "handle", "endpoint", "workflow", "job"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func metricsLikeCall(chain string) bool {
	lower := strings.ToLower(chain)
	for _, marker := range []string{"metric", "counter", "histogram", "gauge", "observe", "record", "inc", "withlabelvalues"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func traceLikeCall(chain string) bool {
	lower := strings.ToLower(chain)
	for _, marker := range []string{"trace", "tracer", "span", "startspan"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func builtinValidationLikeCall(chain string) bool {
	lower := strings.ToLower(chain)
	for _, marker := range []string{"validate", "sanitize", "check", "parse", "clean", "normalize", "verify"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func builtinAuthLikeCall(chain string) bool {
	lower := strings.ToLower(chain)
	for _, marker := range []string{"auth", "authorize", "permission", "permit", "allow", "acl"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func mutationSinkLikeChain(chain string) bool {
	lower := strings.ToLower(chain)
	for _, marker := range []string{"insert", "update", "delete", "create", "write", "exec", "commit", "publish", "enqueue", "send", "post", "put", "patch"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func expensiveCall(chain string) bool {
	lower := strings.ToLower(chain)
	for _, marker := range []string{"compile", "parse", "readfile", "get", "query", "exec"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func utilityLikePackage(dir, pkgName string) bool {
	lower := strings.ToLower(filepath.ToSlash(dir) + ":" + pkgName)
	for _, marker := range []string{"util", "utils", "common", "shared", "helper", "helpers"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func utilityLikePackageWithPolicy(policy ReviewPolicy, dir, pkgName string) bool {
	if utilityLikePackage(dir, pkgName) {
		return true
	}
	lowerDir := strings.ToLower(filepath.ToSlash(dir))
	for _, item := range policy.Architecture.UtilityPackages {
		if item != "" && strings.Contains(lowerDir, strings.ToLower(item)) {
			return true
		}
	}
	return false
}

func utilityPackageLeaksAcrossLayers(pkg *goPackageIndex) bool {
	if pkg == nil {
		return false
	}
	if pkg.HasExternalIO || pkg.HasMutations || spansAdapterDeps(pkg.LocalDeps) {
		return true
	}
	if exportsAdapterVocabulary(pkg) {
		return true
	}
	for _, tag := range pkg.ResponsibilityTags {
		switch tag {
		case "external_io", "mutation", "observability":
			return true
		}
	}
	return false
}

func packageDependencyExplosionRisk(pkg *goPackageIndex, depLayers, depThreshold, layerThreshold int) bool {
	if pkg == nil {
		return false
	}
	score := 0
	if len(pkg.LocalDeps) > depThreshold {
		score++
	}
	if depLayers >= layerThreshold {
		score++
	}
	if countExportedFunctions(pkg) >= 2 {
		score++
	}
	if pkg.HasExternalIO || pkg.HasMutations || pkg.HasConcurrency {
		score++
	}
	return score >= 3
}

func packageHasCohesionRisk(pkg *goPackageIndex) bool {
	if pkg == nil {
		return false
	}
	tagCount := len(pkg.ResponsibilityTags)
	if pkg.UtilityLike && tagCount >= 2 && len(pkg.LocalDeps) >= 2 && (pkg.HasExternalIO || pkg.HasMutations) {
		return true
	}
	if tagCount >= 4 && len(pkg.LocalDeps) >= 2 {
		return true
	}
	if tagCount >= 3 && len(pkg.LocalDeps) >= 2 && (pkg.HasExternalIO || pkg.HasMutations || pkg.HasLocks) {
		return true
	}
	return tagCount >= 5
}

func exportsAdapterVocabulary(pkg *goPackageIndex) bool {
	if pkg == nil {
		return false
	}
	for _, symbol := range pkg.Symbols {
		if !symbol.Exported {
			continue
		}
		if conceptLeakageName(symbol.Name) {
			return true
		}
	}
	return false
}

func snapshotUtilityLeak(summary goPackageSnapshotSummary) bool {
	for _, tag := range summary.ResponsibilityTags {
		switch tag {
		case "external_io", "mutation", "observability", "persistence", "orchestration":
			return true
		}
	}
	for _, name := range summary.ExportedNames {
		if conceptLeakageName(name) {
			return true
		}
	}
	return false
}

func dependencySpreadGrew(before, after goPackageSnapshotSummary) bool {
	return len(after.LocalDeps) > len(before.LocalDeps) || layerSpan(after.LocalDeps) > layerSpan(before.LocalDeps)
}

func cohesionSpreadGrew(before, after goPackageSnapshotSummary) bool {
	return len(after.ResponsibilityTags) > len(before.ResponsibilityTags)
}

func conceptLeakageName(name string) bool {
	lower := strings.ToLower(name)
	for _, marker := range []string{"http", "sql", "query", "dto", "request", "response", "header"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isPassThroughFunc(fn *ast.FuncDecl) bool {
	if fn == nil || fn.Body == nil || len(fn.Body.List) != 1 {
		return false
	}
	switch stmt := fn.Body.List[0].(type) {
	case *ast.ExprStmt:
		_, ok := stmt.X.(*ast.CallExpr)
		return ok
	case *ast.ReturnStmt:
		return len(stmt.Results) == 1 && isSingleCallExpr(stmt.Results[0])
	default:
		return false
	}
}

func isSingleCallExpr(expr ast.Expr) bool {
	_, ok := expr.(*ast.CallExpr)
	return ok
}

func identName(expr ast.Expr) string {
	switch node := expr.(type) {
	case *ast.Ident:
		return node.Name
	case *ast.SelectorExpr:
		return selectorChain(node)
	default:
		return ""
	}
}

func parentAssignForCall(stack []ast.Node) *ast.AssignStmt {
	if len(stack) < 2 {
		return nil
	}
	assign, ok := stack[len(stack)-2].(*ast.AssignStmt)
	if !ok {
		return nil
	}
	return assign
}

func parentIsDefer(stack []ast.Node) bool {
	if len(stack) < 2 {
		return false
	}
	_, ok := stack[len(stack)-2].(*ast.DeferStmt)
	return ok
}

func insideLoop(stack []ast.Node) bool {
	for _, node := range stack {
		switch node.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			return true
		}
	}
	return false
}

func insideRetryScope(stack []ast.Node, content string, fset *token.FileSet) bool {
	for _, node := range stack {
		switch current := node.(type) {
		case *ast.ForStmt:
			if current.Cond == nil || infiniteRetryLike(current.Body, content, fset) {
				return true
			}
		case *ast.CallExpr:
			if retryCallOrLoop(selectorChain(current.Fun)) {
				return true
			}
		}
	}
	return false
}

func growthRiskInLoop(node *ast.RangeStmt, tainted map[string]struct{}) string {
	found := ""
	ast.Inspect(node.Body, func(n ast.Node) bool {
		switch stmt := n.(type) {
		case *ast.AssignStmt:
			for _, lhs := range stmt.Lhs {
				if expr := identName(lhs); strings.Contains(expr, "[") {
					found = "grows a map inside a loop without visible cap/reset semantics"
					return false
				}
			}
		case *ast.CallExpr:
			if selectorChain(stmt.Fun) == "append" && referencesTaintedArgs(stmt.Args, tainted) {
				found = "appends request-derived data inside a loop without visible bounds"
				return false
			}
		}
		return true
	})
	return found
}

func returnCarriesSecret(ret *ast.ReturnStmt, tainted map[string]struct{}) bool {
	if ret == nil {
		return false
	}
	for _, result := range ret.Results {
		if referencesSecret(result, tainted) {
			return true
		}
	}
	return false
}

func (r *Runtime) returnCarriesSecret(ret *ast.ReturnStmt, tainted map[string]struct{}) bool {
	if ret == nil {
		return false
	}
	for _, result := range ret.Results {
		if r.referencesSecret(result, tainted) {
			return true
		}
	}
	return false
}

func returnCarriesError(ret *ast.ReturnStmt) bool {
	if ret == nil {
		return false
	}
	for _, result := range ret.Results {
		if ident, ok := result.(*ast.Ident); ok && ident.Name == "err" {
			return true
		}
	}
	return false
}

func hasCompensationCall(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		chain := strings.ToLower(selectorChain(call.Fun))
		for _, marker := range []string{"rollback", "compens", "cleanup", "undo", "release"} {
			if strings.Contains(chain, marker) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func isNonContextOutbound(chain string) bool {
	switch chain {
	case "http.Get", "http.Post", "http.NewRequest", "exec.Command", "context.Background", "context.TODO":
		return true
	default:
		return strings.HasSuffix(chain, ".Do") && !strings.Contains(strings.ToLower(chain), "context")
	}
}

func isOutboundOrResourceCall(chain string) bool {
	return isIOCall(chain) || strings.HasPrefix(chain, "exec.") || strings.Contains(strings.ToLower(chain), "begin")
}

func releaseKeyForCall(call *ast.CallExpr, chain string, configuredClosers []string) (string, string) {
	switch {
	case chain == "cancel":
		return "cancel", "cancel"
	case strings.HasSuffix(chain, ".Close"):
		return strings.TrimSuffix(chain, ".Close"), "close"
	case strings.HasSuffix(chain, ".Commit"):
		return strings.TrimSuffix(chain, ".Commit"), "transaction"
	case strings.HasSuffix(chain, ".Rollback"):
		return strings.TrimSuffix(chain, ".Rollback"), "transaction"
	case strings.HasSuffix(chain, ".Stop"):
		return strings.TrimSuffix(chain, ".Stop"), "stop"
	case strings.HasSuffix(chain, ".Release"):
		return strings.TrimSuffix(chain, ".Release"), "release"
	default:
		for _, item := range configuredClosers {
			if item != "" && strings.EqualFold(lastSelectorPart(chain), item) {
				if len(call.Args) > 0 {
					if name := identName(call.Args[0]); name != "" {
						return name, "configured"
					}
				}
				if strings.Contains(chain, ".") {
					return strings.TrimSuffix(chain, "."+item), "configured"
				}
			}
		}
		return "", ""
	}
}

func highCardinalityName(name string) bool {
	lower := strings.ToLower(name)
	for _, marker := range []string{"id", "email", "token", "path", "query", "url"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func metricFactHasHighCardinality(fact goMetricFact) bool {
	for _, key := range fact.LabelKeys {
		if highCardinalityName(key) {
			return true
		}
	}
	for _, value := range fact.LabelValues {
		if highCardinalityName(value) {
			return true
		}
	}
	return false
}

func metricFactLooksBusiness(fact goMetricFact, prefixes []string) bool {
	name := strings.ToLower(fact.Name)
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(name, strings.ToLower(prefix)) {
			return true
		}
	}
	if name == "" {
		return false
	}
	for _, marker := range []string{"order", "payment", "invoice", "shipment", "signup", "purchase"} {
		if strings.Contains(name, marker) {
			return true
		}
	}
	for _, operational := range []string{"http", "request", "latency", "retry", "error", "duration"} {
		if strings.Contains(name, operational) {
			return false
		}
	}
	return strings.Contains(name, "_")
}

func reverseLocalDeps(index *goRepoIndex) map[string][]string {
	out := map[string][]string{}
	if index == nil {
		return out
	}
	for dir, pkg := range index.Packages {
		for _, dep := range pkg.LocalDeps {
			out[dep] = append(out[dep], dir)
		}
	}
	for key, items := range out {
		out[key] = uniqueStrings(items)
	}
	return out
}

func layerSpan(deps []string) int {
	layers := map[string]struct{}{}
	for _, dep := range deps {
		if layer := inferredLayer(dep); layer != "" {
			layers[layer] = struct{}{}
		}
	}
	return len(layers)
}

func spansAdapterDeps(deps []string) bool {
	for _, dep := range deps {
		if inferredLayer(dep) == "adapter" {
			return true
		}
	}
	return false
}

func countExportedFunctions(pkg *goPackageIndex) int {
	count := 0
	for _, symbol := range pkg.Symbols {
		if symbol.Exported && (symbol.Kind == "func" || symbol.Kind == "method") {
			count++
		}
	}
	return count
}

func workerLikePackage(dir, pkgName string) bool {
	lower := strings.ToLower(filepath.ToSlash(dir) + ":" + pkgName)
	for _, marker := range []string{"queue", "worker", "consumer", "processor"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func packageHasPoisonHandling(cwd string, pkg *goPackageIndex) bool {
	for _, rel := range pkg.Files {
		data, err := os.ReadFile(filepath.Join(cwd, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		lower := strings.ToLower(string(data))
		for _, marker := range []string{"deadletter", "dead_letter", "poison", "dlq", "drop"} {
			if strings.Contains(lower, marker) {
				return true
			}
		}
	}
	return false
}

func packageTestsInfo(cwd string, pkg *goPackageIndex) packageTestInfo {
	info := packageTestInfo{}
	if pkg == nil || len(pkg.TestFiles) == 0 {
		return info
	}
	hasMockMarker := false
	hasIntegrationMarker := false
	for _, rel := range pkg.TestFiles {
		data, err := os.ReadFile(filepath.Join(cwd, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		lower := strings.ToLower(string(data))
		if strings.Contains(lower, "retry") || strings.Contains(lower, "cancel") || strings.Contains(lower, "exhaust") || strings.Contains(lower, "backoff") {
			info.hasRetryTests = true
		}
		if strings.Contains(lower, "goroutine") || strings.Contains(lower, "waitgroup") || strings.Contains(lower, "channel") || strings.Contains(lower, "parallel") || strings.Contains(lower, "concurrent") {
			info.hasConcurrencyTests = true
		}
		if strings.Contains(lower, "regression") || strings.Contains(lower, "behavior") || strings.Contains(lower, "error") || strings.Contains(lower, "cancel") || strings.Contains(lower, "retry") {
			info.hasRegressionTests = true
		}
		if strings.Contains(lower, "mock") || strings.Contains(lower, "fake") || strings.Contains(lower, "stub") {
			hasMockMarker = true
		}
		if strings.Contains(lower, "httptest") || strings.Contains(lower, "integration") || strings.Contains(lower, "tempdir") || strings.Contains(lower, "sqlite") || strings.Contains(lower, "docker") {
			hasIntegrationMarker = true
		}
	}
	info.mockOnly = hasMockMarker && !hasIntegrationMarker
	return info
}

func repoHasBatchHelper(index *goRepoIndex, policyHelpers []string) bool {
	if len(policyHelpers) > 0 {
		return true
	}
	if index == nil {
		return false
	}
	for _, pkg := range index.Packages {
		for _, symbol := range pkg.Symbols {
			lower := strings.ToLower(symbol.Name)
			for _, marker := range []string{"batch", "bulk", "many"} {
				if strings.Contains(lower, marker) {
					return true
				}
			}
		}
	}
	return false
}

func repoHasCacheHelper(index *goRepoIndex, policyHelpers []string) bool {
	if len(policyHelpers) > 0 {
		return true
	}
	if index == nil {
		return false
	}
	for _, pkg := range index.Packages {
		for _, symbol := range pkg.Symbols {
			lower := strings.ToLower(symbol.Name)
			for _, marker := range []string{"cache", "cached", "memo", "lookup"} {
				if strings.Contains(lower, marker) {
					return true
				}
			}
		}
	}
	return false
}

func packageHasContextWrapperVariant(index *goRepoIndex, pkgDir, chain string, configured []string) bool {
	callee := chain
	if idx := strings.LastIndex(chain, "."); idx >= 0 {
		callee = chain[idx+1:]
	}
	lower := strings.ToLower(callee)
	if strings.Contains(lower, "context") || strings.Contains(lower, "ctx") {
		return false
	}
	checkNames := append([]string(nil), configured...)
	if index != nil && index.Packages[pkgDir] != nil {
		for _, symbol := range index.Packages[pkgDir].Symbols {
			if symbol.HasContext {
				checkNames = append(checkNames, symbol.Name)
			}
		}
	}
	for _, name := range checkNames {
		if name == "" {
			continue
		}
		lowerName := strings.ToLower(name)
		if !strings.Contains(lowerName, "context") && !strings.Contains(lowerName, "withcontext") && !strings.Contains(lowerName, "ctx") {
			continue
		}
		for _, variant := range []string{
			strings.TrimSuffix(lowerName, "context"),
			strings.TrimSuffix(lowerName, "withcontext"),
			strings.TrimSuffix(lowerName, "ctx"),
		} {
			if variant != "" && variant == lower {
				return true
			}
		}
	}
	return false
}

func sideEffectKind(chain string) string {
	switch {
	case mutationSinkLikeChain(chain):
		return "mutation"
	case isExternalCall(chain):
		return "external"
	default:
		return ""
	}
}

func compensationKind(chain string) string {
	lower := strings.ToLower(chain)
	switch {
	case strings.Contains(lower, "rollback"):
		return "mutation"
	case strings.Contains(lower, "release"), strings.Contains(lower, "cleanup"), strings.Contains(lower, "undo"), strings.Contains(lower, "compens"):
		return "external"
	default:
		return ""
	}
}

func compensationMatchesSideEffect(effect sideEffectUse, compensation compensationUse) bool {
	if effect.Kind == compensation.Kind {
		return true
	}
	return effect.Kind == "mutation" && compensation.Kind == "external"
}

func compatibleRelease(expected, actual string) bool {
	if expected == actual {
		return true
	}
	if expected == "transaction" && actual == "transaction" {
		return true
	}
	if expected == "configured" && actual == "configured" {
		return true
	}
	return false
}

func insideConditional(stack []ast.Node) bool {
	for _, node := range stack {
		switch node.(type) {
		case *ast.IfStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			return true
		}
	}
	return false
}

func orderedSideEffectsWithoutCompensation(effects []sideEffectUse, compensations []compensationUse) bool {
	if len(effects) < 2 {
		return false
	}
	kinds := map[string]struct{}{}
	for _, effect := range effects {
		kinds[effect.Kind] = struct{}{}
	}
	if len(kinds) < 2 {
		return false
	}
	sort.Slice(effects, func(i, j int) bool { return effects[i].Line < effects[j].Line })
	if len(compensations) == 0 {
		return effects[0].Line < effects[len(effects)-1].Line
	}
	sort.Slice(compensations, func(i, j int) bool { return compensations[i].Line < compensations[j].Line })
	firstEffect := effects[0]
	for _, compensation := range compensations {
		if compensation.Line > firstEffect.Line && compensationMatchesSideEffect(firstEffect, compensation) {
			return false
		}
	}
	return effects[0].Line < effects[len(effects)-1].Line
}

func nonIdempotentMutationChain(chain string) bool {
	lower := strings.ToLower(chain)
	for _, marker := range []string{"insert", "create", "delete", "update", "write", "post", "put", "patch", "publish", "enqueue", "send"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func genericResourceAcquisition(base, target string) bool {
	baseLower := strings.ToLower(base)
	targetLower := strings.ToLower(target)
	switch {
	case strings.HasPrefix(base, "New"):
		for _, marker := range []string{"client", "conn", "file", "reader", "writer", "lease", "tx", "txn", "body"} {
			if strings.Contains(targetLower, marker) {
				return true
			}
		}
	case strings.Contains(baseLower, "acquire"), strings.Contains(baseLower, "start"), strings.Contains(baseLower, "begin"), strings.Contains(baseLower, "open"):
		return true
	}
	return false
}

func expectedReleaseForAcquisition(base string) (string, string) {
	baseLower := strings.ToLower(base)
	switch {
	case strings.Contains(baseLower, "begin"):
		return "Commit/Rollback", "transaction"
	case strings.Contains(baseLower, "start"):
		return "Stop", "stop"
	case strings.Contains(baseLower, "acquire"):
		return "Release", "release"
	default:
		return "Close", "close"
	}
}

func lastSelectorPart(chain string) string {
	if idx := strings.LastIndex(chain, "."); idx >= 0 {
		return chain[idx+1:]
	}
	return chain
}

func ifStmtProvidesValidation(stmt *ast.IfStmt, pkgDir string, index *goRepoIndex, validated map[string]int, line int) bool {
	if stmt == nil {
		return false
	}
	return guardProvidesValidation(stmt.Init, pkgDir, index, validated, line) || guardProvidesValidation(stmt.Cond, pkgDir, index, validated, line)
}

func enclosingGuardsProvideValidation(stack []ast.Node, args []ast.Expr, pkgDir string, index *goRepoIndex, validated map[string]int, line int) bool {
	for i := len(stack) - 1; i >= 0; i-- {
		if stmt, ok := stack[i].(*ast.IfStmt); ok {
			if guardProvidesValidation(stmt.Init, pkgDir, index, validated, line) || guardProvidesValidation(stmt.Cond, pkgDir, index, validated, line) {
				return true
			}
			for _, arg := range args {
				if referencesValidatedBefore(arg, validated, line) {
					return true
				}
			}
		}
	}
	return false
}

func enclosingGuardsProvideAuth(stack []ast.Node, pkgDir string, index *goRepoIndex) bool {
	for i := len(stack) - 1; i >= 0; i-- {
		if stmt, ok := stack[i].(*ast.IfStmt); ok {
			if guardProvidesAuth(stmt.Init, pkgDir, index) || guardProvidesAuth(stmt.Cond, pkgDir, index) {
				return true
			}
		}
	}
	return false
}

func guardProvidesValidation(node ast.Node, pkgDir string, index *goRepoIndex, validated map[string]int, line int) bool {
	if node == nil {
		return false
	}
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		chain := selectorChain(call.Fun)
		if builtinValidationLikeCall(chain) {
			found = true
			return false
		}
		if summary, ok := resolvedPackageFunctionSummary(index, pkgDir, chain, 2, nil); ok && len(summary.ValidatesParamIndexes) > 0 {
			found = true
			return false
		}
		for _, arg := range call.Args {
			if referencesValidatedBefore(arg, validated, line) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func guardProvidesAuth(node ast.Node, pkgDir string, index *goRepoIndex) bool {
	if node == nil {
		return false
	}
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		chain := selectorChain(call.Fun)
		if builtinAuthLikeCall(chain) {
			found = true
			return false
		}
		if summary, ok := resolvedPackageFunctionSummary(index, pkgDir, chain, 2, nil); ok && summary.Authorizes {
			found = true
			return false
		}
		return true
	})
	return found
}

func packageHasBusinessMetric(pkg *goPackageIndex, prefixes []string) bool {
	if pkg == nil {
		return false
	}
	for _, fact := range pkg.Metrics {
		if metricFactLooksBusiness(fact, prefixes) {
			return true
		}
	}
	return pkg.HasMetrics
}

func sqlSummaryPackageMatches(summaries map[string]SQLSummary, changedPaths []string) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	changedSet := stringSet(changedPaths)
	for rel, summary := range summaries {
		if len(changedSet) > 0 {
			if _, ok := changedSet[rel]; !ok {
				continue
			}
		}
		dir := folderKeyForFile(rel)
		if out[dir] == nil {
			out[dir] = map[string][]string{}
		}
		if summary.HasDDL || summary.HasDML {
			out[dir]["qa_edge_case_obligations"] = append(out[dir]["qa_edge_case_obligations"], fmt.Sprintf("%s contains %s mutation/DDL behavior; add migration and error-path coverage", rel, summary.Dialect))
			out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s changes query or schema behavior; add regression coverage", rel))
		}
		if summary.HasAllowFiltering || summary.JoinCount > 2 || summary.UsesCTE || summary.UsesWindowFunctions {
			out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s has complex %s query semantics; add result-shape regression coverage", rel, summary.Dialect))
		}
	}
	for dir, matches := range out {
		for ruleID, details := range matches {
			out[dir][ruleID] = uniqueStrings(details)
		}
	}
	return out
}

func sqlSummaryRepoMatches(summaries map[string]SQLSummary, changedPaths []string) []string {
	if len(summaries) == 0 {
		return nil
	}
	changedSet := stringSet(changedPaths)
	var changed []string
	for rel, summary := range summaries {
		if len(changedSet) > 0 {
			if _, ok := changedSet[rel]; !ok {
				continue
			}
		}
		if summary.HasDDL || summary.HasDML {
			changed = append(changed, rel)
		}
	}
	sort.Strings(changed)
	if len(changed) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("repo has %d SQL/CQL files with schema or mutation behavior requiring regression coverage: %s", len(changed), strings.Join(changed, ", "))}
}

func changedPathPackageMatches(before, after *WorkspaceSnapshot, changedPaths []string) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	for _, rel := range uniqueStrings(changedPaths) {
		if shouldSkipRegressionForOnboarding(before, after, rel) {
			continue
		}
		dir := folderKeyForFile(rel)
		if out[dir] == nil {
			out[dir] = map[string][]string{}
		}
		if before != nil && after != nil {
			switch filepath.Ext(rel) {
			case ".go":
				if strings.HasSuffix(rel, "_test.go") {
					continue
				}
				beforeGo, beforeOK := before.GoFiles[rel]
				afterGo, afterOK := after.GoFiles[rel]
				if afterOK && (!beforeOK || !sameStrings(beforeGo.ExportedNames, afterGo.ExportedNames)) {
					out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s changes exported Go API surface; add regression coverage", rel))
				}
				if afterOK && beforeOK && changedSignatureNames(beforeGo, afterGo) != "" {
					out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s changes exported signatures (%s); add regression coverage", rel, changedSignatureNames(beforeGo, afterGo)))
				}
				if afterOK && (!beforeOK || beforeGo.HasRetryBehavior != afterGo.HasRetryBehavior || beforeGo.HasCancelBehavior != afterGo.HasCancelBehavior || beforeGo.HasErrorBehavior != afterGo.HasErrorBehavior) {
					out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s changes retry/cancel/error-handling semantics; add regression coverage", rel))
				}
			case ".sql", ".cql":
				beforeSQL, beforeOK := before.SQLFiles[rel]
				afterSQL, afterOK := after.SQLFiles[rel]
				if afterOK && (!beforeOK || !sameSQLSummary(beforeSQL, afterSQL)) {
					out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s changes query or migration semantics; add regression coverage", rel))
				}
				lower := strings.ToLower(filepath.Base(rel))
				if afterOK && (afterSQL.HasDDL || strings.Contains(lower, "migration") || strings.Contains(lower, "schema")) {
					out[dir]["qa_edge_case_obligations"] = append(out[dir]["qa_edge_case_obligations"], fmt.Sprintf("%s changes migration/schema behavior; add failure and idempotency coverage", rel))
				}
			}
			continue
		}
		lower := strings.ToLower(filepath.Base(rel))
		switch filepath.Ext(rel) {
		case ".go":
			if strings.HasSuffix(rel, "_test.go") {
				continue
			}
			out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s changes exported Go API surface; add regression coverage", rel))
			out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s changes retry/cancel/error-handling code paths; add regression coverage", rel))
		case ".sql", ".cql":
			out[dir]["qa_regression_obligations"] = append(out[dir]["qa_regression_obligations"], fmt.Sprintf("%s is a changed query or migration file; add regression coverage", rel))
			if strings.Contains(lower, "migration") || strings.Contains(lower, "schema") {
				out[dir]["qa_edge_case_obligations"] = append(out[dir]["qa_edge_case_obligations"], fmt.Sprintf("%s changes migration/schema behavior; add failure and idempotency coverage", rel))
			}
		}
	}
	for dir, matches := range out {
		for ruleID, details := range matches {
			out[dir][ruleID] = uniqueStrings(details)
		}
	}
	return out
}

func changedPathRepoMatches(before, after *WorkspaceSnapshot, changedPaths []string) []string {
	var api, queries, retry []string
	for _, rel := range uniqueStrings(changedPaths) {
		if shouldSkipRegressionForOnboarding(before, after, rel) {
			continue
		}
		if before != nil && after != nil {
			switch filepath.Ext(rel) {
			case ".go":
				if strings.HasSuffix(rel, "_test.go") {
					continue
				}
				beforeGo, beforeOK := before.GoFiles[rel]
				afterGo, afterOK := after.GoFiles[rel]
				if afterOK && (!beforeOK || !sameStrings(beforeGo.ExportedNames, afterGo.ExportedNames) || changedSignatureNames(beforeGo, afterGo) != "") {
					api = append(api, rel)
				}
				if afterOK && (!beforeOK || beforeGo.HasRetryBehavior != afterGo.HasRetryBehavior || beforeGo.HasCancelBehavior != afterGo.HasCancelBehavior || beforeGo.HasErrorBehavior != afterGo.HasErrorBehavior) {
					retry = append(retry, rel)
				}
			case ".sql", ".cql":
				beforeSQL, beforeOK := before.SQLFiles[rel]
				afterSQL, afterOK := after.SQLFiles[rel]
				if afterOK && (!beforeOK || !sameSQLSummary(beforeSQL, afterSQL)) {
					queries = append(queries, rel)
				}
			}
			continue
		}
		switch filepath.Ext(rel) {
		case ".go":
			if strings.HasSuffix(rel, "_test.go") {
				continue
			}
			api = append(api, rel)
			retry = append(retry, rel)
		case ".sql", ".cql":
			queries = append(queries, rel)
		}
	}
	var out []string
	if len(api) > 0 {
		out = append(out, fmt.Sprintf("repo has %d changed Go files with exported API surface changes requiring regression coverage: %s", len(api), strings.Join(uniqueStrings(api), ", ")))
	}
	if len(queries) > 0 {
		out = append(out, fmt.Sprintf("repo has %d changed SQL/CQL files requiring regression coverage: %s", len(queries), strings.Join(uniqueStrings(queries), ", ")))
	}
	if len(retry) > 0 {
		out = append(out, fmt.Sprintf("repo has %d changed retry/cancel/error-handling files requiring regression coverage: %s", len(retry), strings.Join(uniqueStrings(retry), ", ")))
	}
	return out
}

func shouldSkipPackageMediumObligations(snapshot *WorkspaceSnapshot, dir string) bool {
	if snapshot == nil || snapshot.Onboarding == nil {
		return false
	}
	module, ok := snapshot.Onboarding.Modules[filepath.ToSlash(dir)]
	if !ok {
		return false
	}
	for _, role := range module.Roles {
		if isSupportOrTestRole(role) {
			return true
		}
	}
	return false
}

func shouldSkipRegressionForOnboarding(before, after *WorkspaceSnapshot, rel string) bool {
	role := onboardingRoleForChangedPath(after, rel)
	if role == "" {
		role = onboardingRoleForChangedPath(before, rel)
	}
	return role != "" && (isSupportRole(role) || isTestLikeRole(role))
}

func onboardingRoleForChangedPath(snapshot *WorkspaceSnapshot, rel string) string {
	if snapshot == nil || snapshot.Onboarding == nil {
		return ""
	}
	if info, ok := snapshot.Onboarding.Files[filepath.ToSlash(rel)]; ok {
		return info.Role
	}
	return ""
}

func stringSet(values []string) map[string]struct{} {
	out := make(map[string]struct{}, len(values))
	for _, value := range uniqueStrings(values) {
		out[filepath.ToSlash(value)] = struct{}{}
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func changedSignatureNames(before, after goSnapshotSummary) string {
	if len(after.ExportedSignatures) == 0 {
		return ""
	}
	var changed []string
	for name, afterSig := range after.ExportedSignatures {
		if before.ExportedSignatures[name] != afterSig {
			changed = append(changed, name)
		}
	}
	sort.Strings(changed)
	return strings.Join(changed, ", ")
}

func sameSQLSummary(a, b SQLSummary) bool {
	return a.Dialect == b.Dialect &&
		a.HasDDL == b.HasDDL &&
		a.HasDML == b.HasDML &&
		a.HasWhere == b.HasWhere &&
		a.UsesCTE == b.UsesCTE &&
		a.UsesWindowFunctions == b.UsesWindowFunctions &&
		a.JoinCount == b.JoinCount &&
		a.HasAllowFiltering == b.HasAllowFiltering &&
		sameStrings(a.StatementKinds, b.StatementKinds) &&
		sameStrings(a.Objects, b.Objects) &&
		sameStrings(a.SelectedColumns, b.SelectedColumns) &&
		sameStrings(a.MutatedColumns, b.MutatedColumns) &&
		sameStrings(a.PredicateColumns, b.PredicateColumns)
}

func tagCallResponsibilities(chain string, responsibilities map[string]struct{}) {
	lower := strings.ToLower(chain)
	switch {
	case strings.Contains(lower, "http"), strings.Contains(lower, "exec"), strings.Contains(lower, "readfile"), strings.Contains(lower, "writefile"):
		responsibilities["external_io"] = struct{}{}
	case strings.Contains(lower, "parse"), strings.Contains(lower, "decode"), strings.Contains(lower, "unmarshal"):
		responsibilities["parsing"] = struct{}{}
	case strings.Contains(lower, "format"), strings.Contains(lower, "sprintf"), strings.Contains(lower, "marshal"):
		responsibilities["formatting"] = struct{}{}
	case strings.Contains(lower, "query"), strings.Contains(lower, "exec"), strings.Contains(lower, "insert"), strings.Contains(lower, "update"), strings.Contains(lower, "delete"), strings.Contains(lower, "save"), strings.Contains(lower, "store"), strings.Contains(lower, "repo"):
		responsibilities["persistence"] = struct{}{}
	case strings.Contains(lower, "run"), strings.Contains(lower, "orchestr"), strings.Contains(lower, "workflow"), strings.Contains(lower, "process"):
		responsibilities["orchestration"] = struct{}{}
	case strings.Contains(lower, "log"), strings.Contains(lower, "metric"), strings.Contains(lower, "trace"), strings.Contains(lower, "span"):
		responsibilities["observability"] = struct{}{}
	}
}

func policyResourceOpener(chain string, items []string) bool {
	for _, item := range items {
		if item != "" && strings.Contains(strings.ToLower(chain), strings.ToLower(item)) {
			return true
		}
	}
	return false
}

func (r *Runtime) policyValidationLikeCall(chain string) bool {
	for _, item := range r.policy.Security.ValidationHelpers {
		if item != "" && strings.Contains(strings.ToLower(chain), strings.ToLower(item)) {
			return true
		}
	}
	return false
}

func (r *Runtime) policyAuthLikeCall(chain string) bool {
	for _, item := range append(append([]string(nil), r.policy.Security.AuthHelpers...), r.policy.Security.RequireAuthFor...) {
		if item != "" && strings.Contains(strings.ToLower(chain), strings.ToLower(item)) {
			return true
		}
	}
	return false
}

func (r *Runtime) policyTraceLikeCall(chain string) bool {
	for _, item := range r.policy.Observability.TraceHelpers {
		if item != "" && strings.Contains(strings.ToLower(chain), strings.ToLower(item)) {
			return true
		}
	}
	return false
}
