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

var packagePatternRuleSpecs = map[string]patternRuleSpec{
	"arch_cycle_detection": {
		RuleID:      "arch_cycle_detection",
		ReviewType:  "architectural",
		Scope:       ScopePackage,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Package import cycle",
		PassSummary: "No local package import cycles detected.",
		Analyzer:    "arch-cycles:v1",
		Confidence:  "high",
	},
	"qa_missing_tests": {
		RuleID:      "qa_missing_tests",
		ReviewType:  "qa",
		Scope:       ScopePackage,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Package without tests",
		PassSummary: "Nearby package tests are present.",
		Analyzer:    "qa-missing-tests:v1",
		Confidence:  "high",
	},
	"qa_no_negative_tests": {
		RuleID:      "qa_no_negative_tests",
		ReviewType:  "qa",
		Scope:       ScopePackage,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "Missing negative-path tests",
		PassSummary: "Negative-path test naming signals are present.",
		Analyzer:    "qa-negative-tests:v1",
		Confidence:  "medium",
	},
}

type packageScanInfo struct {
	Dir           string
	CodeFiles     []string
	TestFiles     []string
	NegativeTests bool
	LocalImports  map[string]struct{}
}

func loadModulePath(cwd string) (string, error) {
	data, err := os.ReadFile(filepath.Join(cwd, "go.mod"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("read go.mod: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module ")), nil
		}
	}
	return "", nil
}

func (r *Runtime) packageLowEffortArtifacts(state *runState, snapshot *WorkspaceSnapshot) ([]EvidenceArtifact, error) {
	if snapshot == nil {
		return nil, nil
	}
	packages, err := r.collectPackageScanInfo(snapshot)
	if err != nil {
		return nil, err
	}

	var out []EvidenceArtifact
	pkgDirs := make([]string, 0, len(packages))
	for dir := range packages {
		pkgDirs = append(pkgDirs, dir)
	}
	sort.Strings(pkgDirs)

	for _, dir := range pkgDirs {
		info := packages[dir]
		if len(info.CodeFiles) == 0 {
			continue
		}
		hash := snapshot.FolderHashes[dir]
		missingTests := []string(nil)
		if len(info.TestFiles) == 0 && !strings.HasPrefix(dir, "cmd") {
			missingTests = []string{"package has Go implementation files but no nearby *_test.go files"}
		}
		if artifact, ok, err := r.patternArtifact(state, packagePatternRuleSpecs["qa_missing_tests"], dir, hash, hash, missingTests); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}

		noNegative := []string(nil)
		if len(info.TestFiles) > 0 && !info.NegativeTests {
			noNegative = []string{"package has tests but no obvious negative-path test names"}
		}
		if artifact, ok, err := r.patternArtifact(state, packagePatternRuleSpecs["qa_no_negative_tests"], dir, hash, hash, noNegative); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}
	}

	for _, cycle := range detectPackageCycles(packages) {
		cycleHash := hashStrings(cycle...)
		detail := fmt.Sprintf("local import cycle: %s", strings.Join(append(cycle, cycle[0]), " -> "))
		for _, dir := range cycle {
			hash := snapshot.FolderHashes[dir]
			if artifact, ok, err := r.patternArtifact(state, packagePatternRuleSpecs["arch_cycle_detection"], dir, hash, cycleHash, []string{detail}); err != nil {
				return nil, err
			} else if ok {
				out = append(out, artifact)
			}
		}
	}
	return out, nil
}

func (r *Runtime) collectPackageScanInfo(snapshot *WorkspaceSnapshot) (map[string]*packageScanInfo, error) {
	out := map[string]*packageScanInfo{}
	for _, rel := range sortedFilePaths(snapshot) {
		if filepath.Ext(rel) != ".go" {
			continue
		}
		absPath := filepath.Join(r.cwd, filepath.FromSlash(rel))
		data, err := os.ReadFile(absPath)
		if err != nil {
			return nil, err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, rel, data, 0)
		if err != nil {
			continue
		}
		dir := folderKeyForFile(rel)
		info := out[dir]
		if info == nil {
			info = &packageScanInfo{Dir: dir, LocalImports: map[string]struct{}{}}
			out[dir] = info
		}
		if strings.HasSuffix(rel, "_test.go") {
			info.TestFiles = append(info.TestFiles, rel)
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name == nil {
					continue
				}
				if strings.HasPrefix(fn.Name.Name, "Test") && looksNegativeTestName(fn.Name.Name) {
					info.NegativeTests = true
				}
			}
			continue
		}
		info.CodeFiles = append(info.CodeFiles, rel)
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, `"`)
			if isLocalImport(r.modulePath, importPath) {
				info.LocalImports[importPathToRel(r.modulePath, importPath)] = struct{}{}
			}
		}
	}
	return out, nil
}

func detectPackageCycles(packages map[string]*packageScanInfo) [][]string {
	index := 0
	indexByNode := map[string]int{}
	lowLink := map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var cycles [][]string

	var strongConnect func(string)
	strongConnect = func(node string) {
		indexByNode[node] = index
		lowLink[node] = index
		index++
		stack = append(stack, node)
		onStack[node] = true

		neighbors := sortedImportDirs(packages[node])
		for _, next := range neighbors {
			if _, ok := packages[next]; !ok {
				continue
			}
			if _, seen := indexByNode[next]; !seen {
				strongConnect(next)
				if lowLink[next] < lowLink[node] {
					lowLink[node] = lowLink[next]
				}
			} else if onStack[next] && indexByNode[next] < lowLink[node] {
				lowLink[node] = indexByNode[next]
			}
		}

		if lowLink[node] != indexByNode[node] {
			return
		}
		var component []string
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[last] = false
			component = append(component, last)
			if last == node {
				break
			}
		}
		if len(component) > 1 {
			sort.Strings(component)
			cycles = append(cycles, component)
			return
		}
		only := component[0]
		for _, next := range sortedImportDirs(packages[only]) {
			if next == only {
				cycles = append(cycles, component)
				return
			}
		}
	}

	keys := make([]string, 0, len(packages))
	for key := range packages {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, seen := indexByNode[key]; !seen {
			strongConnect(key)
		}
	}
	return cycles
}

func sortedImportDirs(info *packageScanInfo) []string {
	if info == nil {
		return nil
	}
	out := make([]string, 0, len(info.LocalImports))
	for dir := range info.LocalImports {
		out = append(out, dir)
	}
	sort.Strings(out)
	return out
}
