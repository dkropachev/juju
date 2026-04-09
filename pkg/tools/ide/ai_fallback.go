package ide

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dkropachev/juju/pkg/domain"
)

// AIFallbackInvestigator is used for languages that don't have
// a native type-aware investigator. It collects relevant code
// via text search and packages it so the model can reason about it.
type AIFallbackInvestigator struct {
	dir string
}

// NewAIFallbackInvestigator creates a fallback investigator for non-Go projects.
func NewAIFallbackInvestigator(dir string) *AIFallbackInvestigator {
	return &AIFallbackInvestigator{dir: dir}
}

// Investigate performs a best-effort investigation using text search
// and returns a result that asks the model to do the type-aware
// reasoning itself, giving it the relevant code context.
func (a *AIFallbackInvestigator) Investigate(input *Input) *Result {
	result := &Result{
		Query: ResultQuery{
			Mode:   input.Mode,
			Symbol: input.Symbol,
			Path:   input.Path,
		},
	}

	lang := detectLanguage(a.dir)

	switch input.Mode {
	case ModeSummary:
		return a.summary(input, lang)
	case ModeReferences:
		return a.references(input, lang)
	case ModeDependencies:
		return a.dependencies(input, lang)
	default:
		// For chain/reverse_chain/implementors/call_graph, we can't do
		// type-aware analysis. Return an error with guidance.
		result.TooLarge = &TooLargeError{
			Message: fmt.Sprintf(
				"The '%s' mode requires type-aware analysis which is only available for Go projects. "+
					"The current project appears to be %s. "+
					"You can still investigate by combining simpler queries.",
				input.Mode, lang,
			),
			Suggestions: a.buildFallbackSuggestions(input, lang),
		}
		return result
	}
}

// summary collects the definition of a symbol using text search.
func (a *AIFallbackInvestigator) summary(input *Input, lang string) *Result {
	result := &Result{
		Query: ResultQuery{Mode: input.Mode, Symbol: input.Symbol},
	}

	// Use ripgrep-style patterns to find definitions
	patterns := a.definitionPatterns(input.Symbol, lang)
	var entries []ResultEntry

	for _, pattern := range patterns {
		found := a.searchFiles(pattern, input.Path, input.IncludeTests)
		entries = append(entries, found...)
	}

	result.Results = entries
	result.Total = len(entries)

	if len(entries) == 0 {
		result.TooLarge = &TooLargeError{
			Message:     fmt.Sprintf("Could not find definition of %q using text search.", input.Symbol),
			Suggestions: a.buildFallbackSuggestions(input, lang),
		}
	}

	return result
}

// references finds text occurrences of a symbol name.
func (a *AIFallbackInvestigator) references(input *Input, lang string) *Result {
	result := &Result{
		Query: ResultQuery{Mode: input.Mode, Symbol: input.Symbol},
	}

	// Simple text search for the symbol name
	parts := strings.Split(input.Symbol, ".")
	searchTerm := parts[len(parts)-1] // Use the last part (method/function name)

	entries := a.searchFiles(searchTerm, input.Path, input.IncludeTests)
	result.Results = entries
	result.Total = len(entries)

	// Add a note that these are text matches, not type-aware
	if len(entries) > 0 {
		result.Results[0].DocComment = fmt.Sprintf(
			"NOTE: These are text-based matches for %q in a %s project. "+
				"They may include false positives (comments, strings, similarly-named symbols). "+
				"Use your judgment to determine which are actual references.",
			searchTerm, lang,
		)
	}

	return result
}

// dependencies lists imports/requires for a file or module.
func (a *AIFallbackInvestigator) dependencies(input *Input, lang string) *Result {
	result := &Result{
		Query: ResultQuery{Mode: input.Mode, Path: input.Path},
	}

	// Try to find import/require statements
	patterns := a.importPatterns(lang)
	var entries []ResultEntry

	for _, pattern := range patterns {
		found := a.searchFiles(pattern, input.Path, input.IncludeTests)
		entries = append(entries, found...)
	}

	result.Results = entries
	result.Total = len(entries)

	return result
}

// searchFiles does a simple text search across project files.
func (a *AIFallbackInvestigator) searchFiles(pattern, scopePath string, includeTests bool) []ResultEntry {
	searchDir := a.dir
	if scopePath != "" {
		searchDir = filepath.Join(a.dir, scopePath)
	}

	var results []ResultEntry

	_ = filepath.Walk(searchDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}

		// Skip non-source files
		ext := filepath.Ext(path)
		if !isSourceExt(ext) {
			return nil
		}

		// Skip test files if not included
		if !includeTests && isTestFilePath(path) {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}

		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if strings.Contains(line, pattern) {
				rel, _ := filepath.Rel(a.dir, path)
				results = append(results, ResultEntry{
					File:    rel,
					Line:    i + 1,
					Snippet: strings.TrimSpace(line),
					IsTest:  isTestFilePath(path),
				})
			}
		}

		return nil
	})

	return results
}

// definitionPatterns returns language-specific patterns that match definitions.
func (a *AIFallbackInvestigator) definitionPatterns(symbol, lang string) []string {
	parts := strings.Split(symbol, ".")
	name := parts[len(parts)-1]

	switch lang {
	case "python":
		return []string{
			"def " + name,
			"class " + name,
		}
	case "javascript", "typescript":
		return []string{
			"function " + name,
			"class " + name,
			name + " =",
			"const " + name,
			"let " + name,
			"var " + name,
		}
	case "rust":
		return []string{
			"fn " + name,
			"struct " + name,
			"trait " + name,
			"impl " + name,
			"enum " + name,
		}
	case "java", "kotlin":
		return []string{
			"class " + name,
			"interface " + name,
			" " + name + "(",
		}
	default:
		return []string{name}
	}
}

// importPatterns returns language-specific import statement patterns.
func (a *AIFallbackInvestigator) importPatterns(lang string) []string {
	switch lang {
	case "python":
		return []string{"import ", "from "}
	case "javascript", "typescript":
		return []string{"import ", "require(", "from '", "from \""}
	case "rust":
		return []string{"use ", "mod ", "extern crate"}
	case "java":
		return []string{"import "}
	case "kotlin":
		return []string{"import "}
	default:
		return []string{"import", "require", "include", "use"}
	}
}

// buildFallbackSuggestions creates actionable fallback options.
func (a *AIFallbackInvestigator) buildFallbackSuggestions(input *Input, lang string) []FallbackOption {
	parts := strings.Split(input.Symbol, ".")
	searchTerm := parts[len(parts)-1]

	suggestions := []FallbackOption{
		{
			Description: fmt.Sprintf(
				"Use 'references' mode to find all text occurrences of %q. "+
					"This gives you every file and line where the name appears. "+
					"You can then read those locations to determine which are actual call sites vs definitions vs comments.",
				searchTerm,
			),
			Tool: "investigate",
			Params: mustJSON(Input{
				Mode:         ModeReferences,
				Symbol:       input.Symbol,
				Path:         input.Path,
				IncludeTests: input.IncludeTests,
			}),
		},
		{
			Description: fmt.Sprintf(
				"Use 'summary' mode to find the definition of %q. "+
					"This searches for %s-specific definition patterns (like 'def', 'class', 'function') "+
					"to locate where the symbol is declared, including its signature and surrounding code.",
				input.Symbol, lang,
			),
			Tool: "investigate",
			Params: mustJSON(Input{
				Mode:         ModeSummary,
				Symbol:       input.Symbol,
				Path:         input.Path,
				IncludeTests: input.IncludeTests,
			}),
		},
		{
			Description: fmt.Sprintf(
				"Use fs_search with a regex pattern to find %q with more context. "+
					"This is faster than investigate for simple pattern matching "+
					"and lets you control the regex precisely. "+
					"Use -A and -B flags for surrounding lines.",
				searchTerm,
			),
			Tool: "fs_search",
			Params: mustJSON(map[string]interface{}{
				"pattern":     searchTerm,
				"path":        input.Path,
				"output_mode": "content",
				"-n":          true,
				"-C":          3,
			}),
		},
	}

	// Add chain-specific suggestions
	if input.Mode == ModeChain || input.Mode == ModeReverseChain || input.Mode == ModeCallGraph {
		suggestions = append(suggestions, FallbackOption{
			Description: fmt.Sprintf(
				"Use the 'sage' research agent tool to perform a deep investigation. "+
					"Ask it to trace the call chain of %q across the codebase. "+
					"The research agent can read multiple files and reason about the code flow, "+
					"effectively doing the type-aware analysis that the investigate tool cannot do for %s code.",
				input.Symbol, lang,
			),
			Tool: "sage",
			Params: mustJSON(map[string]interface{}{
				"tasks": []string{
					fmt.Sprintf("Trace all callers and callees of %q in the %s codebase at %s. "+
						"For each call site, report the file path, line number, enclosing function, "+
						"and the actual line of code. Follow the chain %d levels deep.",
						input.Symbol, lang, input.Path, defaultDepth(input.Depth)),
				},
			}),
		})
	}

	return suggestions
}

func defaultDepth(d *int) int {
	if d != nil {
		return *d
	}
	return 3
}

func mustJSON(v interface{}) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}

func detectLanguage(dir string) string {
	checks := map[string][]string{
		"go":         {"go.mod"},
		"python":     {"setup.py", "pyproject.toml", "requirements.txt"},
		"javascript": {"package.json"},
		"typescript": {"tsconfig.json"},
		"rust":       {"Cargo.toml"},
		"java":       {"pom.xml", "build.gradle"},
		"kotlin":     {"build.gradle.kts"},
	}

	for lang, markers := range checks {
		for _, marker := range markers {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return lang
			}
		}
	}
	return "unknown"
}

func isSourceExt(ext string) bool {
	switch ext {
	case ".go", ".py", ".js", ".ts", ".tsx", ".jsx", ".rs", ".java", ".kt", ".rb",
		".c", ".cpp", ".h", ".hpp", ".cs", ".swift", ".scala", ".lua", ".sh", ".bash",
		".php", ".pl", ".pm", ".r", ".R", ".m", ".mm", ".dart", ".ex", ".exs",
		".zig", ".nim", ".v", ".odin":
		return true
	}
	return false
}

func isTestFilePath(path string) bool {
	base := filepath.Base(path)
	return strings.HasSuffix(base, "_test.go") ||
		strings.HasPrefix(base, "test_") ||
		strings.HasSuffix(base, "_test.py") ||
		strings.HasSuffix(base, ".test.js") ||
		strings.HasSuffix(base, ".test.ts") ||
		strings.HasSuffix(base, ".spec.js") ||
		strings.HasSuffix(base, ".spec.ts") ||
		strings.Contains(path, "/test/") ||
		strings.Contains(path, "/tests/") ||
		strings.HasPrefix(path, "tests/") ||
		strings.HasPrefix(path, "test/") ||
		strings.Contains(path, "/__tests__/")
}

// --- Investigator interface methods for AIFallbackInvestigator ---
// These allow AIFallbackInvestigator to satisfy the Investigator interface
// so it can be used as a drop-in replacement when LSP/native isn't available.

func (a *AIFallbackInvestigator) References(symbol string, includeTests bool) ([]ResultEntry, error) {
	parts := strings.Split(symbol, ".")
	searchTerm := parts[len(parts)-1]
	entries := a.searchFiles(searchTerm, "", includeTests)
	return entries, nil
}

func (a *AIFallbackInvestigator) Implementors(symbol string, includeTests bool) ([]ResultEntry, error) {
	lang := detectLanguage(a.dir)
	result := a.Investigate(&Input{Mode: ModeImplementors, Symbol: symbol, IncludeTests: includeTests})
	if result.TooLarge != nil {
		return nil, fmt.Errorf("implementors requires type-aware analysis not available for %s: use LSP or Go native", lang)
	}
	return result.Results, nil
}

func (a *AIFallbackInvestigator) Summary(symbol string) (*SymbolInfo, error) {
	lang := detectLanguage(a.dir)
	patterns := a.definitionPatterns(symbol, lang)
	var entries []ResultEntry
	for _, pattern := range patterns {
		found := a.searchFiles(pattern, "", false)
		entries = append(entries, found...)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("could not find definition of %q via text search", symbol)
	}
	parts := strings.Split(symbol, ".")
	return &SymbolInfo{
		Name:    parts[len(parts)-1],
		Package: strings.Join(parts[:len(parts)-1], "."),
		Kind:    "unknown",
		File:    entries[0].File,
		Line:    entries[0].Line,
	}, nil
}

func (a *AIFallbackInvestigator) Chain(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	lang := detectLanguage(a.dir)
	return nil, fmt.Errorf("chain mode requires type-aware analysis not available for %s: use LSP or Go native", lang)
}

func (a *AIFallbackInvestigator) ReverseChain(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	lang := detectLanguage(a.dir)
	return nil, fmt.Errorf("reverse_chain mode requires type-aware analysis not available for %s: use LSP or Go native", lang)
}

func (a *AIFallbackInvestigator) CallGraph(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	lang := detectLanguage(a.dir)
	return nil, fmt.Errorf("call_graph mode requires type-aware analysis not available for %s: use LSP or Go native", lang)
}

func (a *AIFallbackInvestigator) Dependencies(pkgPath string) (*DepsInfo, error) {
	lang := detectLanguage(a.dir)
	return getDependencies(a.dir, lang, pkgPath)
}

func (a *AIFallbackInvestigator) Rename(symbol, newName string) ([]TextEditEntry, error) {
	lang := detectLanguage(a.dir)
	return nil, fmt.Errorf("rename requires type-aware analysis not available for %s: use LSP or Go native", lang)
}

func (a *AIFallbackInvestigator) CodeActions(path string, line, column int) ([]CodeActionEntry, error) {
	lang := detectLanguage(a.dir)
	return nil, fmt.Errorf("code_action requires type-aware analysis not available for %s: use LSP or Go native", lang)
}

func (a *AIFallbackInvestigator) Format(path string, line, column, endLine, endColumn *int) ([]TextEditEntry, error) {
	lang := detectLanguage(a.dir)
	return nil, fmt.Errorf("format requires type-aware analysis not available for %s: use LSP or Go native", lang)
}

// NewErrorResult creates a result with a TooLargeError.
// Used by the tool implementation when Go analysis also fails.
func NewErrorResult(query ResultQuery, message string, suggestions []FallbackOption) *Result {
	return &Result{
		Query: query,
		TooLarge: &TooLargeError{
			Message:     message,
			Suggestions: suggestions,
		},
	}
}

// ErrorToolOutput creates a domain.ToolOutput from an investigation error,
// formatted so the model gets actionable fallback suggestions.
func ErrorToolOutput(err *TooLargeError) domain.ToolOutput {
	var sb strings.Builder
	sb.WriteString(err.Message)
	sb.WriteString("\n\nHere are lighter alternatives you can try:\n\n")

	for i, s := range err.Suggestions {
		sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, s.Description))
		sb.WriteString(fmt.Sprintf("   Tool: %s\n", s.Tool))
		sb.WriteString(fmt.Sprintf("   Params: %s\n\n", string(s.Params)))
	}

	return domain.NewErrorToolOutput(sb.String())
}
