package shell

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/debuglog"
	"github.com/dkropachev/juju/pkg/domain"
)

const (
	maxPrefixLines = 100
	maxSuffixLines = 100
	maxLineLength  = 500
	commandTimeout = 120 * time.Second
)

// Service executes shell commands.
type Service struct {
	defaultCwd   string
	defaultShell string
	debugLog     *debuglog.Logger
	mu           sync.Mutex
	stats        shellStats
	// TerminalOut is the writer for streaming stdout/stderr to the terminal.
	// When non-nil, shell command output is streamed to this writer in real-time
	// (matching juju's behavior of showing command output as it runs).
	TerminalOut io.Writer
}

type shellStats struct {
	LastCommand  string
	LastCwd      string
	LastExitCode int
	LastOutcome  string
	LastRunAt    time.Time
}

// NewService creates a new shell service.
func NewService(cwd, shell string) *Service {
	if shell == "" {
		if runtime.GOOS == "windows" {
			shell = "cmd"
		} else {
			shell = "/bin/sh"
		}
	}
	return &Service{
		defaultCwd:   cwd,
		defaultShell: shell,
	}
}

func (s *Service) SetDebugLogger(logger *debuglog.Logger) {
	if s == nil {
		return
	}
	s.debugLog = logger
}

// Execute runs a shell command and returns the output.
func (s *Service) Execute(ctx context.Context, input *ShellInput) domain.ToolOutput {
	cwd := s.defaultCwd
	if input.Cwd != nil && *input.Cwd != "" {
		cwd = *input.Cwd
	}

	// Validate the working directory exists
	if _, err := os.Stat(cwd); err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("working directory does not exist: %s", cwd))
	}

	// Create the command
	shellArgs := []string{}
	if runtime.GOOS == "windows" {
		shellArgs = []string{"/c", input.Command}
	} else {
		shellArgs = []string{"-c", input.Command}
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	cmd := exec.CommandContext(timeoutCtx, s.defaultShell, shellArgs...)
	cmd.Dir = cwd
	configureCommandProcessGroup(cmd)

	// Set up environment
	cmd.Env = os.Environ()
	if len(input.Env) > 0 {
		for _, envName := range input.Env {
			if val, ok := os.LookupEnv(envName); ok {
				cmd.Env = append(cmd.Env, envName+"="+val)
			}
		}
	}

	var stdout, stderr bytes.Buffer
	if s.TerminalOut != nil {
		// Stream to both the terminal and the capture buffer (matching juju)
		cmd.Stdout = io.MultiWriter(&stdout, s.TerminalOut)
		cmd.Stderr = io.MultiWriter(&stderr, s.TerminalOut)
	} else {
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
	}

	err := cmd.Run()

	exitCode := 0
	if err != nil {
		if timeoutCtx.Err() != nil {
			terminateCommandProcessGroup(cmd)
			if s.debugLog != nil {
				s.debugLog.Log("shell_command", map[string]interface{}{
					"command":  input.Command,
					"cwd":      cwd,
					"exitCode": -1,
					"status":   "timed_out",
				})
			}
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else if timeoutCtx.Err() != nil {
			if ctx.Err() != nil {
				s.recordStats(input.Command, cwd, -1, "cancelled")
				return domain.NewErrorToolOutput("command execution cancelled")
			}
			s.recordStats(input.Command, cwd, -1, "timed out")
			return domain.NewErrorToolOutput(fmt.Sprintf("command timed out after %v", commandTimeout))
		} else {
			s.recordStats(input.Command, cwd, -1, "execution error")
			return domain.NewErrorToolOutput(fmt.Sprintf("command execution error: %v", err))
		}
	}

	outcome := "succeeded"
	if exitCode != 0 {
		outcome = "non-zero exit"
	}
	s.recordStats(input.Command, cwd, exitCode, outcome)
	if s.debugLog != nil {
		s.debugLog.Log("shell_command", map[string]interface{}{
			"command":  input.Command,
			"cwd":      cwd,
			"exitCode": exitCode,
			"status":   outcome,
			"stdout":   stdout.String(),
			"stderr":   stderr.String(),
		})
	}

	// Build result
	var result strings.Builder

	result.WriteString(fmt.Sprintf("<shell_output\n  command=\"%s\"\n  exit_code=\"%d\"\n>\n",
		escapeXMLAttr(input.Command), exitCode))

	stdoutStr := truncateOutput(stdout.String())
	stderrStr := truncateOutput(stderr.String())

	// Apply middle-cut truncation for overall character budget
	stdoutStr, _ = domain.TruncateBashOutput(stdoutStr)
	stderrStr, _ = domain.TruncateBashOutput(stderrStr)

	if stdoutStr != "" {
		result.WriteString(fmt.Sprintf("<stdout>\n%s\n</stdout>\n", stdoutStr))
	}
	if stderrStr != "" {
		result.WriteString(fmt.Sprintf("<stderr\n  total_lines=\"%d\"\n>\n%s\n</stderr>\n",
			strings.Count(stderr.String(), "\n")+1, stderrStr))
	}

	result.WriteString("</shell_output>")

	if exitCode != 0 {
		return domain.ToolOutput{
			IsError: false, // Non-zero exit is reported but not treated as a tool error
			Values:  []domain.ToolValue{{Text: strPtr(result.String())}},
		}
	}

	return domain.NewTextToolOutput(result.String())
}

func (s *Service) recordStats(command, cwd string, exitCode int, outcome string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats = shellStats{
		LastCommand:  command,
		LastCwd:      cwd,
		LastExitCode: exitCode,
		LastOutcome:  outcome,
		LastRunAt:    time.Now(),
	}
}

func (s *Service) Stats() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.stats.LastCommand == "" {
		return ""
	}

	var b strings.Builder
	b.WriteString("Shell Tool Status\n")
	b.WriteString(fmt.Sprintf("  last command   %s\n", s.stats.LastCommand))
	b.WriteString(fmt.Sprintf("  last cwd       %s\n", s.stats.LastCwd))
	b.WriteString(fmt.Sprintf("  last exit      %d\n", s.stats.LastExitCode))
	b.WriteString(fmt.Sprintf("  last outcome   %s\n", s.stats.LastOutcome))
	b.WriteString(fmt.Sprintf("  last run       %s", s.stats.LastRunAt.Format(time.RFC3339)))
	return b.String()
}

func truncateOutput(s string) string {
	lines := strings.Split(s, "\n")

	// Truncate long lines first
	for i, line := range lines {
		if len(line) > maxLineLength {
			lines[i] = line[:maxLineLength] + "..."
		}
	}

	totalLines := len(lines)
	maxLines := maxPrefixLines + maxSuffixLines

	if totalLines > maxLines {
		// Write full output to a temp file for later access
		tmpFile, err := os.CreateTemp("", "shell-output-*.txt")
		if err == nil {
			tmpFile.WriteString(s)
			tmpFile.Close()
			tmpPath := tmpFile.Name()

			prefix := lines[:maxPrefixLines]
			suffix := lines[totalLines-maxSuffixLines:]
			omitted := totalLines - maxLines
			result := strings.Join(prefix, "\n")
			result += fmt.Sprintf("\n\n... (%d lines omitted) ...\n", omitted)
			result += fmt.Sprintf("Full output written to: %s\n\n", tmpPath)
			result += strings.Join(suffix, "\n")
			return result
		}
		// Fallback: just truncate without temp file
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
	s = strings.ReplaceAll(s, "\"", "&quot;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func strPtr(s string) *string {
	return &s
}
