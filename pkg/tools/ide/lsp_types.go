package ide

import "encoding/json"

// --- LSP Protocol Types ---
// Minimal subset needed for investigation.

type lspPosition struct {
	Line      int `json:"line"`      // 0-based
	Character int `json:"character"` // 0-based
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

type lspLocation struct {
	URI   string   `json:"uri"`
	Range lspRange `json:"range"`
}

type lspTextDocumentIdentifier struct {
	URI string `json:"uri"`
}

type lspTextDocumentPositionParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
}

// --- Initialize ---

type lspInitializeParams struct {
	ProcessID    int                   `json:"processId"`
	RootURI      string                `json:"rootUri"`
	Capabilities lspClientCapabilities `json:"capabilities"`
}

type lspClientCapabilities struct {
	TextDocument *lspTextDocumentClientCapabilities `json:"textDocument,omitempty"`
}

type lspTextDocumentClientCapabilities struct {
	References      *json.RawMessage `json:"references,omitempty"`
	Definition      *json.RawMessage `json:"definition,omitempty"`
	TypeDefinition  *json.RawMessage `json:"typeDefinition,omitempty"`
	Implementation  *json.RawMessage `json:"implementation,omitempty"`
	Hover           *json.RawMessage `json:"hover,omitempty"`
	DocumentSymbol  *lspDocSymbolCap `json:"documentSymbol,omitempty"`
	CallHierarchy   *json.RawMessage `json:"callHierarchy,omitempty"`
	Rename          *json.RawMessage `json:"rename,omitempty"`
	CodeAction      *json.RawMessage `json:"codeAction,omitempty"`
	Formatting      *json.RawMessage `json:"formatting,omitempty"`
	RangeFormatting *json.RawMessage `json:"rangeFormatting,omitempty"`
}

type lspDocSymbolCap struct {
	HierarchicalDocumentSymbolSupport bool `json:"hierarchicalDocumentSymbolSupport"`
}

type lspInitializeResult struct {
	Capabilities json.RawMessage `json:"capabilities"`
}

// --- textDocument/didOpen ---

type lspDidOpenParams struct {
	TextDocument lspTextDocumentItem `json:"textDocument"`
}

type lspTextDocumentItem struct {
	URI        string `json:"uri"`
	LanguageID string `json:"languageId"`
	Version    int    `json:"version"`
	Text       string `json:"text"`
}

// --- textDocument/references ---

type lspReferenceParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
	Context      lspReferenceContext       `json:"context"`
}

type lspReferenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

type lspDiagnostic struct {
	Range    lspRange `json:"range"`
	Severity int      `json:"severity,omitempty"`
	Code     any      `json:"code,omitempty"`
	Source   string   `json:"source,omitempty"`
	Message  string   `json:"message"`
}

// --- textDocument/hover ---

type lspHoverResult struct {
	Contents lspMarkupContent `json:"contents"`
	Range    *lspRange        `json:"range,omitempty"`
}

type lspCodeActionParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Range        lspRange                  `json:"range"`
	Context      lspCodeActionContext      `json:"context"`
}

type lspCodeActionContext struct {
	Diagnostics []lspDiagnostic `json:"diagnostics"`
}

type lspCodeAction struct {
	Title       string            `json:"title"`
	Kind        string            `json:"kind,omitempty"`
	IsPreferred bool              `json:"isPreferred,omitempty"`
	Edit        *lspWorkspaceEdit `json:"edit,omitempty"`
}

type lspFormattingOptions struct {
	TabSize      int  `json:"tabSize"`
	InsertSpaces bool `json:"insertSpaces"`
}

type lspDocumentFormattingParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Options      lspFormattingOptions      `json:"options"`
}

type lspDocumentRangeFormattingParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Range        lspRange                  `json:"range"`
	Options      lspFormattingOptions      `json:"options"`
}

type lspRenameParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
	NewName      string                    `json:"newName"`
}

type lspWorkspaceEdit struct {
	Changes map[string][]lspTextEdit `json:"changes,omitempty"`
}

type lspTextEdit struct {
	Range   lspRange `json:"range"`
	NewText string   `json:"newText"`
}

type lspMarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// --- workspace/symbol ---

type lspWorkspaceSymbolParams struct {
	Query string `json:"query"`
}

type lspSymbolInformation struct {
	Name          string      `json:"name"`
	Kind          int         `json:"kind"` // SymbolKind enum
	Location      lspLocation `json:"location"`
	ContainerName string      `json:"containerName,omitempty"`
}

// LSP SymbolKind constants
const (
	lspSymKindFile          = 1
	lspSymKindModule        = 2
	lspSymKindNamespace     = 3
	lspSymKindPackage       = 4
	lspSymKindClass         = 5
	lspSymKindMethod        = 6
	lspSymKindProperty      = 7
	lspSymKindField         = 8
	lspSymKindConstructor   = 9
	lspSymKindEnum          = 10
	lspSymKindInterface     = 11
	lspSymKindFunction      = 12
	lspSymKindVariable      = 13
	lspSymKindConstant      = 14
	lspSymKindString        = 15
	lspSymKindNumber        = 16
	lspSymKindBoolean       = 17
	lspSymKindArray         = 18
	lspSymKindObject        = 19
	lspSymKindKey           = 20
	lspSymKindNull          = 21
	lspSymKindEnumMember    = 22
	lspSymKindStruct        = 23
	lspSymKindEvent         = 24
	lspSymKindOperator      = 25
	lspSymKindTypeParameter = 26
)

// --- textDocument/documentSymbol ---

type lspDocumentSymbol struct {
	Name           string              `json:"name"`
	Detail         string              `json:"detail,omitempty"`
	Kind           int                 `json:"kind"`
	Range          lspRange            `json:"range"`
	SelectionRange lspRange            `json:"selectionRange"`
	Children       []lspDocumentSymbol `json:"children,omitempty"`
}

// --- callHierarchy ---

type lspCallHierarchyPrepareParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
}

type lspCallHierarchyItem struct {
	Name           string   `json:"name"`
	Kind           int      `json:"kind"`
	Detail         string   `json:"detail,omitempty"`
	URI            string   `json:"uri"`
	Range          lspRange `json:"range"`
	SelectionRange lspRange `json:"selectionRange"`
}

type lspCallHierarchyIncomingCallsParams struct {
	Item lspCallHierarchyItem `json:"item"`
}

type lspCallHierarchyOutgoingCallsParams struct {
	Item lspCallHierarchyItem `json:"item"`
}

type lspCallHierarchyIncomingCall struct {
	From       lspCallHierarchyItem `json:"from"`
	FromRanges []lspRange           `json:"fromRanges"`
}

type lspCallHierarchyOutgoingCall struct {
	To         lspCallHierarchyItem `json:"to"`
	FromRanges []lspRange           `json:"fromRanges"`
}

func symbolKindString(kind int) string {
	switch kind {
	case lspSymKindFile:
		return "file"
	case lspSymKindModule:
		return "module"
	case lspSymKindNamespace:
		return "namespace"
	case lspSymKindPackage:
		return "package"
	case lspSymKindClass:
		return "class"
	case lspSymKindMethod:
		return "method"
	case lspSymKindProperty:
		return "property"
	case lspSymKindField:
		return "field"
	case lspSymKindConstructor:
		return "constructor"
	case lspSymKindEnum:
		return "enum"
	case lspSymKindInterface:
		return "interface"
	case lspSymKindFunction:
		return "func"
	case lspSymKindVariable:
		return "var"
	case lspSymKindConstant:
		return "const"
	case lspSymKindStruct:
		return "struct"
	case lspSymKindEnumMember:
		return "enum_member"
	case lspSymKindTypeParameter:
		return "type_parameter"
	default:
		return "unknown"
	}
}
