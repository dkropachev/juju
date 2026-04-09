package review

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type AnalyzeResponse struct {
	Scope               map[string]string `json:"scope,omitempty"`
	Role                string            `json:"role,omitempty"`
	Layer               string            `json:"layer,omitempty"`
	StaticFacts         []string          `json:"static_facts,omitempty"`
	Constraints         []string          `json:"constraints,omitempty"`
	Hazards             []string          `json:"hazards,omitempty"`
	TestObligations     []string          `json:"test_obligations,omitempty"`
	RecommendedPatterns []string          `json:"recommended_patterns,omitempty"`
	ReviewFindings      []string          `json:"review_findings,omitempty"`
	Confidence          string            `json:"confidence,omitempty"`
	Version             string            `json:"version,omitempty"`
}

type PackedContext struct {
	Task   string            `json:"task,omitempty"`
	Paths  []string          `json:"paths,omitempty"`
	Budget int               `json:"budget,omitempty"`
	Items  []AnalyzeResponse `json:"items,omitempty"`
}

func (r *Runtime) AnalyzeFile(path string, result *RunResult) AnalyzeResponse {
	rel := filepath.ToSlash(path)
	resp := AnalyzeResponse{
		Scope:   map[string]string{"file": rel},
		Version: "v1",
	}
	if onboarding, err := r.repoOnboarding(nil); err == nil && onboarding != nil {
		if info, ok := onboarding.Files[rel]; ok {
			if resp.Role == "" {
				resp.Role = info.Role
			}
			if info.Role != "" {
				resp.StaticFacts = append(resp.StaticFacts, "repo_role="+info.Role)
			}
			if info.Reason != "" {
				resp.StaticFacts = append(resp.StaticFacts, "repo_role_reason="+info.Reason)
			}
		}
	}
	if result != nil {
		layer := inferredLayer(rel)
		if layer != "" {
			resp.Layer = layer
		}
		if sql := result.SQLSummaries[rel]; sql.Dialect != "" {
			resp.Role = "query_or_migration"
			resp.StaticFacts = append(resp.StaticFacts, "dialect="+sql.Dialect)
			if len(sql.StatementKinds) > 0 {
				resp.StaticFacts = append(resp.StaticFacts, "statements="+strings.Join(sql.StatementKinds, ","))
			}
			if len(sql.Objects) > 0 {
				resp.StaticFacts = append(resp.StaticFacts, "objects="+strings.Join(sql.Objects, ","))
			}
		}
		if dialect := result.DetectedDialects[rel]; dialect.Dialect != "" {
			resp.StaticFacts = append(resp.StaticFacts, "detected_dialect="+dialect.Dialect)
			resp.Confidence = dialect.Confidence
		}
		if strings.HasSuffix(rel, ".go") {
			if role := inferFileRoleFromPath(rel); role != "" && resp.Role == "" {
				resp.Role = role
			}
			resp.Constraints = append(resp.Constraints, r.policyConstraintsForFile(rel, layer)...)
			resp.RecommendedPatterns = append(resp.RecommendedPatterns, r.policy.Wrappers...)
		}
		for _, finding := range result.Findings {
			if finding.Subject != rel {
				continue
			}
			switch finding.ReviewTypeID {
			case "architectural":
				resp.Hazards = append(resp.Hazards, finding.Detail)
			case "qa":
				resp.TestObligations = append(resp.TestObligations, finding.Detail)
			default:
				resp.ReviewFindings = append(resp.ReviewFindings, finding.Title+": "+finding.Detail)
			}
		}
	}
	resp.StaticFacts = uniqueStrings(resp.StaticFacts)
	resp.Hazards = uniqueStrings(resp.Hazards)
	resp.Constraints = uniqueStrings(resp.Constraints)
	resp.TestObligations = uniqueStrings(resp.TestObligations)
	resp.RecommendedPatterns = uniqueStrings(resp.RecommendedPatterns)
	resp.ReviewFindings = uniqueStrings(resp.ReviewFindings)
	return resp
}

func (r *Runtime) AnalyzeModule(module string, result *RunResult) AnalyzeResponse {
	module = filepath.ToSlash(module)
	resp := AnalyzeResponse{
		Scope:   map[string]string{"module": module},
		Version: "v1",
	}
	if onboarding, err := r.repoOnboarding(nil); err == nil && onboarding != nil {
		if mod, ok := onboarding.Modules[module]; ok && len(mod.Roles) > 0 {
			resp.StaticFacts = append(resp.StaticFacts, "onboarding_roles="+strings.Join(mod.Roles, ","))
		}
	}
	if result != nil {
		if mod, ok := result.ModuleSummaries[module]; ok {
			resp.Role = "go_package"
			resp.Layer = inferredLayer(module)
			resp.StaticFacts = append(resp.StaticFacts, "package="+mod.PackageName)
			if len(mod.ExportedSymbols) > 0 {
				resp.StaticFacts = append(resp.StaticFacts, "exports="+strings.Join(mod.ExportedSymbols, ","))
			}
			if len(mod.LocalDeps) > 0 {
				resp.Constraints = append(resp.Constraints, "local_deps="+strings.Join(mod.LocalDeps, ","))
			}
			if mod.HasExternalIO {
				resp.Hazards = append(resp.Hazards, "module performs external IO")
			}
			if mod.HasRetry {
				resp.Hazards = append(resp.Hazards, "module has retry-sensitive logic")
			}
			if mod.HasLocks {
				resp.Hazards = append(resp.Hazards, "module uses locks")
			}
			resp.RecommendedPatterns = append(resp.RecommendedPatterns, mod.ApprovedWrappers...)
			resp.RecommendedPatterns = append(resp.RecommendedPatterns, mod.TestHelpers...)
			resp.RecommendedPatterns = append(resp.RecommendedPatterns, mod.Examples...)
			resp.RecommendedPatterns = append(resp.RecommendedPatterns, mod.Patterns...)
			resp.ReviewFindings = append(resp.ReviewFindings, mod.Advisories...)
			resp.Constraints = append(resp.Constraints, r.policyConstraintsForModule(module, resp.Layer)...)
			resp.RecommendedPatterns = append(resp.RecommendedPatterns, r.policy.Wrappers...)
		}
		for _, finding := range result.Findings {
			if finding.Subject != module {
				continue
			}
			switch finding.ReviewTypeID {
			case "architectural", "performance", "reliability":
				resp.Hazards = append(resp.Hazards, finding.Detail)
			case "qa":
				resp.TestObligations = append(resp.TestObligations, finding.Detail)
			default:
				resp.ReviewFindings = append(resp.ReviewFindings, finding.Title+": "+finding.Detail)
			}
		}
	}
	resp.StaticFacts = uniqueStrings(resp.StaticFacts)
	resp.Constraints = uniqueStrings(resp.Constraints)
	resp.Hazards = uniqueStrings(resp.Hazards)
	resp.TestObligations = uniqueStrings(resp.TestObligations)
	resp.RecommendedPatterns = uniqueStrings(resp.RecommendedPatterns)
	resp.ReviewFindings = uniqueStrings(resp.ReviewFindings)
	return resp
}

func (r *Runtime) AnalyzeSymbol(moduleOrFile, symbol string, result *RunResult) AnalyzeResponse {
	scope := map[string]string{"symbol": symbol}
	if moduleOrFile != "" {
		scope["target"] = filepath.ToSlash(moduleOrFile)
	}
	resp := AnalyzeResponse{Scope: scope, Version: "v1"}
	if result != nil {
		for module, mod := range result.ModuleSummaries {
			if containsString(mod.ExportedSymbols, symbol) {
				resp.Role = "go_symbol"
				resp.Layer = inferredLayer(module)
				resp.StaticFacts = append(resp.StaticFacts, "module="+module)
				resp.Constraints = append(resp.Constraints, r.policyConstraintsForModule(module, resp.Layer)...)
				resp.RecommendedPatterns = append(resp.RecommendedPatterns, r.policy.Wrappers...)
				resp.RecommendedPatterns = append(resp.RecommendedPatterns, mod.Patterns...)
			}
		}
	}
	resp.StaticFacts = uniqueStrings(resp.StaticFacts)
	resp.Constraints = uniqueStrings(resp.Constraints)
	resp.RecommendedPatterns = uniqueStrings(resp.RecommendedPatterns)
	return resp
}

func (r *Runtime) PackContext(task string, paths []string, budget int, result *RunResult) PackedContext {
	if budget <= 0 {
		budget = 16
	}
	out := PackedContext{Task: task, Paths: uniqueStrings(paths), Budget: budget}
	seenModules := map[string]struct{}{}
	for _, rel := range out.Paths {
		out.Items = append(out.Items, r.AnalyzeFile(rel, result))
		module := folderKeyForFile(rel)
		if _, ok := seenModules[module]; !ok {
			seenModules[module] = struct{}{}
			out.Items = append(out.Items, r.AnalyzeModule(module, result))
		}
	}
	if result != nil && len(result.RepoPatterns) > 0 {
		out.Items = append(out.Items, AnalyzeResponse{
			Scope:               map[string]string{"repo": "."},
			RecommendedPatterns: append([]string(nil), result.RepoPatterns...),
			Version:             "v1",
		})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		return fmt.Sprint(out.Items[i].Scope) < fmt.Sprint(out.Items[j].Scope)
	})
	remaining := budget
	for i := range out.Items {
		out.Items[i], remaining = compactAnalyzeResponse(out.Items[i], remaining)
		if remaining <= 0 {
			out.Items = out.Items[:i+1]
			break
		}
	}
	return out
}

func compactAnalyzeResponse(resp AnalyzeResponse, remaining int) (AnalyzeResponse, int) {
	if remaining <= 0 {
		resp.StaticFacts = nil
		resp.Constraints = nil
		resp.Hazards = nil
		resp.TestObligations = nil
		resp.RecommendedPatterns = nil
		resp.ReviewFindings = nil
		return resp, 0
	}
	type bucket struct {
		items *[]string
	}
	buckets := []bucket{
		{items: &resp.StaticFacts},
		{items: &resp.Constraints},
		{items: &resp.Hazards},
		{items: &resp.TestObligations},
		{items: &resp.RecommendedPatterns},
		{items: &resp.ReviewFindings},
	}
	for _, bucket := range buckets {
		items := uniqueStrings(*bucket.items)
		if len(items) > remaining {
			items = items[:remaining]
		}
		*bucket.items = items
		remaining -= len(items)
		if remaining <= 0 {
			remaining = 0
			break
		}
	}
	return resp, remaining
}

func inferFileRoleFromPath(rel string) string {
	lower := strings.ToLower(filepath.ToSlash(rel))
	switch {
	case strings.Contains(lower, "/handler/"), strings.Contains(lower, "/transport/"):
		return "transport"
	case strings.Contains(lower, "/service/"), strings.Contains(lower, "/orchestrator/"):
		return "service"
	case strings.Contains(lower, "/repo/"), strings.Contains(lower, "/repository/"), strings.Contains(lower, "/store/"):
		return "repository_impl"
	case strings.HasPrefix(lower, "cmd/"):
		return "entrypoint"
	default:
		return ""
	}
}

func (r *Runtime) policyConstraintsForFile(relPath, layer string) []string {
	if !r.policy.active() || filepath.Ext(relPath) != ".go" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(r.cwd, filepath.FromSlash(relPath)))
	if err != nil {
		return nil
	}
	var out []string
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, data, parser.ImportsOnly)
	if err == nil {
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, `"`)
			if constraint := r.policy.importConstraint(importPath, relPath, layer); constraint != "" {
				out = append(out, constraint)
			}
		}
	} else {
		for _, imp := range regexpMustCompile(`(?m)^\s*import\s+(?:[a-zA-Z0-9_]+\s+)?\"([^\"]+)\"`).FindAllStringSubmatch(string(data), -1) {
			if len(imp) < 2 {
				continue
			}
			if constraint := r.policy.importConstraint(imp[1], relPath, layer); constraint != "" {
				out = append(out, constraint)
			}
		}
	}
	if allowed := r.policy.allowedImportsFor(layer); len(allowed) > 0 {
		out = append(out, "layer "+layer+" may import only: "+strings.Join(allowed, ", "))
	}
	if len(r.policy.Security.BannedAPIs) > 0 {
		out = append(out, "avoid banned APIs: "+strings.Join(r.policy.Security.BannedAPIs, ", "))
	}
	return uniqueStrings(out)
}

func (r *Runtime) policyConstraintsForModule(module, layer string) []string {
	if !r.policy.active() {
		return nil
	}
	var out []string
	if allowed := r.policy.allowedImportsFor(layer); len(allowed) > 0 {
		out = append(out, "layer "+layer+" may import only: "+strings.Join(allowed, ", "))
	}
	if len(r.policy.QA.RequireTestsFor) > 0 {
		out = append(out, "qa requirements: "+strings.Join(r.policy.QA.RequireTestsFor, ", "))
	}
	if len(r.policy.Performance.HotPathTags) > 0 {
		out = append(out, "performance hot-path tags: "+strings.Join(r.policy.Performance.HotPathTags, ", "))
	}
	if len(r.policy.Wrappers) > 0 {
		out = append(out, "approved wrappers: "+strings.Join(r.policy.Wrappers, ", "))
	}
	return uniqueStrings(out)
}
