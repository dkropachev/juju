package review

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dkropachev/juju/pkg/debuglog"
	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/provider"
)

type RuntimeConfig struct {
	HomeDir             string
	CWD                 string
	ModelID             string
	ReviewModelOverride string
	Provider            *provider.ChatCompletionProvider
	Reviewer            AIReviewer
	Commands            CommandRunner
	DebugLogger         *debuglog.Logger
}

type Runtime struct {
	cwd        string
	homeDir    string
	modelID    string
	modulePath string
	branchName string
	sessionKey string
	provider   *provider.ChatCompletionProvider
	reviewer   AIReviewer
	commands   CommandRunner
	active     *ActiveSet
	cache      *Cache
	usage      *UsageStore
	catalog    Catalog
	settings   AnalysisSettings
	policy     ReviewPolicy
	debugLog   *debuglog.Logger
}

type runState struct {
	metrics RunMetrics
}

type WorkspaceSnapshot struct {
	Files        map[string]string
	FolderHashes map[string]string
	RepoHash     string
	GoFiles      map[string]goSnapshotSummary
	GoPackages   map[string]goPackageSnapshotSummary
	SQLFiles     map[string]SQLSummary
	Onboarding   *RepoOnboarding
}

type RepoOnboarding struct {
	FileListHash       string                          `json:"file_list_hash,omitempty"`
	Files              map[string]RepoOnboardingFile   `json:"files,omitempty"`
	Modules            map[string]RepoOnboardingModule `json:"modules,omitempty"`
	ValidationCommands []RepoValidationCommand         `json:"validation_commands,omitempty"`
}

type RepoOnboardingFile struct {
	Role   string `json:"role,omitempty"`
	Reason string `json:"reason,omitempty"`
	Peeked bool   `json:"peeked,omitempty"`
}

type RepoOnboardingModule struct {
	Roles []string `json:"roles,omitempty"`
}

type RepoValidationCommand struct {
	SourceFile       string   `json:"source_file,omitempty"`
	SourceFiles      []string `json:"source_files,omitempty"`
	Provider         string   `json:"provider,omitempty"`
	Event            string   `json:"event,omitempty"`
	Job              string   `json:"job,omitempty"`
	Step             string   `json:"step,omitempty"`
	Command          string   `json:"command,omitempty"`
	Kind             string   `json:"kind,omitempty"`
	Category         string   `json:"category,omitempty"`
	AvgDurationMs    int      `json:"avg_duration_ms,omitempty"`
	LocalSafe        bool     `json:"local_safe,omitempty"`
	SkipLocalReason  string   `json:"skip_local_reason,omitempty"`
	ObservedRuns     int      `json:"observed_runs,omitempty"`
	WorkflowFileHash string   `json:"workflow_file_hash,omitempty"`
}

type goSnapshotSummary struct {
	ExportedNames      []string
	ExportedSignatures map[string]string
	HasRetryBehavior   bool
	HasCancelBehavior  bool
	HasErrorBehavior   bool
}

type goPackageSnapshotSummary struct {
	LocalDeps          []string
	ExportedNames      []string
	ResponsibilityTags []string
}

type AIReviewer interface {
	ReviewFiles(ctx context.Context, req FileAnalysisBatchRequest) (*AIFileAnalysisBatchResult, error)
	ResolveSQLDialect(ctx context.Context, req SQLDialectRequest) (*SQLDialectResult, error)
}

type CommandRunner interface {
	Run(ctx context.Context, dir string, name string, args ...string) (stdout string, stderr string, exitCode int, err error)
}

func NewRuntime(cfg RuntimeConfig) (*Runtime, error) {
	catalog := BuiltinCatalog()
	active, err := catalog.Resolve(cfg.HomeDir, cfg.CWD)
	if err != nil {
		return nil, err
	}
	repoHash := hashStrings(cfg.CWD)
	cache, err := NewCache(filepath.Join(cfg.HomeDir, ".juju", "cache", "reviews", repoHash))
	if err != nil {
		return nil, err
	}
	settings, err := loadAnalysisSettings(cfg.HomeDir, cfg.CWD)
	if err != nil {
		return nil, err
	}
	usageStore, err := NewUsageStore(cache.baseDir)
	if err != nil {
		return nil, err
	}
	modulePath, err := loadModulePath(cfg.CWD)
	if err != nil {
		return nil, err
	}
	policy, err := loadReviewPolicy(cfg.CWD, cache)
	if err != nil {
		return nil, err
	}
	modelID := cfg.ModelID
	if strings.TrimSpace(cfg.ReviewModelOverride) != "" {
		modelID = strings.TrimSpace(cfg.ReviewModelOverride)
	} else if settings.ReviewModelID != "" {
		modelID = settings.ReviewModelID
	}
	rt := &Runtime{
		cwd:        cfg.CWD,
		homeDir:    cfg.HomeDir,
		modelID:    modelID,
		modulePath: modulePath,
		provider:   cfg.Provider,
		reviewer:   cfg.Reviewer,
		commands:   cfg.Commands,
		active:     active,
		cache:      cache,
		usage:      usageStore,
		catalog:    catalog,
		settings:   settings,
		policy:     policy,
		debugLog:   cfg.DebugLogger,
	}
	if git := domain.DetectGitInfo(cfg.CWD); git != nil {
		rt.branchName = git.Branch
	}
	if rt.reviewer == nil && rt.provider != nil {
		if rt.modelID != "" && rt.modelID != cfg.ModelID {
			rt.provider = rt.provider.CloneWithModel(rt.modelID)
		}
		rt.reviewer = &providerReviewer{provider: rt.provider, modelID: rt.modelID}
	}
	if rt.commands == nil {
		rt.commands = execRunner{logger: cfg.DebugLogger}
	}
	return rt, nil
}

func (r *Runtime) Close() error {
	if r == nil || r.usage == nil {
		return nil
	}
	return r.usage.Close()
}

func (r *Runtime) SetSessionKey(key string) {
	if r == nil {
		return
	}
	r.sessionKey = strings.TrimSpace(key)
}

func newRunState() *runState {
	return &runState{
		metrics: RunMetrics{
			StageHits:   make(map[string]int),
			StageMisses: make(map[string]int),
		},
	}
}

func (r *Runtime) CacheDir() string {
	if r == nil || r.cache == nil {
		return ""
	}
	return r.cache.baseDir
}

func (r *Runtime) LoadCacheArtifact(rel string) ([]byte, bool, error) {
	if r == nil || r.cache == nil {
		return nil, false, fmt.Errorf("review cache is not available")
	}
	return r.cache.LoadBytes(rel)
}

func (r *Runtime) SaveCacheArtifact(rel string, data []byte) error {
	if r == nil || r.cache == nil {
		return fmt.Errorf("review cache is not available")
	}
	return r.cache.SaveBytes(rel, data)
}

func (r *Runtime) EffectiveReviewTypes() []EffectiveReviewType {
	if r == nil || r.active == nil {
		return nil
	}
	out := make([]EffectiveReviewType, len(r.active.Types))
	copy(out, r.active.Types)
	return out
}

func (r *Runtime) OverrideTemplate(id string) (string, error) {
	if r == nil {
		return "", fmt.Errorf("review runtime is not available")
	}
	return r.catalog.OverrideTemplate(id)
}

func (r *Runtime) ReviewTypeIDs() []string {
	if r == nil {
		return nil
	}
	return r.catalog.ReviewTypeIDs()
}

func (r *Runtime) AnalysisSettings() AnalysisSettings {
	return r.settings
}

func (r *Runtime) OnboardRepo() (*RepoOnboarding, error) {
	if r == nil {
		return nil, fmt.Errorf("review runtime is not available")
	}
	return r.repoOnboarding(nil)
}

func (r *Runtime) SpendSummary(lastRun *RunResult) (SpendSummary, error) {
	return r.SpendSummaryWithSessionSince(lastRun, "", time.Time{})
}

func (r *Runtime) SpendSummaryWithSession(lastRun *RunResult, sessionKey string) (SpendSummary, error) {
	return r.SpendSummaryWithSessionSince(lastRun, sessionKey, time.Time{})
}

func (r *Runtime) SpendSummaryWithSessionSince(lastRun *RunResult, sessionKey string, since time.Time) (SpendSummary, error) {
	if r == nil || r.usage == nil {
		return SpendSummary{}, fmt.Errorf("review usage store is not available")
	}
	last := SpendReport{ByStage: map[string]SpendTotals{}, ByPath: map[string]SpendTotals{}, ByComponent: map[string]SpendTotals{}, ByLogic: map[string]SpendTotals{}, ByReason: map[string]SpendTotals{}}
	if lastRun != nil {
		last.Total = lastRun.Metrics.TotalSpend
		last.ByStage = cloneSpendMap(lastRun.Metrics.StageSpend)
		last.ByPath = cloneSpendMap(lastRun.Metrics.PathSpend)
		last.ByComponent = cloneSpendMap(lastRun.Metrics.ComponentSpend)
		last.ByLogic = cloneSpendMap(lastRun.Metrics.LogicSpend)
		last.ByReason = cloneSpendMap(lastRun.Metrics.ReasonSpend)
	}
	if strings.TrimSpace(sessionKey) == "" {
		sessionKey = r.sessionKey
	}
	return r.usage.SummarySince(last, r.cwd, r.branchName, sessionKey, since)
}

func (r *Runtime) HasActive() bool {
	return r != nil && r.active != nil && len(r.active.Types) > 0
}

func (r *Runtime) ActiveReviewTypeIDs() []string {
	if !r.HasActive() {
		return nil
	}
	ids := make([]string, 0, len(r.active.Types))
	for _, rt := range r.active.Types {
		ids = append(ids, rt.ID)
	}
	return ids
}

func (r *Runtime) SystemPromptBlock() string {
	if !r.HasActive() {
		return ""
	}
	var b strings.Builder
	b.WriteString("<review_types>\n")
	b.WriteString("- The repository has active built-in review types. Apply them before coding, while coding, and when validating your changes.\n")
	b.WriteString("- Prefer deterministic checks where possible. Use AI judgment only where the existing programmatic infrastructure is not enough.\n")
	b.WriteString("- For stage1 review layering, only file-level review may inspect raw source directly. Higher-level review must rely on cached artifacts and summaries.\n")
	for _, rt := range r.active.Types {
		b.WriteString(fmt.Sprintf("<review_type id=\"%s\" name=\"%s\">\n", rt.ID, rt.Name))
		if rt.PrepareGuidance != "" {
			b.WriteString(fmt.Sprintf("<prepare>%s</prepare>\n", escapeXML(rt.PrepareGuidance)))
		}
		if rt.CodeGuidance != "" {
			b.WriteString(fmt.Sprintf("<code>%s</code>\n", escapeXML(rt.CodeGuidance)))
		}
		b.WriteString("<rules>\n")
		for _, rule := range rt.Rules {
			b.WriteString(fmt.Sprintf(" - %s: %s\n", rule.ID, rule.Description))
		}
		b.WriteString("</rules>\n")
		b.WriteString("</review_type>\n")
	}
	b.WriteString("</review_types>")
	return b.String()
}

func (r *Runtime) CaptureSnapshot() (*WorkspaceSnapshot, error) {
	snap := &WorkspaceSnapshot{
		Files:      make(map[string]string),
		GoFiles:    make(map[string]goSnapshotSummary),
		GoPackages: make(map[string]goPackageSnapshotSummary),
		SQLFiles:   make(map[string]SQLSummary),
	}
	if onboarding, err := r.repoOnboarding(nil); err == nil {
		snap.Onboarding = onboarding
	}
	err := filepath.Walk(r.cwd, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", ".juju", "node_modules", "target", "build", "dist", "out", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(r.cwd, path)
		if err != nil {
			return nil
		}
		hash, err := fileHash(path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		snap.Files[rel] = hash
		if snap.Onboarding != nil {
			if info, ok := snap.Onboarding.Files[rel]; ok && isSupportRole(info.Role) {
				return nil
			}
		}
		if data, err := os.ReadFile(path); err == nil && isTextFile(data) {
			switch strings.ToLower(filepath.Ext(rel)) {
			case ".go":
				if summary, ok := snapshotGoSummary(rel, string(data)); ok {
					snap.GoFiles[rel] = summary
				}
				if pkg, err := buildGoFilePackageFacts(r.modulePath, rel, string(data)); err == nil && pkg != nil {
					current := snap.GoPackages[pkg.Dir]
					current.LocalDeps = append(current.LocalDeps, pkg.LocalDeps...)
					current.ExportedNames = append(current.ExportedNames, pkg.ExportedSymbols...)
					current.ResponsibilityTags = append(current.ResponsibilityTags, pkg.ResponsibilityTags...)
					snap.GoPackages[pkg.Dir] = current
				}
			case ".sql", ".cql":
				if summary, ok := snapshotSQLSummary(rel, string(data)); ok {
					snap.SQLFiles[rel] = summary
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	snap.FolderHashes = computeFolderHashes(snap.Files)
	snap.RepoHash = computeRepoHash(snap.Files)
	for dir, summary := range snap.GoPackages {
		summary.LocalDeps = uniqueStrings(summary.LocalDeps)
		summary.ExportedNames = uniqueStrings(summary.ExportedNames)
		summary.ResponsibilityTags = uniqueStrings(summary.ResponsibilityTags)
		snap.GoPackages[dir] = summary
	}
	return snap, nil
}

func snapshotGoSummary(relPath, content string) (goSnapshotSummary, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, content, parser.ParseComments)
	if err != nil {
		return goSnapshotSummary{}, false
	}
	summary := goSnapshotSummary{ExportedSignatures: map[string]string{}}
	for _, decl := range file.Decls {
		switch node := decl.(type) {
		case *ast.FuncDecl:
			if node.Name != nil && ast.IsExported(node.Name.Name) {
				summary.ExportedNames = append(summary.ExportedNames, node.Name.Name)
				summary.ExportedSignatures[node.Name.Name] = node.Name.Name + sourceTextByPos(content, fset, node.Type.Pos(), node.Type.End())
			}
		case *ast.GenDecl:
			for _, spec := range node.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if ast.IsExported(s.Name.Name) {
						summary.ExportedNames = append(summary.ExportedNames, s.Name.Name)
						summary.ExportedSignatures[s.Name.Name] = s.Name.Name + " " + sourceTextByPos(content, fset, s.Type.Pos(), s.Type.End())
					}
				case *ast.ValueSpec:
					for _, name := range s.Names {
						if ast.IsExported(name.Name) {
							summary.ExportedNames = append(summary.ExportedNames, name.Name)
							summary.ExportedSignatures[name.Name] = name.Name
						}
					}
				}
			}
		}
	}
	lower := strings.ToLower(content)
	summary.ExportedNames = uniqueStrings(summary.ExportedNames)
	summary.HasRetryBehavior = strings.Contains(lower, "retry") || strings.Contains(lower, "backoff")
	summary.HasCancelBehavior = strings.Contains(lower, "context.") || strings.Contains(lower, "ctx.err") || strings.Contains(lower, "cancel")
	summary.HasErrorBehavior = strings.Contains(lower, "if err") || strings.Contains(lower, "return err") || strings.Contains(lower, "errors.")
	return summary, true
}

func snapshotSQLSummary(relPath, content string) (SQLSummary, bool) {
	ext := strings.ToLower(filepath.Ext(relPath))
	switch ext {
	case ".cql":
		return extractSQLSummary(SQLDialectCQL, content), true
	case ".sql":
		return extractStructuredSQLSummary(snapshotLikelySQLDialect(relPath), content), true
	default:
		return SQLSummary{}, false
	}
}

func snapshotLikelySQLDialect(relPath string) SQLDialect {
	lower := strings.ToLower(filepath.ToSlash(relPath))
	switch {
	case strings.Contains(lower, "postgres"), strings.Contains(lower, "pg"):
		return SQLDialectPostgreSQL
	case strings.Contains(lower, "mysql"):
		return SQLDialectMySQL
	case strings.Contains(lower, "tidb"):
		return SQLDialectTiDB
	default:
		return SQLDialectUnknown
	}
}

func sourceTextByPos(content string, fset *token.FileSet, start, end token.Pos) string {
	s := fset.Position(start).Offset
	e := fset.Position(end).Offset
	if s < 0 || e < s || e > len(content) {
		return ""
	}
	return strings.TrimSpace(content[s:e])
}

func (r *Runtime) ValidateTurn(ctx context.Context, before *WorkspaceSnapshot) (*RunResult, error) {
	if !r.HasActive() || before == nil {
		return nil, nil
	}
	after, err := r.CaptureSnapshot()
	if err != nil {
		return nil, err
	}
	changed := changedFiles(before, after)
	if len(changed) == 0 {
		return nil, nil
	}
	result, err := r.validateSnapshot(ctx, before, after, changed, false)
	if err != nil || result == nil {
		return result, err
	}
	result.ChangedFiles = changed
	return result, nil
}

func (r *Runtime) ValidateDirtyWorkspace(ctx context.Context) (*RunResult, error) {
	return r.ValidateWorkspace(ctx)
}

func (r *Runtime) ValidateWorkspace(ctx context.Context) (*RunResult, error) {
	return r.ValidateWorkspaceMode(ctx, r.settings.WorkspaceAI)
}

func (r *Runtime) ValidateWorkspaceMode(ctx context.Context, allowWorkspaceAI bool) (*RunResult, error) {
	if !r.HasActive() {
		return nil, nil
	}
	snapshot, err := r.CaptureSnapshot()
	if err != nil {
		return nil, err
	}
	return r.validateSnapshot(ctx, nil, snapshot, nil, allowWorkspaceAI)
}

func (r *Runtime) ValidatePaths(ctx context.Context, paths []string) (*RunResult, error) {
	if !r.HasActive() {
		return nil, nil
	}
	snapshot, err := r.CaptureSnapshot()
	if err != nil {
		return nil, err
	}
	paths = uniqueStrings(paths)

	deterministic, err := r.validatePathsPhase(ctx, snapshot, paths, false)
	if err != nil {
		return nil, err
	}
	if deterministic == nil {
		if r.reviewer == nil {
			return nil, nil
		}
		return r.validatePathsPhase(ctx, snapshot, paths, true)
	}
	if !r.shouldRunAIPhase(deterministic) {
		return deterministic, nil
	}
	aiResult, err := r.validatePathsPhase(ctx, snapshot, paths, true)
	if err != nil {
		return nil, err
	}
	if aiResult != nil {
		return aiResult, nil
	}
	return deterministic, nil
}

func (r *Runtime) DetectDirtyPaths(ctx context.Context) ([]string, error) {
	stdout, stderr, exitCode, err := r.commands.Run(ctx, r.cwd, "git", "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		if strings.Contains(stderr, "not a git repository") {
			return nil, nil
		}
		return nil, fmt.Errorf("git status failed: %s", firstNonEmpty(strings.TrimSpace(stderr), strings.TrimSpace(stdout)))
	}
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	var out []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if len(line) < 4 {
			continue
		}
		path := strings.TrimSpace(line[3:])
		if idx := strings.Index(path, " -> "); idx >= 0 {
			path = strings.TrimSpace(path[idx+4:])
		}
		out = append(out, filepath.ToSlash(path))
	}
	return uniqueStrings(out), nil
}

func (r *Runtime) validatePathsPhase(ctx context.Context, snapshot *WorkspaceSnapshot, paths []string, allowDialectAI bool) (*RunResult, error) {
	if snapshot == nil {
		return nil, nil
	}
	pathSet := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		pathSet[filepath.ToSlash(path)] = struct{}{}
	}
	state := newRunState()
	fileArtifacts := make(map[string][]EvidenceArtifact)
	for _, rel := range sortedFilePaths(snapshot) {
		if _, ok := pathSet[rel]; !ok {
			continue
		}
		absPath := filepath.Join(r.cwd, filepath.FromSlash(rel))
		info, err := os.Stat(absPath)
		if err != nil || info.IsDir() {
			continue
		}
		content, err := os.ReadFile(absPath)
		if err != nil || !isTextFile(content) {
			continue
		}
		folderHash := snapshot.FolderHashes[folderKeyForFile(rel)]
		artifacts, err := r.fileArtifactsFor(ctx, state, snapshot, rel, string(content), snapshot.Files[rel], folderHash, allowDialectAI)
		if err != nil {
			return nil, err
		}
		if len(artifacts) == 0 {
			continue
		}
		fileArtifacts[rel] = artifacts
	}
	if len(fileArtifacts) == 0 {
		return nil, nil
	}
	startedAt := time.Now()
	packageArtifacts, err := r.packageArtifacts(state, fileArtifacts)
	if err != nil {
		r.recordDeterministicEvent(state, "package_summary", "review.runtime.packageArtifacts", "package_summary", time.Since(startedAt), true, nil, deterministicFailureReason("package_summary"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "package_summary", "review.runtime.packageArtifacts", "package_summary", time.Since(startedAt), false, nil, "")
	startedAt = time.Now()
	goArtifacts, goIndex, err := r.goSemanticsArtifacts(state, snapshot)
	if err != nil {
		r.recordDeterministicEvent(state, "repo_go_index", "review.go_semantics.goSemanticsArtifacts", "go_semantics", time.Since(startedAt), true, nil, deterministicFailureReason("repo_go_index"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "repo_go_index", "review.go_semantics.goSemanticsArtifacts", "go_semantics", time.Since(startedAt), false, nil, "")
	packageArtifacts = append(packageArtifacts, goArtifacts...)
	sqlSummaries := sqlSummariesFromFileArtifacts(fileArtifacts)
	startedAt = time.Now()
	goMediumArtifacts, err := r.goMediumArtifacts(state, nil, snapshot, goIndex, sqlSummaries, paths)
	if err != nil {
		r.recordDeterministicEvent(state, "repo_medium", "review.go_medium.goMediumArtifacts", "go_medium", time.Since(startedAt), true, nil, deterministicFailureReason("repo_medium"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "repo_medium", "review.go_medium.goMediumArtifacts", "go_medium", time.Since(startedAt), false, nil, "")
	packageArtifacts = append(packageArtifacts, goMediumArtifacts...)
	startedAt = time.Now()
	repoArtifact, err := r.repoArtifact(state, snapshot, packageArtifacts)
	if err != nil {
		r.recordDeterministicEvent(state, "repo_summary", "review.runtime.repoArtifact", "repo_summary", time.Since(startedAt), true, nil, deterministicFailureReason("repo_summary"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "repo_summary", "review.runtime.repoArtifact", "repo_summary", time.Since(startedAt), false, nil, "")
	startedAt = time.Now()
	result, err := r.validationResult(state, repoArtifact)
	if err != nil {
		r.recordDeterministicEvent(state, "validation", "review.runtime.validationResult", "validation", time.Since(startedAt), true, nil, deterministicFailureReason("validation"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "validation", "review.runtime.validationResult", "validation", time.Since(startedAt), false, nil, "")
	result.ChangedFiles = paths
	result.DetectedDialects = detectedDialectsFromFileArtifacts(fileArtifacts)
	result.SQLSummaries = sqlSummariesFromFileArtifacts(fileArtifacts)
	result.ModuleSummaries = moduleSummariesFromGoIndex(goIndex)
	result.RepoPatterns = repoPatternsFromGoIndex(goIndex)
	return result, nil
}

func (r *Runtime) fileArtifactsFor(ctx context.Context, state *runState, snapshot *WorkspaceSnapshot, relPath, content, sourceHash, folderHash string, allowDialectAI bool) ([]EvidenceArtifact, error) {
	var out []EvidenceArtifact
	if state != nil {
		state.metrics.AnalyzedFiles++
	}
	startedAt := time.Now()
	if patternArtifacts, err := r.lowEffortFileArtifacts(state, relPath, content, sourceHash, folderHash); err != nil {
		r.recordDeterministicEvent(state, "file_pattern", "review.runtime.lowEffortFileArtifacts", "go_low_effort", time.Since(startedAt), true, []string{relPath}, deterministicFailureReason("file_pattern"))
		return nil, err
	} else {
		r.recordDeterministicEvent(state, "file_pattern", "review.runtime.lowEffortFileArtifacts", "go_low_effort", time.Since(startedAt), false, []string{relPath}, "")
		out = append(out, patternArtifacts...)
	}
	startedAt = time.Now()
	if cqlArtifacts, err := r.cqlFileArtifacts(ctx, state, snapshot, relPath, content, sourceHash, folderHash, allowDialectAI); err != nil {
		r.recordDeterministicEvent(state, "file_sql_pipeline", "review.cql_scans.cqlFileArtifacts", "sql_cql_pipeline", time.Since(startedAt), true, []string{relPath}, deterministicFailureReason("file_sql_pipeline"))
		return nil, err
	} else {
		r.recordDeterministicEvent(state, "file_sql_pipeline", "review.cql_scans.cqlFileArtifacts", "sql_cql_pipeline", time.Since(startedAt), false, []string{relPath}, "")
		out = append(out, cqlArtifacts...)
	}

	startedAt = time.Now()
	if secretArtifact, ok, err := r.secretScanArtifact(state, relPath, content, sourceHash, folderHash); err != nil {
		r.recordDeterministicEvent(state, "file_secret_scan", "review.runtime.secretScanArtifact", "secret_scan", time.Since(startedAt), true, []string{relPath}, deterministicFailureReason("file_secret_scan"))
		return nil, err
	} else if ok {
		r.recordDeterministicEvent(state, "file_secret_scan", "review.runtime.secretScanArtifact", "secret_scan", time.Since(startedAt), false, []string{relPath}, "")
		out = append(out, secretArtifact)
	} else {
		r.recordDeterministicEvent(state, "file_secret_scan", "review.runtime.secretScanArtifact", "secret_scan", time.Since(startedAt), false, []string{relPath}, "")
	}

	startedAt = time.Now()
	if insecureTransportArtifact, ok, err := r.insecureTransportArtifact(state, relPath, content, sourceHash, folderHash); err != nil {
		r.recordDeterministicEvent(state, "file_insecure_transport", "review.runtime.insecureTransportArtifact", "insecure_transport_scan", time.Since(startedAt), true, []string{relPath}, deterministicFailureReason("file_insecure_transport"))
		return nil, err
	} else if ok {
		r.recordDeterministicEvent(state, "file_insecure_transport", "review.runtime.insecureTransportArtifact", "insecure_transport_scan", time.Since(startedAt), false, []string{relPath}, "")
		out = append(out, insecureTransportArtifact)
	} else {
		r.recordDeterministicEvent(state, "file_insecure_transport", "review.runtime.insecureTransportArtifact", "insecure_transport_scan", time.Since(startedAt), false, []string{relPath}, "")
	}

	startedAt = time.Now()
	if gofmtArtifact, ok, err := r.gofmtArtifact(ctx, state, relPath, sourceHash, folderHash); err != nil {
		r.recordDeterministicEvent(state, "file_gofmt", "review.runtime.gofmtArtifact", "gofmt", time.Since(startedAt), true, []string{relPath}, deterministicFailureReason("file_gofmt"))
		return nil, err
	} else if ok {
		r.recordDeterministicEvent(state, "file_gofmt", "review.runtime.gofmtArtifact", "gofmt", time.Since(startedAt), false, []string{relPath}, "")
		out = append(out, gofmtArtifact)
	} else {
		r.recordDeterministicEvent(state, "file_gofmt", "review.runtime.gofmtArtifact", "gofmt", time.Since(startedAt), false, []string{relPath}, "")
	}

	startedAt = time.Now()
	if goTestArtifact, ok, err := r.goTestArtifact(ctx, state, relPath, sourceHash, folderHash); err != nil {
		r.recordDeterministicEvent(state, "package_go_test", "review.runtime.goTestArtifact", "go_test", time.Since(startedAt), true, []string{relPath}, deterministicFailureReason("package_go_test"))
		return nil, err
	} else if ok {
		r.recordDeterministicEvent(state, "package_go_test", "review.runtime.goTestArtifact", "go_test", time.Since(startedAt), false, []string{relPath}, "")
		out = append(out, goTestArtifact)
	} else {
		r.recordDeterministicEvent(state, "package_go_test", "review.runtime.goTestArtifact", "go_test", time.Since(startedAt), false, []string{relPath}, "")
	}

	return out, nil
}

func (r *Runtime) validateSnapshot(ctx context.Context, before *WorkspaceSnapshot, snapshot *WorkspaceSnapshot, changedPaths []string, allowWorkspaceAI bool) (*RunResult, error) {
	deterministic, err := r.validateSnapshotPhase(ctx, before, snapshot, changedPaths, false, false, allowWorkspaceAI)
	if err != nil {
		return nil, err
	}
	if deterministic == nil {
		if r.reviewer == nil {
			return nil, nil
		}
		return r.validateSnapshotPhase(ctx, before, snapshot, changedPaths, true, true, allowWorkspaceAI)
	}
	if !r.shouldRunAIPhase(deterministic) {
		return deterministic, nil
	}
	aiResult, err := r.validateSnapshotPhase(ctx, before, snapshot, changedPaths, true, true, allowWorkspaceAI)
	if err != nil {
		return nil, err
	}
	if aiResult != nil {
		return aiResult, nil
	}
	return deterministic, nil
}

func (r *Runtime) validateSnapshotPhase(ctx context.Context, before *WorkspaceSnapshot, snapshot *WorkspaceSnapshot, changedPaths []string, allowFileAI, allowDialectAI, allowWorkspaceAI bool) (*RunResult, error) {
	if snapshot == nil {
		return nil, nil
	}
	state := newRunState()
	aiArtifacts := map[string]EvidenceArtifact{}
	var err error
	if allowFileAI {
		candidatePaths := changedPaths
		if len(candidatePaths) == 0 && allowWorkspaceAI {
			candidatePaths = sortedFilePaths(snapshot)
		}
		aiArtifacts, err = r.aiArtifactsForSnapshot(ctx, state, snapshot, candidatePaths)
		if err != nil {
			return nil, err
		}
	}
	fileArtifacts := make(map[string][]EvidenceArtifact)
	for _, rel := range sortedFilePaths(snapshot) {
		absPath := filepath.Join(r.cwd, filepath.FromSlash(rel))
		info, err := os.Stat(absPath)
		if err != nil || info.IsDir() {
			continue
		}
		content, err := os.ReadFile(absPath)
		if err != nil || !isTextFile(content) {
			continue
		}
		folderHash := snapshot.FolderHashes[folderKeyForFile(rel)]
		artifacts, err := r.fileArtifactsFor(ctx, state, snapshot, rel, string(content), snapshot.Files[rel], folderHash, allowDialectAI)
		if err != nil {
			return nil, err
		}
		if artifact, ok := aiArtifacts[rel]; ok {
			artifacts = append([]EvidenceArtifact{artifact}, artifacts...)
		}
		if len(artifacts) == 0 {
			continue
		}
		fileArtifacts[rel] = artifacts
	}
	if len(fileArtifacts) == 0 {
		return nil, nil
	}
	startedAt := time.Now()
	packageArtifacts, err := r.packageArtifacts(state, fileArtifacts)
	if err != nil {
		r.recordDeterministicEvent(state, "package_summary", "review.runtime.packageArtifacts", "package_summary", time.Since(startedAt), true, nil, deterministicFailureReason("package_summary"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "package_summary", "review.runtime.packageArtifacts", "package_summary", time.Since(startedAt), false, nil, "")
	startedAt = time.Now()
	goArtifacts, goIndex, err := r.goSemanticsArtifacts(state, snapshot)
	if err != nil {
		r.recordDeterministicEvent(state, "repo_go_index", "review.go_semantics.goSemanticsArtifacts", "go_semantics", time.Since(startedAt), true, nil, deterministicFailureReason("repo_go_index"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "repo_go_index", "review.go_semantics.goSemanticsArtifacts", "go_semantics", time.Since(startedAt), false, nil, "")
	packageArtifacts = append(packageArtifacts, goArtifacts...)
	sqlSummaries := sqlSummariesFromFileArtifacts(fileArtifacts)
	startedAt = time.Now()
	goMediumArtifacts, err := r.goMediumArtifacts(state, before, snapshot, goIndex, sqlSummaries, uniqueStrings(changedPaths))
	if err != nil {
		r.recordDeterministicEvent(state, "repo_medium", "review.go_medium.goMediumArtifacts", "go_medium", time.Since(startedAt), true, nil, deterministicFailureReason("repo_medium"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "repo_medium", "review.go_medium.goMediumArtifacts", "go_medium", time.Since(startedAt), false, nil, "")
	packageArtifacts = append(packageArtifacts, goMediumArtifacts...)
	startedAt = time.Now()
	packagePatternArtifacts, err := r.packageLowEffortArtifacts(state, snapshot)
	if err != nil {
		r.recordDeterministicEvent(state, "package_pattern", "review.low_effort_snapshot.packageLowEffortArtifacts", "package_low_effort", time.Since(startedAt), true, nil, deterministicFailureReason("package_pattern"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "package_pattern", "review.low_effort_snapshot.packageLowEffortArtifacts", "package_low_effort", time.Since(startedAt), false, nil, "")
	packageArtifacts = append(packageArtifacts, packagePatternArtifacts...)
	startedAt = time.Now()
	repoArtifact, err := r.repoArtifact(state, snapshot, packageArtifacts)
	if err != nil {
		r.recordDeterministicEvent(state, "repo_summary", "review.runtime.repoArtifact", "repo_summary", time.Since(startedAt), true, nil, deterministicFailureReason("repo_summary"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "repo_summary", "review.runtime.repoArtifact", "repo_summary", time.Since(startedAt), false, nil, "")
	startedAt = time.Now()
	result, err := r.validationResult(state, repoArtifact)
	if err != nil {
		r.recordDeterministicEvent(state, "validation", "review.runtime.validationResult", "validation", time.Since(startedAt), true, nil, deterministicFailureReason("validation"))
		return nil, err
	}
	r.recordDeterministicEvent(state, "validation", "review.runtime.validationResult", "validation", time.Since(startedAt), false, nil, "")
	result.ChangedFiles = sortedArtifactPaths(fileArtifacts)
	result.DetectedDialects = detectedDialectsFromFileArtifacts(fileArtifacts)
	result.SQLSummaries = sqlSummariesFromFileArtifacts(fileArtifacts)
	result.ModuleSummaries = moduleSummariesFromGoIndex(goIndex)
	result.RepoPatterns = repoPatternsFromGoIndex(goIndex)
	return result, nil
}

func (r *Runtime) hasAIBackedRules() bool {
	for _, rt := range r.active.Types {
		for _, rule := range rt.Rules {
			if rule.Evaluator == EvaluatorAIFileReview {
				return true
			}
		}
	}
	return false
}

func (r *Runtime) shouldRunAIPhase(result *RunResult) bool {
	if result == nil || r.reviewer == nil {
		return false
	}
	for _, reviewType := range result.ReviewTypes {
		for _, rule := range reviewType.RuleResults {
			spec, ok := r.activeRuleSpec(rule.RuleID)
			if !ok || spec.Evaluator == EvaluatorAIFileReview {
				continue
			}
			if rule.Status == StatusFail {
				return false
			}
		}
	}
	return true
}

func (r *Runtime) activeRuleSpec(ruleID string) (RuleSpec, bool) {
	if !r.HasActive() {
		return RuleSpec{}, false
	}
	for _, reviewType := range r.active.Types {
		for _, rule := range reviewType.Rules {
			if rule.ID == ruleID {
				return rule, true
			}
		}
	}
	return RuleSpec{}, false
}

type aiPendingFile struct {
	RelativePath string
	Context      string
	Analyses     []string
	SpecKey      string
	SourceHash   string
}

func (r *Runtime) aiArtifactKey(relPath, sourceHash string, analyses []string) string {
	return hashStrings("ai-file-analysis", relPath, sourceHash, strings.Join(analyses, ","), "file-analysis:v2", r.modelID, r.settings.Hash())
}

func (r *Runtime) aiArtifactsForSnapshot(ctx context.Context, state *runState, snapshot *WorkspaceSnapshot, candidatePaths []string) (map[string]EvidenceArtifact, error) {
	out := make(map[string]EvidenceArtifact)
	if !r.hasAIBackedRules() || r.reviewer == nil {
		return out, nil
	}

	paths := sortedFilePaths(snapshot)
	if len(candidatePaths) > 0 {
		paths = uniqueStrings(candidatePaths)
	}
	var pending []aiPendingFile
	for _, rel := range paths {
		absPath := filepath.Join(r.cwd, filepath.FromSlash(rel))
		info, err := os.Stat(absPath)
		if err != nil || info.IsDir() {
			continue
		}
		content, err := os.ReadFile(absPath)
		if err != nil || !isTextFile(content) || !shouldAIReview(rel, string(content)) {
			continue
		}
		analyses := r.requestedFileAnalyses(rel)
		if len(analyses) == 0 {
			continue
		}
		sourceHash := snapshot.Files[rel]
		key := r.aiArtifactKey(rel, sourceHash, analyses)
		cachePath := filepath.ToSlash(filepath.Join("artifacts", "files", "ai", key+".json"))
		var cached EvidenceArtifact
		if ok, err := r.loadCachedJSON(state, cachePath, &cached); err != nil {
			return nil, err
		} else if ok {
			out[rel] = cached
			continue
		}
		pending = append(pending, aiPendingFile{
			RelativePath: rel,
			Context:      buildPackedFileContext(rel, string(content), r.settings.MaxFileContextChars),
			Analyses:     analyses,
			SpecKey:      strings.Join(analyses, ","),
			SourceHash:   sourceHash,
		})
	}

	for _, batch := range r.bundlePendingFiles(pending) {
		startedAt := time.Now()
		result, retries, reason, err := reviewCallWithRetry(ctx, func(ctx context.Context) (*AIFileAnalysisBatchResult, error) {
			return r.reviewer.ReviewFiles(ctx, r.buildAnalysisBatchRequest(batch))
		})
		logicKey := "file_analysis"
		if len(batch) > 0 && batch[0].SpecKey != "" {
			logicKey = batch[0].SpecKey
		}
		if err != nil {
			usage := &domain.Usage{}
			if state != nil {
				recordStageSpendEvent(state, "file_ai", usage, r.modelID, time.Since(startedAt), true, retries)
				recordPathSpendEvent(state, "file_ai", pendingBatchPaths(batch), usage, r.modelID, time.Since(startedAt), true, retries)
				recordComponentSpendEvent(state, "review.runtime.aiArtifactsForSnapshot", usage, r.modelID, time.Since(startedAt), true, retries)
				recordLogicSpendEvent(state, logicKey, usage, r.modelID, time.Since(startedAt), true, retries)
				recordReasonSpendEvent(state, reason, usage, r.modelID, time.Since(startedAt), true, retries)
			}
			if r.usage != nil {
				_ = r.usage.RecordEvent(SpendEvent{
					Stage:     "file_ai",
					Component: "review.runtime.aiArtifactsForSnapshot",
					Logic:     logicKey,
					ModelID:   r.modelID,
					Usage:     usage,
					Paths:     usageSharesByPath(pendingBatchPaths(batch), usage),
					RepoKey:   r.cwd,
					Branch:    r.branchName,
					Session:   r.sessionKey,
					Latency:   time.Since(startedAt),
					Failed:    true,
					Retries:   retries,
					Reason:    reason,
				})
			}
			return nil, err
		}
		result.Retries = retries
		if state != nil {
			recordStageSpendEvent(state, "file_ai", result.Usage, r.modelID, time.Since(startedAt), false, retries)
			recordPathSpendEvent(state, "file_ai", pendingBatchPaths(batch), result.Usage, r.modelID, time.Since(startedAt), false, retries)
			recordComponentSpendEvent(state, "review.runtime.aiArtifactsForSnapshot", result.Usage, r.modelID, time.Since(startedAt), false, retries)
			recordLogicSpendEvent(state, logicKey, result.Usage, r.modelID, time.Since(startedAt), false, retries)
			recordReasonSpendEvent(state, reason, result.Usage, r.modelID, time.Since(startedAt), false, retries)
		}
		if r.usage != nil {
			if err := r.usage.RecordEvent(SpendEvent{
				Stage:     "file_ai",
				Component: "review.runtime.aiArtifactsForSnapshot",
				Logic:     logicKey,
				ModelID:   r.modelID,
				Usage:     result.Usage,
				Paths:     usageSharesByPath(pendingBatchPaths(batch), result.Usage),
				RepoKey:   r.cwd,
				Branch:    r.branchName,
				Session:   r.sessionKey,
				Latency:   time.Since(startedAt),
				Retries:   retries,
				Reason:    reason,
			}); err != nil {
				return nil, err
			}
		}

		byPath := make(map[string]AIAnalyzedFile, len(result.Files))
		for _, file := range result.Files {
			byPath[file.RelativePath] = file
		}

		for _, pendingFile := range batch {
			analysis, ok := byPath[pendingFile.RelativePath]
			if !ok {
				continue
			}
			artifact := r.buildAIArtifactForFile(pendingFile, analysis)
			cachePath := filepath.ToSlash(filepath.Join("artifacts", "files", "ai", artifact.Key+".json"))
			if err := r.saveJSON(state, cachePath, &artifact); err != nil {
				return nil, err
			}
			out[pendingFile.RelativePath] = artifact
		}
	}
	return out, nil
}

func (r *Runtime) buildAIArtifactForFile(file aiPendingFile, analysis AIAnalyzedFile) EvidenceArtifact {
	result := &AIFileAnalysisResult{
		Summary:      analysis.Summary,
		Architecture: analysis.Architecture,
		Security:     analysis.Security,
		Backend:      analysis.Backend,
		Quality:      analysis.Quality,
	}
	findings, ruleIDs := deriveAIFileFindings(result, file.RelativePath)
	return EvidenceArtifact{
		Key:             r.aiArtifactKey(file.RelativePath, file.SourceHash, file.Analyses),
		Kind:            "ai_file_analysis",
		Scope:           ScopeFile,
		Subject:         file.RelativePath,
		SourceHash:      file.SourceHash,
		Payload:         marshalAnalysisPayload(result),
		Metadata:        map[string]string{"analyses": strings.Join(file.Analyses, ",")},
		Summary:         analysis.Summary,
		Findings:        findings,
		RuleIDs:         ruleIDs,
		AnalyzerVersion: "ai-file-analysis:v1:" + r.modelID,
		CreatedAt:       time.Now(),
	}
}

func (r *Runtime) buildAnalysisBatchRequest(files []aiPendingFile) FileAnalysisBatchRequest {
	req := FileAnalysisBatchRequest{ModelID: r.modelID}
	for _, file := range files {
		req.Files = append(req.Files, FileAnalysisRequest{
			Path:         filepath.Join(r.cwd, filepath.FromSlash(file.RelativePath)),
			RelativePath: file.RelativePath,
			Context:      file.Context,
			Analyses:     append([]string(nil), file.Analyses...),
			ModelID:      r.modelID,
		})
	}
	return req
}

func (r *Runtime) bundlePendingFiles(files []aiPendingFile) [][]aiPendingFile {
	if len(files) == 0 {
		return nil
	}
	grouped := map[string][]aiPendingFile{}
	for _, file := range files {
		grouped[file.SpecKey] = append(grouped[file.SpecKey], file)
	}
	groupKeys := make([]string, 0, len(grouped))
	for key := range grouped {
		groupKeys = append(groupKeys, key)
	}
	sort.Strings(groupKeys)
	var batches [][]aiPendingFile
	if !r.settings.BundleFiles {
		for _, key := range groupKeys {
			for _, file := range grouped[key] {
				batches = append(batches, []aiPendingFile{file})
			}
		}
		return batches
	}

	limit := r.settings.MaxPromptTokens
	for _, key := range groupKeys {
		var current []aiPendingFile
		for _, file := range grouped[key] {
			candidate := append(append([]aiPendingFile(nil), current...), file)
			if len(current) > 0 && r.analysisBatchPromptTokens(candidate) > limit {
				batches = append(batches, append([]aiPendingFile(nil), current...))
				current = current[:0]
			}
			current = append(current, file)
		}
		if len(current) > 0 {
			batches = append(batches, append([]aiPendingFile(nil), current...))
		}
	}
	return batches
}

func (r *Runtime) analysisBatchPromptTokens(files []aiPendingFile) int {
	return estimateTextTokens(buildFileAnalysisBatchPrompt(r.buildAnalysisBatchRequest(files)))
}

func pendingBatchPaths(files []aiPendingFile) []string {
	out := make([]string, 0, len(files))
	for _, file := range files {
		out = append(out, file.RelativePath)
	}
	return uniqueStrings(out)
}

func (r *Runtime) requestedFileAnalyses(relPath string) []string {
	if !r.HasActive() {
		return nil
	}
	seen := map[string]struct{}{}
	add := func(id string) {
		if id == "" {
			return
		}
		seen[id] = struct{}{}
	}
	for _, reviewType := range r.active.Types {
		for _, rule := range reviewType.Rules {
			if rule.Evaluator != EvaluatorAIFileReview {
				continue
			}
			switch rule.ID {
			case "arch_boundary_clarity", "arch_change_scope":
				add("architecture")
			case "security_input_validation":
				add("security")
			case "backend_error_paths":
				if isBackendLikeFile(relPath) {
					add("backend")
				}
			case "quality_readability":
				add("quality")
			}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func deriveAIFileFindings(result *AIFileAnalysisResult, relPath string) ([]Finding, []string) {
	if result == nil {
		return nil, nil
	}
	var findings []Finding
	var ruleIDs []string

	add := func(reviewTypeID, ruleID, title, detail, confidence string, status Status) {
		findings = append(findings, Finding{
			ReviewTypeID: reviewTypeID,
			RuleID:       ruleID,
			Status:       status,
			Scope:        ScopeFile,
			Subject:      relPath,
			Title:        title,
			Detail:       detail,
			Confidence:   confidence,
		})
		ruleIDs = append(ruleIDs, ruleID)
	}

	arch := result.Architecture
	switch {
	case len(arch.BoundaryConcerns) > 0:
		add("architectural", "arch_boundary_clarity", "Boundary concerns", strings.Join(arch.BoundaryConcerns, " | "), arch.Confidence, StatusWarning)
	case arch.PrimaryResponsibility != "" || len(arch.Responsibilities) > 0:
		detail := arch.PrimaryResponsibility
		if detail == "" {
			detail = strings.Join(arch.Responsibilities, ", ")
		}
		add("architectural", "arch_boundary_clarity", "Current responsibilities", detail, arch.Confidence, StatusPass)
	default:
		add("architectural", "arch_boundary_clarity", "Insufficient architectural facts", "The analyzer could not determine stable file-local responsibilities.", arch.Confidence, StatusInsufficientEvidence)
	}

	switch {
	case len(arch.UnnecessaryAbstractions) > 0:
		add("architectural", "arch_change_scope", "Abstraction concerns", strings.Join(arch.UnnecessaryAbstractions, " | "), arch.Confidence, StatusWarning)
	case arch.ArchitecturalRole != "" || arch.PrimaryResponsibility != "":
		detail := arch.ArchitecturalRole
		if detail == "" {
			detail = arch.PrimaryResponsibility
		}
		add("architectural", "arch_change_scope", "Current structural profile", detail, arch.Confidence, StatusPass)
	default:
		add("architectural", "arch_change_scope", "Insufficient structural facts", "The analyzer could not determine whether the current file structure introduces unnecessary abstraction.", arch.Confidence, StatusInsufficientEvidence)
	}

	sec := result.Security
	switch {
	case len(sec.ValidationWeaknesses) > 0 || len(sec.SecurityConcerns) > 0:
		issues := append([]string(nil), sec.ValidationWeaknesses...)
		issues = append(issues, sec.SecurityConcerns...)
		add("security", "security_input_validation", "Input validation concerns", strings.Join(issues, " | "), sec.Confidence, StatusWarning)
	case len(sec.ExternalInputs) > 0:
		add("security", "security_input_validation", "External inputs observed", strings.Join(sec.ExternalInputs, ", "), sec.Confidence, StatusPass)
	default:
		add("security", "security_input_validation", "No external inputs observed", "The analyzer did not identify explicit external inputs in the current file.", sec.Confidence, StatusNotApplicable)
	}

	back := result.Backend
	switch {
	case len(back.ErrorHandlingWeaknesses) > 0 || len(back.BackendRisks) > 0:
		issues := append([]string(nil), back.ErrorHandlingWeaknesses...)
		issues = append(issues, back.BackendRisks...)
		add("backend_qa", "backend_error_paths", "Backend concerns", strings.Join(issues, " | "), back.Confidence, StatusWarning)
	case len(back.SideEffects) > 0:
		add("backend_qa", "backend_error_paths", "Backend side effects observed", strings.Join(back.SideEffects, ", "), back.Confidence, StatusPass)
	default:
		add("backend_qa", "backend_error_paths", "Insufficient backend facts", "The analyzer did not identify enough backend-specific facts for this file.", back.Confidence, StatusInsufficientEvidence)
	}

	qual := result.Quality
	switch {
	case len(qual.ReadabilityConcerns) > 0 || len(qual.ComplexityConcerns) > 0:
		issues := append([]string(nil), qual.ReadabilityConcerns...)
		issues = append(issues, qual.ComplexityConcerns...)
		add("code_quality", "quality_readability", "Readability concerns", strings.Join(issues, " | "), qual.Confidence, StatusWarning)
	default:
		add("code_quality", "quality_readability", "No readability concerns", "The analyzer did not identify material readability or complexity concerns in the current file.", qual.Confidence, StatusPass)
	}

	return findings, uniqueStrings(ruleIDs)
}

func (r *Runtime) secretScanArtifact(state *runState, relPath, content, sourceHash, folderHash string) (EvidenceArtifact, bool, error) {
	key := hashStrings("secret-scan", relPath, sourceHash, folderHash)
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "files", "secret", key+".json"))
	var cached EvidenceArtifact
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, true, nil
	}

	matches := secretMatches(content)
	findings := make([]Finding, 0, len(matches))
	status := StatusPass
	summary := "No obvious embedded secrets detected."
	if len(matches) > 0 {
		status = StatusFail
		summary = fmt.Sprintf("Detected %d possible embedded secret patterns.", len(matches))
		for _, match := range matches {
			findings = append(findings, Finding{
				ReviewTypeID: "security",
				RuleID:       "security_secret_handling",
				Status:       StatusFail,
				Scope:        ScopeFile,
				Subject:      relPath,
				Title:        "Potential embedded secret",
				Detail:       match,
				Confidence:   "medium",
			})
		}
	}

	artifact := EvidenceArtifact{
		Key:             key,
		Kind:            "secret_scan",
		Scope:           ScopeFile,
		Subject:         relPath,
		SourceHash:      sourceHash,
		ReviewTypeID:    "security",
		RuleIDs:         []string{"security_secret_handling"},
		Summary:         summary,
		Findings:        findings,
		Metadata:        map[string]string{"status": string(status), "folder_hash": folderHash},
		AnalyzerVersion: "secret-scan:v1",
		CreatedAt:       time.Now(),
	}
	if err := r.saveJSON(state, cachePath, &artifact); err != nil {
		return EvidenceArtifact{}, false, err
	}
	return artifact, true, nil
}

func (r *Runtime) insecureTransportArtifact(state *runState, relPath, content, sourceHash, folderHash string) (EvidenceArtifact, bool, error) {
	key := hashStrings("insecure-transport", relPath, sourceHash, folderHash)
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "files", "security", key+".json"))
	var cached EvidenceArtifact
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, true, nil
	}

	matches := insecureTransportMatches(content)
	status := StatusPass
	summary := "No obvious insecure transport patterns detected."
	findings := []Finding(nil)
	if len(matches) > 0 {
		status = StatusWarning
		summary = fmt.Sprintf("Detected %d possible insecure transport patterns.", len(matches))
		for _, match := range matches {
			findings = append(findings, Finding{
				ReviewTypeID: "security",
				RuleID:       "security_insecure_transport",
				Status:       StatusWarning,
				Scope:        ScopeFile,
				Subject:      relPath,
				Title:        "Possible insecure transport",
				Detail:       match,
				Confidence:   "high",
			})
		}
	}
	artifact := EvidenceArtifact{
		Key:             key,
		Kind:            "insecure_transport_scan",
		Scope:           ScopeFile,
		Subject:         relPath,
		SourceHash:      sourceHash,
		ReviewTypeID:    "security",
		RuleIDs:         []string{"security_insecure_transport"},
		Summary:         summary,
		Findings:        findings,
		Metadata:        map[string]string{"status": string(status), "folder_hash": folderHash},
		AnalyzerVersion: "insecure-transport:v1",
		CreatedAt:       time.Now(),
	}
	if err := r.saveJSON(state, cachePath, &artifact); err != nil {
		return EvidenceArtifact{}, false, err
	}
	return artifact, true, nil
}

func (r *Runtime) gofmtArtifact(ctx context.Context, state *runState, relPath, sourceHash, folderHash string) (EvidenceArtifact, bool, error) {
	if filepath.Ext(relPath) != ".go" {
		return EvidenceArtifact{}, false, nil
	}
	key := hashStrings("gofmt", relPath, sourceHash, folderHash)
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "files", "gofmt", key+".json"))
	var cached EvidenceArtifact
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, true, nil
	}

	stdout, stderr, exitCode, err := r.commands.Run(ctx, r.cwd, "gofmt", "-l", relPath)
	if err != nil {
		return EvidenceArtifact{}, false, fmt.Errorf("run gofmt on %s: %w", relPath, err)
	}
	stdout = strings.TrimSpace(stdout)
	status := StatusPass
	summary := "File is gofmt-clean."
	findings := []Finding(nil)
	if exitCode != 0 {
		status = StatusInsufficientEvidence
		summary = strings.TrimSpace(stderr)
		if summary == "" {
			summary = "gofmt failed while validating the file."
		}
	} else if stdout != "" {
		status = StatusFail
		summary = "File is not gofmt-clean."
		findings = append(findings, Finding{
			ReviewTypeID: "code_quality",
			RuleID:       "quality_gofmt",
			Status:       StatusFail,
			Scope:        ScopeFile,
			Subject:      relPath,
			Title:        "gofmt required",
			Detail:       fmt.Sprintf("gofmt -l reported %s", stdout),
			Confidence:   "high",
		})
	}

	artifact := EvidenceArtifact{
		Key:             key,
		Kind:            "gofmt",
		Scope:           ScopeFile,
		Subject:         relPath,
		SourceHash:      sourceHash,
		ReviewTypeID:    "code_quality",
		RuleIDs:         []string{"quality_gofmt"},
		Summary:         summary,
		Findings:        findings,
		Metadata:        map[string]string{"status": string(status), "folder_hash": folderHash},
		AnalyzerVersion: "gofmt:v1",
		CreatedAt:       time.Now(),
	}
	if err := r.saveJSON(state, cachePath, &artifact); err != nil {
		return EvidenceArtifact{}, false, err
	}
	return artifact, true, nil
}

func (r *Runtime) goTestArtifact(ctx context.Context, state *runState, relPath, sourceHash, folderHash string) (EvidenceArtifact, bool, error) {
	if filepath.Ext(relPath) != ".go" {
		return EvidenceArtifact{}, false, nil
	}
	pkgDir := filepath.ToSlash(filepath.Dir(relPath))
	if pkgDir == "." {
		pkgDir = "."
	}
	key := hashStrings("go-test", pkgDir, folderHash)
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "packages", "go_test", key+".json"))
	var cached EvidenceArtifact
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, true, nil
	}

	target := "./" + pkgDir
	if pkgDir == "." {
		target = "."
	}
	stdout, stderr, exitCode, err := r.commands.Run(ctx, r.cwd, "go", "test", target)
	if err != nil {
		return EvidenceArtifact{}, false, fmt.Errorf("run go test %s: %w", target, err)
	}
	status := StatusPass
	summary := fmt.Sprintf("go test %s passed.", target)
	findings := []Finding(nil)
	if exitCode != 0 {
		status = StatusFail
		summary = firstNonEmpty(strings.TrimSpace(stderr), strings.TrimSpace(stdout), fmt.Sprintf("go test %s failed.", target))
		findings = append(findings, Finding{
			ReviewTypeID: "backend_qa",
			RuleID:       "backend_behavior_verification",
			Status:       StatusFail,
			Scope:        ScopePackage,
			Subject:      pkgDir,
			Title:        "Package verification failed",
			Detail:       truncate(summary, 600),
			Confidence:   "high",
		})
	}

	artifact := EvidenceArtifact{
		Key:             key,
		Kind:            "go_test",
		Scope:           ScopePackage,
		Subject:         pkgDir,
		SourceHash:      folderHash,
		ReviewTypeID:    "backend_qa",
		RuleIDs:         []string{"backend_behavior_verification"},
		Summary:         summary,
		Findings:        findings,
		Metadata:        map[string]string{"status": string(status), "target": target, "folder_hash": folderHash, "source_hash": sourceHash},
		AnalyzerVersion: "go-test:v1",
		CreatedAt:       time.Now(),
	}
	if err := r.saveJSON(state, cachePath, &artifact); err != nil {
		return EvidenceArtifact{}, false, err
	}
	return artifact, true, nil
}

func (r *Runtime) packageArtifacts(state *runState, fileArtifacts map[string][]EvidenceArtifact) ([]EvidenceArtifact, error) {
	grouped := make(map[string][]EvidenceArtifact)
	for relPath, artifacts := range fileArtifacts {
		pkgDir := filepath.ToSlash(filepath.Dir(relPath))
		grouped[pkgDir] = append(grouped[pkgDir], artifacts...)
	}

	keys := make([]string, 0, len(grouped))
	for pkgDir := range grouped {
		keys = append(keys, pkgDir)
	}
	sort.Strings(keys)

	out := make([]EvidenceArtifact, 0, len(keys))
	for _, pkgDir := range keys {
		deps := grouped[pkgDir]
		depKeys := make([]string, 0, len(deps))
		var findings []Finding
		for _, dep := range deps {
			depKeys = append(depKeys, dep.Key)
			findings = append(findings, dep.Findings...)
		}
		sort.Strings(depKeys)
		key := hashStrings(append([]string{"package-summary", pkgDir}, depKeys...)...)
		cachePath := filepath.ToSlash(filepath.Join("artifacts", "packages", "summary", key+".json"))
		var cached EvidenceArtifact
		if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
			out = append(out, cached)
			continue
		}
		artifact := EvidenceArtifact{
			Key:             key,
			Kind:            "package_summary",
			Scope:           ScopePackage,
			Subject:         pkgDir,
			DependencyKeys:  depKeys,
			Summary:         summarizeFindings("package", pkgDir, findings),
			Findings:        findings,
			AnalyzerVersion: "package-summary:v1",
			CreatedAt:       time.Now(),
		}
		if err := r.saveJSON(state, cachePath, &artifact); err != nil {
			return nil, err
		}
		out = append(out, artifact)
	}
	return out, nil
}

func (r *Runtime) repoArtifact(state *runState, snapshot *WorkspaceSnapshot, packageArtifacts []EvidenceArtifact) (EvidenceArtifact, error) {
	depKeys := make([]string, 0, len(packageArtifacts))
	var findings []Finding
	for _, artifact := range packageArtifacts {
		depKeys = append(depKeys, artifact.Key)
		findings = append(findings, artifact.Findings...)
	}
	sort.Strings(depKeys)
	key := hashStrings(append([]string{"repo-summary", r.cwd, snapshot.RepoHash}, depKeys...)...)
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "repo", "summary", key+".json"))
	var cached EvidenceArtifact
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, nil
	}
	artifact := EvidenceArtifact{
		Key:             key,
		Kind:            "repo_summary",
		Scope:           ScopeRepo,
		Subject:         ".",
		SourceHash:      snapshot.RepoHash,
		DependencyKeys:  depKeys,
		Summary:         summarizeFindings("repo", ".", findings),
		Findings:        findings,
		AnalyzerVersion: "repo-summary:v1",
		CreatedAt:       time.Now(),
	}
	if err := r.saveJSON(state, cachePath, &artifact); err != nil {
		return EvidenceArtifact{}, err
	}
	return artifact, nil
}

func (r *Runtime) validationResult(state *runState, repoArtifact EvidenceArtifact) (*RunResult, error) {
	if !r.HasActive() {
		return nil, nil
	}
	out := &RunResult{}
	var allFindings []Finding
	for _, rt := range r.active.Types {
		rtResult := ReviewTypeResult{ID: rt.ID}
		for _, rule := range rt.Rules {
			evidenceKeys := evidenceKeysForRule(repoArtifact, rule.ID)
			validatorKey := hashStrings(
				"validation",
				rt.ID,
				rule.ID,
				rule.Version,
				repoArtifact.Key,
				strings.Join(evidenceKeys, ","),
			)
			cachePath := filepath.ToSlash(filepath.Join("validations", rt.ID, rule.ID, validatorKey+".json"))

			var validation ValidationArtifact
			if ok, err := r.loadCachedJSON(state, cachePath, &validation); err != nil {
				return nil, err
			} else if !ok {
				ruleFindings := r.validationFindings(rule, findingsForRule(repoArtifact.Findings, rt.ID, rule.ID))
				status, summary := summarizeRule(rule, ruleFindings, repoArtifact)
				validation = ValidationArtifact{
					Key:            validatorKey,
					ReviewTypeID:   rt.ID,
					RuleID:         rule.ID,
					Scope:          ScopeRepo,
					Subject:        ".",
					Status:         status,
					Summary:        summary,
					Findings:       ruleFindings,
					EvidenceKeys:   evidenceKeys,
					ValidatorKey:   "stage1:" + rule.Version,
					DependencyKeys: []string{repoArtifact.Key},
					CreatedAt:      time.Now(),
				}
				if err := r.saveJSON(state, cachePath, &validation); err != nil {
					return nil, err
				}
			}

			rtResult.RuleResults = append(rtResult.RuleResults, RuleResult{
				RuleID:       rule.ID,
				Status:       validation.Status,
				Summary:      validation.Summary,
				Findings:     append([]Finding(nil), validation.Findings...),
				EvidenceKeys: append([]string(nil), validation.EvidenceKeys...),
			})
			allFindings = append(allFindings, validation.Findings...)
		}
		rtResult.Status = aggregateStatus(ruleStatuses(rtResult.RuleResults))
		rtResult.Summary = summarizeReviewType(rtResult)
		out.ReviewTypes = append(out.ReviewTypes, rtResult)
	}
	out.Findings = allFindings
	out.Status = aggregateStatus(reviewTypeStatuses(out.ReviewTypes))
	out.Summary = summarizeRun(out)
	out.Metrics = state.metrics
	return out, nil
}

func findingsForRule(findings []Finding, reviewTypeID, ruleID string) []Finding {
	out := make([]Finding, 0)
	for _, finding := range findings {
		if finding.ReviewTypeID == reviewTypeID && finding.RuleID == ruleID {
			out = append(out, finding)
		}
	}
	return out
}

func (r *Runtime) validationFindings(rule RuleSpec, findings []Finding) []Finding {
	if len(findings) == 0 {
		return nil
	}
	out := make([]Finding, 0, len(findings))
	for _, finding := range findings {
		if r.shouldPromoteFinding(rule, finding) {
			finding.Status = StatusFail
		}
		out = append(out, finding)
	}
	return out
}

func (r *Runtime) shouldPromoteFinding(rule RuleSpec, finding Finding) bool {
	switch rule.ID {
	case "arch_resource_lifecycle", "reliability_resource_leaks":
		if !strings.Contains(finding.Detail, " without ") {
			return false
		}
		for _, marker := range append([]string{"Close", "Body.Close", "Commit/Rollback", "cancel()"}, r.policy.Architecture.ResourceClosers...) {
			if marker != "" && strings.Contains(finding.Detail, marker) {
				return true
			}
		}
	case "arch_context_propagation":
		return strings.Contains(finding.Detail, "context-aware variant exists")
	case "observability_high_cardinality_metrics":
		for _, marker := range []string{" id", " email", " token", " path", " query", " url"} {
			if strings.Contains(strings.ToLower(" "+finding.Detail), marker) {
				return true
			}
		}
	}
	return false
}

func summarizeRule(rule RuleSpec, findings []Finding, repoArtifact EvidenceArtifact) (Status, string) {
	if len(findings) == 0 {
		switch rule.Evaluator {
		case EvaluatorGoFmt, EvaluatorGoTest, EvaluatorSecretScan, EvaluatorInsecureTransportScan, EvaluatorPatternScan:
			return StatusPass, "No violations detected."
		default:
			return StatusInsufficientEvidence, "No file-level evidence was produced for this rule."
		}
	}
	status := aggregateStatus(findingStatuses(findings))
	switch status {
	case StatusFail:
		return status, fmt.Sprintf("%s reported blocking findings.", rule.LongName)
	case StatusWarning:
		return status, fmt.Sprintf("%s reported warning-level findings.", rule.LongName)
	case StatusPass:
		return status, fmt.Sprintf("%s passed based on current review artifacts.", rule.LongName)
	default:
		return status, firstNonEmpty(repoArtifact.Summary, "Insufficient evidence to evaluate the rule.")
	}
}

func evidenceKeysForRule(repoArtifact EvidenceArtifact, ruleID string) []string {
	keys := make([]string, 0)
	if containsString(repoArtifact.RuleIDs, ruleID) {
		keys = append(keys, repoArtifact.Key)
	}
	for _, dep := range repoArtifact.DependencyKeys {
		keys = append(keys, dep)
	}
	return uniqueStrings(keys)
}

func summarizeReviewType(result ReviewTypeResult) string {
	switch result.Status {
	case StatusFail:
		return fmt.Sprintf("%s has blocking review findings.", result.ID)
	case StatusWarning:
		return fmt.Sprintf("%s has warning-level review findings.", result.ID)
	case StatusPass:
		return fmt.Sprintf("%s passed on the analyzed files.", result.ID)
	default:
		return fmt.Sprintf("%s has limited evidence for the analyzed files.", result.ID)
	}
}

func summarizeRun(result *RunResult) string {
	if result == nil {
		return ""
	}
	cache := fmt.Sprintf("cache hits=%d misses=%d", result.Metrics.CacheHits, result.Metrics.CacheMisses)
	switch result.Status {
	case StatusFail:
		return fmt.Sprintf("Review validation found blocking issues in the analyzed files; %s.", cache)
	case StatusWarning:
		return fmt.Sprintf("Review validation found warning-level issues in the analyzed files; %s.", cache)
	case StatusPass:
		return fmt.Sprintf("Review validation passed for the analyzed files; %s.", cache)
	default:
		return fmt.Sprintf("Review validation completed with limited evidence; %s.", cache)
	}
}

func summarizeFindings(scopeLabel, subject string, findings []Finding) string {
	if len(findings) == 0 {
		return fmt.Sprintf("No findings recorded at %s scope for %s.", scopeLabel, subject)
	}
	counts := map[Status]int{}
	for _, finding := range findings {
		counts[finding.Status]++
	}
	parts := make([]string, 0, len(counts))
	for _, status := range []Status{StatusFail, StatusWarning, StatusPass, StatusInsufficientEvidence, StatusNotApplicable} {
		if counts[status] > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", status, counts[status]))
		}
	}
	return fmt.Sprintf("%s scope %s findings: %s.", strings.Title(scopeLabel), subject, strings.Join(parts, ", "))
}

func changedFiles(before, after *WorkspaceSnapshot) []string {
	all := make(map[string]struct{}, len(before.Files)+len(after.Files))
	for path := range before.Files {
		all[path] = struct{}{}
	}
	for path := range after.Files {
		all[path] = struct{}{}
	}

	out := make([]string, 0)
	for path := range all {
		if before.Files[path] != after.Files[path] {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isTextFile(content []byte) bool {
	if len(content) == 0 {
		return true
	}
	if !utf8.Valid(content) {
		return false
	}
	sample := content
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	for _, b := range sample {
		if b == 0 {
			return false
		}
	}
	return true
}

func normalizeStatus(status Status) Status {
	switch status {
	case StatusPass, StatusFail, StatusWarning, StatusNotApplicable, StatusInsufficientEvidence:
		return status
	default:
		return StatusInsufficientEvidence
	}
}

func aggregateStatus(statuses []Status) Status {
	if len(statuses) == 0 {
		return StatusInsufficientEvidence
	}
	hasPass := false
	hasNA := false
	for _, status := range statuses {
		switch status {
		case StatusFail:
			return StatusFail
		case StatusWarning:
			return StatusWarning
		case StatusPass:
			hasPass = true
		case StatusNotApplicable:
			hasNA = true
		}
	}
	if hasPass {
		return StatusPass
	}
	if hasNA {
		return StatusNotApplicable
	}
	return StatusInsufficientEvidence
}

func findingStatuses(findings []Finding) []Status {
	out := make([]Status, 0, len(findings))
	for _, finding := range findings {
		out = append(out, finding.Status)
	}
	return out
}

func ruleStatuses(results []RuleResult) []Status {
	out := make([]Status, 0, len(results))
	for _, result := range results {
		out = append(out, result.Status)
	}
	return out
}

func reviewTypeStatuses(results []ReviewTypeResult) []Status {
	out := make([]Status, 0, len(results))
	for _, result := range results {
		out = append(out, result.Status)
	}
	return out
}

func reviewTypeForRule(reviewTypes []EffectiveReviewType, ruleID string) string {
	for _, rt := range reviewTypes {
		for _, rule := range rt.Rules {
			if rule.ID == ruleID {
				return rt.ID
			}
		}
	}
	return ""
}

func containsString(items []string, needle string) bool {
	for _, item := range items {
		if item == needle {
			return true
		}
	}
	return false
}

func uniqueStrings(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

func sortedFilePaths(snapshot *WorkspaceSnapshot) []string {
	if snapshot == nil {
		return nil
	}
	paths := make([]string, 0, len(snapshot.Files))
	for path := range snapshot.Files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func sortedArtifactPaths(fileArtifacts map[string][]EvidenceArtifact) []string {
	paths := make([]string, 0, len(fileArtifacts))
	for path := range fileArtifacts {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func detectedDialectsFromFileArtifacts(fileArtifacts map[string][]EvidenceArtifact) map[string]DetectedDialect {
	out := make(map[string]DetectedDialect)
	for relPath, artifacts := range fileArtifacts {
		for _, artifact := range artifacts {
			if artifact.Kind != "sql_dialect_resolution" {
				continue
			}
			var result SQLDialectResult
			if len(artifact.Payload) > 0 && json.Unmarshal(artifact.Payload, &result) == nil && result.Dialect != "" {
				out[relPath] = DetectedDialect{
					Dialect:    result.Dialect,
					Confidence: result.Confidence,
					Source:     result.Source,
					Reason:     result.Reason,
				}
				break
			}
			if dialect := artifact.Metadata["dialect"]; dialect != "" {
				out[relPath] = DetectedDialect{
					Dialect:    dialect,
					Confidence: artifact.Metadata["confidence"],
					Source:     artifact.Metadata["source"],
				}
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func folderKeyForFile(relPath string) string {
	dir := filepath.ToSlash(filepath.Dir(relPath))
	if dir == "" {
		return "."
	}
	return dir
}

func computeFolderHashes(files map[string]string) map[string]string {
	grouped := make(map[string][]string)
	for path, hash := range files {
		dir := folderKeyForFile(path)
		grouped[dir] = append(grouped[dir], filepath.Base(path)+"="+hash)
	}
	out := make(map[string]string, len(grouped))
	for dir, parts := range grouped {
		sort.Strings(parts)
		out[dir] = hashStrings(parts...)
	}
	return out
}

func computeRepoHash(files map[string]string) string {
	parts := make([]string, 0, len(files))
	for path, hash := range files {
		parts = append(parts, path+"="+hash)
	}
	sort.Strings(parts)
	return hashStrings(parts...)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max < 4 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

var secretPatternList = []string{
	`(?i)api[_-]?key\s*[:=]\s*["'][A-Za-z0-9_\-]{12,}["']`,
	`(?i)secret\s*[:=]\s*["'][A-Za-z0-9_\-]{12,}["']`,
	`-----BEGIN [A-Z ]*PRIVATE KEY-----`,
	`AKIA[0-9A-Z]{16}`,
}

func secretMatches(content string) []string {
	var matches []string
	for _, expr := range secretPatternList {
		re := regexpMustCompile(expr)
		for _, match := range re.FindAllString(content, -1) {
			matches = append(matches, truncate(match, 80))
		}
	}
	return uniqueStrings(matches)
}

var insecureTransportPatternList = []string{
	`InsecureSkipVerify\s*:\s*true`,
	`(?i)\bhttp://[A-Za-z0-9._:/-]+`,
}

func insecureTransportMatches(content string) []string {
	var matches []string
	for _, expr := range insecureTransportPatternList {
		re := regexpMustCompile(expr)
		for _, match := range re.FindAllString(content, -1) {
			matches = append(matches, truncate(match, 120))
		}
	}
	return uniqueStrings(matches)
}

func escapeXML(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return replacer.Replace(s)
}

type execRunner struct {
	logger *debuglog.Logger
}

func (r execRunner) Run(ctx context.Context, dir string, name string, args ...string) (string, string, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			if r.logger != nil {
				r.logger.Log("review_command", map[string]interface{}{
					"dir":      dir,
					"name":     name,
					"args":     args,
					"exitCode": exitCode,
					"error":    err.Error(),
					"stdout":   stdout.String(),
					"stderr":   stderr.String(),
				})
			}
			return stdout.String(), stderr.String(), exitCode, err
		}
	}
	if r.logger != nil {
		r.logger.Log("review_command", map[string]interface{}{
			"dir":      dir,
			"name":     name,
			"args":     args,
			"exitCode": exitCode,
			"stdout":   stdout.String(),
			"stderr":   stderr.String(),
		})
	}
	return stdout.String(), stderr.String(), exitCode, nil
}

type providerReviewer struct {
	provider *provider.ChatCompletionProvider
	modelID  string
}

func (r *providerReviewer) ReviewFiles(ctx context.Context, req FileAnalysisBatchRequest) (*AIFileAnalysisBatchResult, error) {
	domainCtx := &domain.Context{}
	domainCtx.AppendSystemMessage("You are a strict current-state code analyzer. Return structured JSON facts only.")
	domainCtx.AppendUserMessage(buildFileAnalysisBatchPrompt(req))

	msgCh, errCh := r.provider.ChatStream(ctx, domainCtx)
	var out strings.Builder
	var usage *domain.Usage
	for msg := range msgCh {
		if msg.Usage != nil {
			usage = msg.Usage
		}
		out.WriteString(msg.Content)
	}
	if err := <-errCh; err != nil {
		return nil, err
	}
	var parsed AIFileAnalysisBatchResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &parsed); err != nil {
		return nil, fmt.Errorf("decode AI analysis response: %w", err)
	}
	parsed.Usage = usage
	return &parsed, nil
}

func (r *providerReviewer) ResolveSQLDialect(ctx context.Context, req SQLDialectRequest) (*SQLDialectResult, error) {
	domainCtx := &domain.Context{}
	domainCtx.AppendSystemMessage("You classify SQL-family dialects. Return compact JSON only.")
	domainCtx.AppendUserMessage(buildSQLDialectPrompt(req))

	msgCh, errCh := r.provider.ChatStream(ctx, domainCtx)
	var out strings.Builder
	var usage *domain.Usage
	for msg := range msgCh {
		if msg.Usage != nil {
			usage = msg.Usage
		}
		out.WriteString(msg.Content)
	}
	if err := <-errCh; err != nil {
		return nil, err
	}
	var parsed SQLDialectResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &parsed); err != nil {
		return nil, fmt.Errorf("decode SQL dialect response: %w", err)
	}
	if parsed.Dialect == "" {
		parsed.Dialect = string(SQLDialectUnknown)
	}
	parsed.Usage = usage
	return &parsed, nil
}

func regexpMustCompile(expr string) *regexp.Regexp {
	return regexp.MustCompile(expr)
}

func (r *Runtime) loadCachedJSON(state *runState, rel string, v any) (bool, error) {
	ok, err := r.cache.LoadJSON(rel, v)
	if state != nil {
		category := cacheCategory(rel)
		if ok {
			state.metrics.CacheHits++
			state.metrics.StageHits[category]++
		} else if err == nil {
			state.metrics.CacheMisses++
			state.metrics.StageMisses[category]++
		}
	}
	return ok, err
}

func (r *Runtime) saveJSON(state *runState, rel string, v any) error {
	switch v.(type) {
	case *EvidenceArtifact, EvidenceArtifact:
		if state != nil {
			state.metrics.EvidenceArtifacts++
		}
	case *ValidationArtifact, ValidationArtifact:
		if state != nil {
			state.metrics.ValidationArtifacts++
		}
	}
	return r.cache.SaveJSON(rel, v)
}

func cacheCategory(rel string) string {
	rel = filepath.ToSlash(rel)
	switch {
	case strings.HasPrefix(rel, "artifacts/files/ai/"):
		return "file_ai"
	case strings.HasPrefix(rel, "artifacts/files/secret/"):
		return "file_secret_scan"
	case strings.HasPrefix(rel, "artifacts/files/security/"):
		return "file_insecure_transport"
	case strings.HasPrefix(rel, "artifacts/files/pattern/"):
		return "file_pattern"
	case strings.HasPrefix(rel, "artifacts/files/dialect/"):
		return "file_sql_dialect"
	case strings.HasPrefix(rel, "artifacts/files/dialect_evidence/"):
		return "file_sql_dialect_evidence"
	case strings.HasPrefix(rel, "artifacts/files/sql_semantics/"):
		return "file_sql_semantics"
	case strings.HasPrefix(rel, "artifacts/files/go_medium/"):
		return "file_go_medium"
	case strings.HasPrefix(rel, "artifacts/packages/pattern/"):
		return "package_pattern"
	case strings.HasPrefix(rel, "artifacts/packages/go_medium/"):
		return "package_go_medium"
	case strings.HasPrefix(rel, "artifacts/packages/go_module/"):
		return "package_go_module"
	case strings.HasPrefix(rel, "artifacts/repo/dialect_hints/"):
		return "repo_dialect_hints"
	case strings.HasPrefix(rel, "artifacts/repo/go_index/"):
		return "repo_go_index"
	case strings.HasPrefix(rel, "artifacts/repo/medium/"):
		return "repo_medium"
	case strings.HasPrefix(rel, "artifacts/files/gofmt/"):
		return "file_gofmt"
	case strings.HasPrefix(rel, "artifacts/packages/go_test/"):
		return "package_go_test"
	case strings.HasPrefix(rel, "artifacts/packages/summary/"):
		return "package_summary"
	case strings.HasPrefix(rel, "artifacts/repo/summary/"):
		return "repo_summary"
	case strings.HasPrefix(rel, "validations/"):
		return "validation"
	default:
		return "other"
	}
}

func recordStageSpend(state *runState, stage string, usage *domain.Usage, modelID string) {
	recordStageSpendEvent(state, stage, usage, modelID, 0, false, 0)
}

func recordStageSpendEvent(state *runState, stage string, usage *domain.Usage, modelID string, latency time.Duration, failed bool, retries int) {
	if state == nil || usage == nil {
		return
	}
	if state.metrics.StageSpend == nil {
		state.metrics.StageSpend = make(map[string]SpendTotals)
	}
	stageTotals := state.metrics.StageSpend[stage]
	accumulateSpendEvent(&stageTotals, usage, modelID, latency, failed, retries)
	state.metrics.StageSpend[stage] = stageTotals
	accumulateSpendEvent(&state.metrics.TotalSpend, usage, modelID, latency, failed, retries)
}

func recordPathSpend(state *runState, stage string, paths []string, usage *domain.Usage, modelID string) {
	recordPathSpendEvent(state, stage, paths, usage, modelID, 0, false, 0)
}

func recordPathSpendEvent(state *runState, stage string, paths []string, usage *domain.Usage, modelID string, latency time.Duration, failed bool, retries int) {
	if state == nil || usage == nil || len(paths) == 0 {
		return
	}
	if state.metrics.PathSpend == nil {
		state.metrics.PathSpend = make(map[string]SpendTotals)
	}
	promptShares := splitEvenly(usage.PromptTokens.Value(), len(paths))
	completionShares := splitEvenly(usage.CompletionTokens.Value(), len(paths))
	totalShares := splitEvenly(usage.TotalTokenCount(), len(paths))
	for i, path := range paths {
		key := stage + ":" + path
		totals := state.metrics.PathSpend[key]
		accumulateSpendEvent(&totals, &domain.Usage{
			PromptTokens:     domain.NewApproxTokenCount(promptShares[i]),
			CompletionTokens: domain.NewApproxTokenCount(completionShares[i]),
			TotalTokens:      domain.NewApproxTokenCount(totalShares[i]),
		}, modelID, latency, failed, retries)
		state.metrics.PathSpend[key] = totals
	}
}

func recordComponentSpend(state *runState, component string, usage *domain.Usage, modelID string) {
	recordComponentSpendEvent(state, component, usage, modelID, 0, false, 0)
}

func recordComponentSpendEvent(state *runState, component string, usage *domain.Usage, modelID string, latency time.Duration, failed bool, retries int) {
	if state == nil || usage == nil || component == "" {
		return
	}
	if state.metrics.ComponentSpend == nil {
		state.metrics.ComponentSpend = make(map[string]SpendTotals)
	}
	totals := state.metrics.ComponentSpend[component]
	accumulateSpendEvent(&totals, usage, modelID, latency, failed, retries)
	state.metrics.ComponentSpend[component] = totals
}

func recordLogicSpend(state *runState, logic string, usage *domain.Usage, modelID string) {
	recordLogicSpendEvent(state, logic, usage, modelID, 0, false, 0)
}

func recordLogicSpendEvent(state *runState, logic string, usage *domain.Usage, modelID string, latency time.Duration, failed bool, retries int) {
	if state == nil || usage == nil || logic == "" {
		return
	}
	if state.metrics.LogicSpend == nil {
		state.metrics.LogicSpend = make(map[string]SpendTotals)
	}
	totals := state.metrics.LogicSpend[logic]
	accumulateSpendEvent(&totals, usage, modelID, latency, failed, retries)
	state.metrics.LogicSpend[logic] = totals
}

func recordReasonSpendEvent(state *runState, reason string, usage *domain.Usage, modelID string, latency time.Duration, failed bool, retries int) {
	if state == nil || usage == nil || reason == "" {
		return
	}
	if state.metrics.ReasonSpend == nil {
		state.metrics.ReasonSpend = make(map[string]SpendTotals)
	}
	totals := state.metrics.ReasonSpend[reason]
	accumulateSpendEvent(&totals, usage, modelID, latency, failed, retries)
	state.metrics.ReasonSpend[reason] = totals
}

func (r *Runtime) recordDeterministicEvent(state *runState, stage, component, logic string, latency time.Duration, failed bool, paths []string, reason string) {
	usage := &domain.Usage{}
	recordStageSpendEvent(state, stage, usage, r.modelID, latency, failed, 0)
	if len(paths) > 0 {
		recordPathSpendEvent(state, stage, paths, usage, r.modelID, latency, failed, 0)
	}
	recordComponentSpendEvent(state, component, usage, r.modelID, latency, failed, 0)
	recordLogicSpendEvent(state, logic, usage, r.modelID, latency, failed, 0)
	recordReasonSpendEvent(state, reason, usage, r.modelID, latency, failed, 0)
	if r == nil || r.usage == nil {
		return
	}
	_ = r.usage.RecordEvent(SpendEvent{
		Stage:     stage,
		Component: component,
		Logic:     logic,
		ModelID:   r.modelID,
		Usage:     usage,
		Paths:     usageSharesByPath(paths, usage),
		RepoKey:   r.cwd,
		Branch:    r.branchName,
		Session:   r.sessionKey,
		Latency:   latency,
		Failed:    failed,
		Reason:    reason,
	})
}

func deterministicFailureReason(stage string) string {
	switch stage {
	case "file_pattern":
		return "pattern_scan_error"
	case "file_sql_pipeline":
		return "sql_pipeline_error"
	case "file_secret_scan":
		return "secret_scan_error"
	case "file_insecure_transport":
		return "insecure_transport_error"
	case "file_gofmt":
		return "gofmt_error"
	case "package_go_test":
		return "go_test_error"
	case "package_summary":
		return "package_summary_error"
	case "repo_go_index":
		return "go_semantics_error"
	case "repo_medium":
		return "go_medium_error"
	case "package_pattern":
		return "package_pattern_error"
	case "repo_summary":
		return "repo_summary_error"
	case "validation":
		return "validation_error"
	default:
		return "deterministic_error"
	}
}

func splitEvenly(total, parts int) []int {
	if parts <= 0 {
		return nil
	}
	out := make([]int, parts)
	base := 0
	if total > 0 {
		base = total / parts
	}
	rem := 0
	if total > 0 {
		rem = total % parts
	}
	for i := 0; i < parts; i++ {
		out[i] = base
		if i < rem {
			out[i]++
		}
	}
	return out
}

func usageSharesByPath(paths []string, usage *domain.Usage) map[string]*domain.Usage {
	paths = uniqueStrings(paths)
	if len(paths) == 0 || usage == nil {
		return nil
	}
	promptShares := splitEvenly(usage.PromptTokens.Value(), len(paths))
	completionShares := splitEvenly(usage.CompletionTokens.Value(), len(paths))
	totalShares := splitEvenly(usage.TotalTokenCount(), len(paths))
	out := make(map[string]*domain.Usage, len(paths))
	for i, path := range paths {
		out[path] = &domain.Usage{
			PromptTokens:     domain.NewApproxTokenCount(promptShares[i]),
			CompletionTokens: domain.NewApproxTokenCount(completionShares[i]),
			TotalTokens:      domain.NewApproxTokenCount(totalShares[i]),
		}
	}
	return out
}

func reviewCallWithRetry[T any](ctx context.Context, fn func(context.Context) (T, error)) (T, int, string, error) {
	var zero T
	retryCfg := domain.DefaultRetryConfig()
	maxAttempts := retryCfg.MaxRetryAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	var retries int
	var reason string
	for attempt := 0; attempt < maxAttempts; attempt++ {
		result, err := fn(ctx)
		if err == nil {
			return result, retries, reason, nil
		}
		reason = classifyReviewErrorReason(err)
		if !shouldRetryReviewError(err) {
			return zero, retries, reason, err
		}
		if attempt >= maxAttempts-1 {
			return zero, retries, reason, err
		}
		retries++
		delay := time.Duration(float64(retryCfg.MinDelayMs)*math.Pow(retryCfg.BackoffFactor, float64(attempt))) * time.Millisecond
		select {
		case <-ctx.Done():
			return zero, retries, "canceled", ctx.Err()
		case <-time.After(delay):
		}
	}
	return zero, retries, reason, fmt.Errorf("review retry exhausted")
}

func shouldRetryReviewError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if domain.IsPromptTooLongError(err.Error()) ||
		strings.Contains(msg, "status 401") ||
		strings.Contains(msg, "status 403") ||
		strings.Contains(msg, "unauthorized") ||
		strings.Contains(msg, "authentication") ||
		strings.Contains(msg, "token expired") {
		return false
	}
	if strings.Contains(msg, "http request:") || strings.Contains(msg, "connection reset") || strings.Contains(msg, "timeout") || strings.Contains(msg, "temporary") {
		return true
	}
	for _, code := range []string{"status 408", "status 409", "status 429", "status 500", "status 502", "status 503", "status 504"} {
		if strings.Contains(msg, code) {
			return true
		}
	}
	return false
}

func classifyReviewErrorReason(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.Canceled), strings.Contains(msg, "context canceled"), strings.Contains(msg, "context cancelled"):
		return "canceled"
	case strings.Contains(msg, "status 429"), strings.Contains(msg, "rate limit"), strings.Contains(msg, "rate limited"):
		return "rate_limit"
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return "timeout"
	case strings.Contains(msg, "connection reset"), strings.Contains(msg, "broken pipe"), strings.Contains(msg, "connection refused"), strings.Contains(msg, "http request:"):
		return "connection"
	case strings.Contains(msg, "status 503"), strings.Contains(msg, "overloaded"):
		return "overloaded"
	case strings.Contains(msg, "status 500"), strings.Contains(msg, "status 502"), strings.Contains(msg, "status 504"):
		return "server_error"
	case strings.Contains(msg, "status 401"), strings.Contains(msg, "status 403"), strings.Contains(msg, "unauthorized"), strings.Contains(msg, "authentication"), strings.Contains(msg, "token expired"):
		return "auth"
	case domain.IsPromptTooLongError(err.Error()):
		return "prompt_too_long"
	case strings.Contains(msg, "decode ai analysis response"), strings.Contains(msg, "decode sql dialect response"):
		return "decode_error"
	default:
		return "other"
	}
}
