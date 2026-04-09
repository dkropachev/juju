package domain

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestSecretStoreNewEmpty(t *testing.T) {
	s := NewSecretStore()
	if s.Count() != 0 {
		t.Errorf("expected 0 secrets, got %d", s.Count())
	}
	// Mask with no secrets should return input unchanged
	if got := s.Mask("hello world"); got != "hello world" {
		t.Errorf("expected 'hello world', got '%s'", got)
	}
}

func TestSecretStoreAddNamed(t *testing.T) {
	s := NewSecretStore()
	s.AddNamed("gh_token", "ghp_abc123def456")
	if s.Count() != 1 {
		t.Errorf("expected 1 secret, got %d", s.Count())
	}

	masked := s.Mask("Authorization: Bearer ghp_abc123def456")
	if strings.Contains(masked, "ghp_abc123def456") {
		t.Errorf("secret value should be masked, got: %s", masked)
	}
	if !strings.Contains(masked, "\u00abSECRET:gh_token\u00bb") {
		t.Errorf("expected placeholder «SECRET:gh_token», got: %s", masked)
	}
}

func TestSecretStoreAddUnnamed(t *testing.T) {
	s := NewSecretStore()
	s.AddUnnamed("sk-proj-abc123xyz789")
	if s.Count() != 1 {
		t.Errorf("expected 1 secret, got %d", s.Count())
	}

	masked := s.Mask("Key is sk-proj-abc123xyz789 end")
	if strings.Contains(masked, "sk-proj-abc123xyz789") {
		t.Errorf("secret value should be masked, got: %s", masked)
	}
	// Placeholder should contain SHA256 prefix
	if !strings.Contains(masked, "\u00abSECRET:") || !strings.Contains(masked, "\u00bb") {
		t.Errorf("expected «SECRET:hash» placeholder, got: %s", masked)
	}
}

func TestSecretStoreIgnoresShortValues(t *testing.T) {
	s := NewSecretStore()
	s.AddNamed("tiny", "abc") // 3 chars, too short
	s.AddUnnamed("xy")        // 2 chars, too short
	s.AddNamed("empty", "")   // empty
	if s.Count() != 0 {
		t.Errorf("expected 0 secrets (all too short), got %d", s.Count())
	}
}

func TestSecretStoreMaskUnmaskRoundtrip(t *testing.T) {
	s := NewSecretStore()
	s.AddNamed("api_key", "sk-test-key-123456789")
	s.AddNamed("jira_token", "ATATT3xFfGF0abc123")

	original := `{
		"provider_url": "https://api.openai.com/v1",
		"api_key": "sk-test-key-123456789",
		"jira": "ATATT3xFfGF0abc123",
		"message": "Using key sk-test-key-123456789 for auth"
	}`

	masked := s.Mask(original)

	// Verify secrets are gone
	if strings.Contains(masked, "sk-test-key-123456789") {
		t.Errorf("api_key should be masked")
	}
	if strings.Contains(masked, "ATATT3xFfGF0abc123") {
		t.Errorf("jira_token should be masked")
	}

	// Verify placeholders are present
	if !strings.Contains(masked, "\u00abSECRET:api_key\u00bb") {
		t.Errorf("expected «SECRET:api_key» placeholder")
	}
	if !strings.Contains(masked, "\u00abSECRET:jira_token\u00bb") {
		t.Errorf("expected «SECRET:jira_token» placeholder")
	}

	// Verify non-secret content is preserved
	if !strings.Contains(masked, "https://api.openai.com/v1") {
		t.Errorf("non-secret URL should be preserved")
	}

	// Unmask should restore original
	restored := s.Unmask(masked)
	if restored != original {
		t.Errorf("unmask did not restore original.\nExpected:\n%s\nGot:\n%s", original, restored)
	}
}

func TestSecretStoreUnmaskWith(t *testing.T) {
	s := NewSecretStore()
	s.AddNamed("gh_token", "ghp_original_token_123")

	original := "Token is ghp_original_token_123 end"
	masked := s.Mask(original)

	// Reconstruct with a DIFFERENT value
	mapping := map[string]string{
		"gh_token": "ghp_replacement_token_456",
	}
	reconstructed := UnmaskWith(masked, mapping)
	if reconstructed != "Token is ghp_replacement_token_456 end" {
		t.Errorf("expected replacement value, got: %s", reconstructed)
	}
}

func TestSecretStoreLongerSecretReplacedFirst(t *testing.T) {
	s := NewSecretStore()
	// "abcdef" is a substring of "abcdefghij"
	s.AddNamed("short", "abcdef")
	s.AddNamed("long", "abcdefghij")

	input := "Value: abcdefghij"
	masked := s.Mask(input)

	// The long secret should be replaced as a whole, not partially
	if strings.Contains(masked, "abcdef") && !strings.Contains(masked, "\u00abSECRET:") {
		t.Errorf("partial replacement detected: %s", masked)
	}
	if !strings.Contains(masked, "\u00abSECRET:long\u00bb") {
		t.Errorf("expected «SECRET:long» placeholder, got: %s", masked)
	}
}

func TestSecretStoreMultipleOccurrences(t *testing.T) {
	s := NewSecretStore()
	s.AddNamed("token", "mytoken123")

	input := "first mytoken123 second mytoken123 third"
	masked := s.Mask(input)

	count := strings.Count(masked, "\u00abSECRET:token\u00bb")
	if count != 2 {
		t.Errorf("expected 2 replacements, got %d in: %s", count, masked)
	}
	if strings.Contains(masked, "mytoken123") {
		t.Errorf("secret value still present in: %s", masked)
	}
}

func TestSecretStoreEmptyInput(t *testing.T) {
	s := NewSecretStore()
	s.AddNamed("key", "secret123")
	if s.Mask("") != "" {
		t.Error("mask of empty string should be empty")
	}
	if s.Unmask("") != "" {
		t.Error("unmask of empty string should be empty")
	}
}

func TestSecretStorePlaceholders(t *testing.T) {
	s := NewSecretStore()
	s.AddNamed("gh_token", "ghp_test123")
	s.AddUnnamed("anonymous_secret_value")

	placeholders := s.Placeholders()
	if len(placeholders) != 2 {
		t.Fatalf("expected 2 placeholders, got %d", len(placeholders))
	}
	if !placeholders["gh_token"] {
		t.Error("gh_token should be marked as named (true)")
	}
	// The unnamed one should be false
	found := false
	for key, isNamed := range placeholders {
		if key != "gh_token" {
			found = true
			if isNamed {
				t.Error("unnamed secret should be marked as not named (false)")
			}
		}
	}
	if !found {
		t.Error("expected to find unnamed placeholder")
	}
}

func TestSecretStoreUnnamedStableHash(t *testing.T) {
	s1 := NewSecretStore()
	s1.AddUnnamed("same-secret-value-12345")

	s2 := NewSecretStore()
	s2.AddUnnamed("same-secret-value-12345")

	masked1 := s1.Mask("value: same-secret-value-12345")
	masked2 := s2.Mask("value: same-secret-value-12345")

	if masked1 != masked2 {
		t.Errorf("same value should produce same placeholder.\nGot1: %s\nGot2: %s", masked1, masked2)
	}
}

func TestSecretStoreConcurrentAccess(t *testing.T) {
	s := NewSecretStore()
	s.AddNamed("base", "base_secret_value")

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.Mask("text with base_secret_value inside")
		}()
	}
	wg.Wait()
}

func TestSecretStoreIntegrationWithRecorder(t *testing.T) {
	secrets := NewSecretStore()
	secrets.AddNamed("api_key", "sk-test-secret-key-abc123")
	secrets.AddNamed("gh_token", "ghp_github_token_xyz789")

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, secrets)

	// Record events containing secrets
	recorder.RecordSessionStart("FORGE", "claude-sonnet-4.5",
		"https://api.openai.com/v1", "/home/user/project", nil)

	recorder.RecordSystemPrompt(RoleSystem,
		"API key is sk-test-secret-key-abc123. GitHub token: ghp_github_token_xyz789")

	recorder.RecordUserMessage(
		"use my key sk-test-secret-key-abc123",
		"use my key sk-test-secret-key-abc123")

	recording := recorder.Recording()

	// Verify secrets are masked in ALL events
	for i, event := range recording.Events {
		raw := string(event.Data)
		if strings.Contains(raw, "sk-test-secret-key-abc123") {
			t.Errorf("event %d (%s): api_key not masked in: %s", i, event.Type, raw)
		}
		if strings.Contains(raw, "ghp_github_token_xyz789") {
			t.Errorf("event %d (%s): gh_token not masked in: %s", i, event.Type, raw)
		}
	}

	// Verify system prompt event has placeholders
	var promptData SystemPromptData
	if err := json.Unmarshal(recording.Events[1].Data, &promptData); err != nil {
		t.Fatalf("failed to unmarshal system prompt: %v", err)
	}
	if !strings.Contains(promptData.Content, "\u00abSECRET:api_key\u00bb") {
		t.Errorf("system prompt should contain «SECRET:api_key», got: %s", promptData.Content)
	}
	if !strings.Contains(promptData.Content, "\u00abSECRET:gh_token\u00bb") {
		t.Errorf("system prompt should contain «SECRET:gh_token», got: %s", promptData.Content)
	}

	// Verify we can unmask to reconstruct
	unmasked := secrets.Unmask(promptData.Content)
	if !strings.Contains(unmasked, "sk-test-secret-key-abc123") {
		t.Errorf("unmask should restore api_key, got: %s", unmasked)
	}

	// Verify UnmaskWith works with replacement values
	replacement := UnmaskWith(promptData.Content, map[string]string{
		"api_key":  "sk-NEW-KEY",
		"gh_token": "ghp_NEW_TOKEN",
	})
	if !strings.Contains(replacement, "sk-NEW-KEY") {
		t.Errorf("UnmaskWith should inject replacement, got: %s", replacement)
	}
	if !strings.Contains(replacement, "ghp_NEW_TOKEN") {
		t.Errorf("UnmaskWith should inject replacement, got: %s", replacement)
	}
}

func TestSecretStoreWithToolCallContainingSecret(t *testing.T) {
	secrets := NewSecretStore()
	secrets.AddNamed("api_key", "sk-secret-in-shell-output")

	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, secrets)

	// Simulate: shell command output contains the API key (printenv leak)
	callID := "call_1"
	tc := ToolCallFull{
		CallID:    &callID,
		Name:      "shell",
		Arguments: json.RawMessage(`{"command": "printenv"}`),
	}
	result := ToolResult{
		CallID: &callID,
		Name:   "shell",
		Output: NewTextToolOutput("OPENAI_API_KEY=sk-secret-in-shell-output\nHOME=/home/user"),
	}
	recorder.RecordToolCallEnd(tc, result, 100)

	recording := recorder.Recording()
	raw := string(recording.Events[0].Data)

	if strings.Contains(raw, "sk-secret-in-shell-output") {
		t.Errorf("shell output should have secret masked, got: %s", raw)
	}
	if !strings.Contains(raw, "\u00abSECRET:api_key\u00bb") {
		t.Errorf("expected «SECRET:api_key» in masked output, got: %s", raw)
	}
}

func TestSecretStoreNoSecretsPassthrough(t *testing.T) {
	// nil secrets should work fine (no masking)
	convID := ConversationID(uuid.New())
	recorder := NewSessionRecorder(convID, nil)

	recorder.RecordUserMessage("my secret text", "my secret text")

	recording := recorder.Recording()
	var data SessionUserMessageData
	if err := json.Unmarshal(recording.Events[0].Data, &data); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if data.RawInput != "my secret text" {
		t.Errorf("with nil secrets, text should pass through unchanged, got: %s", data.RawInput)
	}
}

func TestUnmaskWithEmptyMapping(t *testing.T) {
	result := UnmaskWith("text with \u00abSECRET:key\u00bb", nil)
	if !strings.Contains(result, "\u00abSECRET:key\u00bb") {
		t.Error("nil mapping should leave placeholders unchanged")
	}
	result = UnmaskWith("text with \u00abSECRET:key\u00bb", map[string]string{})
	if !strings.Contains(result, "\u00abSECRET:key\u00bb") {
		t.Error("empty mapping should leave placeholders unchanged")
	}
}

func TestSecretStoreJSONSafety(t *testing.T) {
	// Ensure placeholders don't break JSON structure
	secrets := NewSecretStore()
	secrets.AddNamed("key", "secret-value-123")

	data := map[string]string{
		"token": "secret-value-123",
		"other": "normal text",
	}
	raw, _ := json.Marshal(data)
	masked := secrets.Mask(string(raw))

	// Should still be valid JSON
	var result map[string]string
	if err := json.Unmarshal([]byte(masked), &result); err != nil {
		t.Errorf("masked JSON should remain valid, got error: %v\nJSON: %s", err, masked)
	}
	if result["token"] != "\u00abSECRET:key\u00bb" {
		t.Errorf("expected placeholder in token field, got: %s", result["token"])
	}
	if result["other"] != "normal text" {
		t.Errorf("non-secret field should be unchanged, got: %s", result["other"])
	}
}
