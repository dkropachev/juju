package ide

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// LSPInvestigator performs type-aware code investigation for any language
// by communicating with an LSP server (rust-analyzer, gopls, pyright, etc.).
type LSPInvestigator struct {
	dir    string
	lang   string
	client *lspClient
}

// NewLSPInvestigator starts an LSP server for the detected language
// and initializes it for the given project directory.
func NewLSPInvestigator(dir, lang string) (*LSPInvestigator, error) {
	return NewLSPInvestigatorWithStateDir(dir, lang, defaultLSPStateBaseDir())
}

func NewLSPInvestigatorWithStateDir(dir, lang, stateBaseDir string) (*LSPInvestigator, error) {
	srv := findLSPServer(lang)
	if srv == nil {
		return nil, fmt.Errorf("no LSP server found for %s (looked for known binaries on PATH)", lang)
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("invalid directory: %w", err)
	}

	args, env, err := lspLaunchForProject(stateBaseDir, absDir, lang, srv)
	if err != nil {
		return nil, fmt.Errorf("prepare LSP launch: %w", err)
	}
	client, err := newLSPClientWithOptions(srv.Command, lspLaunchOptions{
		Dir: absDir,
		Env: env,
	}, args...)
	if err != nil {
		return nil, fmt.Errorf("start LSP server %s: %w", srv.Command, err)
	}

	inv := &LSPInvestigator{
		dir:    absDir,
		lang:   lang,
		client: client,
	}

	if err := inv.initialize(); err != nil {
		client.close()
		return nil, fmt.Errorf("initialize LSP: %w", err)
	}

	return inv, nil
}

// Close shuts down the LSP server.
func (l *LSPInvestigator) Close() {
	if l.client != nil {
		l.client.close()
	}
}

// initialize performs the LSP initialize handshake.
func (l *LSPInvestigator) initialize() error {
	empty := json.RawMessage(`{}`)
	params := lspInitializeParams{
		ProcessID: os.Getpid(),
		RootURI:   fileURI(l.dir),
		Capabilities: lspClientCapabilities{
			TextDocument: &lspTextDocumentClientCapabilities{
				References:     &empty,
				Definition:     &empty,
				TypeDefinition: &empty,
				Implementation: &empty,
				Hover:          &empty,
				DocumentSymbol: &lspDocSymbolCap{
					HierarchicalDocumentSymbolSupport: true,
				},
				CallHierarchy:   &empty,
				Rename:          &empty,
				CodeAction:      &empty,
				Formatting:      &empty,
				RangeFormatting: &empty,
			},
		},
	}

	result, err := l.client.request("initialize", params)
	if err != nil {
		return fmt.Errorf("initialize request: %w", err)
	}
	if result == nil {
		return fmt.Errorf("initialize returned error")
	}

	// Send initialized notification
	return l.client.notify("initialized", struct{}{})
}

// resolveSymbol finds the file:line:col for a dotted symbol name like
// "module::Type::method" or "Package.Func" using workspace/symbol + goto definition.
func (l *LSPInvestigator) resolveSymbol(symbol string) (*lspLocation, error) {
	// Extract search components
	parts := splitSymbol(symbol)
	searchName := parts[len(parts)-1] // Search for the last component

	// Use workspace/symbol to find candidates
	wsResult, err := l.client.request("workspace/symbol", lspWorkspaceSymbolParams{
		Query: searchName,
	})
	if err != nil {
		return nil, fmt.Errorf("workspace/symbol: %w", err)
	}
	if wsResult == nil {
		return nil, fmt.Errorf("workspace/symbol returned error for %q", searchName)
	}

	var symbols []lspSymbolInformation
	if err := json.Unmarshal(wsResult, &symbols); err != nil {
		return nil, fmt.Errorf("parse workspace/symbol response: %w", err)
	}

	if len(symbols) == 0 {
		return nil, fmt.Errorf("symbol %q not found via workspace/symbol", symbol)
	}

	// Score and pick the best match
	best := l.bestMatch(symbols, parts)
	if best == nil {
		return nil, fmt.Errorf("no matching symbol for %q among %d candidates", symbol, len(symbols))
	}

	return &best.Location, nil
}

// bestMatch scores workspace/symbol results against the dotted symbol parts.
func (l *LSPInvestigator) bestMatch(symbols []lspSymbolInformation, parts []string) *lspSymbolInformation {
	name := parts[len(parts)-1]
	container := ""
	if len(parts) >= 2 {
		container = parts[len(parts)-2]
	}

	var best *lspSymbolInformation
	bestScore := -1

	for i := range symbols {
		s := &symbols[i]
		score := 0

		// Exact name match
		if s.Name == name {
			score += 10
		} else if strings.EqualFold(s.Name, name) {
			score += 5
		} else {
			continue // Name must match at minimum
		}

		// Container match (type/module name)
		if container != "" {
			if s.ContainerName == container ||
				strings.HasSuffix(s.ContainerName, "."+container) ||
				strings.HasSuffix(s.ContainerName, "::"+container) {
				score += 20
			}
		}

		// Prefer project-local files
		filePath := uriToPath(s.Location.URI)
		if strings.HasPrefix(filePath, l.dir) {
			score += 5
		}

		// Prefer non-test files
		if !isTestFilePath(filePath) {
			score += 2
		}

		if score > bestScore {
			bestScore = score
			best = s
		}
	}

	return best
}

// --- Mode Implementations ---

// References finds all usages of a symbol.
func (l *LSPInvestigator) References(symbol string, includeTests bool) ([]ResultEntry, error) {
	loc, err := l.resolveSymbol(symbol)
	if err != nil {
		return nil, err
	}

	// Open the file so the server knows about it
	l.openFile(loc.URI)

	result, err := l.client.request("textDocument/references", lspReferenceParams{
		TextDocument: lspTextDocumentIdentifier{URI: loc.URI},
		Position:     loc.Range.Start,
		Context:      lspReferenceContext{IncludeDeclaration: false},
	})
	if err != nil {
		return nil, fmt.Errorf("textDocument/references: %w", err)
	}
	if result == nil {
		return nil, nil // No results
	}

	var locations []lspLocation
	if err := json.Unmarshal(result, &locations); err != nil {
		return nil, fmt.Errorf("parse references: %w", err)
	}

	return l.locationsToEntries(locations, includeTests), nil
}

// Implementors finds concrete implementations of a trait/interface method.
func (l *LSPInvestigator) Implementors(symbol string, includeTests bool) ([]ResultEntry, error) {
	loc, err := l.resolveSymbol(symbol)
	if err != nil {
		return nil, err
	}

	l.openFile(loc.URI)

	result, err := l.client.request("textDocument/implementation", lspTextDocumentPositionParams{
		TextDocument: lspTextDocumentIdentifier{URI: loc.URI},
		Position:     loc.Range.Start,
	})
	if err != nil {
		return nil, fmt.Errorf("textDocument/implementation: %w", err)
	}
	if result == nil {
		return nil, nil
	}

	var locations []lspLocation
	if err := json.Unmarshal(result, &locations); err != nil {
		return nil, fmt.Errorf("parse implementations: %w", err)
	}

	return l.locationsToEntries(locations, includeTests), nil
}

// Summary returns comprehensive info about a symbol.
func (l *LSPInvestigator) Summary(symbol string) (*SymbolInfo, error) {
	loc, err := l.resolveSymbol(symbol)
	if err != nil {
		return nil, err
	}

	l.openFile(loc.URI)

	// Get hover info (signature + doc comment)
	hoverResult, err := l.client.request("textDocument/hover", lspTextDocumentPositionParams{
		TextDocument: lspTextDocumentIdentifier{URI: loc.URI},
		Position:     loc.Range.Start,
	})
	if err != nil {
		return nil, fmt.Errorf("textDocument/hover: %w", err)
	}

	parts := splitSymbol(symbol)
	info := &SymbolInfo{
		Name:    parts[len(parts)-1],
		Package: strings.Join(parts[:len(parts)-1], "."),
		File:    l.relPath(uriToPath(loc.URI)),
		Line:    loc.Range.Start.Line + 1, // LSP is 0-based
	}

	if hoverResult != nil {
		var hover lspHoverResult
		if err := json.Unmarshal(hoverResult, &hover); err == nil {
			// Parse hover content for signature and doc
			content := hover.Contents.Value
			sigAndDoc := parseHoverContent(content)
			info.Signature = sigAndDoc.signature
			info.DocComment = sigAndDoc.docComment
			info.Kind = sigAndDoc.kind
		}
	}

	if info.Kind == "" {
		info.Kind = "unknown"
	}

	// Get document symbols for struct fields / interface methods
	docSymResult, err := l.client.request("textDocument/documentSymbol", lspTextDocumentIdentifier{
		URI: loc.URI,
	})
	if err == nil && docSymResult != nil {
		var docSyms []lspDocumentSymbol
		if json.Unmarshal(docSymResult, &docSyms) == nil {
			l.enrichSymbolInfo(info, docSyms, loc.Range.Start)
		}
	}

	// Count callers (incoming calls)
	items, err := l.prepareCallHierarchy(loc)
	if err == nil && len(items) > 0 {
		inResult, err := l.client.request("callHierarchy/incomingCalls",
			lspCallHierarchyIncomingCallsParams{Item: items[0]})
		if err == nil && inResult != nil {
			var inCalls []lspCallHierarchyIncomingCall
			if json.Unmarshal(inResult, &inCalls) == nil {
				info.CallerCount = len(inCalls)
			}
		}

		outResult, err := l.client.request("callHierarchy/outgoingCalls",
			lspCallHierarchyOutgoingCallsParams{Item: items[0]})
		if err == nil && outResult != nil {
			var outCalls []lspCallHierarchyOutgoingCall
			if json.Unmarshal(outResult, &outCalls) == nil {
				info.CalleeCount = len(outCalls)
			}
		}
	}

	return info, nil
}

// ReverseChain follows callers of a function, depth levels deep.
func (l *LSPInvestigator) ReverseChain(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	loc, err := l.resolveSymbol(symbol)
	if err != nil {
		return nil, err
	}

	l.openFile(loc.URI)

	items, err := l.prepareCallHierarchy(loc)
	if err != nil {
		return nil, fmt.Errorf("prepareCallHierarchy: %w", err)
	}
	if len(items) == 0 {
		return nil, nil
	}

	visited := map[string]bool{}
	var results []ResultEntry
	l.walkIncomingCalls(items[0], depth, visited, includeTests, &results)
	return results, nil
}

// Chain follows callees from a function, depth levels deep.
func (l *LSPInvestigator) Chain(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	loc, err := l.resolveSymbol(symbol)
	if err != nil {
		return nil, err
	}

	l.openFile(loc.URI)

	items, err := l.prepareCallHierarchy(loc)
	if err != nil {
		return nil, fmt.Errorf("prepareCallHierarchy: %w", err)
	}
	if len(items) == 0 {
		return nil, nil
	}

	visited := map[string]bool{}
	var results []ResultEntry
	l.walkOutgoingCalls(items[0], depth, visited, includeTests, &results)
	return results, nil
}

// CallGraph returns both callers and callees rooted at a symbol.
func (l *LSPInvestigator) CallGraph(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	loc, err := l.resolveSymbol(symbol)
	if err != nil {
		return nil, err
	}

	l.openFile(loc.URI)

	items, err := l.prepareCallHierarchy(loc)
	if err != nil {
		return nil, fmt.Errorf("prepareCallHierarchy: %w", err)
	}
	if len(items) == 0 {
		return nil, nil
	}

	visited := map[string]bool{}
	var results []ResultEntry
	l.walkIncomingCalls(items[0], depth, visited, includeTests, &results)
	l.walkOutgoingCalls(items[0], depth, visited, includeTests, &results)
	return results, nil
}

// Dependencies returns import/imported-by info for a package path.
// Falls back to cargo metadata / go list / etc.
func (l *LSPInvestigator) Dependencies(pkgPath string) (*DepsInfo, error) {
	return getDependencies(l.dir, l.lang, pkgPath)
}

func (l *LSPInvestigator) Rename(symbol, newName string) ([]TextEditEntry, error) {
	loc, err := l.resolveSymbol(symbol)
	if err != nil {
		return nil, err
	}
	l.openFile(loc.URI)
	result, err := l.client.request("textDocument/rename", lspRenameParams{
		TextDocument: lspTextDocumentIdentifier{URI: loc.URI},
		Position:     loc.Range.Start,
		NewName:      newName,
	})
	if err != nil {
		return nil, fmt.Errorf("textDocument/rename: %w", err)
	}
	if result == nil {
		return nil, fmt.Errorf("rename returned no edits")
	}
	var edit lspWorkspaceEdit
	if err := json.Unmarshal(result, &edit); err != nil {
		return nil, fmt.Errorf("parse rename edits: %w", err)
	}
	return workspaceEditToTextEdits(edit), nil
}

func (l *LSPInvestigator) CodeActions(path string, line, column int) ([]CodeActionEntry, error) {
	absPath := path
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(l.dir, path)
	}
	uri := fileURI(absPath)
	l.openFile(uri)
	pos := lspPosition{Line: max(0, line-1), Character: max(0, column-1)}
	result, err := l.client.request("textDocument/codeAction", lspCodeActionParams{
		TextDocument: lspTextDocumentIdentifier{URI: uri},
		Range:        lspRange{Start: pos, End: pos},
		Context:      lspCodeActionContext{Diagnostics: nil},
	})
	if err != nil {
		return nil, fmt.Errorf("textDocument/codeAction: %w", err)
	}
	if result == nil {
		return nil, nil
	}
	var actions []lspCodeAction
	if err := json.Unmarshal(result, &actions); err != nil {
		return nil, fmt.Errorf("parse code actions: %w", err)
	}
	out := make([]CodeActionEntry, 0, len(actions))
	for _, action := range actions {
		entry := CodeActionEntry{
			Title:       action.Title,
			Kind:        action.Kind,
			IsPreferred: action.IsPreferred,
		}
		if action.Edit != nil {
			entry.Edits = workspaceEditToTextEdits(*action.Edit)
		}
		out = append(out, entry)
	}
	return out, nil
}

func (l *LSPInvestigator) Format(path string, line, column, endLine, endColumn *int) ([]TextEditEntry, error) {
	absPath := path
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(l.dir, path)
	}
	uri := fileURI(absPath)
	l.openFile(uri)
	options := lspFormattingOptions{TabSize: 2, InsertSpaces: true}
	var result json.RawMessage
	var err error
	if line != nil && column != nil && endLine != nil && endColumn != nil {
		result, err = l.client.request("textDocument/rangeFormatting", lspDocumentRangeFormattingParams{
			TextDocument: lspTextDocumentIdentifier{URI: uri},
			Range: lspRange{
				Start: lspPosition{Line: max(0, *line-1), Character: max(0, *column-1)},
				End:   lspPosition{Line: max(0, *endLine-1), Character: max(0, *endColumn-1)},
			},
			Options: options,
		})
	} else {
		result, err = l.client.request("textDocument/formatting", lspDocumentFormattingParams{
			TextDocument: lspTextDocumentIdentifier{URI: uri},
			Options:      options,
		})
	}
	if err != nil {
		return nil, fmt.Errorf("format request: %w", err)
	}
	if result == nil {
		return nil, nil
	}
	var edits []lspTextEdit
	if err := json.Unmarshal(result, &edits); err != nil {
		return nil, fmt.Errorf("parse formatting edits: %w", err)
	}
	return textEditsForURI(uri, edits), nil
}

// --- Internal helpers ---

func (l *LSPInvestigator) prepareCallHierarchy(loc *lspLocation) ([]lspCallHierarchyItem, error) {
	result, err := l.client.request("textDocument/prepareCallHierarchy",
		lspCallHierarchyPrepareParams{
			TextDocument: lspTextDocumentIdentifier{URI: loc.URI},
			Position:     loc.Range.Start,
		})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil
	}

	var items []lspCallHierarchyItem
	if err := json.Unmarshal(result, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (l *LSPInvestigator) walkIncomingCalls(item lspCallHierarchyItem, depth int, visited map[string]bool, includeTests bool, results *[]ResultEntry) {
	if depth <= 0 {
		return
	}

	key := fmt.Sprintf("%s:%d:%d", item.URI, item.Range.Start.Line, item.Range.Start.Character)
	if visited[key] {
		return
	}
	visited[key] = true

	result, err := l.client.request("callHierarchy/incomingCalls",
		lspCallHierarchyIncomingCallsParams{Item: item})
	if err != nil || result == nil {
		return
	}

	var calls []lspCallHierarchyIncomingCall
	if json.Unmarshal(result, &calls) != nil {
		return
	}

	for _, call := range calls {
		filePath := uriToPath(call.From.URI)
		if !includeTests && isTestFilePath(filePath) {
			continue
		}
		if !l.isProjectLocal(filePath) {
			continue
		}

		// Use the call site range if available
		line := call.From.SelectionRange.Start.Line + 1
		if len(call.FromRanges) > 0 {
			line = call.FromRanges[0].Start.Line + 1
		}

		entry := ResultEntry{
			File:          l.relPath(filePath),
			Line:          line,
			EnclosingFunc: call.From.Name,
			Snippet:       readFileLine(filePath, line),
			IsTest:        isTestFilePath(filePath),
		}
		*results = append(*results, entry)

		l.walkIncomingCalls(call.From, depth-1, visited, includeTests, results)
	}
}

func (l *LSPInvestigator) walkOutgoingCalls(item lspCallHierarchyItem, depth int, visited map[string]bool, includeTests bool, results *[]ResultEntry) {
	if depth <= 0 {
		return
	}

	key := fmt.Sprintf("%s:%d:%d", item.URI, item.Range.Start.Line, item.Range.Start.Character)
	if visited[key] {
		return
	}
	visited[key] = true

	result, err := l.client.request("callHierarchy/outgoingCalls",
		lspCallHierarchyOutgoingCallsParams{Item: item})
	if err != nil || result == nil {
		return
	}

	var calls []lspCallHierarchyOutgoingCall
	if json.Unmarshal(result, &calls) != nil {
		return
	}

	for _, call := range calls {
		filePath := uriToPath(call.To.URI)
		if !includeTests && isTestFilePath(filePath) {
			continue
		}
		if !l.isProjectLocal(filePath) {
			continue
		}

		line := call.To.SelectionRange.Start.Line + 1

		entry := ResultEntry{
			File:          l.relPath(filePath),
			Line:          line,
			EnclosingFunc: call.To.Name,
			Snippet:       readFileLine(filePath, line),
			IsTest:        isTestFilePath(filePath),
		}
		*results = append(*results, entry)

		l.walkOutgoingCalls(call.To, depth-1, visited, includeTests, results)
	}
}

func (l *LSPInvestigator) openFile(uri string) {
	filePath := uriToPath(uri)
	data, err := os.ReadFile(filePath)
	if err != nil {
		return
	}
	l.client.notify("textDocument/didOpen", lspDidOpenParams{
		TextDocument: lspTextDocumentItem{
			URI:        uri,
			LanguageID: languageID(l.lang),
			Version:    1,
			Text:       string(data),
		},
	})
}

func (l *LSPInvestigator) locationsToEntries(locs []lspLocation, includeTests bool) []ResultEntry {
	var entries []ResultEntry
	for _, loc := range locs {
		filePath := uriToPath(loc.URI)
		if !includeTests && isTestFilePath(filePath) {
			continue
		}

		line := loc.Range.Start.Line + 1
		entries = append(entries, ResultEntry{
			File:    l.relPath(filePath),
			Line:    line,
			Snippet: readFileLine(filePath, line),
			IsTest:  isTestFilePath(filePath),
		})
	}
	return entries
}

func (l *LSPInvestigator) enrichSymbolInfo(info *SymbolInfo, syms []lspDocumentSymbol, pos lspPosition) {
	for _, sym := range syms {
		if sym.SelectionRange.Start.Line == pos.Line {
			info.Kind = symbolKindString(sym.Kind)
			for _, child := range sym.Children {
				switch child.Kind {
				case lspSymKindField, lspSymKindProperty:
					detail := child.Name
					if child.Detail != "" {
						detail += " " + child.Detail
					}
					info.Fields = append(info.Fields, detail)
				case lspSymKindMethod, lspSymKindFunction:
					detail := child.Name
					if child.Detail != "" {
						detail += child.Detail
					}
					info.Methods = append(info.Methods, detail)
				}
			}
			return
		}
		// Recurse into children
		l.enrichSymbolInfo(info, sym.Children, pos)
	}
}

func (l *LSPInvestigator) isProjectLocal(filePath string) bool {
	return strings.HasPrefix(filePath, l.dir)
}

func (l *LSPInvestigator) relPath(absPath string) string {
	rel, err := filepath.Rel(l.dir, absPath)
	if err != nil {
		return absPath
	}
	return rel
}

func workspaceEditToTextEdits(edit lspWorkspaceEdit) []TextEditEntry {
	var out []TextEditEntry
	for uri, edits := range edit.Changes {
		out = append(out, textEditsForURI(uri, edits)...)
	}
	return out
}

func textEditsForURI(uri string, edits []lspTextEdit) []TextEditEntry {
	filePath := uriToPath(uri)
	out := make([]TextEditEntry, 0, len(edits))
	for _, edit := range edits {
		out = append(out, TextEditEntry{
			File:    filePath,
			Line:    edit.Range.Start.Line + 1,
			Column:  edit.Range.Start.Character + 1,
			EndLine: edit.Range.End.Line + 1,
			EndCol:  edit.Range.End.Character + 1,
			NewText: edit.NewText,
		})
	}
	return out
}

// --- Utility functions ---

func fileURI(path string) string {
	absPath, _ := filepath.Abs(path)
	return "file://" + absPath
}

func uriToPath(uri string) string {
	if strings.HasPrefix(uri, "file://") {
		parsed, err := url.Parse(uri)
		if err == nil {
			return parsed.Path
		}
		return strings.TrimPrefix(uri, "file://")
	}
	return uri
}

func splitSymbol(symbol string) []string {
	// Support both Go-style "pkg.Type.Method" and Rust-style "crate::mod::Type::method"
	if strings.Contains(symbol, "::") {
		return strings.Split(symbol, "::")
	}
	return strings.Split(symbol, ".")
}

// parseHoverContent extracts signature and doc comment from hover markdown.
type hoverParsed struct {
	signature  string
	docComment string
	kind       string
}

func parseHoverContent(content string) hoverParsed {
	var result hoverParsed

	lines := strings.Split(content, "\n")
	inCode := false
	var sigLines, docLines []string

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			sigLines = append(sigLines, line)
		} else if trimmed != "" && trimmed != "---" {
			docLines = append(docLines, line)
		}
	}

	result.signature = strings.Join(sigLines, "\n")
	result.docComment = strings.Join(docLines, "\n")

	// Infer kind from signature
	sig := result.signature
	switch {
	case strings.Contains(sig, "fn ") || strings.Contains(sig, "func "):
		result.kind = "func"
	case strings.Contains(sig, "struct "):
		result.kind = "struct"
	case strings.Contains(sig, "trait ") || strings.Contains(sig, "interface "):
		result.kind = "interface"
	case strings.Contains(sig, "enum "):
		result.kind = "enum"
	case strings.Contains(sig, "type "):
		result.kind = "type"
	case strings.Contains(sig, "const "):
		result.kind = "const"
	case strings.Contains(sig, "let ") || strings.Contains(sig, "var ") || strings.Contains(sig, "static "):
		result.kind = "var"
	}

	return result
}

func readFileLine(filename string, line int) string {
	data, err := os.ReadFile(filename)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	return strings.TrimRight(lines[line-1], "\r\n")
}
