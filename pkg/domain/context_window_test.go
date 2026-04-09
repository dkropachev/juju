package domain

import (
	"fmt"
	"strings"
	"testing"
)

func TestGetWarningLevel(t *testing.T) {
	tests := []struct {
		usage int
		want  WarningLevel
	}{
		{0, WarningLevelNone},
		{50_000, WarningLevelNone},
		{113_999, WarningLevelNone},
		{114_000, WarningLevelWarn},
		{130_000, WarningLevelWarn},
		{151_999, WarningLevelWarn},
		{152_000, WarningLevelError},
		{190_000, WarningLevelError},
		{200_000, WarningLevelError},
	}
	for _, tt := range tests {
		if got := GetWarningLevel(tt.usage); got != tt.want {
			t.Errorf("GetWarningLevel(%d) = %d, want %d", tt.usage, got, tt.want)
		}
	}
}

func TestContextRemainingPercent(t *testing.T) {
	tests := []struct {
		usage int
		want  int
	}{
		{0, 100},
		{95_000, 50},
		{190_000, 0},
		{200_000, 0},
	}
	for _, tt := range tests {
		if got := ContextRemainingPercent(tt.usage); got != tt.want {
			t.Errorf("ContextRemainingPercent(%d) = %d, want %d", tt.usage, got, tt.want)
		}
	}
}

func TestFormatContextWarning(t *testing.T) {
	if got := FormatContextWarning(50_000); got != "" {
		t.Errorf("FormatContextWarning(50000) = %q, want empty", got)
	}

	got := FormatContextWarning(130_000)
	if got == "" {
		t.Fatal("FormatContextWarning(130000) should not be empty")
	}
	if !strings.Contains(got, "Context low") {
		t.Errorf("Warning should contain 'Context low': %q", got)
	}
	if !strings.Contains(got, "/compact") {
		t.Errorf("Warning should mention /compact: %q", got)
	}
}

func TestTruncateBashOutput_Short(t *testing.T) {
	content := "hello world\nsecond line"
	truncated, totalLines := TruncateBashOutput(content)
	if truncated != content {
		t.Error("Short content should not be truncated")
	}
	if totalLines != 2 {
		t.Errorf("TotalLines = %d, want 2", totalLines)
	}
}

func TestTruncateBashOutput_Long(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 5000; i++ {
		sb.WriteString(fmt.Sprintf("line %d: some filler content here\n", i))
	}
	content := sb.String()
	if len(content) <= BashMaxOutputLength {
		t.Skip("Test content not long enough")
	}

	truncated, _ := TruncateBashOutput(content)
	if len(truncated) >= len(content) {
		t.Error("Content should have been truncated")
	}
	if !strings.Contains(truncated, "lines truncated") {
		t.Error("Truncated content should contain 'lines truncated' marker")
	}
}

func TestTruncateBashOutput_ExactlyAtLimit(t *testing.T) {
	content := strings.Repeat("a", BashMaxOutputLength)
	truncated, _ := TruncateBashOutput(content)
	if truncated != content {
		t.Error("Content at exactly the limit should not be truncated")
	}
}

func TestTruncateErrorOutput_Short(t *testing.T) {
	msg := "simple error"
	if got := TruncateErrorOutput(msg); got != msg {
		t.Error("Short error should not be truncated")
	}
}

func TestTruncateErrorOutput_Long(t *testing.T) {
	msg := strings.Repeat("x", 20_000)
	got := TruncateErrorOutput(msg)
	if !strings.Contains(got, "characters truncated") {
		t.Error("Long error should contain 'characters truncated' marker")
	}
	expected := 20_000 - ErrorMaxLength
	marker := fmt.Sprintf("%d characters truncated", expected)
	if !strings.Contains(got, marker) {
		t.Errorf("Expected marker %q in output", marker)
	}
}

func TestTruncateErrorOutput_ExactlyAtLimit(t *testing.T) {
	msg := strings.Repeat("e", ErrorMaxLength)
	if got := TruncateErrorOutput(msg); got != msg {
		t.Error("Error at exactly the limit should not be truncated")
	}
}

func TestClassifyAPIError(t *testing.T) {
	tests := []struct {
		errMsg string
		want   APIErrorType
	}{
		{"prompt is too long", APIErrorPromptTooLong},
		{"The prompt is too long for this model", APIErrorPromptTooLong},
		{"Your credit balance is too low", APIErrorLowBalance},
		{"invalid x-api-key", APIErrorInvalidAPIKey},
		{"Invalid X-API-KEY header", APIErrorInvalidAPIKey},
		{"some random error", APIErrorGeneric},
		{"", APIErrorGeneric},
	}
	for _, tt := range tests {
		if got := ClassifyAPIError(tt.errMsg); got != tt.want {
			t.Errorf("ClassifyAPIError(%q) = %d, want %d", tt.errMsg, got, tt.want)
		}
	}
}

func TestIsPromptTooLongError(t *testing.T) {
	if !IsPromptTooLongError("prompt is too long") {
		t.Error("Should recognize prompt-too-long error")
	}
	if IsPromptTooLongError("some other error") {
		t.Error("Should not classify random error as prompt-too-long")
	}
}

func TestShouldRetryAPIError(t *testing.T) {
	tests := []struct {
		status   int
		overload bool
		connErr  bool
		want     bool
	}{
		{408, false, false, true},
		{409, false, false, true},
		{429, false, false, true},
		{500, false, false, true},
		{502, false, false, true},
		{503, false, false, true},
		{400, false, false, false},
		{401, false, false, false},
		{403, false, false, false},
		{0, false, true, true},
		{0, true, false, false},
	}
	for _, tt := range tests {
		if got := ShouldRetryAPIError(tt.status, tt.overload, tt.connErr); got != tt.want {
			t.Errorf("ShouldRetryAPIError(%d, overload=%v, conn=%v) = %v, want %v",
				tt.status, tt.overload, tt.connErr, got, tt.want)
		}
	}
}

func TestGetRetryDelay(t *testing.T) {
	if got := GetRetryDelay(1, 0); got != 500 {
		t.Errorf("Attempt 1: got %d, want 500", got)
	}
	if got := GetRetryDelay(2, 0); got != 1000 {
		t.Errorf("Attempt 2: got %d, want 1000", got)
	}
	if got := GetRetryDelay(3, 0); got != 2000 {
		t.Errorf("Attempt 3: got %d, want 2000", got)
	}
	if got := GetRetryDelay(100, 0); got != 32000 {
		t.Errorf("High attempt: got %d, want 32000 (capped)", got)
	}
	if got := GetRetryDelay(1, 5); got != 5000 {
		t.Errorf("With retryAfter=5: got %d, want 5000", got)
	}
}

func TestGetMaxThinkingTokens(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"Please think harder about this", 31_999},
		{"ultrathink", 31_999},
		{"think very hard", 31_999},
		{"think intensely about the problem", 31_999},
		{"think super hard please", 31_999},
		{"think really hard", 31_999},
		{"think longer about this", 31_999},
		{"megathink", 10_000},
		{"think hard about it", 10_000},
		{"think more please", 10_000},
		{"think about it carefully", 10_000},
		{"think a lot", 10_000},
		{"please think about this", 4_000},
		{"I think you're right", 4_000},
		{"do this task", 0},
		{"help me write code", 0},
		{"", 0},
	}
	for _, tt := range tests {
		if got := GetMaxThinkingTokens(tt.input); got != tt.want {
			t.Errorf("GetMaxThinkingTokens(%q) = %d, want %d", tt.input, got, tt.want)
		}
	}
}

func TestEstimateTokensFromBytes(t *testing.T) {
	if got := EstimateTokensFromBytes(4000); got != 1000 {
		t.Errorf("EstimateTokensFromBytes(4000) = %d, want 1000", got)
	}
	if got := EstimateTokensFromBytes(0); got != 0 {
		t.Errorf("EstimateTokensFromBytes(0) = %d, want 0", got)
	}
}

func TestThresholdConstants(t *testing.T) {
	if WarningThreshold != 114_000 {
		t.Errorf("WarningThreshold = %d, want 114000", WarningThreshold)
	}
	if ErrorThreshold != 152_000 {
		t.Errorf("ErrorThreshold = %d, want 152000", ErrorThreshold)
	}
	if MaxContextTokens != 190_000 {
		t.Errorf("MaxContextTokens = %d, want 190000", MaxContextTokens)
	}
}
