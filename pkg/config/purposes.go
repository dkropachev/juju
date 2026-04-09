package config

import (
	"fmt"
	"sort"
	"strings"
)

const (
	PurposeChatDefault   = "chat.default"
	PurposeAnalyticsFast = "analytics.fast"
	PurposeAnalyticsDeep = "analytics.deep"
	PurposeReviewAI      = "review.ai"
	PurposeEvalJudge     = "eval.judge"
)

type ResolvedPurposeTarget struct {
	Purpose       string            `json:"purpose"`
	AccountID     string            `json:"account_id,omitempty"`
	ProviderID    string            `json:"provider_id"`
	ModelID       string            `json:"model_id"`
	APIKey        string            `json:"-"`
	BaseURL       string            `json:"base_url,omitempty"`
	CustomHeaders map[string]string `json:"custom_headers,omitempty"`
}

type ResolveTargetOptions struct {
	ForceRefresh bool
}

func SupportedPurposes() []string {
	return []string{
		PurposeChatDefault,
		PurposeAnalyticsFast,
		PurposeAnalyticsDeep,
		PurposeReviewAI,
		PurposeEvalJudge,
	}
}

func ComparablePurposes() []string {
	return []string{
		PurposeAnalyticsFast,
		PurposeAnalyticsDeep,
		PurposeReviewAI,
		PurposeEvalJudge,
	}
}

func NormalizePurpose(purpose string) string {
	return strings.TrimSpace(strings.ToLower(purpose))
}

func (cfg *Config) ensureMaps() {
	if cfg.Accounts == nil {
		cfg.Accounts = map[string]ProviderAccount{}
	}
	if cfg.Purposes == nil {
		cfg.Purposes = map[string]PurposeBinding{}
	}
}

func (cfg *Config) MigrateLegacyDefaults() {
	if cfg == nil {
		return
	}
	cfg.ensureMaps()
}

func (cfg *Config) Account(accountID string) (ProviderAccount, bool) {
	if cfg == nil {
		return ProviderAccount{}, false
	}
	cfg.MigrateLegacyDefaults()
	accountID = strings.TrimSpace(accountID)
	acc, ok := cfg.Accounts[accountID]
	return acc, ok
}

func (cfg *Config) ListAccounts() []string {
	if cfg == nil {
		return nil
	}
	cfg.MigrateLegacyDefaults()
	out := make([]string, 0, len(cfg.Accounts))
	for key := range cfg.Accounts {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func (cfg *Config) UpsertAccount(accountID, providerID, baseURL string) {
	if cfg == nil {
		return
	}
	cfg.ensureMaps()
	accountID = strings.TrimSpace(accountID)
	providerID = strings.TrimSpace(providerID)
	if accountID == "" || providerID == "" {
		return
	}
	if baseURL == "" {
		baseURL = ResolveBaseURL(providerID)
	}
	cfg.Accounts[accountID] = ProviderAccount{ProviderID: providerID, BaseURL: baseURL}
}

func (cfg *Config) SetPurposeBinding(purpose, accountID, modelID string) {
	if cfg == nil {
		return
	}
	cfg.ensureMaps()
	purpose = NormalizePurpose(purpose)
	if purpose == "" || strings.TrimSpace(accountID) == "" || strings.TrimSpace(modelID) == "" {
		return
	}
	cfg.Purposes[purpose] = PurposeBinding{
		AccountID: strings.TrimSpace(accountID),
		ModelID:   strings.TrimSpace(modelID),
	}
}

func (cfg *Config) UnsetPurposeBinding(purpose string) {
	if cfg == nil || cfg.Purposes == nil {
		return
	}
	delete(cfg.Purposes, NormalizePurpose(purpose))
}

func ResolvePurposeTarget(purpose, explicitAccountID, explicitModelID, explicitAPIKey, explicitBaseURL string) (ResolvedPurposeTarget, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return ResolvedPurposeTarget{}, err
	}
	if cfg == nil {
		cfg = &Config{}
	}
	cfg.MigrateLegacyDefaults()
	purpose = NormalizePurpose(purpose)
	binding := cfg.Purposes[purpose]
	accountID := firstNonEmpty(explicitAccountID, binding.AccountID)
	modelID := firstNonEmpty(explicitModelID, binding.ModelID)
	if accountID == "" {
		accounts := cfg.ListAccounts()
		if len(accounts) == 1 {
			accountID = accounts[0]
		}
	}
	if accountID == "" {
		return ResolvedPurposeTarget{}, fmt.Errorf("no account configured for purpose %q", purpose)
	}
	account, ok := cfg.Account(accountID)
	if !ok {
		return ResolvedPurposeTarget{}, fmt.Errorf("account %q is not configured", accountID)
	}
	if modelID == "" {
		return ResolvedPurposeTarget{}, fmt.Errorf("no model configured for purpose %q", purpose)
	}
	apiKey := strings.TrimSpace(explicitAPIKey)
	if apiKey == "" {
		apiKey = ResolveAccountAPIKey(accountID)
		if apiKey == "" {
			apiKey = ResolveAPIKey(account.ProviderID)
		}
	}
	baseURL := strings.TrimSpace(explicitBaseURL)
	if baseURL == "" {
		baseURL = account.BaseURL
		if baseURL == "" {
			baseURL = ResolveBaseURL(account.ProviderID)
		}
	}
	headers := ResolveAccountCustomHeaders(accountID)
	if len(headers) == 0 {
		headers = ResolveCustomHeaders(account.ProviderID)
	}
	return ResolvedPurposeTarget{
		Purpose:       purpose,
		AccountID:     accountID,
		ProviderID:    account.ProviderID,
		ModelID:       modelID,
		APIKey:        apiKey,
		BaseURL:       baseURL,
		CustomHeaders: headers,
	}, nil
}

func ResolveUsableAccountTarget(accountID, modelID, explicitAPIKey, explicitBaseURL string, opts ResolveTargetOptions) (ResolvedPurposeTarget, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return ResolvedPurposeTarget{}, err
	}
	if cfg == nil {
		cfg = &Config{}
	}
	cfg.MigrateLegacyDefaults()
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		accounts := cfg.ListAccounts()
		if len(accounts) == 1 {
			accountID = accounts[0]
		}
	}
	if accountID == "" {
		return ResolvedPurposeTarget{}, fmt.Errorf("no account configured")
	}
	account, ok := cfg.Account(accountID)
	if !ok {
		return ResolvedPurposeTarget{}, fmt.Errorf("account %q is not configured", accountID)
	}
	modelID = strings.TrimSpace(modelID)

	apiKey := strings.TrimSpace(explicitAPIKey)
	headers := ResolveAccountCustomHeaders(accountID)
	if len(headers) == 0 {
		headers = ResolveCustomHeaders(account.ProviderID)
	}
	if apiKey == "" {
		apiKey = ResolveAccountAPIKey(accountID)
		if account.ProviderID == "github_copilot" {
			if cred, _, err := RefreshGitHubCopilotCredentialForAccountIfNeeded(accountID, opts.ForceRefresh); err == nil && cred != nil {
				if cred.CopilotOAuth != nil && cred.CopilotOAuth.APIKey != "" {
					apiKey = cred.CopilotOAuth.APIKey
				} else {
					apiKey = cred.APIKey
				}
				if len(cred.CustomHeaders) > 0 {
					headers = cred.CustomHeaders
				} else if cred.CopilotOAuth != nil && len(cred.CopilotOAuth.Config.CustomHeaders) > 0 {
					headers = cred.CopilotOAuth.Config.CustomHeaders
				}
			} else if err != nil && opts.ForceRefresh {
				return ResolvedPurposeTarget{}, err
			}
		}
		if apiKey == "" {
			apiKey = ResolveAPIKey(account.ProviderID)
		}
	}
	baseURL := strings.TrimSpace(explicitBaseURL)
	if baseURL == "" {
		baseURL = account.BaseURL
		if baseURL == "" {
			baseURL = ResolveBaseURL(account.ProviderID)
		}
	}
	return ResolvedPurposeTarget{
		AccountID:     accountID,
		ProviderID:    account.ProviderID,
		ModelID:       modelID,
		APIKey:        apiKey,
		BaseURL:       baseURL,
		CustomHeaders: headers,
	}, nil
}

func ResolveUsablePurposeTarget(purpose, explicitAccountID, explicitModelID, explicitAPIKey, explicitBaseURL string, opts ResolveTargetOptions) (ResolvedPurposeTarget, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return ResolvedPurposeTarget{}, err
	}
	if cfg == nil {
		cfg = &Config{}
	}
	cfg.MigrateLegacyDefaults()
	purpose = NormalizePurpose(purpose)
	binding := cfg.Purposes[purpose]
	accountID := firstNonEmpty(explicitAccountID, binding.AccountID)
	modelID := firstNonEmpty(explicitModelID, binding.ModelID)
	if strings.TrimSpace(modelID) == "" {
		return ResolvedPurposeTarget{}, fmt.Errorf("no model configured for purpose %q", purpose)
	}
	target, err := ResolveUsableAccountTarget(accountID, modelID, explicitAPIKey, explicitBaseURL, opts)
	if err != nil {
		return ResolvedPurposeTarget{}, err
	}
	target.Purpose = purpose
	return target, nil
}
