package domain

import (
	"fmt"
	"math"
	"strings"
)

// Context window management constants ported from Claude Code CLI.
// Source: src/components/TokenWarning.tsx, src/utils/tokens.ts
const (
	// MaxContextTokens is the total context window budget.
	// Set to 190,000 (not 200,000) to leave wiggle room for /compact.
	MaxContextTokens = 190_000

	// WarningThreshold: when token usage >= 60% of MaxContextTokens the UI
	// shows a yellow warning.
	WarningThreshold = int(float64(MaxContextTokens) * 0.6) // 114,000

	// ErrorThreshold: when token usage >= 80% of MaxContextTokens the UI
	// shows a red error.
	ErrorThreshold = int(float64(MaxContextTokens) * 0.8) // 152,000

	// BashMaxOutputLength is the maximum character length of stdout/stderr
	// returned from a bash tool invocation before middle-cut truncation.
	BashMaxOutputLength = 30_000

	// ErrorMaxLength is the maximum character length of a tool-use error message
	// before middle-cut truncation.
	ErrorMaxLength = 10_000

	// FileReadMaxLines is the default maximum number of lines read from a file.
	FileReadMaxLines = 2000

	// FileReadMaxLineLength is the maximum character length per line.
	FileReadMaxLineLength = 2000

	// BytesPerToken is a rough heuristic for estimating token counts from byte lengths.
	BytesPerToken = 4
)

// WarningLevel indicates the severity of the context window usage warning.
type WarningLevel int

const (
	WarningLevelNone  WarningLevel = iota
	WarningLevelWarn               // usage is 60-80%
	WarningLevelError              // usage is >= 80%
)

// GetWarningLevel determines the warning level for a given token usage count.
func GetWarningLevel(tokenUsage int) WarningLevel {
	if tokenUsage >= ErrorThreshold {
		return WarningLevelError
	}
	if tokenUsage >= WarningThreshold {
		return WarningLevelWarn
	}
	return WarningLevelNone
}

// ContextRemainingPercent returns the percentage of context remaining (0-100).
func ContextRemainingPercent(tokenUsage int) int {
	pct := 100 - int(math.Round(float64(tokenUsage)/float64(MaxContextTokens)*100))
	if pct < 0 {
		return 0
	}
	return pct
}

// FormatContextWarning returns a human-readable warning string, or "" if no
// warning is needed.
func FormatContextWarning(tokenUsage int) string {
	level := GetWarningLevel(tokenUsage)
	if level == WarningLevelNone {
		return ""
	}
	remaining := ContextRemainingPercent(tokenUsage)
	return fmt.Sprintf("Context low (%d%% remaining) - Run /compact to compact & continue", remaining)
}

// TruncateBashOutput applies the middle-cut truncation strategy to bash
// command output. If the content is within BashMaxOutputLength, it is
// returned as-is. Otherwise, the first half and last half are kept, with
// a marker showing how many lines were removed.
func TruncateBashOutput(content string) (truncated string, totalLines int) {
	totalLines = strings.Count(content, "\n") + 1

	if len(content) <= BashMaxOutputLength {
		return content, totalLines
	}

	halfLength := BashMaxOutputLength / 2
	start := content[:halfLength]
	end := content[len(content)-halfLength:]
	middle := content[halfLength : len(content)-halfLength]
	middleLines := strings.Count(middle, "\n") + 1

	truncated = fmt.Sprintf("%s\n\n... [%d lines truncated] ...\n\n%s", start, middleLines, end)
	return truncated, totalLines
}

// TruncateErrorOutput applies middle-cut truncation to error messages.
// Uses ErrorMaxLength (10,000) as the threshold.
func TruncateErrorOutput(message string) string {
	if len(message) <= ErrorMaxLength {
		return message
	}
	halfLength := ErrorMaxLength / 2
	start := message[:halfLength]
	end := message[len(message)-halfLength:]
	charsRemoved := len(message) - ErrorMaxLength
	return fmt.Sprintf("%s\n\n... [%d characters truncated] ...\n\n%s", start, charsRemoved, end)
}

// EstimateTokensFromBytes provides a rough token count estimate using the
// heuristic of 4 bytes per token.
func EstimateTokensFromBytes(byteCount int) int {
	return byteCount / BytesPerToken
}

// APIErrorType classifies the kind of API error received.
type APIErrorType int

const (
	APIErrorUnknown       APIErrorType = iota
	APIErrorPromptTooLong              // "prompt is too long"
	APIErrorLowBalance                 // "Your credit balance is too low"
	APIErrorInvalidAPIKey              // contains "x-api-key"
	APIErrorGeneric                    // any other error
)

// ClassifyAPIError examines an error message string and returns the
// appropriate classification.
func ClassifyAPIError(errMsg string) APIErrorType {
	lower := strings.ToLower(errMsg)
	switch {
	case strings.Contains(lower, "prompt is too long"):
		return APIErrorPromptTooLong
	case strings.Contains(errMsg, "Your credit balance is too low"):
		return APIErrorLowBalance
	case strings.Contains(lower, "x-api-key"):
		return APIErrorInvalidAPIKey
	default:
		return APIErrorGeneric
	}
}

// IsPromptTooLongError is a convenience check: does the error indicate that
// the context window has been exceeded?
func IsPromptTooLongError(errMsg string) bool {
	return ClassifyAPIError(errMsg) == APIErrorPromptTooLong
}

// ShouldRetryAPIError determines if a given HTTP status code warrants a retry.
func ShouldRetryAPIError(statusCode int, isOverloaded bool, isConnectionError bool) bool {
	if isOverloaded {
		return false
	}
	if isConnectionError {
		return true
	}
	switch statusCode {
	case 408, 409, 429:
		return true
	}
	if statusCode >= 500 {
		return true
	}
	return false
}

// GetRetryDelay computes the backoff delay (in milliseconds) for a given retry attempt.
// Uses exponential backoff starting at 500ms, capped at 32s.
// If retryAfterSeconds > 0, it overrides the computed delay.
func GetRetryDelay(attempt int, retryAfterSeconds int) int {
	if retryAfterSeconds > 0 {
		return retryAfterSeconds * 1000
	}
	pow := math.Pow(2, float64(attempt-1))
	delayF := 500.0 * pow
	if delayF > 32000 {
		return 32000
	}
	return int(delayF)
}

// GetMaxThinkingTokens determines the thinking token budget based on keywords
// in the user's last message.
func GetMaxThinkingTokens(lastUserMessage string) int {
	lower := strings.ToLower(lastUserMessage)

	// Highest tier: ultra-think keywords -> 31999 tokens
	ultraKeywords := []string{
		"think harder",
		"think intensely",
		"think longer",
		"think really hard",
		"think super hard",
		"think very hard",
		"ultrathink",
	}
	for _, kw := range ultraKeywords {
		if strings.Contains(lower, kw) {
			return 32_000 - 1
		}
	}

	// High tier: mega-think keywords -> 10000 tokens
	megaKeywords := []string{
		"think about it",
		"think a lot",
		"think hard",
		"think more",
		"megathink",
	}
	for _, kw := range megaKeywords {
		if strings.Contains(lower, kw) {
			return 10_000
		}
	}

	// Base tier: just "think" -> 4000 tokens
	if strings.Contains(lower, "think") {
		return 4_000
	}

	return 0
}

// CompactSummaryPrompt is the prompt appended to the conversation when
// generating a summary during /compact.
const CompactSummaryPrompt = "Provide a detailed but concise summary of our conversation above. Focus on information that would be helpful for continuing the conversation, including what we did, what we're doing, which files we're working on, and what we're going to do next."

// CompactSystemPrompt is the system prompt used when generating the summary.
const CompactSystemPrompt = "You are a helpful AI assistant tasked with summarizing conversations."

// CompactSeedMessage is the user message placed at the start of the new
// (compacted) conversation, immediately before the summary.
const CompactSeedMessage = "Use the /compact command to clear the conversation history, and start a new conversation with the summary in context."
