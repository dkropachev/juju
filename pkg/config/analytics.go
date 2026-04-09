package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	AnalyticsKindAnalyzeFile       = "analyze_file"
	AnalyticsKindAnalyzeModule     = "analyze_module"
	AnalyticsKindAnalyzeSymbol     = "analyze_symbol"
	AnalyticsKindPackContext       = "pack_context"
	AnalyticsKindVerifyPatch       = "verify_patch"
	AnalyticsKindReviewWorkspace   = "review_workspace"
	AnalyticsKindReviewPaths       = "review_paths"
	AnalyticsKindReviewPatch       = "review_patch"
	AnalyticsKindReviewDiagnostics = "review_diagnostics"
)

var analyticsKindAliases = map[string]string{
	"analyze-file":       AnalyticsKindAnalyzeFile,
	"analyze_file":       AnalyticsKindAnalyzeFile,
	"analyze-module":     AnalyticsKindAnalyzeModule,
	"analyze_module":     AnalyticsKindAnalyzeModule,
	"analyze-symbol":     AnalyticsKindAnalyzeSymbol,
	"analyze_symbol":     AnalyticsKindAnalyzeSymbol,
	"pack-context":       AnalyticsKindPackContext,
	"pack_context":       AnalyticsKindPackContext,
	"verify-patch":       AnalyticsKindVerifyPatch,
	"verify_patch":       AnalyticsKindVerifyPatch,
	"review-workspace":   AnalyticsKindReviewWorkspace,
	"review_workspace":   AnalyticsKindReviewWorkspace,
	"review-paths":       AnalyticsKindReviewPaths,
	"review_paths":       AnalyticsKindReviewPaths,
	"review-patch":       AnalyticsKindReviewPatch,
	"review_patch":       AnalyticsKindReviewPatch,
	"review-diagnostics": AnalyticsKindReviewDiagnostics,
	"review_diagnostics": AnalyticsKindReviewDiagnostics,
}

type RepoReviewConfig struct {
	Analysis struct {
		BundleFiles           *bool `toml:"bundle_files"`
		MaxPromptChars        int   `toml:"max_prompt_chars"`
		MaxPromptTokens       int   `toml:"max_prompt_tokens"`
		MaxFileContextChars   int   `toml:"max_file_context_chars"`
		MaxDialectPromptChars int   `toml:"max_dialect_prompt_chars"`
		WorkspaceAI           *bool `toml:"workspace_ai"`
	} `toml:"analysis"`
	Model struct {
		ReviewModelID string `toml:"review_model_id"`
	} `toml:"model"`
	Analytics AnalyticsConfig `toml:"analytics"`
}

type ResolvedAnalyticsTarget struct {
	AccountID     string            `json:"account_id,omitempty"`
	ProviderID    string            `json:"provider_id"`
	ModelID       string            `json:"model_id"`
	APIKey        string            `json:"-"`
	BaseURL       string            `json:"base_url,omitempty"`
	CustomHeaders map[string]string `json:"custom_headers,omitempty"`
}

func NormalizeAnalyticsKind(kind string) string {
	kind = strings.TrimSpace(strings.ToLower(kind))
	if resolved, ok := analyticsKindAliases[kind]; ok {
		return resolved
	}
	kind = strings.ReplaceAll(kind, "-", "_")
	return kind
}

func AnalyticsKinds() []string {
	keys := make([]string, 0, len(analyticsKindAliases))
	seen := map[string]struct{}{}
	for _, kind := range analyticsKindAliases {
		if _, ok := seen[kind]; ok {
			continue
		}
		seen[kind] = struct{}{}
		keys = append(keys, kind)
	}
	sort.Strings(keys)
	return keys
}

func LoadRepoReviewConfig(repoPath string) (*RepoReviewConfig, error) {
	path, err := repoReviewConfigPath(repoPath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var cfg RepoReviewConfig
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func SaveRepoReviewConfig(repoPath string, cfg *RepoReviewConfig) error {
	if cfg == nil {
		return fmt.Errorf("repo review config is required")
	}
	path, err := repoReviewConfigPath(repoPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	if err := toml.NewEncoder(&b).Encode(cfg); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func ResolveAnalyticsTarget(repoPath, kind, explicitProviderID, explicitModelID, explicitAPIKey, explicitBaseURL string) (ResolvedAnalyticsTarget, error) {
	return ResolveUsableAnalyticsTarget(repoPath, kind, explicitProviderID, explicitModelID, explicitAPIKey, explicitBaseURL, ResolveTargetOptions{})
}

func ResolveUsableAnalyticsTarget(repoPath, kind, explicitProviderID, explicitModelID, explicitAPIKey, explicitBaseURL string, opts ResolveTargetOptions) (ResolvedAnalyticsTarget, error) {
	kind = NormalizeAnalyticsKind(kind)
	if strings.TrimSpace(explicitProviderID) == "" {
		purpose := PurposeForAnalyticsKind(kind)
		if purpose != "" {
			target, err := ResolveUsablePurposeTarget(purpose, "", explicitModelID, explicitAPIKey, explicitBaseURL, opts)
			if err == nil {
				return ResolvedAnalyticsTarget{
					AccountID:     target.AccountID,
					ProviderID:    target.ProviderID,
					ModelID:       target.ModelID,
					APIKey:        target.APIKey,
					BaseURL:       target.BaseURL,
					CustomHeaders: target.CustomHeaders,
				}, nil
			}
		}
	}
	providerID := strings.TrimSpace(explicitProviderID)
	modelID := strings.TrimSpace(explicitModelID)

	if providerID == "" {
		providerID = "openai"
	}
	if modelID == "" {
		modelID = "gpt-4o"
	}
	if savedCfg, err := LoadConfig(); err == nil && savedCfg != nil {
		if _, ok := savedCfg.Account(providerID); ok {
			accountTarget, err := ResolveUsableAccountTarget(providerID, modelID, explicitAPIKey, explicitBaseURL, opts)
			if err != nil {
				return ResolvedAnalyticsTarget{}, err
			}
			return ResolvedAnalyticsTarget{
				AccountID:     accountTarget.AccountID,
				ProviderID:    accountTarget.ProviderID,
				ModelID:       accountTarget.ModelID,
				APIKey:        accountTarget.APIKey,
				BaseURL:       accountTarget.BaseURL,
				CustomHeaders: accountTarget.CustomHeaders,
			}, nil
		}
	}
	if providerID != "" && FindProviderByID(providerID) == nil {
		return ResolvedAnalyticsTarget{}, fmt.Errorf("unknown provider %q", providerID)
	}
	apiKey := strings.TrimSpace(explicitAPIKey)
	if apiKey == "" {
		apiKey = ResolveAPIKey(providerID)
	}
	baseURL := strings.TrimSpace(explicitBaseURL)
	if baseURL == "" {
		baseURL = ResolveBaseURL(providerID)
	}
	return ResolvedAnalyticsTarget{
		AccountID:     providerID,
		ProviderID:    providerID,
		ModelID:       modelID,
		APIKey:        apiKey,
		BaseURL:       baseURL,
		CustomHeaders: ResolveCustomHeaders(providerID),
	}, nil
}

func PurposeForAnalyticsKind(kind string) string {
	switch NormalizeAnalyticsKind(kind) {
	case AnalyticsKindAnalyzeFile, AnalyticsKindAnalyzeModule, AnalyticsKindAnalyzeSymbol, AnalyticsKindPackContext, AnalyticsKindVerifyPatch:
		return PurposeAnalyticsFast
	case AnalyticsKindReviewWorkspace, AnalyticsKindReviewPaths, AnalyticsKindReviewPatch, AnalyticsKindReviewDiagnostics:
		return PurposeReviewAI
	default:
		return PurposeAnalyticsFast
	}
}

func ResolveAnalyticsJudgeTarget(repoPath, explicitProviderID, explicitModelID string) (ResolvedAnalyticsTarget, error) {
	return ResolveUsableAnalyticsJudgeTarget(repoPath, explicitProviderID, explicitModelID, ResolveTargetOptions{})
}

func ResolveUsableAnalyticsJudgeTarget(repoPath, explicitProviderID, explicitModelID string, opts ResolveTargetOptions) (ResolvedAnalyticsTarget, error) {
	if strings.TrimSpace(explicitProviderID) == "" {
		target, err := ResolveUsablePurposeTarget(PurposeEvalJudge, "", explicitModelID, "", "", opts)
		if err == nil {
			return ResolvedAnalyticsTarget{
				AccountID:     target.AccountID,
				ProviderID:    target.ProviderID,
				ModelID:       target.ModelID,
				APIKey:        target.APIKey,
				BaseURL:       target.BaseURL,
				CustomHeaders: target.CustomHeaders,
			}, nil
		}
	}
	providerID := strings.TrimSpace(explicitProviderID)
	modelID := strings.TrimSpace(explicitModelID)
	if providerID == "" {
		providerID = "openai"
	}
	if modelID == "" {
		if providerID == "openai" {
			modelID = "gpt-5.4"
		}
	}
	return ResolveUsableAnalyticsTarget(repoPath, "", providerID, modelID, "", "", opts)
}

func repoReviewConfigPath(repoPath string) (string, error) {
	if strings.TrimSpace(repoPath) == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		repoPath = cwd
	}
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(abs, ".juju", "review.toml"), nil
}

func overrideField(overrides map[string]ModelConfig, kind string, provider bool) string {
	if len(overrides) == 0 {
		return ""
	}
	cfg, ok := overrides[kind]
	if !ok {
		return ""
	}
	if provider {
		return cfg.ProviderID
	}
	return cfg.ModelID
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}
