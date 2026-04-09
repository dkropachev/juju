package git

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/debuglog"
	"github.com/dkropachev/juju/pkg/domain"
)

const (
	commandTimeout = 120 * time.Second
	maxPrefixLines = 100
	maxSuffixLines = 100
	maxLineLength  = 500
)

// Service executes git commands directly.
type Service struct {
	defaultCwd string
	debugLog   *debuglog.Logger
	mu         sync.Mutex
	stats      gitStats
}

type gitStats struct {
	LastPrompt   string
	LastCommand  string
	LastCwd      string
	LastMode     string
	LastExitCode int
	LastOutcome  string
	LastRunAt    time.Time
}

// NewService creates a git service rooted at the given working directory.
func NewService(defaultCwd string) *Service {
	return &Service{defaultCwd: defaultCwd}
}

func (s *Service) SetDebugLogger(logger *debuglog.Logger) {
	if s == nil {
		return
	}
	s.debugLog = logger
}

// Execute resolves and runs the git request.
func (s *Service) Execute(ctx context.Context, input *GitInput) domain.ToolOutput {
	request := strings.TrimSpace(input.Prompt)
	if request == "" {
		return domain.NewErrorToolOutput("git prompt is required")
	}

	cwd := s.defaultCwd
	if input.Cwd != nil && *input.Cwd != "" {
		cwd = *input.Cwd
	}
	if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(s.defaultCwd, cwd)
	}

	if _, err := os.Stat(cwd); err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("working directory does not exist: %s", cwd))
	}

	args, mode, err := resolveGitRequest(request)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	cmd := exec.CommandContext(timeoutCtx, "git", args...)
	cmd.Dir = cwd

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else if timeoutCtx.Err() != nil {
			s.recordStats(request, formatGitCommand(args), cwd, mode, -1, "timed out")
			if s.debugLog != nil {
				s.debugLog.Log("git_command", map[string]interface{}{
					"prompt":   request,
					"command":  formatGitCommand(args),
					"cwd":      cwd,
					"mode":     mode,
					"exitCode": -1,
					"status":   "timed_out",
				})
			}
			return domain.NewErrorToolOutput(fmt.Sprintf("git command timed out after %v", commandTimeout))
		} else {
			s.recordStats(request, formatGitCommand(args), cwd, mode, -1, "execution error")
			return domain.NewErrorToolOutput(fmt.Sprintf("git execution error: %v", runErr))
		}
	}

	outcome := "succeeded"
	if exitCode != 0 {
		outcome = "non-zero exit"
	}
	s.recordStats(request, formatGitCommand(args), cwd, mode, exitCode, outcome)
	if s.debugLog != nil {
		s.debugLog.Log("git_command", map[string]interface{}{
			"prompt":   request,
			"command":  formatGitCommand(args),
			"cwd":      cwd,
			"mode":     mode,
			"exitCode": exitCode,
			"status":   outcome,
			"stdout":   stdout.String(),
			"stderr":   stderr.String(),
		})
	}

	stdoutStr := truncateOutput(stdout.String())
	stderrStr := truncateOutput(stderr.String())
	stdoutStr, _ = domain.TruncateBashOutput(stdoutStr)
	stderrStr, _ = domain.TruncateBashOutput(stderrStr)

	var result strings.Builder
	result.WriteString(fmt.Sprintf("<git_output\n  prompt=\"%s\"\n  command=\"%s\"\n  exit_code=\"%d\"\n  mode=\"%s\"\n>\n",
		escapeXMLAttr(request), escapeXMLAttr(formatGitCommand(args)), exitCode, escapeXMLAttr(mode)))
	if stdoutStr != "" {
		result.WriteString(fmt.Sprintf("<stdout>\n%s\n</stdout>\n", stdoutStr))
	}
	if stderrStr != "" {
		result.WriteString(fmt.Sprintf("<stderr\n  total_lines=\"%d\"\n>\n%s\n</stderr>\n",
			strings.Count(stderr.String(), "\n")+1, stderrStr))
	}
	result.WriteString("</git_output>")

	if exitCode != 0 {
		return domain.ToolOutput{
			IsError: false,
			Values:  []domain.ToolValue{{Text: strPtr(result.String())}},
		}
	}
	return domain.NewTextToolOutput(result.String())
}

// ExecuteStructured runs a structured git operation for higher-level callers like tool_proxy.
func (s *Service) ExecuteStructured(ctx context.Context, input *StructuredRequest) (*StructuredResult, error) {
	if input == nil {
		return nil, fmt.Errorf("git structured request is required")
	}
	timeoutCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	run := func(args ...string) (string, string, int, error) {
		cmd := exec.CommandContext(timeoutCtx, "git", args...)
		cmd.Dir = s.defaultCwd
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		exitCode := 0
		if err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				exitCode = exitErr.ExitCode()
			} else {
				return "", "", -1, err
			}
		}
		if s.debugLog != nil {
			s.debugLog.Log("git_command_structured", map[string]interface{}{
				"command":  formatGitCommand(args),
				"cwd":      s.defaultCwd,
				"exitCode": exitCode,
				"stdout":   strings.TrimSpace(stdout.String()),
				"stderr":   strings.TrimSpace(stderr.String()),
			})
		}
		return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), exitCode, nil
	}

	switch input.Operation {
	case "show_file":
		if strings.TrimSpace(input.Ref) == "" || strings.TrimSpace(input.Path) == "" {
			return nil, fmt.Errorf("show_file requires ref and path")
		}
		stdout, stderr, exitCode, err := run("show", fmt.Sprintf("%s:%s", input.Ref, input.Path))
		if err != nil {
			return nil, fmt.Errorf("git show_file: %w", err)
		}
		if exitCode != 0 {
			return nil, fmt.Errorf("git show_file failed: %s", firstNonEmpty(stderr, stdout))
		}
		return &StructuredResult{
			Operation: input.Operation,
			Ref:       input.Ref,
			Path:      input.Path,
			Data: map[string]interface{}{
				"content": stdout,
			},
		}, nil
	case "blame":
		if strings.TrimSpace(input.Path) == "" {
			return nil, fmt.Errorf("blame requires path")
		}
		args := []string{"blame", "--", input.Path}
		if strings.TrimSpace(input.Ref) != "" {
			args = []string{"blame", input.Ref, "--", input.Path}
		}
		stdout, stderr, exitCode, err := run(args...)
		if err != nil {
			return nil, fmt.Errorf("git blame: %w", err)
		}
		if exitCode != 0 {
			return nil, fmt.Errorf("git blame failed: %s", firstNonEmpty(stderr, stdout))
		}
		return &StructuredResult{
			Operation: input.Operation,
			Ref:       input.Ref,
			Path:      input.Path,
			Data: map[string]interface{}{
				"blame": stdout,
			},
		}, nil
	case "diff_base":
		if strings.TrimSpace(input.BaseRef) == "" {
			return nil, fmt.Errorf("diff_base requires base_ref")
		}
		args := []string{"diff", input.BaseRef}
		if strings.TrimSpace(input.Path) != "" {
			args = append(args, "--", input.Path)
		}
		stdout, stderr, exitCode, err := run(args...)
		if err != nil {
			return nil, fmt.Errorf("git diff_base: %w", err)
		}
		if exitCode != 0 {
			return nil, fmt.Errorf("git diff_base failed: %s", firstNonEmpty(stderr, stdout))
		}
		return &StructuredResult{
			Operation: input.Operation,
			BaseRef:   input.BaseRef,
			Path:      input.Path,
			Data: map[string]interface{}{
				"diff": stdout,
			},
		}, nil
	case "changed_files":
		if strings.TrimSpace(input.BaseRef) == "" {
			return nil, fmt.Errorf("changed_files requires base_ref")
		}
		args := []string{"diff", "--name-only", input.BaseRef}
		if strings.TrimSpace(input.Path) != "" {
			args = append(args, "--", input.Path)
		}
		stdout, stderr, exitCode, err := run(args...)
		if err != nil {
			return nil, fmt.Errorf("git changed_files: %w", err)
		}
		if exitCode != 0 {
			return nil, fmt.Errorf("git changed_files failed: %s", firstNonEmpty(stderr, stdout))
		}
		files := []string{}
		if stdout != "" {
			files = strings.Split(stdout, "\n")
		}
		limit := input.Limit
		if limit > 0 && len(files) > limit {
			files = files[:limit]
		}
		return &StructuredResult{
			Operation: input.Operation,
			BaseRef:   input.BaseRef,
			Path:      input.Path,
			Data: map[string]interface{}{
				"files": files,
			},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported git structured operation %q", input.Operation)
	}
}

// Stats returns the last git request metadata.
func (s *Service) Stats() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.stats.LastCommand == "" {
		return ""
	}

	var b strings.Builder
	b.WriteString("Git Tool Status\n")
	b.WriteString(fmt.Sprintf("  last prompt    %s\n", s.stats.LastPrompt))
	b.WriteString(fmt.Sprintf("  last command   %s\n", s.stats.LastCommand))
	b.WriteString(fmt.Sprintf("  last cwd       %s\n", s.stats.LastCwd))
	b.WriteString(fmt.Sprintf("  mode           %s\n", s.stats.LastMode))
	b.WriteString(fmt.Sprintf("  last exit      %d\n", s.stats.LastExitCode))
	b.WriteString(fmt.Sprintf("  last outcome   %s\n", s.stats.LastOutcome))
	b.WriteString(fmt.Sprintf("  last run       %s", s.stats.LastRunAt.Format(time.RFC3339)))
	return b.String()
}

func (s *Service) recordStats(prompt, command, cwd, mode string, exitCode int, outcome string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats = gitStats{
		LastPrompt:   prompt,
		LastCommand:  command,
		LastCwd:      cwd,
		LastMode:     mode,
		LastExitCode: exitCode,
		LastOutcome:  outcome,
		LastRunAt:    time.Now(),
	}
}

func resolveGitRequest(request string) ([]string, string, error) {
	trimmed := strings.TrimSpace(request)
	if strings.HasPrefix(trimmed, "git ") {
		args, err := splitCommandLine(trimmed)
		if err != nil {
			return nil, "", fmt.Errorf("parse git command: %w", err)
		}
		if len(args) < 2 || args[0] != "git" {
			return nil, "", fmt.Errorf("direct git commands must start with 'git '")
		}
		return args[1:], "command", nil
	}

	lower := strings.ToLower(strings.TrimSpace(trimmed))
	switch {
	case lower == "status" || lower == "show status" || lower == "repo status":
		return []string{"status"}, "prompt", nil
	case lower == "diff" || lower == "show diff" || lower == "what changed":
		return []string{"diff"}, "prompt", nil
	case lower == "log" || lower == "show log" || lower == "recent commits":
		return []string{"log", "--oneline", "-10"}, "prompt", nil
	case lower == "current branch" || lower == "show current branch" || lower == "what branch am i on":
		return []string{"branch", "--show-current"}, "prompt", nil
	case lower == "list branches" || lower == "show branches":
		return []string{"branch", "--all"}, "prompt", nil
	case lower == "pull":
		return []string{"pull"}, "prompt", nil
	case lower == "push":
		return []string{"push"}, "prompt", nil
	case lower == "fetch":
		return []string{"fetch", "--all", "--prune"}, "prompt", nil
	case lower == "stash":
		return []string{"stash"}, "prompt", nil
	case lower == "stash pop" || lower == "pop stash":
		return []string{"stash", "pop"}, "prompt", nil
	case lower == "add all" || lower == "stage all":
		return []string{"add", "-A"}, "prompt", nil
	}

	if branch := remainderAfter(lower, "rebase on "); branch != "" {
		return []string{"rebase", branch}, "prompt", nil
	}
	if branch := remainderAfter(lower, "rebase onto "); branch != "" {
		return []string{"rebase", branch}, "prompt", nil
	}
	if branch := remainderAfter(lower, "rebase "); branch != "" {
		return []string{"rebase", branch}, "prompt", nil
	}
	if branch := remainderAfter(lower, "switch to "); branch != "" {
		return []string{"switch", branch}, "prompt", nil
	}
	if branch := remainderAfter(lower, "checkout "); branch != "" {
		return []string{"switch", branch}, "prompt", nil
	}
	if branch := remainderAfter(lower, "create branch "); branch != "" {
		return []string{"switch", "-c", branch}, "prompt", nil
	}
	if branch := remainderAfter(lower, "new branch "); branch != "" {
		return []string{"switch", "-c", branch}, "prompt", nil
	}
	if target := remainderAfter(lower, "add "); target != "" {
		return []string{"add", target}, "prompt", nil
	}
	if message := extractCommitMessage(trimmed); message != "" {
		return []string{"commit", "-m", message}, "prompt", nil
	}

	return nil, "", fmt.Errorf("unsupported git request %q; provide a concrete command like \"git status\"", request)
}

func extractCommitMessage(request string) string {
	lower := strings.ToLower(strings.TrimSpace(request))
	switch {
	case strings.HasPrefix(lower, "commit with message "):
		return strings.TrimSpace(request[len("commit with message "):])
	case strings.HasPrefix(lower, "commit message "):
		return strings.TrimSpace(request[len("commit message "):])
	case strings.HasPrefix(lower, "commit "):
		msg := strings.TrimSpace(request[len("commit "):])
		msg = strings.Trim(msg, `"'`)
		if msg != "" {
			return msg
		}
	}
	return ""
}

func remainderAfter(input, prefix string) string {
	if !strings.HasPrefix(input, prefix) {
		return ""
	}
	return strings.TrimSpace(input[len(prefix):])
}

func formatGitCommand(args []string) string {
	return "git " + strings.Join(args, " ")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func splitCommandLine(input string) ([]string, error) {
	var args []string
	var current strings.Builder
	var quote rune
	escaped := false

	flush := func() {
		if current.Len() > 0 {
			args = append(args, current.String())
			current.Reset()
		}
	}

	for _, r := range input {
		switch {
		case escaped:
			current.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				current.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			current.WriteRune(r)
		}
	}

	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote")
	}
	if escaped {
		return nil, fmt.Errorf("unfinished escape sequence")
	}
	flush()
	return args, nil
}

func truncateOutput(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if len(line) > maxLineLength {
			lines[i] = line[:maxLineLength] + "..."
		}
	}

	totalLines := len(lines)
	maxLines := maxPrefixLines + maxSuffixLines
	if totalLines > maxLines {
		tmpFile, err := os.CreateTemp("", "git-output-*.txt")
		if err == nil {
			_, _ = tmpFile.WriteString(s)
			_ = tmpFile.Close()
			prefix := lines[:maxPrefixLines]
			suffix := lines[totalLines-maxSuffixLines:]
			omitted := totalLines - maxLines
			result := strings.Join(prefix, "\n")
			result += fmt.Sprintf("\n\n... (%d lines omitted) ...\n", omitted)
			result += fmt.Sprintf("Full output written to: %s\n\n", tmpFile.Name())
			result += strings.Join(suffix, "\n")
			return result
		}
		prefix := lines[:maxPrefixLines]
		suffix := lines[totalLines-maxSuffixLines:]
		omitted := totalLines - maxLines
		result := strings.Join(prefix, "\n")
		result += fmt.Sprintf("\n\n... (%d lines omitted) ...\n\n", omitted)
		result += strings.Join(suffix, "\n")
		return result
	}

	return strings.Join(lines, "\n")
}

func escapeXMLAttr(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func strPtr(s string) *string {
	return &s
}
