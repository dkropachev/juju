package ide

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dkropachev/juju/pkg/domain"
)

const toolName = "ide"

// IDETool implements the tools.Tool and tools.ToolWithStats interfaces for code intelligence.
type IDETool struct {
	dir         string
	initializer *ProjectInitializer
	mu          sync.Mutex
	queryCount  map[string]int
	langCount   map[string]int
	totalCalls  int
	errorCount  int
}

// NewIDETool creates the ide tool for the given working directory.
func NewIDETool(dir string) *IDETool {
	return &IDETool{
		dir: dir,
		initializer: NewProjectInitializer(InitializerConfig{
			ProjectDir: dir,
		}),
		queryCount: make(map[string]int),
		langCount:  make(map[string]int),
	}
}

// Close shuts down any running containers and cleans up resources.
func (t *IDETool) Close() {
	if t.initializer != nil {
		t.initializer.Close()
	}
}

// Name returns the tool name.
func (t *IDETool) Name() domain.ToolName {
	return domain.ToolName(toolName)
}

// Definition returns the tool schema for LLM consumption.
func (t *IDETool) Definition() domain.ToolDefinition {
	schema := t.Schema()
	return domain.ToolDefinition{
		Name:        domain.ToolName(toolName),
		Description: t.Description(),
		InputSchema: schema,
	}
}

// Execute runs the investigation.
func (t *IDETool) Execute(ctx context.Context, call domain.ToolCallFull) domain.ToolResult {
	var input Input
	if err := json.Unmarshal(call.Arguments, &input); err != nil {
		return domain.NewToolResult(call.Name, call.CallID,
			domain.NewErrorToolOutput(fmt.Sprintf("invalid input: %v", err)))
	}

	// Validate required fields per mode
	if input.Mode == "" {
		return domain.NewToolResult(call.Name, call.CallID,
			domain.NewErrorToolOutput("'mode' is required"))
	}
	needsSymbol := input.Mode != ModeDependencies && input.Mode != ModeDiagnostics &&
		input.Mode != ModeFormat && input.Mode != ModeCompletions &&
		input.Mode != ModeSignature && input.Mode != ModeCodeAction
	if needsSymbol && input.Symbol == "" {
		return domain.NewToolResult(call.Name, call.CallID,
			domain.NewErrorToolOutput("'symbol' is required for mode '"+string(input.Mode)+"'"))
	}
	if input.Mode == ModeRename && input.NewName == "" {
		return domain.NewToolResult(call.Name, call.CallID,
			domain.NewErrorToolOutput("'new_name' is required for 'rename' mode"))
	}
	if (input.Mode == ModeCodeAction || input.Mode == ModeSignature || input.Mode == ModeCompletions) && (input.Path == "" || input.Line == nil || input.Column == nil) {
		return domain.NewToolResult(call.Name, call.CallID,
			domain.NewErrorToolOutput("'path', 'line', and 'column' are required for position-based modes"))
	}
	if input.Mode == ModeFormat && input.Path == "" {
		return domain.NewToolResult(call.Name, call.CallID,
			domain.NewErrorToolOutput("'path' is required for 'format' mode"))
	}

	// Default depth
	depth := 3
	if input.Depth != nil {
		depth = *input.Depth
	}

	// Track stats
	t.totalCalls++
	t.queryCount[string(input.Mode)]++
	if input.Language != "" {
		t.langCount[input.Language]++
	}

	// Determine which language to investigate.
	// If the model specified one, use it. Otherwise, discover from project.
	lang := input.Language
	if lang == "" {
		if err := t.initializer.Initialize(); err == nil && t.initializer.Profile() != nil {
			lang = t.initializer.Profile().PrimaryLanguage()
		} else {
			lang = detectLanguage(t.dir)
		}
	}

	// Use the initializer to get the right investigator (native Go, container LSP, or AI fallback).
	var result *Result
	inv, cleanup, err := t.initializer.GetInvestigator(lang, input.Branch)
	if err != nil {
		// Total failure — fall back to Go native or AI
		if lang == "go" {
			result = t.executeGo(ctx, &input, depth)
		} else {
			fb := NewAIFallbackInvestigator(t.dir)
			result = fb.Investigate(&input)
		}
	} else {
		defer cleanup()
		result = t.executeWithInvestigator(inv, &input, lang, depth)
	}

	// Check size budget
	resultJSON, _ := json.Marshal(result)
	if len(resultJSON) > MaxResultBytes && result.TooLarge == nil {
		result = t.buildTooLargeResult(&input, len(resultJSON), lang)
	}

	// Serialize result
	output, err2 := json.MarshalIndent(result, "", "  ")
	if err2 != nil {
		return domain.NewToolResult(call.Name, call.CallID,
			domain.NewErrorToolOutput(fmt.Sprintf("failed to serialize result: %v", err2)))
	}

	// If there's a too_large error, return it as an error output
	// so the model knows to try alternatives
	if result.TooLarge != nil {
		return domain.NewToolResult(call.Name, call.CallID,
			ErrorToolOutput(result.TooLarge))
	}

	return domain.NewToolResult(call.Name, call.CallID,
		domain.NewTextToolOutput(string(output)))
}

// executeWithInvestigator runs the investigation using the Investigator interface.
// This is the unified path that works with any backend (Go native, LSP, container, AI fallback).
func (t *IDETool) executeWithInvestigator(inv Investigator, input *Input, lang string, depth int) *Result {
	query := ResultQuery{
		Mode:   input.Mode,
		Symbol: input.Symbol,
		Path:   input.Path,
		Depth:  depth,
	}

	fb := NewAIFallbackInvestigator(t.dir)
	makeErr := func(msg string) *Result {
		return &Result{Query: query, TooLarge: &TooLargeError{
			Message:     msg,
			Suggestions: fb.buildFallbackSuggestions(input, lang),
		}}
	}

	switch input.Mode {
	case ModeReferences:
		entries, err := inv.References(input.Symbol, input.IncludeTests)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to find references: %v", err))
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeImplementors:
		entries, err := inv.Implementors(input.Symbol, input.IncludeTests)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to find implementors: %v", err))
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeChain:
		entries, err := inv.Chain(input.Symbol, depth, input.IncludeTests)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to build call chain: %v", err))
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeReverseChain:
		entries, err := inv.ReverseChain(input.Symbol, depth, input.IncludeTests)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to build reverse chain: %v", err))
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeCallGraph:
		entries, err := inv.CallGraph(input.Symbol, depth, input.IncludeTests)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to build call graph: %v", err))
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeDependencies:
		deps, err := inv.Dependencies(input.Path)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to find dependencies: %v", err))
		}
		return &Result{Query: query, Deps: deps, Total: len(deps.Imports) + len(deps.ImportedBy)}

	case ModeSummary:
		info, err := inv.Summary(input.Symbol)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to summarize: %v", err))
		}
		return &Result{Query: query, Summary: info, Total: 1}

	case ModeRename:
		edits, err := inv.Rename(input.Symbol, input.NewName)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to rename: %v", err))
		}
		return &Result{Query: query, Edits: edits, Total: len(edits)}

	case ModeCodeAction:
		actions, err := inv.CodeActions(input.Path, derefInt(input.Line), derefInt(input.Column))
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to get code actions: %v", err))
		}
		return &Result{Query: query, CodeActions: actions, Total: len(actions)}

	case ModeFormat:
		edits, err := inv.Format(input.Path, input.Line, input.Column, input.EndLine, input.EndCol)
		if err != nil {
			return makeErr(fmt.Sprintf("Failed to format: %v", err))
		}
		return &Result{Query: query, Edits: edits, Total: len(edits)}

	default:
		return &Result{Query: query, TooLarge: &TooLargeError{
			Message: fmt.Sprintf("Unknown mode %q. Available modes: summary, references, definition, type_definition, implementors, chain, reverse_chain, call_graph, dependencies, diagnostics, rename, code_action, completions, signature, format, type_hierarchy", input.Mode),
		}}
	}
}

// executeGo runs the Go-specific type-aware investigator.
func (t *IDETool) executeGo(ctx context.Context, input *Input, depth int) *Result {
	query := ResultQuery{
		Mode:   input.Mode,
		Symbol: input.Symbol,
		Path:   input.Path,
		Depth:  depth,
	}

	gi, err := NewGoInvestigator(t.dir)
	if err != nil {
		// Fall back to AI investigator if Go loading fails
		fb := NewAIFallbackInvestigator(t.dir)
		result := fb.Investigate(input)
		result.Query = query
		return result
	}

	switch input.Mode {
	case ModeReferences:
		entries, err := gi.References(input.Symbol, input.IncludeTests)
		if err != nil {
			return &Result{Query: query, TooLarge: &TooLargeError{
				Message:     fmt.Sprintf("Failed to find references: %v", err),
				Suggestions: NewAIFallbackInvestigator(t.dir).buildFallbackSuggestions(input, "go"),
			}}
		}
		if input.IncludeBody {
			t.attachFunctionBodies(gi, entries)
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeImplementors:
		entries, err := gi.Implementors(input.Symbol, input.IncludeTests)
		if err != nil {
			return &Result{Query: query, TooLarge: &TooLargeError{
				Message:     fmt.Sprintf("Failed to find implementors: %v", err),
				Suggestions: NewAIFallbackInvestigator(t.dir).buildFallbackSuggestions(input, "go"),
			}}
		}
		if input.IncludeBody {
			t.attachFunctionBodies(gi, entries)
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeChain:
		entries, err := gi.Chain(input.Symbol, depth, input.IncludeTests)
		if err != nil {
			return &Result{Query: query, TooLarge: &TooLargeError{
				Message:     fmt.Sprintf("Failed to build call chain: %v", err),
				Suggestions: NewAIFallbackInvestigator(t.dir).buildFallbackSuggestions(input, "go"),
			}}
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeReverseChain:
		entries, err := gi.ReverseChain(input.Symbol, depth, input.IncludeTests)
		if err != nil {
			return &Result{Query: query, TooLarge: &TooLargeError{
				Message:     fmt.Sprintf("Failed to build reverse chain: %v", err),
				Suggestions: NewAIFallbackInvestigator(t.dir).buildFallbackSuggestions(input, "go"),
			}}
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeCallGraph:
		entries, err := gi.CallGraph(input.Symbol, depth, input.IncludeTests)
		if err != nil {
			return &Result{Query: query, TooLarge: &TooLargeError{
				Message:     fmt.Sprintf("Failed to build call graph: %v", err),
				Suggestions: NewAIFallbackInvestigator(t.dir).buildFallbackSuggestions(input, "go"),
			}}
		}
		return &Result{Query: query, Results: entries, Total: len(entries)}

	case ModeDependencies:
		deps, err := gi.Dependencies(input.Path)
		if err != nil {
			return &Result{Query: query, TooLarge: &TooLargeError{
				Message:     fmt.Sprintf("Failed to find dependencies: %v", err),
				Suggestions: NewAIFallbackInvestigator(t.dir).buildFallbackSuggestions(input, "go"),
			}}
		}
		return &Result{Query: query, Deps: deps, Total: len(deps.Imports) + len(deps.ImportedBy)}

	case ModeSummary:
		info, err := gi.Summary(input.Symbol)
		if err != nil {
			return &Result{Query: query, TooLarge: &TooLargeError{
				Message:     fmt.Sprintf("Failed to summarize: %v", err),
				Suggestions: NewAIFallbackInvestigator(t.dir).buildFallbackSuggestions(input, "go"),
			}}
		}
		return &Result{Query: query, Summary: info, Total: 1}

	default:
		return &Result{Query: query, TooLarge: &TooLargeError{
			Message: fmt.Sprintf("Unknown mode %q for Go. Available modes: summary, references, implementors, chain, reverse_chain, call_graph, dependencies", input.Mode),
		}}
	}
}

// attachFunctionBodies reads the enclosing function body for each entry.
func (t *IDETool) attachFunctionBodies(gi *GoInvestigator, entries []ResultEntry) {
	for i := range entries {
		if entries[i].EnclosingFunc != "" {
			// Read a generous window around the line
			start := entries[i].Line - 5
			if start < 1 {
				start = 1
			}
			end := entries[i].Line + 30
			absPath := entries[i].File
			if !filepath.IsAbs(absPath) {
				absPath = filepath.Join(gi.dir, absPath)
			}
			entries[i].Context = gi.readLines(absPath, start, end)
			entries[i].EndLine = end
		}
	}
}

// buildTooLargeResult constructs the error with fallback suggestions
// when the result exceeds the size budget.
func (t *IDETool) buildTooLargeResult(input *Input, size int, lang string) *Result {
	query := ResultQuery{
		Mode:   input.Mode,
		Symbol: input.Symbol,
		Path:   input.Path,
	}

	suggestions := []FallbackOption{
		{
			Description: "Narrow the search scope by specifying a 'path' to limit to a specific package or directory. " +
				"This reduces the number of results significantly.",
			Tool: "ide",
			Params: mustJSON(Input{
				Mode:   input.Mode,
				Symbol: input.Symbol,
				Path:   "pkg/",
			}),
		},
		{
			Description: "Reduce depth for chain/reverse_chain modes. Depth 1 shows only direct callers/callees, " +
				"which is usually enough to understand the immediate context.",
			Tool: "ide",
			Params: func() json.RawMessage {
				d := 1
				return mustJSON(Input{
					Mode:   input.Mode,
					Symbol: input.Symbol,
					Path:   input.Path,
					Depth:  &d,
				})
			}(),
		},
		{
			Description: "Disable 'include_body' to get just file:line references without the surrounding code. " +
				"You can then selectively read the specific files that are most relevant.",
			Tool: "ide",
			Params: mustJSON(Input{
				Mode:        input.Mode,
				Symbol:      input.Symbol,
				Path:        input.Path,
				IncludeBody: false,
			}),
		},
		{
			Description: "Exclude test files to focus on production code only. " +
				"Test files often contain many references that are not part of the main call chain.",
			Tool: "ide",
			Params: mustJSON(Input{
				Mode:         input.Mode,
				Symbol:       input.Symbol,
				Path:         input.Path,
				IncludeTests: false,
			}),
		},
		{
			Description: "Use fs_search for a quick text-based search if you just need to find where a name appears. " +
				"It's faster and returns less data than type-aware investigation.",
			Tool: "fs_search",
			Params: mustJSON(map[string]interface{}{
				"pattern":     extractSearchTerm(input.Symbol),
				"path":        input.Path,
				"output_mode": "content",
				"-n":          true,
			}),
		},
	}

	return &Result{
		Query: query,
		TooLarge: &TooLargeError{
			Message: fmt.Sprintf(
				"The investigation result is too large (%d bytes, budget is %d bytes). "+
					"This typically happens when a symbol has many references across the codebase, "+
					"the call chain is deep, or include_body is adding too much code context. "+
					"Try one of the lighter alternatives below.",
				size, MaxResultBytes,
			),
			ResultSize:  size,
			Budget:      MaxResultBytes,
			Suggestions: suggestions,
		},
	}
}

func extractSearchTerm(symbol string) string {
	parts := strings.Split(symbol, ".")
	return parts[len(parts)-1]
}

func derefInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

func (t *IDETool) Description() string {
	return `Code intelligence tool providing IDE-level features for any language. ` +
		`Supports two categories of operations: ` +
		`READ modes for investigation (references, implementors, chain, reverse_chain, call_graph, ` +
		`dependencies, summary, definition, type_definition, type_hierarchy, diagnostics, completions, signature) ` +
		`and WRITE modes for modification (rename, code_action, format). ` +
		`Automatically discovers project languages and uses the best available analysis backend: ` +
		`Go-native (go/packages + SSA/VTA) for Go projects, Docker containers via lspcontainers ` +
		`for all other major languages (Rust, TypeScript, Python, C/C++, etc.), or AI-assisted text search ` +
		`for minor languages. Supports multi-language projects and branch-isolated analysis via git worktrees.`
}

func (t *IDETool) Schema() *json.RawMessage {
	s := json.RawMessage(`{
	"$schema": "https://json-schema.org/draft/2020-12/schema",
	"type": "object",
	"properties": {
		"mode": {
			"type": "string",
			"enum": ["references", "implementors", "chain", "reverse_chain", "call_graph", "dependencies", "summary", "definition", "type_definition", "type_hierarchy", "diagnostics", "completions", "signature", "rename", "code_action", "format"],
			"description": "Operation mode. READ modes: 'references' (find all usages), 'implementors' (find interface/trait implementations), 'chain' (follow callees N levels), 'reverse_chain' (follow callers N levels), 'call_graph' (full call graph), 'dependencies' (package imports/imported-by), 'summary' (signature, fields, doc), 'definition' (jump to definition), 'type_definition' (jump to type of variable), 'type_hierarchy' (supertypes/subtypes), 'diagnostics' (compiler errors/warnings), 'completions' (available methods/fields at position), 'signature' (function parameters at call site). WRITE modes: 'rename' (safe rename across project), 'code_action' (refactorings/fixes), 'format' (format file/range)."
		},
		"symbol": {
			"type": "string",
			"description": "The symbol to investigate, in dotted notation: 'Package.Name' for functions/types, 'Package.Type.Method' for methods. Required for most modes except 'dependencies', 'diagnostics', 'format'."
		},
		"path": {
			"type": "string",
			"nullable": true,
			"description": "Scope limiter or target file. For investigation: restrict to a package/directory. For 'dependencies': the package to analyze. For 'diagnostics'/'format': the file path. For 'completions'/'signature'/'code_action': the file containing the position."
		},
		"depth": {
			"type": "integer",
			"nullable": true,
			"description": "Levels of call chain to follow for 'chain', 'reverse_chain', 'call_graph'. Default: 3."
		},
		"include_tests": {
			"type": "boolean",
			"default": false,
			"description": "Include test files in results."
		},
		"include_body": {
			"type": "boolean",
			"default": false,
			"description": "Include surrounding function body for each result."
		},
		"language": {
			"type": "string",
			"nullable": true,
			"description": "Target language (e.g., 'go', 'rust', 'typescript', 'python'). Auto-detected if omitted."
		},
		"branch": {
			"type": "string",
			"nullable": true,
			"description": "Git branch to analyze. Creates a worktree if different from current branch."
		},
		"new_name": {
			"type": "string",
			"nullable": true,
			"description": "New name for 'rename' mode."
		},
		"line": {
			"type": "integer",
			"nullable": true,
			"description": "1-based line number for position-based modes: 'completions', 'signature', 'code_action'."
		},
		"column": {
			"type": "integer",
			"nullable": true,
			"description": "1-based column number for position-based modes."
		},
		"end_line": {
			"type": "integer",
			"nullable": true,
			"description": "End line for 'format' range mode."
		},
		"end_column": {
			"type": "integer",
			"nullable": true,
			"description": "End column for 'format' range mode."
		}
	},
	"required": ["mode"]
}`)
	return &s
}

// Stats returns a human-readable summary of IDE tool usage statistics.
// Implements the ToolWithStats interface.
func (t *IDETool) Stats() string {
	t.mu.Lock()
	defer t.mu.Unlock()

	var b strings.Builder
	b.WriteString("IDE Tool Stats\n")
	b.WriteString(fmt.Sprintf("  total calls:  %d\n", t.totalCalls))
	b.WriteString(fmt.Sprintf("  errors:       %d\n", t.errorCount))

	if len(t.queryCount) > 0 {
		b.WriteString("\n  Queries by mode:\n")
		for mode, count := range t.queryCount {
			b.WriteString(fmt.Sprintf("    %-16s %d\n", mode, count))
		}
	}

	if len(t.langCount) > 0 {
		b.WriteString("\n  Queries by language:\n")
		for lang, count := range t.langCount {
			b.WriteString(fmt.Sprintf("    %-16s %d\n", lang, count))
		}
	}

	if t.initializer != nil {
		profile := t.initializer.Profile()
		if profile != nil {
			b.WriteString("\n  Project profile:\n")
			b.WriteString(fmt.Sprintf("    total files:  %d\n", profile.TotalFiles))
			if len(profile.MajorLangs) > 0 {
				b.WriteString(fmt.Sprintf("    major langs:  %v\n", profile.MajorLangs))
			}
			if len(profile.MinorLangs) > 0 {
				b.WriteString(fmt.Sprintf("    minor langs:  %v\n", profile.MinorLangs))
			}
		}
	}

	return b.String()
}
