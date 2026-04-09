package ide

import "encoding/json"

// Mode defines the query type for the ide tool.
type Mode string

const (
	// Read modes (investigation)

	// ModeReferences finds all call sites / usages of a symbol.
	ModeReferences Mode = "references"

	// ModeImplementors finds all concrete implementations of an interface method.
	ModeImplementors Mode = "implementors"

	// ModeChain follows callees from a function, depth levels deep.
	ModeChain Mode = "chain"

	// ModeReverseChain follows callers of a function, depth levels deep.
	ModeReverseChain Mode = "reverse_chain"

	// ModeDependencies shows what a package/file imports and what imports it.
	ModeDependencies Mode = "dependencies"

	// ModeSummary returns signature, doc comment, struct fields, caller count.
	ModeSummary Mode = "summary"

	// ModeCallGraph returns the full call graph rooted at a symbol.
	ModeCallGraph Mode = "call_graph"

	// ModeDefinition jumps to where a symbol is defined.
	ModeDefinition Mode = "definition"

	// ModeTypeDefinition jumps to the type definition of a variable/expression.
	ModeTypeDefinition Mode = "type_definition"

	// ModeTypeHierarchy shows supertypes and subtypes of a type.
	ModeTypeHierarchy Mode = "type_hierarchy"

	// ModeDiagnostics returns compiler errors, warnings, and lint issues for a file or project.
	ModeDiagnostics Mode = "diagnostics"

	// ModeCompletions returns available completions at a position (methods, fields, etc).
	ModeCompletions Mode = "completions"

	// ModeSignature returns parameter info for a function call at a position.
	ModeSignature Mode = "signature"

	// Write modes (modification)

	// ModeRename performs a safe rename of a symbol across the project.
	ModeRename Mode = "rename"

	// ModeCodeAction returns available refactorings/fixes at a position.
	ModeCodeAction Mode = "code_action"

	// ModeFormat formats a file or range using the language's formatter.
	ModeFormat Mode = "format"
)

// Input is the tool's parameter set.
type Input struct {
	Mode         Mode   `json:"mode"`
	Symbol       string `json:"symbol,omitempty"`
	Path         string `json:"path,omitempty"`
	Depth        *int   `json:"depth,omitempty"`
	IncludeTests bool   `json:"include_tests,omitempty"`
	IncludeBody  bool   `json:"include_body,omitempty"`
	Language     string `json:"language,omitempty"` // target language (auto-detected if empty)
	Branch       string `json:"branch,omitempty"`   // git branch (current branch if empty)

	// Write mode parameters
	NewName string `json:"new_name,omitempty"`   // for rename mode
	Line    *int   `json:"line,omitempty"`       // for completions, signature, code_action (1-based)
	Column  *int   `json:"column,omitempty"`     // for completions, signature, code_action (1-based)
	EndLine *int   `json:"end_line,omitempty"`   // for format range
	EndCol  *int   `json:"end_column,omitempty"` // for format range
}

// Result is the structured output the model receives.
type Result struct {
	Query   ResultQuery   `json:"query"`
	Results []ResultEntry `json:"results,omitempty"`
	Summary *SymbolInfo   `json:"summary,omitempty"`
	Deps    *DepsInfo     `json:"deps,omitempty"`
	Total   int           `json:"total"`

	// New mode outputs
	TypeHierarchy *TypeHierarchyInfo `json:"type_hierarchy,omitempty"`
	Diagnostics   []DiagnosticEntry  `json:"diagnostics,omitempty"`
	Completions   []CompletionEntry  `json:"completions,omitempty"`
	Signature     *SignatureInfo     `json:"signature,omitempty"`
	Edits         []TextEditEntry    `json:"edits,omitempty"` // for rename, code_action, format
	CodeActions   []CodeActionEntry  `json:"code_actions,omitempty"`

	// TooLarge is set when the result exceeds the size budget.
	TooLarge *TooLargeError `json:"too_large,omitempty"`
}

// ResultQuery echoes the input so the model knows what was asked.
type ResultQuery struct {
	Mode   Mode   `json:"mode"`
	Symbol string `json:"symbol,omitempty"`
	Path   string `json:"path,omitempty"`
	Depth  int    `json:"depth,omitempty"`
}

// ResultEntry is a single reference/call-site in the output.
type ResultEntry struct {
	File          string `json:"file"`
	Line          int    `json:"line"`
	EndLine       int    `json:"end_line,omitempty"`
	EnclosingFunc string `json:"enclosing_func,omitempty"`
	Snippet       string `json:"snippet"`
	Context       string `json:"context,omitempty"`
	IsTest        bool   `json:"is_test,omitempty"`
	DocComment    string `json:"doc_comment,omitempty"`
}

// SymbolInfo is returned by the "summary" and "definition" modes.
type SymbolInfo struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Package     string   `json:"package"`
	File        string   `json:"file"`
	Line        int      `json:"line"`
	Signature   string   `json:"signature,omitempty"`
	DocComment  string   `json:"doc_comment,omitempty"`
	Fields      []string `json:"fields,omitempty"`
	Methods     []string `json:"methods,omitempty"`
	CallerCount int      `json:"caller_count"`
	CalleeCount int      `json:"callee_count"`
}

// DepsInfo is returned by the "dependencies" mode.
type DepsInfo struct {
	Package    string   `json:"package"`
	Imports    []string `json:"imports"`
	ImportedBy []string `json:"imported_by"`
}

// TypeHierarchyInfo shows the type tree for a type.
type TypeHierarchyInfo struct {
	Name       string              `json:"name"`
	Kind       string              `json:"kind"`
	File       string              `json:"file"`
	Line       int                 `json:"line"`
	Supertypes []TypeHierarchyItem `json:"supertypes,omitempty"`
	Subtypes   []TypeHierarchyItem `json:"subtypes,omitempty"`
}

// TypeHierarchyItem is a single entry in the type hierarchy.
type TypeHierarchyItem struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	File string `json:"file"`
	Line int    `json:"line"`
}

// DiagnosticEntry represents a compiler error, warning, or lint issue.
type DiagnosticEntry struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	EndLine  int    `json:"end_line,omitempty"`
	EndCol   int    `json:"end_column,omitempty"`
	Severity string `json:"severity"` // "error", "warning", "info", "hint"
	Message  string `json:"message"`
	Source   string `json:"source,omitempty"` // e.g., "rustc", "gopls", "pyright"
	Code     string `json:"code,omitempty"`
}

// CompletionEntry represents a single completion suggestion.
type CompletionEntry struct {
	Label      string `json:"label"`
	Kind       string `json:"kind"` // "method", "field", "function", "variable", "class", etc.
	Detail     string `json:"detail,omitempty"`
	DocComment string `json:"doc_comment,omitempty"`
	InsertText string `json:"insert_text,omitempty"`
}

// SignatureInfo represents function parameter information.
type SignatureInfo struct {
	Label       string          `json:"label"` // full signature
	DocComment  string          `json:"doc_comment,omitempty"`
	Parameters  []ParameterInfo `json:"parameters"`
	ActiveParam int             `json:"active_parameter"`
}

// ParameterInfo describes a single function parameter.
type ParameterInfo struct {
	Label string `json:"label"`
	Doc   string `json:"doc,omitempty"`
}

// TextEditEntry represents a text edit to be applied.
type TextEditEntry struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	EndLine int    `json:"end_line"`
	EndCol  int    `json:"end_column"`
	NewText string `json:"new_text"`
}

// CodeActionEntry represents a refactoring or fix suggestion.
type CodeActionEntry struct {
	Title       string          `json:"title"`
	Kind        string          `json:"kind"` // "quickfix", "refactor", "refactor.extract", etc.
	IsPreferred bool            `json:"is_preferred,omitempty"`
	Edits       []TextEditEntry `json:"edits,omitempty"`
}

// TooLargeError is returned when the result exceeds the size budget.
type TooLargeError struct {
	Message     string           `json:"message"`
	ResultSize  int              `json:"result_size_bytes"`
	Budget      int              `json:"budget_bytes"`
	Suggestions []FallbackOption `json:"suggestions"`
}

// FallbackOption is a lighter alternative the model can try.
type FallbackOption struct {
	Description string          `json:"description"`
	Tool        string          `json:"tool"`
	Params      json.RawMessage `json:"params"`
}

// MaxResultBytes is the default size budget (32KB).
const MaxResultBytes = 32 * 1024
