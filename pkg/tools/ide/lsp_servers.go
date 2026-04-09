package ide

import (
	"os"
	"os/exec"
	"path/filepath"
)

// lspServerInfo describes how to start an LSP server for a language.
type lspServerInfo struct {
	Language string   // "go", "rust", "typescript", etc.
	Command  string   // Binary name: "gopls", "rust-analyzer", etc.
	Args     []string // Extra args for LSP mode
}

// knownLSPServers maps languages to their LSP server binaries.
var knownLSPServers = []lspServerInfo{
	{Language: "go", Command: "gopls", Args: []string{"serve"}},
	{Language: "rust", Command: "rust-analyzer", Args: nil},
	{Language: "typescript", Command: "typescript-language-server", Args: []string{"--stdio"}},
	{Language: "javascript", Command: "typescript-language-server", Args: []string{"--stdio"}},
	{Language: "python", Command: "pyright-langserver", Args: []string{"--stdio"}},
	{Language: "java", Command: "jdtls", Args: nil},
	{Language: "c", Command: "clangd", Args: nil},
	{Language: "cpp", Command: "clangd", Args: nil},
	{Language: "zig", Command: "zls", Args: nil},
	{Language: "kotlin", Command: "kotlin-language-server", Args: nil},
	{Language: "ruby", Command: "solargraph", Args: []string{"stdio"}},
	{Language: "csharp", Command: "OmniSharp", Args: []string{"--languageserver"}},
}

// findLSPServer returns the server info for a language, or nil if
// the binary isn't found on PATH.
func findLSPServer(lang string) *lspServerInfo {
	for _, srv := range knownLSPServers {
		if srv.Language == lang {
			if _, err := exec.LookPath(srv.Command); err == nil {
				return &srv
			}
		}
	}
	return nil
}

func lspLaunchForProject(baseStateDir, projectDir, lang string, srv *lspServerInfo) ([]string, []string, error) {
	dirs := lspStateDirectories(baseStateDir, projectDir, lang)
	if err := ensureLSPStateDirs(dirs); err != nil {
		return nil, nil, err
	}
	args := append([]string(nil), srv.Args...)
	if lang == "java" {
		args = append(args, "-data", dirs.Workspace)
	}
	env := []string{
		"XDG_CACHE_HOME=" + dirs.CacheHome,
		"XDG_CONFIG_HOME=" + dirs.ConfigHome,
		"XDG_DATA_HOME=" + dirs.DataHome,
	}
	if home, _ := os.UserHomeDir(); home != "" {
		env = append(env, "HOME="+home)
	}
	if lang == "java" {
		env = append(env, "JDTLS_WORKSPACE="+dirs.Workspace)
	}
	return args, env, nil
}

func containerLSPEnv(baseStateDir, projectDir, lang string) ([]string, string, error) {
	dirs := lspStateDirectories(baseStateDir, projectDir, lang)
	if err := ensureLSPStateDirs(dirs); err != nil {
		return nil, "", err
	}
	cacheMount := filepath.Clean(dirs.Root)
	env := []string{
		"XDG_CACHE_HOME=/juju-cache/cache",
		"XDG_CONFIG_HOME=/juju-cache/config",
		"XDG_DATA_HOME=/juju-cache/data",
	}
	return env, cacheMount, nil
}

// languageID returns the LSP language identifier for a detected language.
func languageID(lang string) string {
	switch lang {
	case "go":
		return "go"
	case "rust":
		return "rust"
	case "typescript":
		return "typescript"
	case "javascript":
		return "javascript"
	case "python":
		return "python"
	case "java":
		return "java"
	case "c":
		return "c"
	case "cpp":
		return "cpp"
	case "zig":
		return "zig"
	case "kotlin":
		return "kotlin"
	case "ruby":
		return "ruby"
	case "csharp":
		return "csharp"
	default:
		return lang
	}
}
