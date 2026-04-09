package review

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type goRepoIndex struct {
	Packages map[string]*goPackageIndex `json:"packages,omitempty"`
}

type goPackageIndex struct {
	Dir                 string              `json:"dir,omitempty"`
	Name                string              `json:"name,omitempty"`
	Files               []string            `json:"files,omitempty"`
	TestFiles           []string            `json:"test_files,omitempty"`
	Imports             []string            `json:"imports,omitempty"`
	LocalDeps           []string            `json:"local_deps,omitempty"`
	ExportedSymbols     []string            `json:"exported_symbols,omitempty"`
	Symbols             []goSymbolFact      `json:"symbols,omitempty"`
	Calls               []goCallEdge        `json:"calls,omitempty"`
	Patterns            []string            `json:"patterns,omitempty"`
	Wrappers            []string            `json:"wrappers,omitempty"`
	TestHelpers         []string            `json:"test_helpers,omitempty"`
	Examples            []string            `json:"examples,omitempty"`
	Advisories          []string            `json:"advisories,omitempty"`
	RiskScore           int                 `json:"risk_score,omitempty"`
	HasExternalIO       bool                `json:"has_external_io,omitempty"`
	HasRetry            bool                `json:"has_retry,omitempty"`
	HasLocks            bool                `json:"has_locks,omitempty"`
	Layer               string              `json:"layer,omitempty"`
	UtilityLike         bool                `json:"utility_like,omitempty"`
	HasContext          bool                `json:"has_context,omitempty"`
	HasConcurrency      bool                `json:"has_concurrency,omitempty"`
	HasMetrics          bool                `json:"has_metrics,omitempty"`
	HasTracing          bool                `json:"has_tracing,omitempty"`
	HasValidation       bool                `json:"has_validation,omitempty"`
	HasAuth             bool                `json:"has_auth,omitempty"`
	HasMutations        bool                `json:"has_mutations,omitempty"`
	ExternalCalls       int                 `json:"external_calls,omitempty"`
	RetryScopedExternal bool                `json:"retry_scoped_external,omitempty"`
	RetryScopedMutation bool                `json:"retry_scoped_mutation,omitempty"`
	Metrics             []goMetricFact      `json:"metrics,omitempty"`
	ResponsibilityTags  []string            `json:"responsibility_tags,omitempty"`
	Functions           []goFunctionSummary `json:"functions,omitempty"`
}

type goSymbolFact struct {
	Name       string `json:"name,omitempty"`
	Kind       string `json:"kind,omitempty"`
	File       string `json:"file,omitempty"`
	Exported   bool   `json:"exported,omitempty"`
	HasContext bool   `json:"has_context,omitempty"`
}

type goCallEdge struct {
	Caller       string `json:"caller,omitempty"`
	Callee       string `json:"callee,omitempty"`
	TargetPkgDir string `json:"target_pkg_dir,omitempty"`
}

type goFunctionSummary struct {
	Name                  string               `json:"name,omitempty"`
	File                  string               `json:"file,omitempty"`
	HasContext            bool                 `json:"has_context,omitempty"`
	ParamNames            []string             `json:"param_names,omitempty"`
	ValidatesParamIndexes []int                `json:"validates_param_indexes,omitempty"`
	Authorizes            bool                 `json:"authorizes,omitempty"`
	ReturnsTaintedParam   bool                 `json:"returns_tainted_param,omitempty"`
	ReturnsParamIndexes   []int                `json:"returns_param_indexes,omitempty"`
	SinkParamUses         []goSinkParamUse     `json:"sink_param_uses,omitempty"`
	LocalCalls            []goLocalCallSummary `json:"local_calls,omitempty"`
	ReturnedCalls         []goLocalCallSummary `json:"returned_calls,omitempty"`
	MutatesState          bool                 `json:"mutates_state,omitempty"`
}

type goSinkParamUse struct {
	Kind       string `json:"kind,omitempty"`
	ParamIndex int    `json:"param_index,omitempty"`
	Chain      string `json:"chain,omitempty"`
}

type goLocalCallSummary struct {
	Callee          string `json:"callee,omitempty"`
	ArgParamIndexes []int  `json:"arg_param_indexes,omitempty"`
}

type goMetricFact struct {
	Name        string   `json:"name,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	LabelKeys   []string `json:"label_keys,omitempty"`
	LabelValues []string `json:"label_values,omitempty"`
}

func (r *Runtime) goIndexForSnapshot(state *runState, snapshot *WorkspaceSnapshot) (*goRepoIndex, error) {
	if snapshot == nil {
		return nil, nil
	}
	key := hashStrings("go-index", snapshot.RepoHash, r.modulePath)
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "repo", "go_index", key+".json"))
	var cached goRepoIndex
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return &cached, nil
	}

	index := &goRepoIndex{Packages: map[string]*goPackageIndex{}}
	for _, rel := range sortedFilePaths(snapshot) {
		if filepath.Ext(rel) != ".go" {
			continue
		}
		abs := filepath.Join(r.cwd, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil || !isTextFile(data) {
			continue
		}
		pkg, err := buildGoFilePackageFacts(r.modulePath, rel, string(data))
		if err != nil || pkg == nil {
			continue
		}
		existing := index.Packages[pkg.Dir]
		if existing == nil {
			index.Packages[pkg.Dir] = pkg
			continue
		}
		mergeGoPackageIndex(existing, pkg)
	}
	finalizeGoIndex(index)
	if err := r.saveJSON(state, cachePath, index); err != nil {
		return nil, err
	}
	return index, nil
}

func buildGoFilePackageFacts(modulePath, relPath, content string) (*goPackageIndex, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, content, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	dir := folderKeyForFile(relPath)
	out := &goPackageIndex{
		Dir:         dir,
		Name:        file.Name.Name,
		Files:       []string{},
		Layer:       inferredLayer(relPath),
		UtilityLike: utilityLikePackage(dir, file.Name.Name),
	}
	if strings.HasSuffix(relPath, "_test.go") {
		out.TestFiles = append(out.TestFiles, relPath)
	} else {
		out.Files = append(out.Files, relPath)
	}

	importAliases := map[string]string{}
	for _, imp := range file.Imports {
		pathValue := strings.Trim(imp.Path.Value, `"`)
		out.Imports = append(out.Imports, pathValue)
		if isLocalImport(modulePath, pathValue) {
			out.LocalDeps = append(out.LocalDeps, importPathToRel(modulePath, pathValue))
		}
		alias := filepath.Base(pathValue)
		if imp.Name != nil && imp.Name.Name != "" && imp.Name.Name != "_" && imp.Name.Name != "." {
			alias = imp.Name.Name
		}
		importAliases[alias] = pathValue
	}

	for _, decl := range file.Decls {
		switch node := decl.(type) {
		case *ast.FuncDecl:
			name := node.Name.Name
			kind := "func"
			if node.Recv != nil {
				kind = "method"
			}
			out.Symbols = append(out.Symbols, goSymbolFact{Name: name, Kind: kind, File: relPath, Exported: ast.IsExported(name), HasContext: functionHasContextParam(node)})
			if ast.IsExported(name) {
				out.ExportedSymbols = append(out.ExportedSymbols, name)
			}
			if looksWrapperName(name) {
				out.Wrappers = append(out.Wrappers, name)
			}
			if strings.HasSuffix(relPath, "_test.go") && looksHelperName(name) {
				out.TestHelpers = append(out.TestHelpers, name)
			}
			if strings.HasPrefix(name, "Example") {
				out.Examples = append(out.Examples, relPath+":"+name)
			}
			out.Functions = append(out.Functions, summarizeGoFunction(node, relPath))
			inspectGoFunction(node, relPath, content, fset, dir, importAliases, out)
		case *ast.GenDecl:
			for _, spec := range node.Specs {
				switch specNode := spec.(type) {
				case *ast.TypeSpec:
					name := specNode.Name.Name
					out.Symbols = append(out.Symbols, goSymbolFact{Name: name, Kind: "type", File: relPath, Exported: ast.IsExported(name)})
					if ast.IsExported(name) {
						out.ExportedSymbols = append(out.ExportedSymbols, name)
					}
				case *ast.ValueSpec:
					for _, nameNode := range specNode.Names {
						kind := "var"
						if node.Tok == token.CONST {
							kind = "const"
						}
						name := nameNode.Name
						out.Symbols = append(out.Symbols, goSymbolFact{Name: name, Kind: kind, File: relPath, Exported: ast.IsExported(name)})
						if ast.IsExported(name) {
							out.ExportedSymbols = append(out.ExportedSymbols, name)
						}
					}
				}
			}
		}
	}
	return out, nil
}

func inspectGoFunction(fn *ast.FuncDecl, relPath, content string, fset *token.FileSet, dir string, importAliases map[string]string, out *goPackageIndex) {
	if fn.Body == nil || fn.Name == nil {
		return
	}
	caller := dir + "." + fn.Name.Name
	if strings.Contains(strings.ToLower(fn.Name.Name), "retry") {
		out.HasRetry = true
	}
	if functionHasContextParam(fn) {
		out.HasContext = true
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
		case *ast.ForStmt:
			if node.Cond == nil {
				out.HasRetry = true
			}
		case *ast.GoStmt:
			out.HasConcurrency = true
		case *ast.ChanType:
			out.HasConcurrency = true
		case *ast.SelectStmt:
			out.HasConcurrency = true
		case *ast.RangeStmt:
			_ = node
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		chain := selectorChain(call.Fun)
		targetPkg := ""
		if ident, ok := call.Fun.(*ast.Ident); ok {
			targetPkg = dir
			chain = ident.Name
		} else if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if pkgIdent, ok := sel.X.(*ast.Ident); ok {
				if importPath := importAliases[pkgIdent.Name]; importPath != "" && strings.HasPrefix(importPath, "") {
					targetPkg = importPath
				}
			}
		}
		if chain != "" {
			out.Calls = append(out.Calls, goCallEdge{Caller: caller, Callee: chain, TargetPkgDir: targetPkg})
		}
		if isIOCall(chain) {
			out.HasExternalIO = true
			out.ExternalCalls++
			out.ResponsibilityTags = append(out.ResponsibilityTags, "external_io")
		}
		if strings.Contains(strings.ToLower(chain), "retry") {
			out.HasRetry = true
			out.ResponsibilityTags = append(out.ResponsibilityTags, "retry")
		}
		if insideRetryScope(stack, content, fset) {
			if isExternalCall(chain) {
				out.RetryScopedExternal = true
			}
			if nonIdempotentMutationChain(chain) {
				out.RetryScopedMutation = true
			}
		}
		if strings.HasSuffix(chain, ".Lock") || strings.HasSuffix(chain, ".RLock") {
			out.HasLocks = true
			out.HasConcurrency = true
			out.ResponsibilityTags = append(out.ResponsibilityTags, "concurrency")
		}
		if strings.Contains(strings.ToLower(chain), "waitgroup") || strings.HasSuffix(chain, ".Add") || strings.HasSuffix(chain, ".Done") || strings.HasSuffix(chain, ".Wait") {
			out.HasConcurrency = true
			out.ResponsibilityTags = append(out.ResponsibilityTags, "concurrency")
		}
		if metricsLikeCall(chain) {
			out.HasMetrics = true
			if fact, ok := extractMetricFact(call, chain); ok {
				out.Metrics = append(out.Metrics, fact)
			}
			out.ResponsibilityTags = append(out.ResponsibilityTags, "observability")
		}
		if traceLikeCall(chain) {
			out.HasTracing = true
			out.ResponsibilityTags = append(out.ResponsibilityTags, "observability")
		}
		if builtinValidationLikeCall(chain) {
			out.HasValidation = true
			out.ResponsibilityTags = append(out.ResponsibilityTags, "validation")
		}
		if builtinAuthLikeCall(chain) {
			out.HasAuth = true
			out.ResponsibilityTags = append(out.ResponsibilityTags, "auth")
		}
		if mutationSinkLikeChain(chain) {
			out.HasMutations = true
			out.ResponsibilityTags = append(out.ResponsibilityTags, "mutation")
		}
		if strings.Contains(strings.ToLower(chain), "query") || strings.Contains(strings.ToLower(chain), "save") || strings.Contains(strings.ToLower(chain), "store") || strings.Contains(strings.ToLower(chain), "repo") {
			out.ResponsibilityTags = append(out.ResponsibilityTags, "persistence")
		}
		if strings.Contains(strings.ToLower(chain), "run") || strings.Contains(strings.ToLower(chain), "workflow") || strings.Contains(strings.ToLower(chain), "process") || strings.Contains(strings.ToLower(chain), "orchestr") {
			out.ResponsibilityTags = append(out.ResponsibilityTags, "orchestration")
		}
		if strings.Contains(strings.ToLower(chain), "parse") || strings.Contains(strings.ToLower(chain), "decode") || strings.Contains(strings.ToLower(chain), "unmarshal") {
			out.ResponsibilityTags = append(out.ResponsibilityTags, "parsing")
		}
		if strings.Contains(strings.ToLower(chain), "format") || strings.Contains(strings.ToLower(chain), "sprintf") || strings.Contains(strings.ToLower(chain), "marshal") {
			out.ResponsibilityTags = append(out.ResponsibilityTags, "formatting")
		}
		return true
	})
}

func summarizeGoFunction(fn *ast.FuncDecl, relPath string) goFunctionSummary {
	summary := goFunctionSummary{
		Name:       fn.Name.Name,
		File:       relPath,
		HasContext: functionHasContextParam(fn),
	}
	if fn.Type == nil || fn.Body == nil {
		return summary
	}
	paramIndexes := map[string]int{}
	if fn.Type.Params != nil {
		idx := 0
		for _, field := range fn.Type.Params.List {
			for _, name := range field.Names {
				summary.ParamNames = append(summary.ParamNames, name.Name)
				paramIndexes[name.Name] = idx
				idx++
			}
		}
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ReturnStmt:
			for _, result := range node.Results {
				if indexes := referencedParamIndexes(result, paramIndexes); len(indexes) > 0 {
					summary.ReturnsParamIndexes = append(summary.ReturnsParamIndexes, indexes...)
					summary.ReturnsTaintedParam = true
				}
				if call, ok := result.(*ast.CallExpr); ok {
					if localCall, ok := localCallSummaryFromExpr(call, paramIndexes); ok {
						summary.ReturnedCalls = append(summary.ReturnedCalls, localCall)
					}
				}
			}
		case *ast.CallExpr:
			chain := selectorChain(node.Fun)
			if localCall, ok := localCallSummaryFromExpr(node, paramIndexes); ok {
				summary.LocalCalls = append(summary.LocalCalls, localCall)
			}
			if builtinAuthLikeCall(chain) {
				summary.Authorizes = true
			}
			if mutationSinkLikeChain(chain) {
				summary.MutatesState = true
			}
			if builtinValidationLikeCall(chain) {
				for _, arg := range node.Args {
					if idx, ok := paramIndexForExpr(arg, paramIndexes); ok {
						summary.ValidatesParamIndexes = append(summary.ValidatesParamIndexes, idx)
					}
				}
			}
			sinkKind := sinkKindForChain(chain)
			if sinkKind == "" {
				return true
			}
			for _, arg := range node.Args {
				if idx, ok := paramIndexForExpr(arg, paramIndexes); ok {
					summary.SinkParamUses = append(summary.SinkParamUses, goSinkParamUse{
						Kind:       sinkKind,
						ParamIndex: idx,
						Chain:      chain,
					})
				}
			}
		}
		return true
	})
	summary.ValidatesParamIndexes = uniqueInts(summary.ValidatesParamIndexes)
	summary.ReturnsParamIndexes = uniqueInts(summary.ReturnsParamIndexes)
	return summary
}

func referencesParam(expr ast.Expr, paramIndexes map[string]int) bool {
	return len(referencedParamIndexes(expr, paramIndexes)) > 0
}

func referencedParamIndexes(expr ast.Expr, paramIndexes map[string]int) []int {
	var out []int
	ast.Inspect(expr, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
			if idx, ok := paramIndexes[node.Name]; ok {
				out = append(out, idx)
			}
		case *ast.SelectorExpr:
			if id, ok := node.X.(*ast.Ident); ok {
				if idx, exists := paramIndexes[id.Name]; exists {
					out = append(out, idx)
				}
			}
		}
		return true
	})
	return uniqueInts(out)
}

func paramIndexForExpr(expr ast.Expr, paramIndexes map[string]int) (int, bool) {
	switch node := expr.(type) {
	case *ast.Ident:
		idx, ok := paramIndexes[node.Name]
		return idx, ok
	case *ast.SelectorExpr:
		if id, ok := node.X.(*ast.Ident); ok {
			idx, exists := paramIndexes[id.Name]
			return idx, exists
		}
	}
	return 0, false
}

func localCallSummaryFromExpr(call *ast.CallExpr, paramIndexes map[string]int) (goLocalCallSummary, bool) {
	ident, ok := call.Fun.(*ast.Ident)
	if !ok {
		return goLocalCallSummary{}, false
	}
	summary := goLocalCallSummary{Callee: ident.Name}
	for _, arg := range call.Args {
		if idx, ok := paramIndexForExpr(arg, paramIndexes); ok {
			summary.ArgParamIndexes = append(summary.ArgParamIndexes, idx)
		} else {
			summary.ArgParamIndexes = append(summary.ArgParamIndexes, -1)
		}
	}
	return summary, true
}

func sinkKindForChain(chain string) string {
	switch {
	case isSSRFSink(chain):
		return "ssrf"
	case isDeserializationCall(chain):
		return "deserialization"
	case isDangerousSinkChain(chain):
		return "sink"
	default:
		return ""
	}
}

func uniqueInts(values []int) []int {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(values))
	out := make([]int, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Ints(out)
	return out
}

func extractMetricFact(call *ast.CallExpr, chain string) (goMetricFact, bool) {
	fact := goMetricFact{Kind: metricKindForChain(chain)}
	if fact.Kind == "" {
		return goMetricFact{}, false
	}
	if len(call.Args) > 0 {
		if name, ok := metricNameFromExpr(call.Args[0]); ok {
			fact.Name = name
		}
		if strings.HasSuffix(chain, ".WithLabelValues") {
			for _, arg := range call.Args {
				if value := metricValueHint(arg); value != "" {
					fact.LabelValues = append(fact.LabelValues, value)
				}
			}
		}
	}
	if strings.HasSuffix(chain, ".With") || strings.HasSuffix(chain, ".Labels") {
		for _, arg := range call.Args {
			if key := metricLabelKeyHint(arg); key != "" {
				fact.LabelKeys = append(fact.LabelKeys, key)
			}
			if value := metricValueHint(arg); value != "" {
				fact.LabelValues = append(fact.LabelValues, value)
			}
		}
	}
	fact.LabelKeys = uniqueStrings(fact.LabelKeys)
	fact.LabelValues = uniqueStrings(fact.LabelValues)
	return fact, fact.Name != "" || len(fact.LabelValues) > 0
}

func metricKindForChain(chain string) string {
	lower := strings.ToLower(chain)
	switch {
	case strings.Contains(lower, "histogram"), strings.Contains(lower, "observe"):
		return "histogram"
	case strings.Contains(lower, "gauge"):
		return "gauge"
	case strings.Contains(lower, "counter"), strings.Contains(lower, "inc"):
		return "counter"
	case strings.Contains(lower, "withlabelvalues"), strings.Contains(lower, "labels"), strings.Contains(lower, "metric"):
		return "metric"
	default:
		return ""
	}
}

func metricNameFromExpr(expr ast.Expr) (string, bool) {
	switch node := expr.(type) {
	case *ast.BasicLit:
		if node.Kind == token.STRING {
			return strings.Trim(node.Value, `"`+"`"), true
		}
	case *ast.Ident:
		return node.Name, true
	}
	return "", false
}

func metricValueHint(expr ast.Expr) string {
	switch node := expr.(type) {
	case *ast.Ident:
		return node.Name
	case *ast.SelectorExpr:
		return selectorChain(node)
	case *ast.BasicLit:
		if node.Kind == token.STRING {
			return strings.Trim(node.Value, `"`+"`")
		}
	}
	return ""
}

func metricLabelKeyHint(expr ast.Expr) string {
	if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		value := strings.Trim(lit.Value, `"`+"`")
		if strings.Contains(value, "_") || strings.Contains(value, "-") || strings.Contains(strings.ToLower(value), "id") || strings.Contains(strings.ToLower(value), "path") {
			return value
		}
	}
	return ""
}

func uniqueMetricFacts(values []goMetricFact) []goMetricFact {
	if len(values) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]goMetricFact, 0, len(values))
	for _, value := range values {
		key := value.Name + "|" + value.Kind + "|" + strings.Join(value.LabelKeys, ",") + "|" + strings.Join(value.LabelValues, ",")
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, value)
	}
	return out
}

func mergeGoPackageIndex(dst, src *goPackageIndex) {
	dst.Files = append(dst.Files, src.Files...)
	dst.TestFiles = append(dst.TestFiles, src.TestFiles...)
	dst.Imports = append(dst.Imports, src.Imports...)
	dst.LocalDeps = append(dst.LocalDeps, src.LocalDeps...)
	dst.ExportedSymbols = append(dst.ExportedSymbols, src.ExportedSymbols...)
	dst.Symbols = append(dst.Symbols, src.Symbols...)
	dst.Calls = append(dst.Calls, src.Calls...)
	dst.Wrappers = append(dst.Wrappers, src.Wrappers...)
	dst.TestHelpers = append(dst.TestHelpers, src.TestHelpers...)
	dst.Examples = append(dst.Examples, src.Examples...)
	dst.Advisories = append(dst.Advisories, src.Advisories...)
	if src.RiskScore > dst.RiskScore {
		dst.RiskScore = src.RiskScore
	}
	dst.HasExternalIO = dst.HasExternalIO || src.HasExternalIO
	dst.HasRetry = dst.HasRetry || src.HasRetry
	dst.HasLocks = dst.HasLocks || src.HasLocks
	dst.UtilityLike = dst.UtilityLike || src.UtilityLike
	dst.HasContext = dst.HasContext || src.HasContext
	dst.HasConcurrency = dst.HasConcurrency || src.HasConcurrency
	dst.HasMetrics = dst.HasMetrics || src.HasMetrics
	dst.HasTracing = dst.HasTracing || src.HasTracing
	dst.HasValidation = dst.HasValidation || src.HasValidation
	dst.HasAuth = dst.HasAuth || src.HasAuth
	dst.HasMutations = dst.HasMutations || src.HasMutations
	dst.RetryScopedExternal = dst.RetryScopedExternal || src.RetryScopedExternal
	dst.RetryScopedMutation = dst.RetryScopedMutation || src.RetryScopedMutation
	dst.Metrics = append(dst.Metrics, src.Metrics...)
	dst.ResponsibilityTags = append(dst.ResponsibilityTags, src.ResponsibilityTags...)
	if dst.Layer == "" {
		dst.Layer = src.Layer
	}
	dst.ExternalCalls += src.ExternalCalls
	dst.Functions = append(dst.Functions, src.Functions...)
}

func finalizeGoIndex(index *goRepoIndex) {
	if index == nil {
		return
	}
	for _, pkg := range index.Packages {
		pkg.Files = uniqueStrings(pkg.Files)
		pkg.TestFiles = uniqueStrings(pkg.TestFiles)
		pkg.Imports = uniqueStrings(pkg.Imports)
		pkg.LocalDeps = uniqueStrings(pkg.LocalDeps)
		pkg.ExportedSymbols = uniqueStrings(pkg.ExportedSymbols)
		pkg.Wrappers = uniqueStrings(pkg.Wrappers)
		pkg.TestHelpers = uniqueStrings(pkg.TestHelpers)
		pkg.Examples = uniqueStrings(pkg.Examples)
		pkg.Advisories = uniqueStrings(pkg.Advisories)
		sort.Slice(pkg.Functions, func(i, j int) bool {
			if pkg.Functions[i].Name == pkg.Functions[j].Name {
				return pkg.Functions[i].File < pkg.Functions[j].File
			}
			return pkg.Functions[i].Name < pkg.Functions[j].Name
		})
		pkg.Metrics = uniqueMetricFacts(pkg.Metrics)
		pkg.ResponsibilityTags = uniqueStrings(pkg.ResponsibilityTags)
		sort.Slice(pkg.Symbols, func(i, j int) bool {
			if pkg.Symbols[i].Name == pkg.Symbols[j].Name {
				return pkg.Symbols[i].File < pkg.Symbols[j].File
			}
			return pkg.Symbols[i].Name < pkg.Symbols[j].Name
		})
		sort.Slice(pkg.Calls, func(i, j int) bool {
			if pkg.Calls[i].Caller == pkg.Calls[j].Caller {
				return pkg.Calls[i].Callee < pkg.Calls[j].Callee
			}
			return pkg.Calls[i].Caller < pkg.Calls[j].Caller
		})
		pkg.Patterns = minePackagePatterns(pkg)
		pkg.RiskScore = packageRiskScore(pkg)
		pkg.Advisories = packageAdvisories(pkg)
	}
}

func minePackagePatterns(pkg *goPackageIndex) []string {
	if pkg == nil {
		return nil
	}
	var patterns []string
	callCounts := map[string]int{}
	for _, edge := range pkg.Calls {
		callCounts[edge.Callee]++
	}
	for callee, count := range callCounts {
		if count >= 2 && (strings.Contains(callee, "Wrap") || strings.Contains(callee, "Client") || strings.Contains(callee, "Fixture") || strings.Contains(callee, "Helper")) {
			patterns = append(patterns, fmt.Sprintf("common helper/wrapper %s used %d times", callee, count))
		}
	}
	if len(pkg.TestFiles) > 0 {
		patterns = append(patterns, "package has colocated tests")
	}
	if pkg.HasExternalIO {
		patterns = append(patterns, "package performs external IO")
	}
	if len(pkg.Wrappers) > 0 {
		patterns = append(patterns, "approved wrappers: "+strings.Join(pkg.Wrappers, ", "))
	}
	if len(pkg.TestHelpers) > 0 {
		patterns = append(patterns, "test helpers: "+strings.Join(pkg.TestHelpers, ", "))
	}
	return uniqueStrings(patterns)
}

func moduleSummariesFromGoIndex(index *goRepoIndex) map[string]ModuleSummary {
	if index == nil {
		return nil
	}
	out := make(map[string]ModuleSummary)
	for dir, pkg := range index.Packages {
		out[dir] = ModuleSummary{
			PackagePath:       dir,
			PackageName:       pkg.Name,
			Files:             append([]string(nil), pkg.Files...),
			ExportedSymbols:   append([]string(nil), pkg.ExportedSymbols...),
			LocalDeps:         append([]string(nil), pkg.LocalDeps...),
			CalledPackages:    calledPackagesFor(pkg),
			Patterns:          append(append([]string(nil), pkg.Patterns...), "responsibilities="+strings.Join(pkg.ResponsibilityTags, ",")),
			ApprovedWrappers:  append([]string(nil), pkg.Wrappers...),
			TestHelpers:       append([]string(nil), pkg.TestHelpers...),
			Examples:          append([]string(nil), pkg.Examples...),
			Advisories:        append([]string(nil), pkg.Advisories...),
			RiskScore:         pkg.RiskScore,
			HasTests:          len(pkg.TestFiles) > 0,
			HasExternalIO:     pkg.HasExternalIO,
			HasRetry:          pkg.HasRetry,
			HasLocks:          pkg.HasLocks,
			Layer:             pkg.Layer,
			UtilityLike:       pkg.UtilityLike,
			HasContext:        pkg.HasContext,
			HasConcurrency:    pkg.HasConcurrency,
			HasMetrics:        pkg.HasMetrics,
			HasTracing:        pkg.HasTracing,
			HasValidation:     pkg.HasValidation,
			HasAuth:           pkg.HasAuth,
			HasMutations:      pkg.HasMutations,
			ExternalCallCount: pkg.ExternalCalls,
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func calledPackagesFor(pkg *goPackageIndex) []string {
	var out []string
	for _, edge := range pkg.Calls {
		if edge.TargetPkgDir == "" || edge.TargetPkgDir == pkg.Dir {
			continue
		}
		out = append(out, edge.TargetPkgDir)
	}
	return uniqueStrings(out)
}

func looksWrapperName(name string) bool {
	return strings.Contains(name, "Wrap") || strings.Contains(name, "Client") || strings.Contains(name, "Adapter")
}

func looksHelperName(name string) bool {
	return strings.Contains(name, "Helper") || strings.Contains(name, "Fixture") || strings.HasPrefix(name, "new") || strings.HasPrefix(name, "must")
}

func repoPatternsFromGoIndex(index *goRepoIndex) []string {
	if index == nil {
		return nil
	}
	var patterns []string
	for _, pkg := range index.Packages {
		patterns = append(patterns, pkg.Patterns...)
	}
	return uniqueStrings(patterns)
}

func (r *Runtime) goSemanticsArtifacts(state *runState, snapshot *WorkspaceSnapshot) ([]EvidenceArtifact, *goRepoIndex, error) {
	index, err := r.goIndexForSnapshot(state, snapshot)
	if err != nil || index == nil {
		return nil, index, err
	}
	var out []EvidenceArtifact
	for dir, summary := range moduleSummariesFromGoIndex(index) {
		key := hashStrings("go-module-summary", dir, snapshot.FolderHashes[dir], strings.Join(summary.ExportedSymbols, ","), strings.Join(summary.LocalDeps, ","), strings.Join(summary.CalledPackages, ","))
		cachePath := filepath.ToSlash(filepath.Join("artifacts", "packages", "go_module", key+".json"))
		var cached EvidenceArtifact
		if ok, err := r.loadCachedJSON(state, cachePath, &cached); err != nil {
			return nil, nil, err
		} else if ok {
			out = append(out, cached)
			continue
		}
		payload, _ := json.Marshal(summary)
		artifact := EvidenceArtifact{
			Key:             key,
			Kind:            "go_module_summary",
			Scope:           ScopePackage,
			Subject:         dir,
			SourceHash:      snapshot.FolderHashes[dir],
			Summary:         summarizeModule(summary),
			Payload:         payload,
			AnalyzerVersion: "go-module:v1",
			CreatedAt:       time.Now(),
		}
		if err := r.saveJSON(state, cachePath, &artifact); err != nil {
			return nil, nil, err
		}
		out = append(out, artifact)
	}
	return out, index, nil
}

func summarizeModule(summary ModuleSummary) string {
	parts := []string{summary.PackagePath}
	if summary.PackageName != "" {
		parts = append(parts, "pkg="+summary.PackageName)
	}
	if len(summary.ExportedSymbols) > 0 {
		parts = append(parts, "exports="+strings.Join(summary.ExportedSymbols, ","))
	}
	if len(summary.LocalDeps) > 0 {
		parts = append(parts, "deps="+strings.Join(summary.LocalDeps, ","))
	}
	if summary.HasExternalIO {
		parts = append(parts, "io=true")
	}
	if summary.HasRetry {
		parts = append(parts, "retry=true")
	}
	if summary.HasLocks {
		parts = append(parts, "locks=true")
	}
	if summary.Layer != "" {
		parts = append(parts, "layer="+summary.Layer)
	}
	if summary.UtilityLike {
		parts = append(parts, "utility=true")
	}
	if summary.HasContext {
		parts = append(parts, "ctx=true")
	}
	if summary.HasConcurrency {
		parts = append(parts, "concurrency=true")
	}
	if summary.HasMetrics {
		parts = append(parts, "metrics=true")
	}
	if summary.HasTracing {
		parts = append(parts, "tracing=true")
	}
	if summary.HasValidation {
		parts = append(parts, "validation=true")
	}
	if summary.HasAuth {
		parts = append(parts, "auth=true")
	}
	if summary.HasMutations {
		parts = append(parts, "mutations=true")
	}
	if summary.ExternalCallCount > 0 {
		parts = append(parts, fmt.Sprintf("external_calls=%d", summary.ExternalCallCount))
	}
	if summary.RiskScore > 0 {
		parts = append(parts, fmt.Sprintf("risk=%d", summary.RiskScore))
	}
	return strings.Join(parts, " ")
}

func packageRiskScore(pkg *goPackageIndex) int {
	score := 0
	if pkg.HasExternalIO {
		score += 2
	}
	if pkg.HasRetry {
		score += 2
	}
	if pkg.HasLocks {
		score += 2
	}
	if len(pkg.LocalDeps) > 4 {
		score++
	}
	if len(pkg.TestFiles) == 0 {
		score++
	}
	return score
}

func packageAdvisories(pkg *goPackageIndex) []string {
	var out []string
	if pkg.HasLocks && pkg.HasExternalIO {
		out = append(out, "package mixes locks and external IO; contention risk is elevated")
	}
	if pkg.HasRetry && pkg.HasExternalIO {
		out = append(out, "package retries external IO; watch retry amplification and cancellation behavior")
	}
	if len(pkg.TestFiles) == 0 && (pkg.HasExternalIO || pkg.HasRetry) {
		out = append(out, "package lacks nearby tests despite higher-risk behavior")
	}
	return uniqueStrings(out)
}
