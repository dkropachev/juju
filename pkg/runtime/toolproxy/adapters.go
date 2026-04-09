package toolproxy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	runtimefs "github.com/dkropachev/juju/pkg/runtime/fs"
	gitrt "github.com/dkropachev/juju/pkg/runtime/git"
	githubrt "github.com/dkropachev/juju/pkg/runtime/github"
	"github.com/dkropachev/juju/pkg/runtime/search"
	webrt "github.com/dkropachev/juju/pkg/runtime/web"
	"github.com/dkropachev/juju/pkg/tools/ide"
)

type IDEExecutor interface {
	Execute(ctx context.Context, call domain.ToolCallFull) domain.ToolResult
	Name() domain.ToolName
}

type FileAdapter struct {
	cwd    string
	reader func(input *runtimefs.ReadInput) domain.ToolOutput
	writer func(input *runtimefs.WriteInput) domain.ToolOutput
	patch  func(input *runtimefs.PatchInput) domain.ToolOutput
	search func(input *search.FsSearchInput) domain.ToolOutput
	stage  OptimizationStage
	cache  map[string]cachedFileRead
	mu     sync.Mutex
}

type cachedFileRead struct {
	content string
	size    int64
	modTime time.Time
}

func NewFileAdapter(
	cwd string,
	reader func(input *runtimefs.ReadInput) domain.ToolOutput,
	writer func(input *runtimefs.WriteInput) domain.ToolOutput,
	patch func(input *runtimefs.PatchInput) domain.ToolOutput,
	searchFn func(input *search.FsSearchInput) domain.ToolOutput,
	stage OptimizationStage,
) *FileAdapter {
	return &FileAdapter{
		cwd:    cwd,
		reader: reader,
		writer: writer,
		patch:  patch,
		search: searchFn,
		stage:  NormalizeStage(string(stage)),
		cache:  map[string]cachedFileRead{},
	}
}

func (a *FileAdapter) Name() Area { return AreaFile }

func (a *FileAdapter) Capabilities() []CapabilityDoc {
	caps := []CapabilityDoc{}
	if a.stage.AtLeast(StageBatch) {
		caps = append(caps, CapabilityDoc{
			ID:          "file_batch_read",
			Description: "Read multiple files by exact paths in one request and return a bundled artifact-backed response.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnContent, ReturnJSON},
			Keywords:    []string{"batch read multiple files bundle paths content"},
			WhereHints:  []string{"constraints.paths list of file paths"},
			ReturnHints: []string{"content bundle files"},
		})
	}
	caps = append(caps, []CapabilityDoc{
		{
			ID:          "file_read",
			Description: "Read the contents of a file by exact path and return inline text or line-oriented snippets.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnSummary, ReturnContent, ReturnJSON},
			Keywords:    []string{"read file contents lines snippet exact path"},
			WhereHints:  []string{"file path absolute relative"},
			ReturnHints: []string{"content text lines snippet"},
		},
		{
			ID:          "file_search",
			Description: "Search files or directories by text or regex-like pattern and return matching files or matching lines.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile, TargetKindDirectory, TargetKindQuery},
			Returns:     []ReturnType{ReturnSummary, ReturnMatches, ReturnJSON},
			Keywords:    []string{"search find regex pattern matches directory files"},
			WhereHints:  []string{"directory dir file pattern regex path"},
			ReturnHints: []string{"matches results files lines"},
		},
		{
			ID:          "file_glob",
			Description: "Find candidate files or directories by glob-like path pattern without reading file contents.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile, TargetKindDirectory, TargetKindQuery},
			Returns:     []ReturnType{ReturnMatches, ReturnJSON},
			Keywords:    []string{"glob filename path match discover candidate files directories"},
			WhereHints:  []string{"glob path pattern **/*.go pkg/**/service.go"},
			ReturnHints: []string{"matching paths candidate files"},
		},
		{
			ID:          "file_tree",
			Description: "Render a bounded tree of files and directories for a path.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindDirectory, TargetKindFile},
			Returns:     []ReturnType{ReturnSummary, ReturnContent, ReturnJSON},
			Keywords:    []string{"tree directory structure folders files layout"},
			WhereHints:  []string{"directory root module path"},
			ReturnHints: []string{"tree structure layout"},
		},
		{
			ID:          "file_write",
			Description: "Write full content to a file. Requires constraints.content and optionally constraints.overwrite.",
			Actions:     []Action{ActionWrite},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnStatus, ReturnJSON},
			Keywords:    []string{"write file create overwrite content save"},
			WhereHints:  []string{"file path absolute relative"},
			ReturnHints: []string{"write status created overwritten"},
		},
		{
			ID:          "file_conditional_write",
			Description: "Patch a file with exact old_string to new_string replacement. Requires constraints.old_string and constraints.new_string.",
			Actions:     []Action{ActionConditionalWrite},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnStatus, ReturnJSON},
			Keywords:    []string{"conditional write patch replace update exact match old_string new_string"},
			WhereHints:  []string{"file path absolute relative"},
			ReturnHints: []string{"patch status updated replaced"},
		},
	}...)
	return caps
}

func (a *FileAdapter) Execute(ctx context.Context, capability CapabilityDoc, req *Request) (*AdapterResult, error) {
	switch capability.ID {
	case "file_batch_read":
		paths, err := a.resolveBatchPaths(req)
		if err != nil {
			return nil, err
		}
		files := make([]map[string]interface{}, 0, len(paths))
		for _, path := range paths {
			content, err := a.readFileContent(path)
			if err != nil {
				return nil, err
			}
			files = append(files, map[string]interface{}{
				"path":    path,
				"content": content,
			})
		}
		return &AdapterResult{
			Payload: map[string]interface{}{
				"files": files,
				"count": len(files),
			},
			Evidence: []Evidence{{Kind: "file", Location: strings.Join(paths, ","), Label: "Batch file read"}},
		}, nil
	case "file_read":
		path, err := a.resolvePath(req.Where)
		if err != nil {
			return nil, err
		}
		if err := enforceFileGuards(path, req.Guard); err != nil {
			return nil, err
		}
		content, err := a.readFileContent(path)
		if err != nil {
			return nil, err
		}
		payload := map[string]interface{}{
			"path":    path,
			"content": content,
		}
		return &AdapterResult{
			Payload:  shapeReadPayload(req.ReturnType, payload, content),
			Evidence: []Evidence{{Kind: "file", Location: path, Label: "File read"}},
		}, nil
	case "file_search":
		path := req.Where
		pattern := firstConstraintString(req.Constraints, "pattern")
		if pattern == "" {
			pattern = deriveSearchPattern(req)
		}
		if strings.TrimSpace(pattern) == "" {
			return nil, fmt.Errorf("search pattern could not be inferred")
		}
		if path == "" || !looksLikePath(path) {
			path = a.cwd
		} else if !filepath.IsAbs(path) {
			path = filepath.Join(a.cwd, path)
		}
		mode := firstConstraintString(req.Constraints, "output_mode")
		if mode == "" {
			mode = "content"
		}
		lineNumbers := true
		headLimit := firstConstraintInt(req.Constraints, "head_limit", 50)
		if err := enforcePathGuardForSearch(path, req.Guard); err != nil {
			return nil, err
		}
		out := a.search(&search.FsSearchInput{
			Pattern:     pattern,
			Path:        &path,
			OutputMode:  &mode,
			HeadLimit:   &headLimit,
			LineNumbers: &lineNumbers,
		})
		if out.IsError {
			return nil, fmt.Errorf("%s", textOutput(out))
		}
		payload := map[string]interface{}{
			"path":    path,
			"pattern": pattern,
			"matches": textOutput(out),
			"mode":    mode,
		}
		return &AdapterResult{
			Payload:  shapeSearchPayload(req.ReturnType, payload),
			Evidence: []Evidence{{Kind: "search", Location: path, Label: "Filesystem search"}},
		}, nil
	case "file_glob":
		root := a.cwd
		if looksLikePath(req.Where) && !looksRegex(req.Where) {
			if filepath.IsAbs(req.Where) {
				root = filepath.Dir(req.Where)
			}
		}
		pattern := firstConstraintString(req.Constraints, "glob")
		if pattern == "" {
			pattern = strings.TrimSpace(req.Where)
		}
		if pattern == "" {
			pattern = firstQuoted(req.What)
		}
		if pattern == "" {
			return nil, fmt.Errorf("glob requires where or constraints.glob")
		}
		limit := firstConstraintInt(req.Constraints, "limit", 50)
		matches, err := collectGlobMatches(root, pattern, limit)
		if err != nil {
			return nil, err
		}
		payload := map[string]interface{}{
			"root":    root,
			"glob":    pattern,
			"matches": matches,
		}
		return &AdapterResult{
			Payload: payload,
			Evidence: []Evidence{{
				Kind:     "search",
				Location: root,
				Label:    "Filesystem glob",
			}},
		}, nil
	case "file_tree":
		root := strings.TrimSpace(req.Where)
		if root == "" {
			root = a.cwd
		}
		if !filepath.IsAbs(root) {
			root = filepath.Join(a.cwd, root)
		}
		maxDepth := firstConstraintInt(req.Constraints, "max_depth", 3)
		include := firstConstraintString(req.Constraints, "include")
		exclude := firstConstraintString(req.Constraints, "exclude")
		tree, entries, err := buildTree(root, maxDepth, include, exclude)
		if err != nil {
			return nil, err
		}
		payload := map[string]interface{}{
			"root":      root,
			"max_depth": maxDepth,
			"tree":      tree,
			"entries":   entries,
		}
		if req.ReturnType == ReturnJSON {
			return &AdapterResult{Payload: payload, Evidence: []Evidence{{Kind: "file", Location: root, Label: "Filesystem tree"}}}, nil
		}
		return &AdapterResult{
			Payload: shapeReadPayload(req.ReturnType, map[string]interface{}{"path": root}, tree),
			Evidence: []Evidence{{
				Kind:     "file",
				Location: root,
				Label:    "Filesystem tree",
			}},
		}, nil
	case "file_write":
		path := a.resolveWritablePath(req.Where)
		if path == "" {
			return nil, fmt.Errorf("where must point to a file path")
		}
		if err := enforceFileGuards(path, req.Guard); err != nil {
			return nil, err
		}
		content := firstConstraintString(req.Constraints, "content")
		if strings.TrimSpace(content) == "" {
			content = req.What
		}
		if strings.TrimSpace(content) == "" {
			return nil, fmt.Errorf("write requires constraints.content or non-empty what")
		}
		overwrite := firstConstraintBool(req.Constraints, "overwrite", true)
		out := a.writer(&runtimefs.WriteInput{
			FilePath:  path,
			Content:   content,
			Overwrite: &overwrite,
		})
		if out.IsError {
			return nil, fmt.Errorf("%s", textOutput(out))
		}
		a.invalidateCache(path)
		payload := map[string]interface{}{
			"status":  "written",
			"changed": true,
			"path":    path,
			"detail":  textOutput(out),
		}
		return &AdapterResult{
			Payload:  shapeMutationPayload(req.ReturnType, payload),
			Evidence: []Evidence{{Kind: "file", Location: path, Label: "File write"}},
		}, nil
	case "file_conditional_write":
		path := a.resolveWritablePath(req.Where)
		if path == "" {
			return nil, fmt.Errorf("where must point to a file path")
		}
		guard := copyMap(req.Guard)
		if _, ok := guard["must_exist"]; !ok {
			guard["must_exist"] = true
		}
		if err := enforceFileGuards(path, guard); err != nil {
			return nil, err
		}
		oldString := firstConstraintString(req.Constraints, "old_string")
		newString := firstConstraintString(req.Constraints, "new_string")
		if oldString == "" || newString == "" {
			return nil, fmt.Errorf("conditional-write requires constraints.old_string and constraints.new_string")
		}
		replaceAll := firstConstraintBool(req.Constraints, "replace_all", false)
		original, _ := a.readFileContent(path)
		out := a.patch(&runtimefs.PatchInput{
			FilePath:   path,
			OldString:  oldString,
			NewString:  newString,
			ReplaceAll: &replaceAll,
		})
		if out.IsError {
			text := textOutput(out)
			if a.stage.AtLeast(StageBatch) && strings.Contains(text, "old_string not found") {
				return nil, fmt.Errorf("%s\nRecovery hints:\n%s", text, buildConditionalWriteRecoveryHints(original, oldString))
			}
			return nil, fmt.Errorf("%s", text)
		}
		a.invalidateCache(path)
		payload := map[string]interface{}{
			"status":      "patched",
			"changed":     true,
			"path":        path,
			"replace_all": replaceAll,
			"detail":      textOutput(out),
		}
		return &AdapterResult{
			Payload:  shapeMutationPayload(req.ReturnType, payload),
			Evidence: []Evidence{{Kind: "file", Location: path, Label: "Conditional file write"}},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported file capability %q", capability.ID)
	}
}

func (a *FileAdapter) readFileContent(path string) (string, error) {
	if a.stage.AtLeast(StageBatch) {
		if cached, ok := a.cachedContent(path); ok {
			return cached, nil
		}
	}
	out := a.reader(&runtimefs.ReadInput{FilePath: path})
	if out.IsError {
		return "", fmt.Errorf("%s", textOutput(out))
	}
	content := textOutput(out)
	if a.stage.AtLeast(StageBatch) {
		a.storeCache(path, content)
	}
	return content, nil
}

func (a *FileAdapter) cachedContent(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.cache[path]
	if !ok {
		return "", false
	}
	if entry.size != info.Size() || !entry.modTime.Equal(info.ModTime()) {
		delete(a.cache, path)
		return "", false
	}
	return entry.content, true
}

func (a *FileAdapter) storeCache(path, content string) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cache[path] = cachedFileRead{content: content, size: info.Size(), modTime: info.ModTime()}
}

func (a *FileAdapter) invalidateCache(path string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.cache, path)
}

func (a *FileAdapter) resolveBatchPaths(req *Request) ([]string, error) {
	paths := constraintStringList(req.Constraints, "paths")
	if len(paths) == 0 {
		if strings.TrimSpace(req.Where) != "" {
			paths = []string{req.Where}
		}
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("batch read requires constraints.paths")
	}
	resolved := make([]string, 0, len(paths))
	for _, path := range paths {
		resolvedPath, err := a.resolvePath(path)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, resolvedPath)
	}
	return resolved, nil
}

func (a *FileAdapter) resolvePath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("where must point to a file path")
	}
	path := raw
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.cwd, path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("file path does not exist: %s", path)
	}
	if info.IsDir() {
		return "", fmt.Errorf("expected file path, got directory: %s", path)
	}
	return path, nil
}

func (a *FileAdapter) resolveWritablePath(raw string) string {
	path := strings.TrimSpace(raw)
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.cwd, path)
	}
	return path
}

type CodeAdapter struct {
	cwd    string
	ide    IDEExecutor
	reader func(input *runtimefs.ReadInput) domain.ToolOutput
	writer func(input *runtimefs.WriteInput) domain.ToolOutput
}

func NewCodeAdapter(cwd string, ideTool IDEExecutor, reader func(input *runtimefs.ReadInput) domain.ToolOutput, writer func(input *runtimefs.WriteInput) domain.ToolOutput) *CodeAdapter {
	return &CodeAdapter{cwd: cwd, ide: ideTool, reader: reader, writer: writer}
}

func (a *CodeAdapter) Name() Area { return AreaCode }

func (a *CodeAdapter) Capabilities() []CapabilityDoc {
	return []CapabilityDoc{
		{
			ID:          "code_summary",
			Description: "Summarize a symbol or definition with signature, file location, doc comment, and metadata.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindSymbol, TargetKindFile},
			Returns:     []ReturnType{ReturnSummary, ReturnJSON},
			Keywords:    []string{"summary explain definition symbol signature doc"},
			WhereHints:  []string{"symbol identifier method function type"},
			ReturnHints: []string{"summary definition metadata signature"},
		},
		{
			ID:          "code_references",
			Description: "Find references, usages, implementors, callers, or call chains for a symbol.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindSymbol},
			Returns:     []ReturnType{ReturnMatches, ReturnJSON},
			Keywords:    []string{"references usages callers implementors chain call graph"},
			WhereHints:  []string{"symbol identifier method function type"},
			ReturnHints: []string{"references usages call sites callers chain"},
		},
		{
			ID:          "code_diagnostics",
			Description: "Collect diagnostics, warnings, and compiler-style issues for a file.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnSummary, ReturnJSON},
			Keywords:    []string{"diagnostics errors warnings compile problems"},
			WhereHints:  []string{"file path source file"},
			ReturnHints: []string{"diagnostics warnings errors"},
		},
		{
			ID:          "code_rename",
			Description: "Rename a symbol across the project using type-aware edits.",
			Actions:     []Action{ActionWrite},
			TargetKinds: []TargetKind{TargetKindSymbol},
			Returns:     []ReturnType{ReturnStatus, ReturnJSON},
			Keywords:    []string{"rename symbol refactor project-wide"},
			WhereHints:  []string{"symbol identifier"},
			ReturnHints: []string{"rename status edits"},
		},
		{
			ID:          "code_code_action",
			Description: "Apply a code action or quick fix at a file position.",
			Actions:     []Action{ActionWrite},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnStatus, ReturnJSON},
			Keywords:    []string{"code action quickfix refactor apply"},
			WhereHints:  []string{"file path"},
			ReturnHints: []string{"status applied edits"},
		},
		{
			ID:          "code_format",
			Description: "Format a file or file range using IDE formatting.",
			Actions:     []Action{ActionWrite},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnStatus, ReturnJSON},
			Keywords:    []string{"format file code style"},
			WhereHints:  []string{"file path"},
			ReturnHints: []string{"status edits"},
		},
	}
}

func (a *CodeAdapter) Execute(ctx context.Context, capability CapabilityDoc, req *Request) (*AdapterResult, error) {
	if capabilitySupportsAction(capability, ActionRead) && req.Action != ActionRead && !capabilitySupportsAction(capability, req.Action) {
		return nil, fmt.Errorf("unsupported action %q for capability %q", req.Action, capability.ID)
	}
	input, apply, err := buildIDEInput(capability.ID, req)
	if err != nil {
		return nil, err
	}
	args, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("marshal ide input: %w", err)
	}
	result := a.ide.Execute(ctx, domain.ToolCallFull{
		Name:      a.ide.Name(),
		Arguments: args,
	})
	if result.Output.IsError {
		return nil, fmt.Errorf("%s", textOutput(result.Output))
	}
	raw := textOutput(result.Output)
	var payload interface{}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		payload = map[string]interface{}{"raw": raw}
	}
	if apply {
		applied, err := a.applyEdits(payload)
		if err != nil {
			return nil, err
		}
		payload = applied
	}
	return &AdapterResult{
		Payload: payload,
		Evidence: []Evidence{{
			Kind:     "tool",
			Location: string(a.ide.Name()),
			Label:    fmt.Sprintf("IDE mode %s", input.Mode),
		}},
	}, nil
}

func buildIDEInput(capabilityID string, req *Request) (*ide.Input, bool, error) {
	switch capabilityID {
	case "code_summary":
		symbol := strings.TrimSpace(req.Where)
		if symbol == "" {
			return nil, false, fmt.Errorf("where must identify a symbol for code summary")
		}
		input := &ide.Input{Mode: ide.ModeSummary, Symbol: symbol}
		if looksLikePath(req.Where) {
			input.Path = req.Where
			input.Symbol = deriveSymbol(req)
			if input.Symbol == "" {
				return nil, false, fmt.Errorf("symbol could not be inferred from request")
			}
		}
		return input, false, nil
	case "code_references":
		symbol := deriveSymbol(req)
		if symbol == "" {
			return nil, false, fmt.Errorf("symbol could not be inferred from request")
		}
		mode := ide.ModeReferences
		lower := strings.ToLower(req.What + " " + req.ReturnDetail + " " + string(req.ReturnType))
		switch {
		case strings.Contains(lower, "implementor"):
			mode = ide.ModeImplementors
		case strings.Contains(lower, "caller"), strings.Contains(lower, "chain"):
			mode = ide.ModeReverseChain
		}
		return &ide.Input{Mode: mode, Symbol: symbol, Path: derivePathHint(req)}, false, nil
	case "code_diagnostics":
		path := strings.TrimSpace(req.Where)
		if path == "" {
			path = derivePathHint(req)
		}
		if path == "" {
			return nil, false, fmt.Errorf("where must identify a file path for diagnostics")
		}
		return &ide.Input{Mode: ide.ModeDiagnostics, Path: path}, false, nil
	case "code_rename":
		symbol := deriveSymbol(req)
		if symbol == "" {
			return nil, false, fmt.Errorf("where must identify a symbol for rename")
		}
		newName := firstConstraintString(req.Constraints, "new_name")
		if newName == "" {
			return nil, false, fmt.Errorf("rename requires constraints.new_name")
		}
		return &ide.Input{Mode: ide.ModeRename, Symbol: symbol, NewName: newName}, true, nil
	case "code_code_action":
		path := strings.TrimSpace(req.Where)
		if path == "" {
			return nil, false, fmt.Errorf("where must identify a file path for code_action")
		}
		line := firstConstraintInt(req.Constraints, "line", 0)
		column := firstConstraintInt(req.Constraints, "column", 0)
		if line <= 0 || column <= 0 {
			return nil, false, fmt.Errorf("code_action requires constraints.line and constraints.column")
		}
		return &ide.Input{Mode: ide.ModeCodeAction, Path: path, Line: &line, Column: &column}, true, nil
	case "code_format":
		path := strings.TrimSpace(req.Where)
		if path == "" {
			return nil, false, fmt.Errorf("where must identify a file path for format")
		}
		input := &ide.Input{Mode: ide.ModeFormat, Path: path}
		if line := firstConstraintInt(req.Constraints, "line", 0); line > 0 {
			col := firstConstraintInt(req.Constraints, "column", 1)
			endLine := firstConstraintInt(req.Constraints, "end_line", 0)
			endCol := firstConstraintInt(req.Constraints, "end_column", 1)
			if endLine > 0 {
				input.Line = &line
				input.Column = &col
				input.EndLine = &endLine
				input.EndCol = &endCol
			}
		}
		return input, true, nil
	default:
		return nil, false, fmt.Errorf("unsupported code capability %q", capabilityID)
	}
}

func (a *CodeAdapter) applyEdits(payload interface{}) (interface{}, error) {
	resultMap, ok := payload.(map[string]interface{})
	if !ok {
		return payload, nil
	}
	rawEdits, ok := resultMap["edits"]
	if !ok {
		rawActions, ok := resultMap["code_actions"]
		if !ok {
			return payload, nil
		}
		actions, err := decodeCodeActions(rawActions)
		if err != nil {
			return nil, err
		}
		selected := selectCodeAction(actions)
		if selected == nil || len(selected.Edits) == 0 {
			return nil, fmt.Errorf("code_action returned no editable changes")
		}
		rawEdits = selected.Edits
	}
	edits, err := decodeTextEdits(rawEdits)
	if err != nil {
		return nil, err
	}
	if len(edits) == 0 {
		return map[string]interface{}{"status": "no_changes", "changed": false}, nil
	}
	if err := a.applyTextEdits(edits); err != nil {
		return nil, err
	}
	files := uniqueStrings(func() []string {
		out := make([]string, 0, len(edits))
		for _, edit := range edits {
			out = append(out, a.absPath(edit.File))
		}
		return out
	}())
	return map[string]interface{}{
		"status":  "applied",
		"changed": true,
		"files":   files,
		"edits":   edits,
	}, nil
}

type GitHubExecutor interface {
	Execute(ctx context.Context, input *githubrt.Request) (*githubrt.Result, error)
}

type GitStructuredExecutor interface {
	ExecuteStructured(ctx context.Context, input *gitrt.StructuredRequest) (*gitrt.StructuredResult, error)
}

type GitAdapter struct {
	service GitStructuredExecutor
}

func NewGitAdapter(service GitStructuredExecutor) *GitAdapter {
	return &GitAdapter{service: service}
}

func (a *GitAdapter) Name() Area { return AreaGit }

func (a *GitAdapter) Capabilities() []CapabilityDoc {
	return []CapabilityDoc{
		{
			ID:          "git_show_file",
			Description: "Show the contents of a file at a specific git ref.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnContent, ReturnJSON},
			Keywords:    []string{"git show file ref revision contents"},
			WhereHints:  []string{"file path"},
			ReturnHints: []string{"file content"},
		},
		{
			ID:          "git_blame",
			Description: "Show git blame information for a file.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnSummary, ReturnContent, ReturnJSON},
			Keywords:    []string{"git blame ownership author line history"},
			WhereHints:  []string{"file path"},
			ReturnHints: []string{"blame lines history"},
		},
		{
			ID:          "git_diff_base",
			Description: "Show diff against a base ref or branch.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile, TargetKindRepository},
			Returns:     []ReturnType{ReturnContent, ReturnJSON},
			Keywords:    []string{"git diff base branch changes patch"},
			WhereHints:  []string{"file path optional base branch ref"},
			ReturnHints: []string{"diff patch"},
		},
		{
			ID:          "git_changed_files",
			Description: "List changed files against a base ref or branch.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile, TargetKindRepository},
			Returns:     []ReturnType{ReturnMatches, ReturnJSON},
			Keywords:    []string{"git changed files name-only base branch"},
			WhereHints:  []string{"file path optional base branch ref"},
			ReturnHints: []string{"changed file paths"},
		},
	}
}

func (a *GitAdapter) Execute(ctx context.Context, capability CapabilityDoc, req *Request) (*AdapterResult, error) {
	if req.Action != ActionRead {
		return nil, fmt.Errorf("area %q currently supports only action %q", a.Name(), ActionRead)
	}
	base := firstConstraintString(req.Constraints, "base")
	ref := firstConstraintString(req.Constraints, "ref")
	path := strings.TrimSpace(req.Where)
	if req.TargetKind == TargetKindRepository && strings.Contains(path, "/") == false {
		path = ""
	}
	switch capability.ID {
	case "git_show_file":
		result, err := a.service.ExecuteStructured(ctx, &gitrt.StructuredRequest{
			Operation: "show_file",
			Ref:       ref,
			Path:      path,
		})
		if err != nil {
			return nil, err
		}
		return &AdapterResult{Payload: result, Evidence: []Evidence{{Kind: "git", Location: localFirstNonEmpty(path, ref), Label: "Git show file"}}}, nil
	case "git_blame":
		result, err := a.service.ExecuteStructured(ctx, &gitrt.StructuredRequest{
			Operation: "blame",
			Ref:       ref,
			Path:      path,
		})
		if err != nil {
			return nil, err
		}
		return &AdapterResult{Payload: result, Evidence: []Evidence{{Kind: "git", Location: path, Label: "Git blame"}}}, nil
	case "git_diff_base":
		result, err := a.service.ExecuteStructured(ctx, &gitrt.StructuredRequest{
			Operation: "diff_base",
			BaseRef:   base,
			Path:      path,
		})
		if err != nil {
			return nil, err
		}
		return &AdapterResult{Payload: result, Evidence: []Evidence{{Kind: "git", Location: localFirstNonEmpty(path, base), Label: "Git diff base"}}}, nil
	case "git_changed_files":
		result, err := a.service.ExecuteStructured(ctx, &gitrt.StructuredRequest{
			Operation: "changed_files",
			BaseRef:   base,
			Path:      path,
			Limit:     firstConstraintInt(req.Constraints, "limit", 100),
		})
		if err != nil {
			return nil, err
		}
		return &AdapterResult{Payload: result, Evidence: []Evidence{{Kind: "git", Location: localFirstNonEmpty(path, base), Label: "Git changed files"}}}, nil
	default:
		return nil, fmt.Errorf("unsupported git capability %q", capability.ID)
	}
}

type GitHubAdapter struct {
	service GitHubExecutor
}

func NewGitHubAdapter(service GitHubExecutor) *GitHubAdapter {
	return &GitHubAdapter{service: service}
}

func (a *GitHubAdapter) Name() Area { return AreaGitHub }

func (a *GitHubAdapter) Capabilities() []CapabilityDoc {
	return []CapabilityDoc{
		{
			ID:          "github_issue",
			Description: "Fetch a GitHub issue or pull request by repository and number.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindIssue, TargetKindPullRequest},
			Returns:     []ReturnType{ReturnSummary, ReturnContent, ReturnJSON},
			Keywords:    []string{"issue pull request pr ticket discussion"},
			WhereHints:  []string{"owner repo issue number owner/repo#123 https://github.com/owner/repo/issues/123"},
			ReturnHints: []string{"issue body labels state title content"},
		},
		{
			ID:          "github_file",
			Description: "Fetch a file from a GitHub repository at a ref.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindFile},
			Returns:     []ReturnType{ReturnContent, ReturnJSON},
			Keywords:    []string{"file contents source read blob"},
			WhereHints:  []string{"owner/repo:path ref branch sha"},
			ReturnHints: []string{"file content blob source text"},
		},
		{
			ID:          "github_repo",
			Description: "Fetch repository metadata or search repositories on GitHub.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindRepository, TargetKindQuery},
			Returns:     []ReturnType{ReturnSummary, ReturnJSON},
			Keywords:    []string{"repository repo metadata stars topics search"},
			WhereHints:  []string{"owner/repo textual description"},
			ReturnHints: []string{"repo metadata search results"},
		},
	}
}

func (a *GitHubAdapter) Execute(ctx context.Context, capability CapabilityDoc, req *Request) (*AdapterResult, error) {
	if req.Action != ActionRead {
		return nil, fmt.Errorf("area %q currently supports only action %q", a.Name(), ActionRead)
	}
	input, evidenceLocation, err := buildGitHubRequest(capability.ID, req)
	if err != nil {
		return nil, err
	}
	result, err := a.service.Execute(ctx, input)
	if err != nil {
		return nil, err
	}
	evidence := []Evidence{{Kind: "url", Location: result.URL, Label: "GitHub result"}}
	if evidenceLocation != "" {
		evidence = append(evidence, Evidence{Kind: "github", Location: evidenceLocation, Label: "GitHub target"})
	}
	return &AdapterResult{Payload: result, Evidence: evidence}, nil
}

func buildGitHubRequest(capabilityID string, req *Request) (*githubrt.Request, string, error) {
	switch capabilityID {
	case "github_issue":
		repo, number, err := parseIssueRefWithFallback(req.Where, req.What)
		if err != nil {
			return nil, "", err
		}
		return &githubrt.Request{Operation: "issue_get", Repo: repo, Number: number}, fmt.Sprintf("%s#%d", repo, number), nil
	case "github_file":
		repo, path, ref, err := parseGitHubFileRef(req.Where)
		if err != nil {
			return nil, "", err
		}
		if override := firstConstraintString(req.Constraints, "ref"); override != "" {
			ref = override
		}
		return &githubrt.Request{Operation: "file_get", Repo: repo, Path: path, Ref: ref}, req.Where, nil
	case "github_repo":
		if repo := parseRepoOnly(req.Where); repo != "" {
			return &githubrt.Request{Operation: "repo_get", Repo: repo}, repo, nil
		}
		limit := firstConstraintInt(req.Constraints, "limit", 5)
		query := strings.TrimSpace(req.Where)
		if query == "" {
			query = req.What
		}
		return &githubrt.Request{Operation: "repo_search", Query: query, Limit: limit}, query, nil
	default:
		return nil, "", fmt.Errorf("unsupported github capability %q", capabilityID)
	}
}

type WebExecutor interface {
	Execute(ctx context.Context, input *webrt.Request) (*webrt.Result, error)
}

type WebAdapter struct {
	service WebExecutor
}

func NewWebAdapter(service WebExecutor) *WebAdapter {
	return &WebAdapter{service: service}
}

func (a *WebAdapter) Name() Area { return AreaWeb }

func (a *WebAdapter) Capabilities() []CapabilityDoc {
	return []CapabilityDoc{
		{
			ID:          "web_fetch",
			Description: "Fetch a specific web page by URL and return page title and extracted text.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindURL},
			Returns:     []ReturnType{ReturnContent, ReturnJSON},
			Keywords:    []string{"fetch url page content article html"},
			WhereHints:  []string{"url http https"},
			ReturnHints: []string{"page content title text"},
		},
		{
			ID:          "web_search",
			Description: "Search the public web by textual query and return top search results.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindQuery},
			Returns:     []ReturnType{ReturnMatches, ReturnJSON},
			Keywords:    []string{"search web query results links snippets"},
			WhereHints:  []string{"textual description query keywords"},
			ReturnHints: []string{"search results links snippets"},
		},
		{
			ID:          "web_research",
			Description: "Perform bounded web research and return a summary plus sources.",
			Actions:     []Action{ActionRead},
			TargetKinds: []TargetKind{TargetKindQuery},
			Returns:     []ReturnType{ReturnSummary, ReturnJSON},
			Keywords:    []string{"web research investigate summarize sources"},
			WhereHints:  []string{"goal topic query"},
			ReturnHints: []string{"summary sources"},
		},
	}
}

func (a *WebAdapter) Execute(ctx context.Context, capability CapabilityDoc, req *Request) (*AdapterResult, error) {
	if req.Action != ActionRead {
		return nil, fmt.Errorf("area %q currently supports only action %q", a.Name(), ActionRead)
	}
	var input *webrt.Request
	switch capability.ID {
	case "web_fetch":
		url := strings.TrimSpace(req.Where)
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			return nil, fmt.Errorf("where must be a URL for web fetch")
		}
		input = &webrt.Request{Operation: "fetch", URL: url}
	case "web_search":
		query := strings.TrimSpace(req.Where)
		if strings.HasPrefix(query, "http://") || strings.HasPrefix(query, "https://") || query == "" {
			query = strings.TrimSpace(req.What)
		}
		if query == "" {
			return nil, fmt.Errorf("web search query is required")
		}
		input = &webrt.Request{Operation: "search", Query: query, Limit: firstConstraintInt(req.Constraints, "limit", 5)}
	case "web_research":
		goal := strings.TrimSpace(req.Where)
		if goal == "" {
			goal = strings.TrimSpace(req.What)
		}
		input = &webrt.Request{
			Operation: "research",
			Goal:      goal,
			Context:   req.ReturnDetail,
			Limit:     firstConstraintInt(req.Constraints, "limit", 3),
		}
	default:
		return nil, fmt.Errorf("unsupported web capability %q", capability.ID)
	}
	result, err := a.service.Execute(ctx, input)
	if err != nil {
		return nil, err
	}
	location := result.URL
	if capability.ID == "web_search" {
		location = input.Query
	}
	return &AdapterResult{
		Payload: result,
		Evidence: []Evidence{{
			Kind:     "web",
			Location: location,
			Label:    "Web result",
		}},
	}, nil
}

func textOutput(output domain.ToolOutput) string {
	if len(output.Values) == 0 || output.Values[0].Text == nil {
		return ""
	}
	return *output.Values[0].Text
}

func deriveSearchPattern(req *Request) string {
	if looksRegex(req.Where) {
		return req.Where
	}
	if pattern := firstQuoted(req.What); pattern != "" {
		return pattern
	}
	return deriveSymbol(req)
}

func deriveSymbol(req *Request) string {
	if !looksLikePath(req.Where) && req.Where != "" {
		return req.Where
	}
	return firstQuoted(req.What)
}

func derivePathHint(req *Request) string {
	if looksLikePath(req.Where) {
		return req.Where
	}
	return firstQuoted(req.ReturnDetail)
}

func (a *CodeAdapter) absPath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(a.cwd, path)
}

func (a *CodeAdapter) applyTextEdits(edits []ide.TextEditEntry) error {
	grouped := map[string][]ide.TextEditEntry{}
	for _, edit := range edits {
		path := a.absPath(edit.File)
		grouped[path] = append(grouped[path], edit)
	}
	for path, fileEdits := range grouped {
		contentOut := a.reader(&runtimefs.ReadInput{FilePath: path, ShowLineNumbers: boolPtr(false)})
		if contentOut.IsError {
			return fmt.Errorf("%s", textOutput(contentOut))
		}
		current := textOutput(contentOut)
		next, err := applyEditsToContent(current, fileEdits)
		if err != nil {
			return fmt.Errorf("apply edits to %s: %w", path, err)
		}
		overwrite := true
		writeOut := a.writer(&runtimefs.WriteInput{FilePath: path, Content: next, Overwrite: &overwrite})
		if writeOut.IsError {
			return fmt.Errorf("%s", textOutput(writeOut))
		}
	}
	return nil
}

func applyEditsToContent(content string, edits []ide.TextEditEntry) (string, error) {
	offsets := lineColumnOffsets(content)
	sort.Slice(edits, func(i, j int) bool {
		if edits[i].Line == edits[j].Line {
			if edits[i].Column == edits[j].Column {
				if edits[i].EndLine == edits[j].EndLine {
					return edits[i].EndCol > edits[j].EndCol
				}
				return edits[i].EndLine > edits[j].EndLine
			}
			return edits[i].Column > edits[j].Column
		}
		return edits[i].Line > edits[j].Line
	})
	for _, edit := range edits {
		start, err := offsetForPosition(offsets, edit.Line, edit.Column)
		if err != nil {
			return "", err
		}
		end, err := offsetForPosition(offsets, edit.EndLine, edit.EndCol)
		if err != nil {
			return "", err
		}
		if start > end || start < 0 || end > len(content) {
			return "", fmt.Errorf("invalid edit range")
		}
		content = content[:start] + edit.NewText + content[end:]
		offsets = lineColumnOffsets(content)
	}
	return content, nil
}

func lineColumnOffsets(content string) []int {
	offsets := []int{0}
	for idx, ch := range content {
		if ch == '\n' {
			offsets = append(offsets, idx+1)
		}
	}
	return offsets
}

func offsetForPosition(offsets []int, line, column int) (int, error) {
	if line <= 0 || line > len(offsets) {
		return 0, fmt.Errorf("line %d out of range", line)
	}
	return offsets[line-1] + max(0, column-1), nil
}

func decodeTextEdits(raw interface{}) ([]ide.TextEditEntry, error) {
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("marshal edits: %w", err)
	}
	var edits []ide.TextEditEntry
	if err := json.Unmarshal(data, &edits); err != nil {
		return nil, fmt.Errorf("decode edits: %w", err)
	}
	return edits, nil
}

func decodeCodeActions(raw interface{}) ([]ide.CodeActionEntry, error) {
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("marshal code actions: %w", err)
	}
	var actions []ide.CodeActionEntry
	if err := json.Unmarshal(data, &actions); err != nil {
		return nil, fmt.Errorf("decode code actions: %w", err)
	}
	return actions, nil
}

func selectCodeAction(actions []ide.CodeActionEntry) *ide.CodeActionEntry {
	for i := range actions {
		if actions[i].IsPreferred {
			return &actions[i]
		}
	}
	if len(actions) == 0 {
		return nil
	}
	return &actions[0]
}

func collectGlobMatches(root, pattern string, limit int) ([]string, error) {
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	regex, err := globPatternToRegexp(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid glob pattern: %w", err)
	}
	matches := []string{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			rel = ""
		}
		candidate := rel
		if candidate == "" {
			candidate = filepath.Base(root)
		}
		if regex.MatchString(candidate) {
			matches = append(matches, path)
			if limit > 0 && len(matches) >= limit {
				return fs.SkipAll
			}
		}
		return nil
	})
	if err != nil && err != fs.SkipAll {
		return nil, err
	}
	return matches, nil
}

func globPatternToRegexp(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		switch ch {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString(`[^/]*`)
			}
		case '?':
			b.WriteString(`[^/]`)
		case '.', '+', '(', ')', '[', ']', '{', '}', '^', '$', '|', '\\':
			b.WriteString(`\`)
			b.WriteByte(ch)
		default:
			b.WriteByte(ch)
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func buildTree(root string, maxDepth int, include, exclude string) (string, []string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return "", nil, fmt.Errorf("tree root not found: %w", err)
	}
	if !info.IsDir() {
		return filepath.Base(root), []string{root}, nil
	}
	includeRe, _ := optionalGlobRegexp(include)
	excludeRe, _ := optionalGlobRegexp(exclude)
	lines := []string{filepath.Base(root)}
	entries := []string{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == root {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		depth := strings.Count(rel, "/") + 1
		if maxDepth > 0 && depth > maxDepth {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if includeRe != nil && !includeRe.MatchString(rel) && !d.IsDir() {
			return nil
		}
		if excludeRe != nil && excludeRe.MatchString(rel) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		lines = append(lines, strings.Repeat("  ", depth)+d.Name())
		entries = append(entries, path)
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return strings.Join(lines, "\n"), entries, nil
}

func optionalGlobRegexp(pattern string) (*regexp.Regexp, error) {
	if strings.TrimSpace(pattern) == "" {
		return nil, nil
	}
	return globPatternToRegexp(filepath.ToSlash(strings.TrimSpace(pattern)))
}

func firstQuoted(value string) string {
	for _, quote := range []string{`"`, `'`, "`"} {
		parts := strings.Split(value, quote)
		if len(parts) >= 3 && strings.TrimSpace(parts[1]) != "" {
			return strings.TrimSpace(parts[1])
		}
	}
	return ""
}

func boolPtr(v bool) *bool { return &v }

func localFirstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func uniqueStrings(values []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func looksRegex(value string) bool {
	return strings.ContainsAny(value, `.*+?[]()|^$`)
}

func looksLikePath(value string) bool {
	return strings.Contains(value, "/") || strings.HasSuffix(value, ".go") || strings.HasSuffix(value, ".ts") || strings.HasSuffix(value, ".py")
}

func firstConstraintString(constraints map[string]interface{}, key string) string {
	if constraints == nil {
		return ""
	}
	raw, ok := constraints[key]
	if !ok {
		return ""
	}
	switch value := raw.(type) {
	case string:
		return strings.TrimSpace(value)
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", raw))
	}
}

func constraintStringList(constraints map[string]interface{}, key string) []string {
	if constraints == nil {
		return nil
	}
	raw, ok := constraints[key]
	if !ok {
		return nil
	}
	switch value := raw.(type) {
	case []string:
		return uniqueStrings(value)
	case []interface{}:
		var out []string
		for _, item := range value {
			text := strings.TrimSpace(fmt.Sprintf("%v", item))
			if text != "" {
				out = append(out, text)
			}
		}
		return uniqueStrings(out)
	case string:
		if value == "" {
			return nil
		}
		parts := splitMultiPathWhere(value)
		if len(parts) > 0 {
			return parts
		}
		return []string{strings.TrimSpace(value)}
	default:
		return nil
	}
}

func firstConstraintInt(constraints map[string]interface{}, key string, fallback int) int {
	if constraints == nil {
		return fallback
	}
	raw, ok := constraints[key]
	if !ok {
		return fallback
	}
	switch value := raw.(type) {
	case int:
		return value
	case float64:
		return int(value)
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err == nil {
			return parsed
		}
	}
	return fallback
}

func firstConstraintBool(constraints map[string]interface{}, key string, fallback bool) bool {
	if constraints == nil {
		return fallback
	}
	raw, ok := constraints[key]
	if !ok {
		return fallback
	}
	switch value := raw.(type) {
	case bool:
		return value
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "1", "yes":
			return true
		case "false", "0", "no":
			return false
		}
	}
	return fallback
}

func shapeReadPayload(returnType ReturnType, payload map[string]interface{}, content string) interface{} {
	switch returnType {
	case ReturnContent:
		return map[string]interface{}{
			"path":    payload["path"],
			"content": content,
		}
	case ReturnSummary:
		return map[string]interface{}{
			"path":    payload["path"],
			"summary": summarizeInline(content, 200),
		}
	default:
		return payload
	}
}

func shapeSearchPayload(returnType ReturnType, payload map[string]interface{}) interface{} {
	switch returnType {
	case ReturnSummary:
		return map[string]interface{}{
			"path":    payload["path"],
			"pattern": payload["pattern"],
			"summary": summarizeInline(fmt.Sprintf("%v", payload["matches"]), 200),
		}
	default:
		return payload
	}
}

func shapeMutationPayload(returnType ReturnType, payload map[string]interface{}) interface{} {
	switch returnType {
	case ReturnStatus:
		return map[string]interface{}{
			"status":  payload["status"],
			"changed": payload["changed"],
			"path":    payload["path"],
		}
	default:
		return payload
	}
}

func summarizeInline(value string, max int) string {
	value = strings.Join(strings.Fields(value), " ")
	if len(value) <= max {
		return value
	}
	if max <= 3 {
		return value[:max]
	}
	return value[:max-3] + "..."
}

func buildConditionalWriteRecoveryHints(content, oldString string) string {
	candidate := firstNonEmptyLine(oldString)
	if candidate == "" {
		return "No non-empty old_string line was available for recovery."
	}
	lines := strings.Split(content, "\n")
	var matches []string
	for idx, line := range lines {
		if strings.Contains(line, candidate) {
			start := max(0, idx-2)
			end := min(len(lines), idx+3)
			matches = append(matches, fmt.Sprintf("around line %d:\n%s", idx+1, strings.Join(lines[start:end], "\n")))
		}
		if len(matches) >= 3 {
			break
		}
	}
	if len(matches) == 0 {
		return fmt.Sprintf("Nearest match not found for first significant line: %q", candidate)
	}
	return strings.Join(matches, "\n---\n")
}

func firstNonEmptyLine(value string) string {
	for _, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func enforcePathGuardForSearch(path string, guard map[string]interface{}) error {
	if len(guard) == 0 {
		return nil
	}
	if mustExist, ok := guard["must_exist"]; ok && firstConstraintBool(map[string]interface{}{"must_exist": mustExist}, "must_exist", false) {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("guard failed: path must exist: %s", path)
		}
	}
	return nil
}

func enforceFileGuards(path string, guard map[string]interface{}) error {
	if len(guard) == 0 {
		return nil
	}
	info, statErr := os.Stat(path)
	mustExist := firstConstraintBool(guard, "must_exist", false)
	mustNotExist := firstConstraintBool(guard, "must_not_exist", false)
	if mustExist && statErr != nil {
		return fmt.Errorf("guard failed: file must exist: %s", path)
	}
	if mustNotExist && statErr == nil {
		return fmt.Errorf("guard failed: file must not exist: %s", path)
	}
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return nil
		}
		return fmt.Errorf("guard stat failed: %w", statErr)
	}
	if info.IsDir() {
		return fmt.Errorf("guard failed: expected file, got directory: %s", path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("guard read failed: %w", err)
	}
	if expected := firstConstraintString(guard, "expected_contains"); expected != "" && !strings.Contains(string(content), expected) {
		return fmt.Errorf("guard failed: file does not contain expected text")
	}
	if unexpected := firstConstraintString(guard, "expected_not_contains"); unexpected != "" && strings.Contains(string(content), unexpected) {
		return fmt.Errorf("guard failed: file contains forbidden text")
	}
	if expectedHash := firstConstraintString(guard, "expected_hash"); expectedHash != "" {
		sum := sha256.Sum256(content)
		actual := fmt.Sprintf("%x", sum[:])
		if !strings.EqualFold(actual, expectedHash) {
			return fmt.Errorf("guard failed: expected hash %s, got %s", expectedHash, actual)
		}
	}
	return nil
}

func copyMap(src map[string]interface{}) map[string]interface{} {
	if len(src) == 0 {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{}, len(src))
	for key, value := range src {
		out[key] = value
	}
	return out
}

func parseIssueRef(value string) (string, int, error) {
	parts := strings.Split(strings.TrimSpace(value), "#")
	if len(parts) != 2 {
		return "", 0, fmt.Errorf("where must look like owner/repo#123")
	}
	repo := parseRepoOnly(parts[0])
	if repo == "" {
		return "", 0, fmt.Errorf("invalid repository reference %q", parts[0])
	}
	number, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || number <= 0 {
		return "", 0, fmt.Errorf("invalid issue number %q", parts[1])
	}
	return repo, number, nil
}

func parseIssueRefWithFallback(where, what string) (string, int, error) {
	if repo, number, err := parseIssueRef(where); err == nil {
		return repo, number, nil
	}
	if repo, number, ok := parseGitHubIssueURL(where); ok {
		return repo, number, nil
	}
	repo := parseRepoOnly(where)
	if repo != "" {
		number, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(what, "#")))
		if err == nil && number > 0 {
			return repo, number, nil
		}
	}
	return "", 0, fmt.Errorf("where must look like owner/repo#123, owner/repo with what=#123, or a GitHub issue URL")
}

func parseGitHubIssueURL(value string) (string, int, bool) {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "https://github.com/")
	value = strings.TrimPrefix(value, "http://github.com/")
	parts := strings.Split(value, "/")
	if len(parts) < 4 {
		return "", 0, false
	}
	if parts[0] == "" || parts[1] == "" {
		return "", 0, false
	}
	if parts[2] != "issues" && parts[2] != "pull" {
		return "", 0, false
	}
	number, err := strconv.Atoi(strings.TrimSpace(parts[3]))
	if err != nil || number <= 0 {
		return "", 0, false
	}
	return parts[0] + "/" + parts[1], number, true
}

func parseGitHubFileRef(value string) (repo, path, ref string, err error) {
	parts := strings.SplitN(strings.TrimSpace(value), ":", 2)
	if len(parts) != 2 {
		return "", "", "", fmt.Errorf("where must look like owner/repo:path@ref")
	}
	repo = parseRepoOnly(parts[0])
	if repo == "" {
		return "", "", "", fmt.Errorf("invalid repository reference %q", parts[0])
	}
	pathRef := parts[1]
	if at := strings.LastIndex(pathRef, "@"); at >= 0 {
		ref = strings.TrimSpace(pathRef[at+1:])
		pathRef = pathRef[:at]
	}
	path = strings.TrimSpace(pathRef)
	if path == "" {
		return "", "", "", fmt.Errorf("file path is required")
	}
	return repo, path, ref, nil
}

func parseRepoOnly(value string) string {
	value = strings.TrimSpace(strings.TrimPrefix(value, "https://github.com/"))
	parts := strings.Split(value, "/")
	if len(parts) < 2 {
		return ""
	}
	if parts[0] == "" || parts[1] == "" {
		return ""
	}
	return parts[0] + "/" + parts[1]
}
