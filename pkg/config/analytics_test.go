package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveAnalyticsTargetPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := SaveConfig(&Config{
		Accounts: map[string]ProviderAccount{
			"openai-work":  {ProviderID: "openai", BaseURL: ResolveBaseURL("openai")},
			"anthropic-ai": {ProviderID: "anthropic", BaseURL: ResolveBaseURL("anthropic")},
			"xai-lab":      {ProviderID: "xai", BaseURL: ResolveBaseURL("xai")},
		},
		Purposes: map[string]PurposeBinding{
			PurposeAnalyticsFast: {AccountID: "anthropic-ai", ModelID: "global-model"},
			PurposeReviewAI:      {AccountID: "openai-work", ModelID: "review-model"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	target, err := ResolveAnalyticsTarget("", AnalyticsKindAnalyzeFile, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if target.AccountID != "anthropic-ai" || target.ProviderID != "anthropic" || target.ModelID != "global-model" {
		t.Fatalf("unexpected analyze-file target: %#v", target)
	}

	target, err = ResolveAnalyticsTarget("", AnalyticsKindPackContext, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if target.AccountID != "anthropic-ai" || target.ProviderID != "anthropic" || target.ModelID != "global-model" {
		t.Fatalf("unexpected pack-context target: %#v", target)
	}

	target, err = ResolveAnalyticsTarget("", AnalyticsKindReviewPatch, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if target.AccountID != "openai-work" || target.ProviderID != "openai" || target.ModelID != "review-model" {
		t.Fatalf("expected review purpose target, got %#v", target)
	}

	target, err = ResolveAnalyticsTarget("", AnalyticsKindReviewPatch, "xai-lab", "explicit-model", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if target.ProviderID != "xai" || target.ModelID != "explicit-model" {
		t.Fatalf("unexpected explicit target: %#v", target)
	}
}

func TestResolveAnalyticsJudgeTargetAndRepoConfigRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := SaveConfig(&Config{
		Accounts: map[string]ProviderAccount{
			"judge-account": {ProviderID: "open_router", BaseURL: ResolveBaseURL("open_router")},
		},
		Purposes: map[string]PurposeBinding{
			PurposeEvalJudge: {AccountID: "judge-account", ModelID: "judge-model"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	cfg := &RepoReviewConfig{}
	cfg.Model.ReviewModelID = "legacy-review-model"
	cfg.Analytics.ProviderID = "anthropic"
	cfg.Analytics.ModelID = "repo-default"
	cfg.Analytics.Judge = ModelConfig{ProviderID: "open_router", ModelID: "judge-model"}
	cfg.Analytics.Overrides = map[string]ModelConfig{
		AnalyticsKindAnalyzeModule: {ProviderID: "deepseek", ModelID: "module-model"},
	}
	if err := SaveRepoReviewConfig(repo, cfg); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadRepoReviewConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	if loaded == nil || loaded.Model.ReviewModelID != "legacy-review-model" {
		t.Fatalf("repo config round-trip failed: %#v", loaded)
	}
	if loaded.Analytics.Overrides[AnalyticsKindAnalyzeModule].ModelID != "module-model" {
		t.Fatalf("repo analytics override missing after round-trip: %#v", loaded.Analytics)
	}

	judge, err := ResolveAnalyticsJudgeTarget(repo, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if judge.AccountID != "judge-account" || judge.ProviderID != "open_router" || judge.ModelID != "judge-model" {
		t.Fatalf("unexpected judge target: %#v", judge)
	}

	path := filepath.Join(repo, ".juju", "review.toml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected review config at %s: %v", path, err)
	}
}
