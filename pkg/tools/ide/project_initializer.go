package ide

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ProjectInitializer manages the full lifecycle of project analysis:
// 1. Discovers languages and classifies them as major/minor
// 2. For major languages: sets up LSP via container (preferred) or native binary
// 3. For minor languages: uses AI fallback
// 4. Manages git worktrees for branch-isolated analysis
type ProjectInitializer struct {
	projectDir string
	configDir  string // e.g. ~/.config/juju

	profile    *ProjectProfile
	worktrees  *WorktreeManager
	containers *ContainerManager

	mu          sync.RWMutex
	initialized bool
}

// InitializerConfig controls how the initializer sets up the project.
type InitializerConfig struct {
	ProjectDir  string
	ConfigDir   string        // base config dir (~/.config/juju)
	IdleTimeout time.Duration // for containers, default 10m
}

// NewProjectInitializer creates a project initializer.
// It does NOT scan or start anything yet — call Initialize() for that.
func NewProjectInitializer(cfg InitializerConfig) *ProjectInitializer {
	if cfg.ConfigDir == "" {
		home, _ := os.UserHomeDir()
		cfg.ConfigDir = filepath.Join(home, ".config", "juju")
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 10 * time.Minute
	}

	return &ProjectInitializer{
		projectDir: cfg.ProjectDir,
		configDir:  cfg.ConfigDir,
		containers: NewContainerManager(filepath.Join(cfg.ConfigDir, "lsp"), cfg.IdleTimeout),
	}
}

// Initialize performs project discovery and sets up infrastructure.
// Safe to call multiple times — only initializes once.
func (pi *ProjectInitializer) Initialize() error {
	pi.mu.Lock()
	defer pi.mu.Unlock()

	if pi.initialized {
		return nil
	}

	// 1. Discover project languages
	profile, err := DiscoverProject(pi.projectDir)
	if err != nil {
		return fmt.Errorf("discover project: %w", err)
	}
	pi.profile = profile

	// 2. Set up worktree manager
	worktreeDir := filepath.Join(pi.configDir, "worktrees")
	wm, err := NewWorktreeManager(worktreeDir)
	if err != nil {
		return fmt.Errorf("worktree manager: %w", err)
	}
	pi.worktrees = wm

	pi.initialized = true
	return nil
}

// Profile returns the discovered project profile.
func (pi *ProjectInitializer) Profile() *ProjectProfile {
	pi.mu.RLock()
	defer pi.mu.RUnlock()
	return pi.profile
}

// AnalysisStrategy describes how a particular language will be analyzed.
type AnalysisStrategy struct {
	Language string `json:"language"`
	Method   string `json:"method"` // "go_native", "lsp_container", "ai_fallback"
	Reason   string `json:"reason"` // human-readable explanation
}

// StrategyForLanguage determines the best analysis strategy for a language.
// Priority:
//  1. Go-native (for Go projects — fastest, no subprocess, uses go/packages + SSA/VTA)
//  2. Docker LSP container via lspcontainers (reproducible, always used for non-Go)
//  3. AI fallback (text search + model reasoning, for minor languages or missing Docker)
func (pi *ProjectInitializer) StrategyForLanguage(lang string) AnalysisStrategy {
	pi.mu.RLock()
	defer pi.mu.RUnlock()

	// Minor language — always AI fallback
	if pi.profile != nil && !pi.profile.IsMajorLanguage(lang) {
		return AnalysisStrategy{
			Language: lang,
			Method:   "ai_fallback",
			Reason:   fmt.Sprintf("%s is a minor language in this project (below %.0f%% threshold), using AI text search", lang, MajorLanguageThreshold),
		}
	}

	// Go gets native investigator (no subprocess)
	if lang == "go" {
		return AnalysisStrategy{
			Language: lang,
			Method:   "go_native",
			Reason:   "Go projects use the native go/packages + SSA/VTA investigator (fastest, most precise)",
		}
	}

	// All non-Go major languages use Docker containers for reproducibility
	if HasContainerSupport(lang) && isDockerAvailable() {
		return AnalysisStrategy{
			Language: lang,
			Method:   "lsp_container",
			Reason:   fmt.Sprintf("Using Docker container %s for reproducible analysis", GetContainerImage(lang)),
		}
	}

	// Docker not available or no container image for this language
	if !isDockerAvailable() {
		return AnalysisStrategy{
			Language: lang,
			Method:   "ai_fallback",
			Reason:   fmt.Sprintf("Docker is not available; install Docker to enable LSP analysis for %s, falling back to AI text search", lang),
		}
	}

	return AnalysisStrategy{
		Language: lang,
		Method:   "ai_fallback",
		Reason:   fmt.Sprintf("No lspcontainers image available for %s, falling back to AI text search", lang),
	}
}

// GetInvestigator returns the appropriate investigator for a language and branch.
// It handles worktree creation for branch isolation and container management.
func (pi *ProjectInitializer) GetInvestigator(lang, branch string) (Investigator, func(), error) {
	if err := pi.Initialize(); err != nil {
		return nil, nil, err
	}

	strategy := pi.StrategyForLanguage(lang)

	// Determine the working directory (might be a worktree for non-current branches)
	workDir := pi.projectDir
	if branch != "" {
		wt, err := pi.worktrees.GetOrCreateWorktree(pi.projectDir, branch)
		if err != nil {
			// Worktree failed — use original dir
			workDir = pi.projectDir
		} else {
			workDir = wt.Path
		}
	}

	cleanup := func() {} // no-op by default

	switch strategy.Method {
	case "go_native":
		gi, err := NewGoInvestigator(workDir)
		if err != nil {
			// Fall through to AI fallback
			return &AIFallbackInvestigator{dir: workDir}, cleanup, nil
		}
		return gi, cleanup, nil

	case "lsp_container":
		cname, err := pi.containers.EnsureContainer(lang, workDir)
		if err != nil {
			// Container failed — fall back to AI
			return &AIFallbackInvestigator{dir: workDir}, cleanup, nil
		}

		client, err := pi.containers.NewContainerLSPClient(cname, lang)
		if err != nil {
			pi.containers.ReleaseConnection(cname)
			return &AIFallbackInvestigator{dir: workDir}, cleanup, nil
		}

		inv := &LSPInvestigator{
			dir:    workDir,
			lang:   lang,
			client: client,
		}
		if err := inv.initialize(); err != nil {
			client.close()
			pi.containers.ReleaseConnection(cname)
			return &AIFallbackInvestigator{dir: workDir}, cleanup, nil
		}

		cleanup = func() {
			inv.Close()
			pi.containers.ReleaseConnection(cname)
		}
		return inv, cleanup, nil

	default: // ai_fallback
		return &AIFallbackInvestigator{dir: workDir}, cleanup, nil
	}
}

// Close cleans up all resources: stops idle containers, prunes worktrees.
func (pi *ProjectInitializer) Close() {
	pi.mu.Lock()
	defer pi.mu.Unlock()

	if pi.containers != nil {
		pi.containers.StopAll()
	}
}

// Investigator is the common interface for all investigation backends.
// Both GoInvestigator, LSPInvestigator, and AIFallbackInvestigator implement
// subsets of this, but the tool implementation routes per-mode.
type Investigator interface {
	References(symbol string, includeTests bool) ([]ResultEntry, error)
	Implementors(symbol string, includeTests bool) ([]ResultEntry, error)
	Summary(symbol string) (*SymbolInfo, error)
	Chain(symbol string, depth int, includeTests bool) ([]ResultEntry, error)
	ReverseChain(symbol string, depth int, includeTests bool) ([]ResultEntry, error)
	CallGraph(symbol string, depth int, includeTests bool) ([]ResultEntry, error)
	Dependencies(pkgPath string) (*DepsInfo, error)
	Rename(symbol, newName string) ([]TextEditEntry, error)
	CodeActions(path string, line, column int) ([]CodeActionEntry, error)
	Format(path string, line, column, endLine, endColumn *int) ([]TextEditEntry, error)
}
