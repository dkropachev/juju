package config

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFetchModelsForProviderOpenAI(t *testing.T) {
	var authHeader string
	var customHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		customHeader = r.Header.Get("X-Test")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id":"model-b","name":"Bravo"},
				{"id":"model-a","name":"Alpha"}
			]
		}`))
	}))
	defer srv.Close()

	models, err := fetchModelsForProvider(ProviderDef{
		ID:           "test_openai",
		ModelsURL:    srv.URL,
		ResponseType: "openai",
	}, "secret", map[string]string{"X-Test": "ok"})
	if err != nil {
		t.Fatalf("fetchModelsForProvider returned error: %v", err)
	}
	if authHeader != "Bearer secret" {
		t.Fatalf("Authorization = %q, want Bearer secret", authHeader)
	}
	if customHeader != "ok" {
		t.Fatalf("X-Test = %q, want ok", customHeader)
	}
	if len(models) != 2 {
		t.Fatalf("len(models) = %d, want 2", len(models))
	}
	if models[0].ID != "model-b" || models[1].ID != "model-a" {
		t.Fatalf("unexpected models: %#v", models)
	}
}

func TestFetchModelsForProviderAnthropic(t *testing.T) {
	var keyHeader string
	var versionHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keyHeader = r.Header.Get("x-api-key")
		versionHeader = r.Header.Get("anthropic-version")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id":"claude-opus-4-6","display_name":"Claude Opus 4.6"}
			]
		}`))
	}))
	defer srv.Close()

	models, err := fetchModelsForProvider(ProviderDef{
		ID:           "test_anthropic",
		ModelsURL:    srv.URL,
		ResponseType: "anthropic",
	}, "anth-key", nil)
	if err != nil {
		t.Fatalf("fetchModelsForProvider returned error: %v", err)
	}
	if keyHeader != "anth-key" {
		t.Fatalf("x-api-key = %q, want anth-key", keyHeader)
	}
	if versionHeader != "2023-06-01" {
		t.Fatalf("anthropic-version = %q, want 2023-06-01", versionHeader)
	}
	if len(models) != 1 || models[0].Name != "Claude Opus 4.6" {
		t.Fatalf("unexpected models: %#v", models)
	}
}

func TestSelectModelFromFetchedModels(t *testing.T) {
	oldClient := modelsHTTPClient
	defer func() { modelsHTTPClient = oldClient }()
	oldProviders := builtinProviders
	defer func() { builtinProviders = oldProviders }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id":"model-b","name":"Bravo"},
				{"id":"model-a","name":"Alpha"}
			]
		}`))
	}))
	defer srv.Close()

	modelsHTTPClient = srv.Client()
	builtinProviders = []ProviderDef{
		{
			ID:           "remote_test",
			Name:         "Remote Test",
			APIKeyEnvVar: "REMOTE_TEST_API_KEY",
			BaseURL:      "https://example.test/v1",
			ResponseType: "openai",
			ModelsURL:    srv.URL,
		},
	}

	t.Setenv("REMOTE_TEST_API_KEY", "test-key")

	reader := bufio.NewReader(strings.NewReader("1\n"))
	modelID, err := SelectModel(reader, "remote_test")
	if err != nil {
		t.Fatalf("SelectModel returned error: %v", err)
	}
	if modelID != "model-a" {
		t.Fatalf("modelID = %q, want model-a", modelID)
	}
}

func TestSelectModelWithAuthUsesProvidedHeaders(t *testing.T) {
	oldClient := modelsHTTPClient
	defer func() { modelsHTTPClient = oldClient }()
	oldProviders := builtinProviders
	defer func() { builtinProviders = oldProviders }()

	var authHeader string
	var customHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		customHeader = r.Header.Get("X-Test")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"remote-model","name":"Remote Model"}]}`))
	}))
	defer srv.Close()

	modelsHTTPClient = srv.Client()
	builtinProviders = []ProviderDef{
		{
			ID:           "remote_auth_test",
			Name:         "Remote Auth Test",
			BaseURL:      "https://example.test/v1",
			ResponseType: "openai",
			ModelsURL:    srv.URL,
		},
	}

	reader := bufio.NewReader(strings.NewReader("1\n"))
	modelID, err := SelectModelWithAuth(reader, "remote_auth_test", "secret-key", map[string]string{"X-Test": "present"})
	if err != nil {
		t.Fatalf("SelectModelWithAuth returned error: %v", err)
	}
	if modelID != "remote-model" {
		t.Fatalf("modelID = %q, want remote-model", modelID)
	}
	if authHeader != "Bearer secret-key" {
		t.Fatalf("Authorization = %q, want Bearer secret-key", authHeader)
	}
	if customHeader != "present" {
		t.Fatalf("X-Test = %q, want present", customHeader)
	}
}

func TestSelectModelWithAuthReturnsRemoteFetchError(t *testing.T) {
	oldClient := modelsHTTPClient
	defer func() { modelsHTTPClient = oldClient }()
	oldProviders := builtinProviders
	defer func() { builtinProviders = oldProviders }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "token expired", http.StatusUnauthorized)
	}))
	defer srv.Close()

	modelsHTTPClient = srv.Client()
	builtinProviders = []ProviderDef{
		{
			ID:           "remote_fail_test",
			Name:         "Remote Fail Test",
			BaseURL:      "https://example.test/v1",
			ResponseType: "openai",
			ModelsURL:    srv.URL,
		},
	}

	reader := bufio.NewReader(strings.NewReader(""))
	_, err := SelectModelWithAuth(reader, "remote_fail_test", "secret-key", nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "token expired") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMigrateLegacyJujuStateMovesConfigAndCredentialsToHiddenDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Legacy visible-dir state at ~/juju
	if err := os.MkdirAll(filepath.Join(home, "juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "juju", ".juju.toml"), []byte("[session]\nprovider_id = \"github_copilot\"\nmodel_id = \"claude-opus-4.6\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jujuOrigCreds := []map[string]any{
		{
			"id": "github_copilot",
			"auth_details": map[string]any{
				"o_auth_with_api_key": map[string]any{
					"api_key": "fresh-juju-token",
					"config": map[string]any{
						"custom_headers": map[string]string{
							"editor-version": "vscode/test",
						},
					},
				},
			},
		},
	}
	data, _ := json.Marshal(jujuOrigCreds)
	if err := os.WriteFile(filepath.Join(home, "juju", ".credentials.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	MigrateLegacyJujuState()

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil {
		t.Fatalf("unexpected migrated config: %#v", cfg)
	}
	if cfg.Accounts["github_copilot"].ProviderID != "github_copilot" || cfg.Purposes[PurposeChatDefault].ModelID != "claude-opus-4.6" {
		t.Fatalf("unexpected migrated config: %#v", cfg)
	}

	got := ResolveAPIKey("github_copilot")
	if got != "fresh-juju-token" {
		t.Fatalf("ResolveAPIKey(github_copilot) = %q, want fresh-juju-token", got)
	}
	headers := ResolveCustomHeaders("github_copilot")
	if headers["editor-version"] != "vscode/test" {
		t.Fatalf("expected migrated custom headers, got %#v", headers)
	}
}

func TestResolveToolProxyRAGConfigFromSavedConfigAndEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	enabled := false
	cfg := &Config{
		ToolProxy: ToolProxyConfig{
			RAG: ToolProxyRAGConfig{
				Enabled:           &enabled,
				TopK:              11,
				ModelID:           "saved-model",
				ModelRepo:         "saved/repo",
				CacheDir:          "/tmp/saved-cache",
				NodeBinary:        "saved-node",
				NPMBinary:         "saved-npm",
				BackendPreference: "sqlite-blob",
			},
		},
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}

	t.Setenv("JUJU_TOOLPROXY_RAG_ENABLED", "true")
	t.Setenv("JUJU_TOOLPROXY_RAG_TOP_K", "7")
	t.Setenv("JUJU_TOOLPROXY_RAG_MODEL_REPO", "env/repo")

	resolved := ResolveToolProxyRAGConfig()
	if !resolved.Enabled {
		t.Fatal("expected env to enable rag")
	}
	if resolved.TopK != 7 {
		t.Fatalf("TopK = %d, want 7", resolved.TopK)
	}
	if resolved.ModelID != "saved-model" {
		t.Fatalf("ModelID = %q, want saved-model", resolved.ModelID)
	}
	if resolved.ModelRepo != "env/repo" {
		t.Fatalf("ModelRepo = %q, want env/repo", resolved.ModelRepo)
	}
	if resolved.BackendPreference != "sqlite-blob" {
		t.Fatalf("BackendPreference = %q, want sqlite-blob", resolved.BackendPreference)
	}
}

func TestImportLegacyGitHubCopilotCredentialPreservesOAuthBundle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(home, "juju"), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := []map[string]any{
		{
			"id": "github_copilot",
			"auth_details": map[string]any{
				"o_auth_with_api_key": map[string]any{
					"api_key": "copilot-api-token",
					"tokens": map[string]any{
						"access_token": "oauth-access-token",
						"expires_at":   "2026-04-03T04:27:32Z",
					},
					"config": map[string]any{
						"auth_url":          "https://github.com/login/device/code",
						"token_url":         "https://github.com/login/oauth/access_token",
						"token_refresh_url": "https://api.github.com/copilot_internal/v2/token",
						"client_id":         "client-id",
						"scopes":            []string{"read:user"},
						"use_pkce":          false,
						"custom_headers": map[string]string{
							"editor-version": "vscode/test",
						},
					},
				},
			},
		},
	}
	data, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(home, "juju", ".credentials.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	cred, err := ImportLegacyGitHubCopilotCredential()
	if err != nil {
		t.Fatalf("ImportLegacyGitHubCopilotCredential error: %v", err)
	}
	if cred.CopilotOAuth == nil {
		t.Fatal("expected CopilotOAuth to be preserved")
	}
	if cred.CopilotOAuth.Tokens.AccessToken != "oauth-access-token" {
		t.Fatalf("unexpected access token in migrated credential")
	}
	if cred.CustomHeaders["editor-version"] != "vscode/test" {
		t.Fatalf("expected custom headers to be preserved")
	}
}

func TestResolveAccountCustomHeadersFallsBackForCopilot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cred := Credential{
		ID:         "copilot-work",
		ProviderID: "github_copilot",
		APIKey:     "token",
	}
	if err := UpsertCredential(cred); err != nil {
		t.Fatal(err)
	}

	headers := ResolveAccountCustomHeaders("copilot-work")
	if headers["editor-version"] == "" || headers["editor-plugin-version"] == "" {
		t.Fatalf("expected default copilot headers, got %#v", headers)
	}
}

func TestRefreshGitHubCopilotCredentialForAccountIfNeeded(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	oldClient := authHTTPClient
	defer func() { authHTTPClient = oldClient }()
	mux := http.NewServeMux()
	mux.HandleFunc("/refresh", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer oauth-access" {
			t.Fatalf("unexpected Authorization header: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"fresh-token","expires_at":4102444800,"refresh_in":1500,"tracking_id":"tid"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	authHTTPClient = srv.Client()

	cred := Credential{
		ID:         "copilot-work",
		ProviderID: "github_copilot",
		APIKey:     "stale-token",
		CopilotOAuth: &CopilotOAuth{
			APIKey:          "stale-token",
			APIKeyExpiresAt: time.Now().Unix() - 1,
			Tokens: CopilotOAuthTokens{
				AccessToken: "oauth-access",
			},
			Config: CopilotOAuthConfig{
				TokenRefreshURL: srv.URL + "/refresh",
				CustomHeaders:   defaultCopilotOAuthConfig.CustomHeaders,
			},
		},
	}
	if err := UpsertCredential(cred); err != nil {
		t.Fatal(err)
	}

	got, refreshed, err := RefreshGitHubCopilotCredentialForAccountIfNeeded("copilot-work", false)
	if err != nil {
		t.Fatal(err)
	}
	if !refreshed || got == nil || got.APIKey != "fresh-token" {
		t.Fatalf("unexpected refreshed credential: refreshed=%v cred=%#v", refreshed, got)
	}
}

func TestAuthenticateGitHubCopilotWithDeviceFlow(t *testing.T) {
	oldAuthClient := authHTTPClient
	defer func() { authHTTPClient = oldAuthClient }()
	oldCfg := defaultCopilotOAuthConfig
	defer func() { defaultCopilotOAuthConfig = oldCfg }()
	oldOpen := openBrowserFunc
	defer func() { openBrowserFunc = oldOpen }()
	oldCopy := copyToClipboardFunc
	defer func() { copyToClipboardFunc = oldCopy }()

	var openedURL string
	openBrowserFunc = func(url string) error {
		openedURL = url
		return nil
	}
	var copiedText string
	copyToClipboardFunc = func(text string) error {
		copiedText = text
		return nil
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"device_code":"devcode","user_code":"ABCD-EFGH","verification_uri":"https://example.test/device","expires_in":900,"interval":0}`))
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access-token","token_type":"bearer","scope":"read:user"}`))
	})
	mux.HandleFunc("/refresh", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer access-token" {
			t.Fatalf("unexpected Authorization header: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"copilot-token","expires_at":1775227245,"refresh_in":1500,"tracking_id":"track-1"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	authHTTPClient = srv.Client()
	defaultCopilotOAuthConfig = CopilotOAuthConfig{
		AuthURL:         srv.URL + "/device",
		TokenURL:        srv.URL + "/token",
		TokenRefreshURL: srv.URL + "/refresh",
		ClientID:        "client-id",
		Scopes:          []string{"read:user"},
		CustomHeaders: map[string]string{
			"editor-version": "vscode/test",
		},
	}

	var out strings.Builder
	cred, err := AuthenticateGitHubCopilotWithDeviceFlow(&out)
	if err != nil {
		t.Fatalf("AuthenticateGitHubCopilotWithDeviceFlow error: %v", err)
	}
	if cred.APIKey != "copilot-token" {
		t.Fatalf("APIKey = %q, want copilot-token", cred.APIKey)
	}
	if cred.CopilotOAuth == nil || cred.CopilotOAuth.Tokens.AccessToken != "access-token" {
		t.Fatalf("expected stored access token in credential")
	}
	if openedURL != "https://example.test/device" {
		t.Fatalf("openedURL = %q, want https://example.test/device", openedURL)
	}
	if copiedText != "ABCD-EFGH" {
		t.Fatalf("copiedText = %q, want ABCD-EFGH", copiedText)
	}
	if !strings.Contains(out.String(), "ABCD-EFGH") || !strings.Contains(out.String(), "GitHub Copilot authentication completed") || !strings.Contains(out.String(), "Browser opened automatically") || !strings.Contains(out.String(), "Device code copied to clipboard") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestRefreshStoredGitHubCopilotCredential(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	oldAuthClient := authHTTPClient
	defer func() { authHTTPClient = oldAuthClient }()

	mux := http.NewServeMux()
	mux.HandleFunc("/refresh", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer access-token" {
			t.Fatalf("unexpected Authorization header: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"fresh-api-token","expires_at":1775227245,"refresh_in":1500,"tracking_id":"track-2"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	authHTTPClient = srv.Client()

	cred := Credential{
		ID:            "github_copilot",
		APIKey:        "old-api-token",
		CustomHeaders: map[string]string{"editor-version": "vscode/test"},
		CopilotOAuth: &CopilotOAuth{
			APIKey: "old-api-token",
			Tokens: CopilotOAuthTokens{AccessToken: "access-token"},
			Config: CopilotOAuthConfig{
				TokenRefreshURL: srv.URL + "/refresh",
				CustomHeaders:   map[string]string{"editor-version": "vscode/test"},
			},
		},
	}
	if err := UpsertCredential(cred); err != nil {
		t.Fatal(err)
	}

	refreshed, err := RefreshStoredGitHubCopilotCredential()
	if err != nil {
		t.Fatalf("RefreshStoredGitHubCopilotCredential error: %v", err)
	}
	if refreshed.APIKey != "fresh-api-token" {
		t.Fatalf("APIKey = %q, want fresh-api-token", refreshed.APIKey)
	}
	got := ResolveAPIKey("github_copilot")
	if got != "fresh-api-token" {
		t.Fatalf("ResolveAPIKey = %q, want fresh-api-token", got)
	}
}

func TestRefreshStoredGitHubCopilotCredentialIfNeededSkipsWhenFresh(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cred := Credential{
		ID:     "github_copilot",
		APIKey: "current-api-token",
		CopilotOAuth: &CopilotOAuth{
			APIKey:          "current-api-token",
			APIKeyExpiresAt: time.Now().Add(10 * time.Minute).Unix(),
			Tokens:          CopilotOAuthTokens{AccessToken: "access-token"},
			Config: CopilotOAuthConfig{
				TokenRefreshURL: "https://unused.example/refresh",
			},
		},
	}
	if err := UpsertCredential(cred); err != nil {
		t.Fatal(err)
	}

	got, refreshed, err := RefreshStoredGitHubCopilotCredentialIfNeeded(false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if refreshed {
		t.Fatal("expected no refresh")
	}
	if got == nil || got.APIKey != "current-api-token" {
		t.Fatalf("unexpected credential: %#v", got)
	}
}
