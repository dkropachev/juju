package config

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// JujuDir returns the path to juju's config directory (~/.juju).
func JujuDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".juju")
}

// Config represents the saved configuration.
type Config struct {
	Accounts  map[string]ProviderAccount `json:"accounts,omitempty"`
	Purposes  map[string]PurposeBinding  `json:"purposes,omitempty"`
	ToolProxy ToolProxyConfig            `json:"tool_proxy,omitempty"`
}

type ToolProxyConfig struct {
	RAG ToolProxyRAGConfig `json:"rag,omitempty"`
}

type ToolProxyRAGConfig struct {
	Enabled           *bool  `json:"enabled,omitempty"`
	TopK              int    `json:"top_k,omitempty"`
	ModelID           string `json:"model_id,omitempty"`
	ModelRepo         string `json:"model_repo,omitempty"`
	CacheDir          string `json:"cache_dir,omitempty"`
	NodeBinary        string `json:"node_binary,omitempty"`
	NPMBinary         string `json:"npm_binary,omitempty"`
	BackendPreference string `json:"backend_preference,omitempty"`
}

type ResolvedToolProxyRAGConfig struct {
	Enabled           bool   `json:"enabled"`
	TopK              int    `json:"top_k"`
	ModelID           string `json:"model_id"`
	ModelRepo         string `json:"model_repo"`
	CacheDir          string `json:"cache_dir,omitempty"`
	NodeBinary        string `json:"node_binary,omitempty"`
	NPMBinary         string `json:"npm_binary,omitempty"`
	BackendPreference string `json:"backend_preference"`
}

// ModelConfig stores provider and model selection.
type ModelConfig struct {
	ProviderID string `json:"provider_id" toml:"provider_id"`
	ModelID    string `json:"model_id" toml:"model_id"`
}

// AnalyticsConfig stores provider/model selection for analytics flows.
type AnalyticsConfig struct {
	ProviderID string                 `json:"provider_id,omitempty" toml:"provider_id"`
	ModelID    string                 `json:"model_id,omitempty" toml:"model_id"`
	Overrides  map[string]ModelConfig `json:"overrides,omitempty" toml:"overrides"`
	Judge      ModelConfig            `json:"judge,omitempty" toml:"judge"`
}

type ProviderAccount struct {
	ProviderID string `json:"provider_id" toml:"provider_id"`
	BaseURL    string `json:"base_url,omitempty" toml:"base_url"`
}

type PurposeBinding struct {
	AccountID string `json:"account_id" toml:"account_id"`
	ModelID   string `json:"model_id" toml:"model_id"`
}

// Credential stores authentication details for a provider.
type Credential struct {
	ID            string            `json:"id"`
	ProviderID    string            `json:"provider_id,omitempty"`
	APIKey        string            `json:"api_key,omitempty"`
	URLParams     map[string]string `json:"url_params,omitempty"`
	CustomHeaders map[string]string `json:"custom_headers,omitempty"`
	CopilotOAuth  *CopilotOAuth     `json:"copilot_oauth,omitempty"`
}

type CopilotOAuth struct {
	APIKey          string                 `json:"api_key,omitempty"`
	APIKeyExpiresAt int64                  `json:"api_key_expires_at,omitempty"`
	RefreshIn       int                    `json:"refresh_in,omitempty"`
	TrackingID      string                 `json:"tracking_id,omitempty"`
	Tokens          CopilotOAuthTokens     `json:"tokens"`
	Config          CopilotOAuthConfig     `json:"config"`
	Raw             map[string]interface{} `json:"raw,omitempty"`
}

type CopilotOAuthTokens struct {
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresAt    string `json:"expires_at,omitempty"`
}

type CopilotOAuthConfig struct {
	AuthURL         string            `json:"auth_url,omitempty"`
	TokenURL        string            `json:"token_url,omitempty"`
	TokenRefreshURL string            `json:"token_refresh_url,omitempty"`
	ClientID        string            `json:"client_id,omitempty"`
	Scopes          []string          `json:"scopes,omitempty"`
	UsePKCE         bool              `json:"use_pkce,omitempty"`
	CustomHeaders   map[string]string `json:"custom_headers,omitempty"`
}

type copilotDeviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type copilotAccessTokenResponse struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	Interval         int    `json:"interval"`
}

type copilotRefreshResponse struct {
	Token      string                 `json:"token"`
	ExpiresAt  int64                  `json:"expires_at"`
	RefreshIn  int                    `json:"refresh_in"`
	TrackingID string                 `json:"tracking_id"`
	Raw        map[string]interface{} `json:"-"`
}

// JujuOrigCredential represents the legacy visible-dir credential format
// used by older compatible CLIs.
type JujuOrigCredential struct {
	ID          string                 `json:"id"`
	AuthDetails map[string]interface{} `json:"auth_details"`
	URLParams   map[string]string      `json:"url_params,omitempty"`
}

// ExtractAPIKey extracts the API key from juju's complex auth_details structure.
func (c *JujuOrigCredential) ExtractAPIKey() string {
	// Try simple ApiKey first
	if key, ok := c.AuthDetails["ApiKey"]; ok {
		if s, ok := key.(string); ok {
			return s
		}
	}

	// Try o_auth_with_api_key (GitHub Copilot style)
	if oauth, ok := c.AuthDetails["o_auth_with_api_key"]; ok {
		if m, ok := oauth.(map[string]interface{}); ok {
			if apiKey, ok := m["api_key"]; ok {
				if s, ok := apiKey.(string); ok {
					return s
				}
			}
		}
	}

	return ""
}

// ExtractCustomHeaders extracts custom headers from juju's OAuth config.
func (c *JujuOrigCredential) ExtractCustomHeaders() map[string]string {
	headers := make(map[string]string)

	// Check o_auth_with_api_key -> config -> custom_headers
	if oauth, ok := c.AuthDetails["o_auth_with_api_key"]; ok {
		if m, ok := oauth.(map[string]interface{}); ok {
			if cfg, ok := m["config"]; ok {
				if cfgMap, ok := cfg.(map[string]interface{}); ok {
					if ch, ok := cfgMap["custom_headers"]; ok {
						if chMap, ok := ch.(map[string]interface{}); ok {
							for k, v := range chMap {
								if s, ok := v.(string); ok {
									headers[k] = s
								}
							}
						}
					}
				}
			}
		}
	}

	return headers
}

func (c *JujuOrigCredential) ExtractCopilotOAuth() *CopilotOAuth {
	oauth, ok := c.AuthDetails["o_auth_with_api_key"]
	if !ok {
		return nil
	}
	m, ok := oauth.(map[string]interface{})
	if !ok {
		return nil
	}

	auth := &CopilotOAuth{
		Config: defaultCopilotOAuthConfig,
		Raw:    make(map[string]interface{}),
	}

	if apiKey, ok := m["api_key"].(string); ok {
		auth.APIKey = apiKey
	}
	if tokens, ok := m["tokens"].(map[string]interface{}); ok {
		if v, ok := tokens["access_token"].(string); ok {
			auth.Tokens.AccessToken = v
		}
		if v, ok := tokens["refresh_token"].(string); ok {
			auth.Tokens.RefreshToken = v
		}
		if v, ok := tokens["expires_at"].(string); ok {
			auth.Tokens.ExpiresAt = v
		}
	}
	if cfg, ok := m["config"].(map[string]interface{}); ok {
		if v, ok := cfg["auth_url"].(string); ok {
			auth.Config.AuthURL = v
		}
		if v, ok := cfg["token_url"].(string); ok {
			auth.Config.TokenURL = v
		}
		if v, ok := cfg["token_refresh_url"].(string); ok {
			auth.Config.TokenRefreshURL = v
		}
		if v, ok := cfg["client_id"].(string); ok {
			auth.Config.ClientID = v
		}
		if v, ok := cfg["use_pkce"].(bool); ok {
			auth.Config.UsePKCE = v
		}
		if scopes, ok := cfg["scopes"].([]interface{}); ok {
			auth.Config.Scopes = nil
			for _, scope := range scopes {
				if s, ok := scope.(string); ok {
					auth.Config.Scopes = append(auth.Config.Scopes, s)
				}
			}
		}
		if ch, ok := cfg["custom_headers"].(map[string]interface{}); ok {
			auth.Config.CustomHeaders = make(map[string]string)
			for k, v := range ch {
				if s, ok := v.(string); ok {
					auth.Config.CustomHeaders[k] = s
				}
			}
		}
	}

	if auth.APIKey == "" && auth.Tokens.AccessToken == "" {
		return nil
	}
	return auth
}

// jujuOrigTOMLConfig represents the legacy visible-dir TOML config format.
type jujuOrigTOMLConfig struct {
	Session struct {
		ProviderID string `toml:"provider_id"`
		ModelID    string `toml:"model_id"`
	} `toml:"session"`
}

type legacyVisibleDirSource struct {
	dir        string
	configName string
}

func legacyVisibleDirSources() []legacyVisibleDirSource {
	home, _ := os.UserHomeDir()
	return []legacyVisibleDirSource{
		{dir: filepath.Join(home, legacyCompatDirName()), configName: legacyCompatConfigName()},
		{dir: filepath.Join(home, "juju"), configName: ".juju.toml"},
	}
}

func legacyCompatDirName() string {
	return string([]byte{'f', 'o', 'r', 'g', 'e'})
}

func legacyCompatConfigName() string {
	return "." + legacyCompatDirName() + ".toml"
}

// ProviderDef defines a known LLM provider.
type ProviderDef struct {
	ID           string
	Name         string
	APIKeyEnvVar string
	BaseURL      string     // Chat completions endpoint
	ModelsURL    string     // Models list endpoint (empty for hardcoded)
	ResponseType string     // "openai" or "anthropic"
	Models       []ModelDef // Hardcoded models (if ModelsURL is empty)
	URLParamVars []string   // Additional URL template params
}

// ModelDef defines a known model.
type ModelDef struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	ContextLength int    `json:"context_length"`
	ToolSupported bool   `json:"tools_supported"`
}

var modelsHTTPClient = &http.Client{Timeout: 15 * time.Second}
var authHTTPClient = &http.Client{Timeout: 30 * time.Second}
var defaultCopilotOAuthConfig = CopilotOAuthConfig{
	AuthURL:         "https://github.com/login/device/code",
	TokenURL:        "https://github.com/login/oauth/access_token",
	TokenRefreshURL: "https://api.github.com/copilot_internal/v2/token",
	ClientID:        "Iv1.b507a08c87ecfe98",
	Scopes:          []string{"read:user"},
	UsePKCE:         false,
	CustomHeaders: map[string]string{
		"User-Agent":            "GitHubCopilotChat/0.26.7",
		"Accept":                "application/json",
		"editor-plugin-version": "copilot-chat/0.26.7",
		"editor-version":        "vscode/1.99.3",
	},
}
var builtinProviders = []ProviderDef{
	{
		ID:           "openai",
		Name:         "OpenAI",
		APIKeyEnvVar: "OPENAI_API_KEY",
		BaseURL:      "https://api.openai.com/v1",
		ResponseType: "openai",
		Models: []ModelDef{
			{ID: "gpt-5.4-pro-2026-03-05", Name: "GPT 5.4 Pro", ContextLength: 1000000, ToolSupported: true},
			{ID: "gpt-5.4-2026-03-05", Name: "GPT 5.4", ContextLength: 1000000, ToolSupported: true},
			{ID: "gpt-5.4-mini", Name: "GPT-5.4 Mini", ContextLength: 400000, ToolSupported: true},
			{ID: "gpt-5.3-codex", Name: "GPT-5.3 Codex", ContextLength: 400000, ToolSupported: true},
			{ID: "gpt-5.2-pro", Name: "GPT-5.2 Pro", ContextLength: 200000, ToolSupported: true},
			{ID: "gpt-5.2", Name: "GPT-5.2", ContextLength: 200000, ToolSupported: true},
			{ID: "gpt-5.1", Name: "GPT-5.1", ContextLength: 200000, ToolSupported: true},
			{ID: "gpt-5", Name: "GPT-5", ContextLength: 200000, ToolSupported: true},
			{ID: "gpt-5-mini", Name: "GPT-5 Mini", ContextLength: 200000, ToolSupported: true},
			{ID: "o4-mini", Name: "O4 Mini", ContextLength: 200000, ToolSupported: true},
			{ID: "o3", Name: "O3", ContextLength: 200000, ToolSupported: true},
			{ID: "o3-mini", Name: "O3 Mini", ContextLength: 200000, ToolSupported: true},
			{ID: "o1", Name: "O1", ContextLength: 200000, ToolSupported: true},
			{ID: "gpt-4.1", Name: "GPT-4.1", ContextLength: 128000, ToolSupported: true},
			{ID: "gpt-4.1-mini", Name: "GPT-4.1 Mini", ContextLength: 128000, ToolSupported: true},
			{ID: "gpt-4.1-nano", Name: "GPT-4.1 Nano", ContextLength: 128000, ToolSupported: true},
			{ID: "gpt-4o", Name: "GPT-4o", ContextLength: 128000, ToolSupported: true},
			{ID: "gpt-4o-mini", Name: "GPT-4o Mini", ContextLength: 128000, ToolSupported: true},
			{ID: "gpt-4-turbo", Name: "GPT-4 Turbo", ContextLength: 128000, ToolSupported: true},
		},
	},
	{
		ID:           "anthropic",
		Name:         "Anthropic",
		APIKeyEnvVar: "ANTHROPIC_API_KEY",
		BaseURL:      "https://api.anthropic.com/v1",
		ResponseType: "anthropic",
		ModelsURL:    "https://api.anthropic.com/v1/models",
		Models: []ModelDef{
			{ID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6", ContextLength: 1000000, ToolSupported: true},
			{ID: "claude-opus-4-6", Name: "Claude Opus 4.6", ContextLength: 1000000, ToolSupported: true},
			{ID: "claude-sonnet-4-5-20250929", Name: "Claude Sonnet 4.5", ContextLength: 200000, ToolSupported: true},
			{ID: "claude-opus-4-5-20251101", Name: "Claude Opus 4.5", ContextLength: 200000, ToolSupported: true},
			{ID: "claude-opus-4-1-20250805", Name: "Claude Opus 4.1", ContextLength: 200000, ToolSupported: true},
			{ID: "claude-opus-4-20250514", Name: "Claude Opus 4", ContextLength: 200000, ToolSupported: true},
			{ID: "claude-sonnet-4-20250514", Name: "Claude Sonnet 4", ContextLength: 200000, ToolSupported: true},
			{ID: "claude-haiku-4-5-20251001", Name: "Claude Haiku 4.5", ContextLength: 200000, ToolSupported: true},
			{ID: "claude-3-7-sonnet-20250219", Name: "Claude Sonnet 3.7", ContextLength: 200000, ToolSupported: true},
			{ID: "claude-3-5-haiku-20241022", Name: "Claude Haiku 3.5", ContextLength: 200000, ToolSupported: true},
		},
	},
	{
		ID:           "deepseek",
		Name:         "DeepSeek",
		APIKeyEnvVar: "DEEPSEEK_API_KEY",
		BaseURL:      "https://api.deepseek.com",
		ResponseType: "openai",
		ModelsURL:    "https://api.deepseek.com/models",
	},
	{
		ID:           "github_copilot",
		Name:         "GitHub Copilot",
		APIKeyEnvVar: "GITHUB_COPILOT_API_KEY",
		BaseURL:      "https://api.githubcopilot.com",
		ResponseType: "openai",
		ModelsURL:    "https://api.githubcopilot.com/models",
	},
	{
		ID:           "open_router",
		Name:         "OpenRouter",
		APIKeyEnvVar: "OPENROUTER_API_KEY",
		BaseURL:      "https://openrouter.ai/api/v1",
		ResponseType: "openai",
		ModelsURL:    "https://openrouter.ai/api/v1/models",
	},
	{
		ID:           "requesty",
		Name:         "Requesty",
		APIKeyEnvVar: "REQUESTY_API_KEY",
		BaseURL:      "https://router.requesty.ai/v1",
		ResponseType: "openai",
		ModelsURL:    "https://router.requesty.ai/v1/models",
	},
	{
		ID:           "xai",
		Name:         "xAI",
		APIKeyEnvVar: "XAI_API_KEY",
		BaseURL:      "https://api.x.ai/v1",
		ResponseType: "openai",
		ModelsURL:    "https://api.x.ai/v1/models",
	},
	{
		ID:           "openai_compatible",
		Name:         "OpenAI Compatible",
		APIKeyEnvVar: "OPENAI_API_KEY",
		BaseURL:      "",
		ResponseType: "openai",
		URLParamVars: []string{"OPENAI_URL"},
	},
	{
		ID:           "cerebras",
		Name:         "Cerebras",
		APIKeyEnvVar: "CEREBRAS_API_KEY",
		BaseURL:      "https://api.cerebras.ai/v1",
		ResponseType: "openai",
		ModelsURL:    "https://api.cerebras.ai/v1/models",
	},
	{
		ID:           "ollama",
		Name:         "Ollama (Local)",
		APIKeyEnvVar: "OLLAMA_API_KEY",
		BaseURL:      "http://localhost:11434/v1",
		ResponseType: "openai",
		URLParamVars: []string{"OLLAMA_URL", "OLLAMA_PORT"},
	},
	{
		ID:           "lm_studio",
		Name:         "LM Studio (Local)",
		APIKeyEnvVar: "LM_STUDIO_API_KEY",
		BaseURL:      "http://localhost:1234/v1",
		ResponseType: "openai",
		URLParamVars: []string{"LM_STUDIO_URL", "LM_STUDIO_PORT"},
	},
}

// GetBuiltinProviders returns the list of known providers.
// This is a subset of jujucode's provider.json focused on the most common ones.
func GetBuiltinProviders() []ProviderDef {
	providers := make([]ProviderDef, len(builtinProviders))
	copy(providers, builtinProviders)
	return providers
}

// FindProviderByID finds a provider by its ID.
func FindProviderByID(id string) *ProviderDef {
	for i := range builtinProviders {
		if builtinProviders[i].ID == id {
			return &builtinProviders[i]
		}
	}
	return nil
}

// LoadConfig loads the saved configuration from ~/.juju/.config.json.
func LoadConfig() (*Config, error) {
	path := filepath.Join(JujuDir(), ".config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	cfg.MigrateLegacyDefaults()
	return &cfg, nil
}

// LoadJujuOrigConfig loads config from the first legacy visible-dir source.
func LoadJujuOrigConfig() (*Config, error) {
	for _, src := range legacyVisibleDirSources() {
		path := filepath.Join(src.dir, src.configName)
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}

		var tomlCfg jujuOrigTOMLConfig
		if err := toml.Unmarshal(data, &tomlCfg); err != nil {
			return nil, err
		}

		if tomlCfg.Session.ProviderID == "" && tomlCfg.Session.ModelID == "" {
			continue
		}

		return &Config{
			Accounts: map[string]ProviderAccount{
				tomlCfg.Session.ProviderID: {
					ProviderID: tomlCfg.Session.ProviderID,
					BaseURL:    ResolveBaseURL(tomlCfg.Session.ProviderID),
				},
			},
			Purposes: map[string]PurposeBinding{
				PurposeChatDefault: {
					AccountID: tomlCfg.Session.ProviderID,
					ModelID:   tomlCfg.Session.ModelID,
				},
			},
		}, nil
	}
	return nil, nil
}

// LoadJujuOrigCredentials loads credentials from the first legacy visible-dir source.
func LoadJujuOrigCredentials() ([]JujuOrigCredential, error) {
	for _, src := range legacyVisibleDirSources() {
		path := filepath.Join(src.dir, ".credentials.json")
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}

		var creds []JujuOrigCredential
		if err := json.Unmarshal(data, &creds); err != nil {
			return nil, err
		}
		if len(creds) == 0 {
			continue
		}
		return creds, nil
	}
	return nil, nil
}

// GetJujuOrigCredential returns the juju credential for a specific provider.
func GetJujuOrigCredential(providerID string) *JujuOrigCredential {
	creds, err := LoadJujuOrigCredentials()
	if err != nil || creds == nil {
		return nil
	}
	for _, c := range creds {
		if c.ID == providerID {
			return &c
		}
	}
	return nil
}

// SaveConfig saves the configuration to ~/.juju/.config.json.
func SaveConfig(cfg *Config) error {
	dir := JujuDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if cfg != nil {
		cfg.MigrateLegacyDefaults()
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(dir, ".config.json")
	return os.WriteFile(path, data, 0o600)
}

// LoadCredentials loads saved credentials from ~/.juju/.credentials.json.
func LoadCredentials() ([]Credential, error) {
	path := filepath.Join(JujuDir(), ".credentials.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var creds []Credential
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, err
	}
	return creds, nil
}

// SaveCredentials saves credentials to ~/.juju/.credentials.json.
func SaveCredentials(creds []Credential) error {
	dir := JujuDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(dir, ".credentials.json")
	return os.WriteFile(path, data, 0o600)
}

// MigrateLegacyJujuState copies legacy visible-dir config/credentials from ~/juju
// into the active hidden config dir ~/.juju when needed.
func MigrateLegacyJujuState() {
	if _, err := LoadConfig(); err == nil {
		// Only migrate config if current config is absent.
		if cfg, _ := LoadConfig(); cfg == nil {
			if legacyCfg, _ := LoadJujuOrigConfig(); legacyCfg != nil {
				_ = SaveConfig(legacyCfg)
			}
		}
	}

	if creds, _ := LoadCredentials(); len(creds) == 0 {
		legacyCreds, err := LoadJujuOrigCredentials()
		if err == nil && len(legacyCreds) > 0 {
			migrated := make([]Credential, 0, len(legacyCreds))
			for _, c := range legacyCreds {
				cred := Credential{
					ID:            c.ID,
					APIKey:        c.ExtractAPIKey(),
					URLParams:     c.URLParams,
					CustomHeaders: c.ExtractCustomHeaders(),
				}
				if c.ID == "github_copilot" {
					if oauth := c.ExtractCopilotOAuth(); oauth != nil {
						cred.CopilotOAuth = oauth
						if oauth.APIKey != "" {
							cred.APIKey = oauth.APIKey
						}
						if len(oauth.Config.CustomHeaders) > 0 {
							cred.CustomHeaders = oauth.Config.CustomHeaders
						}
					}
				}
				migrated = append(migrated, cred)
			}
			_ = SaveCredentials(migrated)
		}
	}
}

// GetCredentialForProvider returns the saved API key for a provider.
func GetCredentialForProvider(providerID string) string {
	cred := GetCredentialRecordByProvider(providerID)
	if cred == nil {
		return ""
	}
	if cred.CopilotOAuth != nil && cred.CopilotOAuth.APIKey != "" {
		return cred.CopilotOAuth.APIKey
	}
	return cred.APIKey
}

// GetCredentialRecord returns the saved credential record for an account id.
func GetCredentialRecord(accountID string) *Credential {
	creds, err := LoadCredentials()
	if err != nil || creds == nil {
		return nil
	}

	for _, c := range creds {
		if c.ID == accountID {
			cred := c
			return &cred
		}
	}
	return nil
}

func GetCredentialRecordByProvider(providerID string) *Credential {
	creds, err := LoadCredentials()
	if err != nil || creds == nil {
		return nil
	}
	for _, c := range creds {
		credProviderID := c.ProviderID
		if credProviderID == "" {
			credProviderID = c.ID
		}
		if credProviderID == providerID {
			cred := c
			return &cred
		}
	}
	return nil
}

func ResolveAccountAPIKey(accountID string) string {
	cred := GetCredentialRecord(accountID)
	if cred == nil {
		return ""
	}
	if cred.CopilotOAuth != nil && cred.CopilotOAuth.APIKey != "" {
		return cred.CopilotOAuth.APIKey
	}
	return cred.APIKey
}

func ResolveAccountCustomHeaders(accountID string) map[string]string {
	if cred := GetCredentialRecord(accountID); cred != nil && cred.CopilotOAuth != nil && len(cred.CopilotOAuth.Config.CustomHeaders) > 0 {
		return cred.CopilotOAuth.Config.CustomHeaders
	}
	if cred := GetCredentialRecord(accountID); cred != nil && len(cred.CustomHeaders) > 0 {
		return cred.CustomHeaders
	}
	if cred := GetCredentialRecord(accountID); cred != nil {
		providerID := strings.TrimSpace(cred.ProviderID)
		if providerID == "github_copilot" {
			return defaultCopilotOAuthConfig.CustomHeaders
		}
	}
	return nil
}

// SetCredentialForProvider saves an API key for a provider.
func SetCredentialForProvider(providerID, apiKey string) error {
	return SetCredentialDetailsForProvider(providerID, apiKey, nil)
}

// SetCredentialDetailsForProvider saves an API key and optional custom headers for a provider.
func SetCredentialDetailsForProvider(providerID, apiKey string, headers map[string]string) error {
	return UpsertCredential(Credential{
		ID:            providerID,
		ProviderID:    providerID,
		APIKey:        apiKey,
		CustomHeaders: headers,
	})
}

// UpsertCredential creates or updates a credential record.
func UpsertCredential(newCred Credential) error {
	if strings.TrimSpace(newCred.ProviderID) == "" {
		newCred.ProviderID = newCred.ID
	}
	creds, err := LoadCredentials()
	if err != nil {
		creds = nil
	}

	// Update or add
	found := false
	for i, c := range creds {
		if c.ID == newCred.ID {
			creds[i] = newCred
			found = true
			break
		}
	}
	if !found {
		creds = append(creds, newCred)
	}

	return SaveCredentials(creds)
}

// MigrateEnvCredentials scans environment variables for known API keys
// and saves them to the credentials file (like jujucode's migrate_env_to_file).
func MigrateEnvCredentials() {
	creds, _ := LoadCredentials()
	if creds != nil && len(creds) > 0 {
		return // Already have credentials, don't override
	}

	var newCreds []Credential
	for _, p := range GetBuiltinProviders() {
		if p.APIKeyEnvVar == "" {
			continue
		}
		if key := os.Getenv(p.APIKeyEnvVar); key != "" {
			newCreds = append(newCreds, Credential{ID: p.ID, ProviderID: p.ID, APIKey: key})
		}
	}

	if len(newCreds) > 0 {
		_ = SaveCredentials(newCreds)
	}
}

// ResolveAPIKey resolves the API key for a given provider.
// Priority: env var > juju saved credentials > juju original credentials.
func ResolveAPIKey(providerID string) string {
	prov := FindProviderByID(providerID)
	if prov != nil && prov.APIKeyEnvVar != "" {
		if key := os.Getenv(prov.APIKeyEnvVar); key != "" {
			return key
		}
	}
	// Check juju credentials
	if key := GetCredentialForProvider(providerID); key != "" {
		return key
	}
	return ""
}

// ResolveCustomHeaders resolves any custom HTTP headers for a provider
// (e.g., GitHub Copilot's editor-version headers from OAuth config).
func ResolveCustomHeaders(providerID string) map[string]string {
	if cred := GetCredentialRecordByProvider(providerID); cred != nil && cred.CopilotOAuth != nil && len(cred.CopilotOAuth.Config.CustomHeaders) > 0 {
		return cred.CopilotOAuth.Config.CustomHeaders
	}
	if cred := GetCredentialRecordByProvider(providerID); cred != nil && len(cred.CustomHeaders) > 0 {
		return cred.CustomHeaders
	}
	if providerID == "github_copilot" {
		return defaultCopilotOAuthConfig.CustomHeaders
	}
	return nil
}

// ResolveBaseURL resolves the base URL for a given provider.
func ResolveBaseURL(providerID string) string {
	prov := FindProviderByID(providerID)
	if prov != nil {
		return prov.BaseURL
	}
	return "https://api.openai.com/v1"
}

func ResolveToolProxyRAGConfig() ResolvedToolProxyRAGConfig {
	resolved := ResolvedToolProxyRAGConfig{
		Enabled:           true,
		TopK:              6,
		ModelID:           "intfloat/e5-base-v2",
		ModelRepo:         "Xenova/e5-base-v2",
		BackendPreference: "auto",
	}

	if cfg, err := LoadConfig(); err == nil && cfg != nil {
		if cfg.ToolProxy.RAG.Enabled != nil {
			resolved.Enabled = *cfg.ToolProxy.RAG.Enabled
		}
		if cfg.ToolProxy.RAG.TopK > 0 {
			resolved.TopK = cfg.ToolProxy.RAG.TopK
		}
		if v := strings.TrimSpace(cfg.ToolProxy.RAG.ModelID); v != "" {
			resolved.ModelID = v
		}
		if v := strings.TrimSpace(cfg.ToolProxy.RAG.ModelRepo); v != "" {
			resolved.ModelRepo = v
		}
		if v := strings.TrimSpace(cfg.ToolProxy.RAG.CacheDir); v != "" {
			resolved.CacheDir = v
		}
		if v := strings.TrimSpace(cfg.ToolProxy.RAG.NodeBinary); v != "" {
			resolved.NodeBinary = v
		}
		if v := strings.TrimSpace(cfg.ToolProxy.RAG.NPMBinary); v != "" {
			resolved.NPMBinary = v
		}
		if v := strings.TrimSpace(cfg.ToolProxy.RAG.BackendPreference); v != "" {
			resolved.BackendPreference = v
		}
	}

	if v, ok := lookupEnvBool("JUJU_TOOLPROXY_RAG_ENABLED"); ok {
		resolved.Enabled = v
	}
	if v := strings.TrimSpace(os.Getenv("JUJU_TOOLPROXY_RAG_MODEL_ID")); v != "" {
		resolved.ModelID = v
	}
	if v := strings.TrimSpace(os.Getenv("JUJU_TOOLPROXY_RAG_MODEL_REPO")); v != "" {
		resolved.ModelRepo = v
	}
	if v := strings.TrimSpace(os.Getenv("JUJU_TOOLPROXY_RAG_CACHE_DIR")); v != "" {
		resolved.CacheDir = v
	}
	if v := strings.TrimSpace(os.Getenv("JUJU_TOOLPROXY_RAG_NODE_BINARY")); v != "" {
		resolved.NodeBinary = v
	}
	if v := strings.TrimSpace(os.Getenv("JUJU_TOOLPROXY_RAG_NPM_BINARY")); v != "" {
		resolved.NPMBinary = v
	}
	if v := strings.TrimSpace(os.Getenv("JUJU_TOOLPROXY_RAG_BACKEND")); v != "" {
		resolved.BackendPreference = v
	}
	if v := strings.TrimSpace(os.Getenv("JUJU_TOOLPROXY_RAG_TOP_K")); v != "" {
		if parsed := parsePositiveInt(v); parsed > 0 {
			resolved.TopK = parsed
		}
	}
	return resolved
}

func lookupEnvBool(name string) (bool, bool) {
	raw, ok := os.LookupEnv(name)
	if !ok {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func parsePositiveInt(raw string) int {
	value := 0
	for _, ch := range strings.TrimSpace(raw) {
		if ch < '0' || ch > '9' {
			return 0
		}
		value = value*10 + int(ch-'0')
	}
	return value
}

// GetProviderStatus returns login status for all providers.
type ProviderStatus struct {
	Provider ProviderDef
	LoggedIn bool
}

// GetAllProviderStatus returns status for all providers.
func GetAllProviderStatus() []ProviderStatus {
	var statuses []ProviderStatus
	for _, p := range GetBuiltinProviders() {
		loggedIn := false
		if p.APIKeyEnvVar != "" {
			if os.Getenv(p.APIKeyEnvVar) != "" {
				loggedIn = true
			}
		}
		if !loggedIn && GetCredentialForProvider(p.ID) != "" {
			loggedIn = true
		}
		statuses = append(statuses, ProviderStatus{Provider: p, LoggedIn: loggedIn})
	}
	return statuses
}

// FormatContextLength formats a context length number (e.g., 200000 -> "200k", 1000000 -> "1M").
func FormatContextLength(length int) string {
	if length >= 1000000 {
		if length%1000000 == 0 {
			return fmt.Sprintf("%dM", length/1000000)
		}
		return fmt.Sprintf("%.1fM", float64(length)/1000000)
	}
	if length >= 1000 {
		if length%1000 == 0 {
			return fmt.Sprintf("%dk", length/1000)
		}
		return fmt.Sprintf("%.1fk", float64(length)/1000)
	}
	return fmt.Sprintf("%d", length)
}

// GetModelsForProvider returns the available models for a provider.
func GetModelsForProvider(providerID string) []ModelDef {
	models, _ := LoadModelsForProviderWithAuth(providerID, ResolveAPIKey(providerID), ResolveCustomHeaders(providerID))
	return models
}

// GetModelsForProviderWithAuth returns the available models for a provider,
// swallowing remote discovery errors for callers that only need a best-effort list.
func GetModelsForProviderWithAuth(providerID, apiKey string, headers map[string]string) []ModelDef {
	models, _ := LoadModelsForProviderWithAuth(providerID, apiKey, headers)
	return models
}

// LoadModelsForProviderWithAuth returns the available models for a provider
// using the supplied API key and headers when remote model discovery is needed.
func LoadModelsForProviderWithAuth(providerID, apiKey string, headers map[string]string) ([]ModelDef, error) {
	prov := FindProviderByID(providerID)
	if prov == nil {
		return nil, nil
	}
	models := cloneAndSortModels(prov.Models)
	if len(models) == 0 && prov.ModelsURL != "" {
		fetched, err := fetchModelsForProvider(*prov, apiKey, headers)
		if err != nil {
			return nil, err
		}
		if len(fetched) > 0 {
			models = cloneAndSortModels(fetched)
		}
	}
	return models, nil
}

func cloneAndSortModels(in []ModelDef) []ModelDef {
	models := make([]ModelDef, len(in))
	copy(models, in)
	sort.Slice(models, func(i, j int) bool {
		left := strings.ToLower(models[i].Name)
		if left == "" {
			left = strings.ToLower(models[i].ID)
		}
		right := strings.ToLower(models[j].Name)
		if right == "" {
			right = strings.ToLower(models[j].ID)
		}
		return left < right
	})
	return models
}

func fetchModelsForProvider(prov ProviderDef, apiKey string, extraHeaders map[string]string) ([]ModelDef, error) {
	req, err := http.NewRequest("GET", prov.ModelsURL, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", "Juju")
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		if prov.ResponseType == "anthropic" {
			req.Header.Set("x-api-key", apiKey)
			req.Header.Set("anthropic-version", "2023-06-01")
		} else {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := modelsHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg != "" {
			return nil, fmt.Errorf("models request failed: HTTP %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("models request failed: HTTP %d", resp.StatusCode)
	}

	if prov.ResponseType == "anthropic" {
		var payload struct {
			Data []struct {
				ID          string `json:"id"`
				DisplayName string `json:"display_name"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			return nil, err
		}
		models := make([]ModelDef, 0, len(payload.Data))
		for _, item := range payload.Data {
			name := item.DisplayName
			if name == "" {
				name = item.ID
			}
			models = append(models, ModelDef{ID: item.ID, Name: name})
		}
		return models, nil
	}

	var payload struct {
		Data []ModelDef `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	for i := range payload.Data {
		if payload.Data[i].Name == "" {
			payload.Data[i].Name = payload.Data[i].ID
		}
	}
	return payload.Data, nil
}

func HasLegacyGitHubCopilotCredential() bool {
	cred := GetJujuOrigCredential("github_copilot")
	return cred != nil && cred.ExtractCopilotOAuth() != nil
}

func ImportLegacyGitHubCopilotCredential() (*Credential, error) {
	cred := GetJujuOrigCredential("github_copilot")
	if cred == nil {
		return nil, fmt.Errorf("no existing GitHub Copilot login found")
	}
	oauth := cred.ExtractCopilotOAuth()
	if oauth == nil {
		return nil, fmt.Errorf("existing GitHub Copilot credential is incomplete")
	}
	newCred := Credential{
		ID:            "github_copilot",
		APIKey:        oauth.APIKey,
		URLParams:     cred.URLParams,
		CustomHeaders: oauth.Config.CustomHeaders,
		CopilotOAuth:  oauth,
	}
	if err := UpsertCredential(newCred); err != nil {
		return nil, err
	}
	return &newCred, nil
}

func StartGitHubCopilotDeviceFlow() (*copilotDeviceCodeResponse, error) {
	values := "client_id=" + defaultCopilotOAuthConfig.ClientID + "&scope=" + strings.Join(defaultCopilotOAuthConfig.Scopes, " ")
	req, err := http.NewRequest("POST", defaultCopilotOAuthConfig.AuthURL, strings.NewReader(values))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := authHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("device code request failed: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var out copilotDeviceCodeResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

func PollGitHubCopilotAccessToken(deviceCode string, intervalSec int) (string, error) {
	if intervalSec <= 0 {
		intervalSec = 5
	}
	deadline := time.Now().Add(15 * time.Minute)
	for time.Now().Before(deadline) {
		values := strings.NewReader("client_id=" + defaultCopilotOAuthConfig.ClientID +
			"&device_code=" + deviceCode +
			"&grant_type=urn:ietf:params:oauth:grant-type:device_code")
		req, err := http.NewRequest("POST", defaultCopilotOAuthConfig.TokenURL, values)
		if err != nil {
			return "", err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := authHTTPClient.Do(req)
		if err != nil {
			return "", err
		}
		var out copilotAccessTokenResponse
		err = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if err != nil {
			return "", err
		}
		if out.AccessToken != "" {
			return out.AccessToken, nil
		}
		switch out.Error {
		case "authorization_pending":
			time.Sleep(time.Duration(intervalSec) * time.Second)
			continue
		case "slow_down":
			intervalSec += 5
			time.Sleep(time.Duration(intervalSec) * time.Second)
			continue
		case "expired_token":
			return "", fmt.Errorf("device code expired before authorization completed")
		case "access_denied":
			return "", fmt.Errorf("authorization was denied")
		default:
			if out.ErrorDescription != "" {
				return "", fmt.Errorf("%s", out.ErrorDescription)
			}
			if out.Error != "" {
				return "", fmt.Errorf("%s", out.Error)
			}
			return "", fmt.Errorf("token exchange failed")
		}
	}
	return "", fmt.Errorf("device authorization timed out")
}

func RefreshGitHubCopilotAPIKey(accessToken, refreshURL string, headers map[string]string) (*copilotRefreshResponse, error) {
	req, err := http.NewRequest("GET", refreshURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := authHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("copilot token refresh failed: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var raw map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	out := &copilotRefreshResponse{Raw: raw}
	if v, ok := raw["token"].(string); ok {
		out.Token = v
	}
	if v, ok := raw["expires_at"].(float64); ok {
		out.ExpiresAt = int64(v)
	}
	if v, ok := raw["refresh_in"].(float64); ok {
		out.RefreshIn = int(v)
	}
	if v, ok := raw["tracking_id"].(string); ok {
		out.TrackingID = v
	}
	return out, nil
}

func BuildGitHubCopilotCredentialFromAccessToken(accessToken string) (*Credential, error) {
	refresh, err := RefreshGitHubCopilotAPIKey(accessToken, defaultCopilotOAuthConfig.TokenRefreshURL, defaultCopilotOAuthConfig.CustomHeaders)
	if err != nil {
		return nil, err
	}
	cred := &Credential{
		ID:            "github_copilot",
		APIKey:        refresh.Token,
		CustomHeaders: defaultCopilotOAuthConfig.CustomHeaders,
		CopilotOAuth: &CopilotOAuth{
			APIKey:          refresh.Token,
			APIKeyExpiresAt: refresh.ExpiresAt,
			RefreshIn:       refresh.RefreshIn,
			TrackingID:      refresh.TrackingID,
			Tokens: CopilotOAuthTokens{
				AccessToken: accessToken,
			},
			Config: defaultCopilotOAuthConfig,
			Raw:    refresh.Raw,
		},
	}
	return cred, nil
}

func RefreshGitHubCopilotCredentialForAccount(accountID string) (*Credential, error) {
	cred := GetCredentialRecord(accountID)
	if cred == nil || cred.CopilotOAuth == nil || cred.CopilotOAuth.Tokens.AccessToken == "" {
		return nil, fmt.Errorf("no refreshable GitHub Copilot login found")
	}
	headers := cred.CopilotOAuth.Config.CustomHeaders
	if len(headers) == 0 {
		headers = cred.CustomHeaders
	}
	refreshURL := cred.CopilotOAuth.Config.TokenRefreshURL
	if refreshURL == "" {
		refreshURL = defaultCopilotOAuthConfig.TokenRefreshURL
	}
	refresh, err := RefreshGitHubCopilotAPIKey(cred.CopilotOAuth.Tokens.AccessToken, refreshURL, headers)
	if err != nil {
		return nil, err
	}
	cred.APIKey = refresh.Token
	cred.CustomHeaders = headers
	cred.CopilotOAuth.APIKey = refresh.Token
	cred.CopilotOAuth.APIKeyExpiresAt = refresh.ExpiresAt
	cred.CopilotOAuth.RefreshIn = refresh.RefreshIn
	cred.CopilotOAuth.TrackingID = refresh.TrackingID
	cred.CopilotOAuth.Raw = refresh.Raw
	if err := UpsertCredential(*cred); err != nil {
		return nil, err
	}
	return cred, nil
}

func RefreshGitHubCopilotCredentialForAccountIfNeeded(accountID string, force bool) (*Credential, bool, error) {
	cred := GetCredentialRecord(accountID)
	if cred == nil || cred.CopilotOAuth == nil || cred.CopilotOAuth.Tokens.AccessToken == "" {
		return nil, false, nil
	}
	if !force {
		if cred.CopilotOAuth.APIKey != "" && cred.CopilotOAuth.APIKeyExpiresAt > time.Now().Unix()+30 {
			return cred, false, nil
		}
	}
	refreshed, err := RefreshGitHubCopilotCredentialForAccount(accountID)
	if err != nil {
		return nil, false, err
	}
	return refreshed, true, nil
}

func RefreshStoredGitHubCopilotCredential() (*Credential, error) {
	return RefreshGitHubCopilotCredentialForAccount("github_copilot")
}

func RefreshStoredGitHubCopilotCredentialIfNeeded(force bool) (*Credential, bool, error) {
	return RefreshGitHubCopilotCredentialForAccountIfNeeded("github_copilot", force)
}
