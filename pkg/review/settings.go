package review

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

type AnalysisSettings struct {
	BundleFiles           bool
	MaxPromptChars        int
	MaxPromptTokens       int
	MaxFileContextChars   int
	MaxDialectPromptChars int
	ReviewModelID         string
	WorkspaceAI           bool
}

type reviewSettingsFile struct {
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
}

func defaultAnalysisSettings() AnalysisSettings {
	return AnalysisSettings{
		BundleFiles:           true,
		MaxPromptChars:        24000,
		MaxPromptTokens:       6000,
		MaxFileContextChars:   3200,
		MaxDialectPromptChars: 2400,
		WorkspaceAI:           false,
	}
}

func loadAnalysisSettings(homeDir, cwd string) (AnalysisSettings, error) {
	settings := defaultAnalysisSettings()
	explicitPromptTokens := false
	paths := []string{
		filepath.Join(homeDir, ".juju", "review.toml"),
		filepath.Join(cwd, ".juju", "review.toml"),
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return AnalysisSettings{}, fmt.Errorf("read review settings %s: %w", path, err)
		}
		var parsed reviewSettingsFile
		if err := toml.Unmarshal(data, &parsed); err != nil {
			return AnalysisSettings{}, fmt.Errorf("decode review settings %s: %w", path, err)
		}
		if parsed.Analysis.BundleFiles != nil {
			settings.BundleFiles = *parsed.Analysis.BundleFiles
		}
		if parsed.Analysis.MaxPromptChars > 0 {
			settings.MaxPromptChars = parsed.Analysis.MaxPromptChars
		}
		if parsed.Analysis.MaxPromptTokens > 0 {
			settings.MaxPromptTokens = parsed.Analysis.MaxPromptTokens
			explicitPromptTokens = true
		}
		if parsed.Analysis.MaxFileContextChars > 0 {
			settings.MaxFileContextChars = parsed.Analysis.MaxFileContextChars
		}
		if parsed.Analysis.MaxDialectPromptChars > 0 {
			settings.MaxDialectPromptChars = parsed.Analysis.MaxDialectPromptChars
		}
		if parsed.Analysis.WorkspaceAI != nil {
			settings.WorkspaceAI = *parsed.Analysis.WorkspaceAI
		}
		if parsed.Model.ReviewModelID != "" {
			settings.ReviewModelID = parsed.Model.ReviewModelID
		}
	}
	if settings.MaxPromptChars <= 0 {
		settings.MaxPromptChars = defaultAnalysisSettings().MaxPromptChars
	}
	if settings.MaxPromptTokens <= 0 || !explicitPromptTokens {
		settings.MaxPromptTokens = estimatePromptTokens(settings.MaxPromptChars)
	}
	if settings.MaxFileContextChars <= 0 {
		settings.MaxFileContextChars = defaultAnalysisSettings().MaxFileContextChars
	}
	if settings.MaxDialectPromptChars <= 0 {
		settings.MaxDialectPromptChars = defaultAnalysisSettings().MaxDialectPromptChars
	}
	return settings, nil
}

func (s AnalysisSettings) Hash() string {
	return hashStrings(
		fmt.Sprintf("bundle=%t", s.BundleFiles),
		fmt.Sprintf("max_prompt_chars=%d", s.MaxPromptChars),
		fmt.Sprintf("max_prompt_tokens=%d", s.MaxPromptTokens),
		fmt.Sprintf("max_file_context_chars=%d", s.MaxFileContextChars),
		fmt.Sprintf("max_dialect_prompt_chars=%d", s.MaxDialectPromptChars),
		fmt.Sprintf("review_model_id=%s", s.ReviewModelID),
		fmt.Sprintf("workspace_ai=%t", s.WorkspaceAI),
	)
}
