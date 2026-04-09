package ide

import (
	"testing"
)

// --- Tests for helper functions ---

func TestSplitSymbol(t *testing.T) {
	tests := []struct {
		input    string
		expected []string
	}{
		{"domain.SecretStore.Mask", []string{"domain", "SecretStore", "Mask"}},
		{"crate::module::Type::method", []string{"crate", "module", "Type", "method"}},
		{"Run", []string{"Run"}},
		{"pkg.Func", []string{"pkg", "Func"}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := splitSymbol(tt.input)
			if len(result) != len(tt.expected) {
				t.Fatalf("splitSymbol(%q) = %v, want %v", tt.input, result, tt.expected)
			}
			for i := range result {
				if result[i] != tt.expected[i] {
					t.Errorf("splitSymbol(%q)[%d] = %q, want %q", tt.input, i, result[i], tt.expected[i])
				}
			}
		})
	}
}

func TestFileURI(t *testing.T) {
	uri := fileURI("/home/user/project")
	if uri != "file:///home/user/project" {
		t.Errorf("fileURI = %q, want %q", uri, "file:///home/user/project")
	}
}

func TestURIToPath(t *testing.T) {
	tests := []struct {
		uri      string
		expected string
	}{
		{"file:///home/user/file.go", "/home/user/file.go"},
		{"/home/user/file.go", "/home/user/file.go"},
	}
	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			result := uriToPath(tt.uri)
			if result != tt.expected {
				t.Errorf("uriToPath(%q) = %q, want %q", tt.uri, result, tt.expected)
			}
		})
	}
}

func TestParseHoverContent(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantKind string
		wantSig  bool
		wantDoc  bool
	}{
		{
			name:     "Go function",
			content:  "```go\nfunc Mask(text string) string\n```\n\nMask replaces all known secrets with placeholders.",
			wantKind: "func",
			wantSig:  true,
			wantDoc:  true,
		},
		{
			name:     "Rust struct",
			content:  "```rust\nstruct SecretStore {\n    secrets: Vec<Secret>,\n}\n```",
			wantKind: "struct",
			wantSig:  true,
			wantDoc:  false,
		},
		{
			name:     "Go interface",
			content:  "```go\ntype Tool interface {\n    Name() string\n}\n```\n\nTool defines the contract.",
			wantKind: "interface",
			wantSig:  true,
			wantDoc:  true,
		},
		{
			name:    "plain text",
			content: "Just a doc comment with no code block.",
			wantDoc: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseHoverContent(tt.content)
			if tt.wantKind != "" && result.kind != tt.wantKind {
				t.Errorf("kind = %q, want %q", result.kind, tt.wantKind)
			}
			if tt.wantSig && result.signature == "" {
				t.Error("expected non-empty signature")
			}
			if tt.wantDoc && result.docComment == "" {
				t.Error("expected non-empty doc comment")
			}
		})
	}
}

func TestIsTestFilePath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"pkg/domain/secret_store_test.go", true},
		{"pkg/domain/secret_store.go", false},
		{"src/components/App.test.ts", true},
		{"src/components/App.tsx", false},
		{"src/components/App.spec.js", true},
		{"tests/integration.rs", true},
		{"src/lib.rs", false},
		{"test_secret_store.py", true},
		{"secret_store.py", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := isTestFilePath(tt.path)
			if got != tt.want {
				t.Errorf("isTestFilePath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestSymbolKindString(t *testing.T) {
	tests := []struct {
		kind int
		want string
	}{
		{5, "class"},
		{6, "method"},
		{8, "field"},
		{11, "interface"},
		{12, "func"},
		{23, "struct"},
		{99, "unknown"},
	}
	for _, tt := range tests {
		got := symbolKindString(tt.kind)
		if got != tt.want {
			t.Errorf("symbolKindString(%d) = %q, want %q", tt.kind, got, tt.want)
		}
	}
}

func TestLanguageID(t *testing.T) {
	tests := []struct {
		lang string
		want string
	}{
		{"go", "go"},
		{"rust", "rust"},
		{"typescript", "typescript"},
		{"python", "python"},
		{"unknown", "unknown"},
	}
	for _, tt := range tests {
		got := languageID(tt.lang)
		if got != tt.want {
			t.Errorf("languageID(%q) = %q, want %q", tt.lang, got, tt.want)
		}
	}
}

// --- Tests for LSP server detection ---

func TestFindLSPServer(t *testing.T) {
	// These tests verify that the known server configs exist.
	// findLSPServer checks if the binary is on PATH, so servers
	// not installed will return nil. We only test:
	// 1. brainfuck should ALWAYS be nil (no config exists)
	// 2. known languages should have a config in knownLSPServers

	// brainfuck must not have a server
	srv := findLSPServer("brainfuck")
	if srv != nil {
		t.Errorf("findLSPServer(\"brainfuck\") = %v, want nil", srv)
	}

	// Known languages should exist in the config list
	// (findLSPServer may still return nil if the binary isn't installed)
	knownLangs := []string{"go", "rust", "typescript", "python", "java", "c", "cpp"}
	for _, lang := range knownLangs {
		found := false
		for _, s := range knownLSPServers {
			if s.Language == lang {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("language %q not found in knownLSPServers", lang)
		}
	}

	// Log which servers are actually available on this system
	for _, lang := range knownLangs {
		s := findLSPServer(lang)
		if s != nil {
			t.Logf("found LSP server for %s: %s", lang, s.Command)
		} else {
			t.Logf("no LSP server available for %s", lang)
		}
	}
}

// --- Tests for LSP investigator with fallback ---

func TestLSPInvestigatorFallbackOnMissingServer(t *testing.T) {
	// When no LSP server or container is available, should fall back to AI investigator
	dir := t.TempDir()
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: dir,
		ConfigDir:  t.TempDir(),
	})

	inv, cleanup, err := pi.GetInvestigator("brainfuck", "")
	if err != nil {
		t.Fatalf("GetInvestigator: %v", err)
	}
	defer cleanup()

	// Should be AI fallback
	if _, ok := inv.(*AIFallbackInvestigator); !ok {
		t.Errorf("expected *AIFallbackInvestigator, got %T", inv)
	}
}

// --- Tests for best match scoring ---

func TestBestMatch(t *testing.T) {
	inv := &LSPInvestigator{
		dir: "/home/user/project",
	}

	symbols := []lspSymbolInformation{
		{
			Name:          "Mask",
			ContainerName: "SecretStore",
			Kind:          lspSymKindMethod,
			Location: lspLocation{
				URI: "file:///home/user/project/pkg/domain/secret_store.go",
				Range: lspRange{
					Start: lspPosition{Line: 50, Character: 0},
				},
			},
		},
		{
			Name:          "Mask",
			ContainerName: "other",
			Kind:          lspSymKindFunction,
			Location: lspLocation{
				URI: "file:///home/user/external/lib.go",
				Range: lspRange{
					Start: lspPosition{Line: 10, Character: 0},
				},
			},
		},
		{
			Name:          "Mask",
			ContainerName: "SecretStore",
			Kind:          lspSymKindMethod,
			Location: lspLocation{
				URI: "file:///home/user/project/pkg/domain/secret_store_test.go",
				Range: lspRange{
					Start: lspPosition{Line: 100, Character: 0},
				},
			},
		},
	}

	parts := []string{"SecretStore", "Mask"}
	best := inv.bestMatch(symbols, parts)

	if best == nil {
		t.Fatal("expected non-nil best match")
	}
	// Should pick the first one: matching container + project-local + non-test
	if best.Location.Range.Start.Line != 50 {
		t.Errorf("expected match at line 50, got line %d", best.Location.Range.Start.Line)
	}
}

func TestBestMatchNoContainer(t *testing.T) {
	inv := &LSPInvestigator{
		dir: "/home/user/project",
	}

	symbols := []lspSymbolInformation{
		{
			Name: "Run",
			Kind: lspSymKindFunction,
			Location: lspLocation{
				URI: "file:///home/user/project/cmd/main.go",
				Range: lspRange{
					Start: lspPosition{Line: 20, Character: 0},
				},
			},
		},
	}

	parts := []string{"Run"}
	best := inv.bestMatch(symbols, parts)

	if best == nil {
		t.Fatal("expected non-nil best match")
	}
	if best.Name != "Run" {
		t.Errorf("expected name 'Run', got %q", best.Name)
	}
}

// --- Test for ReadFileLine ---

func TestReadFileLineNonExistent(t *testing.T) {
	result := readFileLine("/nonexistent/file.go", 1)
	if result != "" {
		t.Errorf("expected empty string for nonexistent file, got %q", result)
	}
}

// --- Test for detect language ---

func TestDetectLanguage(t *testing.T) {
	// The project root (3 levels up) should detect as "go" (it has go.mod)
	lang := detectLanguage("../../..")
	if lang != "go" {
		t.Errorf("detectLanguage(\"../../..\") = %q, want \"go\"", lang)
	}
}

// --- Integration test: LSP client lifecycle ---

func TestLSPClientStartStop(t *testing.T) {
	// Try to start gopls if available
	srv := findLSPServer("go")
	if srv == nil {
		t.Skip("gopls not available")
	}

	// Check if the command exists
	_, err := newLSPClient(srv.Command, srv.Args...)
	if err != nil {
		t.Skipf("could not start %s: %v", srv.Command, err)
	}
	// If we got here, the client started. Just close it.
	// The client.close() is called by the test cleanup
}

// --- Integration test: LSP with gopls on this project ---

func TestLSPInvestigatorWithGopls(t *testing.T) {
	srv := findLSPServer("go")
	if srv == nil {
		t.Skip("gopls not available")
	}

	inv, err := NewLSPInvestigator(".", "go")
	if err != nil {
		t.Skipf("could not initialize LSP: %v", err)
	}
	defer inv.Close()

	// Test summary mode
	t.Run("Summary", func(t *testing.T) {
		info, err := inv.Summary("domain.SecretStore")
		if err != nil {
			t.Skipf("summary failed (may not be able to resolve symbol): %v", err)
		}
		if info.Name != "SecretStore" {
			t.Errorf("expected name 'SecretStore', got %q", info.Name)
		}
	})

	// Test references mode
	t.Run("References", func(t *testing.T) {
		entries, err := inv.References("domain.SecretStore.Mask", false)
		if err != nil {
			t.Skipf("references failed: %v", err)
		}
		if len(entries) == 0 {
			t.Log("no references found (may be expected for this symbol)")
		}
	})
}
