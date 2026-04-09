package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

// ProposalGenerator turns a diagnosis prompt into a fix proposal.
type ProposalGenerator func(ctx context.Context, prompt string) (string, error)

// TestRunResult captures one executed test command.
type TestRunResult struct {
	Kind     string   `json:"kind"`
	Command  []string `json:"command"`
	Passed   bool     `json:"passed"`
	ExitCode int      `json:"exit_code"`
	Output   string   `json:"output,omitempty"`
}

// Diagnosis summarizes the current state of a managed tool.
type Diagnosis struct {
	Metadata    ManagedToolMetadata `json:"metadata"`
	Structure   StructureReport     `json:"structure"`
	Spec        string              `json:"spec,omitempty"`
	Failures    []FailureRecord     `json:"failures,omitempty"`
	Programs    []ProgramAttempt    `json:"programs,omitempty"`
	TestRuns    []TestRunResult     `json:"test_runs,omitempty"`
	Summary     string              `json:"summary"`
	FixPrompt   string              `json:"fix_prompt"`
	Proposal    string              `json:"proposal,omitempty"`
	ProposalErr string              `json:"proposal_error,omitempty"`
}

// DiagnoseOptions controls managed tool diagnosis behavior.
type DiagnoseOptions struct {
	RepoRoot           string
	IncludeIntegration bool
	FailureLimit       int
	ProgramStore       *ProgramAttemptStore
	ProposalGenerator  ProposalGenerator
}

// DiagnoseManagedTool builds a diagnosis bundle for a managed tool.
func DiagnoseManagedTool(ctx context.Context, registry *Registry, name domain.ToolName, failureStore *FailureStore, opts DiagnoseOptions) (*Diagnosis, error) {
	if registry == nil {
		return nil, fmt.Errorf("registry is required")
	}
	meta, ok := registry.GetManaged(name)
	if !ok {
		return nil, fmt.Errorf("managed tool %q not found", name)
	}
	if err := meta.Validate(); err != nil {
		return nil, err
	}
	repoRoot := opts.RepoRoot
	if strings.TrimSpace(repoRoot) == "" {
		repoRoot, _ = os.Getwd()
	}
	structure := ValidateManagedToolStructure(repoRoot, meta)

	specBytes, err := os.ReadFile(meta.ResolvedSpecPath(repoRoot))
	if err != nil {
		return nil, fmt.Errorf("read spec: %w", err)
	}

	var failures []FailureRecord
	if failureStore != nil {
		failures, err = failureStore.List(FailureFilter{
			ToolNames: []domain.ToolName{name},
			Limit:     max(1, opts.FailureLimit),
		})
		if err != nil {
			return nil, err
		}
	}
	var programs []ProgramAttempt
	if opts.ProgramStore != nil && name == domain.ToolName("tool_proxy") {
		programs, _ = opts.ProgramStore.List(ProgramAttemptFilter{ToolName: name, Limit: 5})
	}

	testRuns, err := runManagedToolTests(ctx, meta, repoRoot, opts.IncludeIntegration)
	if err != nil {
		return nil, err
	}

	diag := &Diagnosis{
		Metadata:  meta,
		Structure: structure,
		Spec:      strings.TrimSpace(string(specBytes)),
		Failures:  failures,
		Programs:  programs,
		TestRuns:  testRuns,
	}
	diag.Summary = summarizeDiagnosis(diag)
	diag.FixPrompt = BuildDiagnosisPrompt(diag)

	if opts.ProposalGenerator != nil && shouldGenerateProposal(diag) {
		proposal, proposalErr := opts.ProposalGenerator(ctx, diag.FixPrompt)
		if proposalErr != nil {
			diag.ProposalErr = proposalErr.Error()
		} else {
			diag.Proposal = strings.TrimSpace(proposal)
		}
	}

	return diag, nil
}

func runManagedToolTests(ctx context.Context, meta ManagedToolMetadata, repoRoot string, includeIntegration bool) ([]TestRunResult, error) {
	commands := meta.TestCommands(repoRoot, includeIntegration)
	results := make([]TestRunResult, 0, len(commands))
	for _, command := range commands {
		result := TestRunResult{
			Kind:    command.Kind,
			Command: append([]string(nil), command.Command...),
		}
		if len(command.Command) == 0 {
			results = append(results, result)
			continue
		}
		cmd := exec.CommandContext(ctx, command.Command[0], command.Command[1:]...)
		cmd.Dir = command.Dir
		out, err := cmd.CombinedOutput()
		result.Output = truncateForRecord(string(out), 12000)
		if err == nil {
			result.Passed = true
			results = append(results, result)
			continue
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
		} else {
			result.ExitCode = -1
		}
		results = append(results, result)
	}
	return results, nil
}

// BuildDiagnosisPrompt creates the AI-facing repair prompt from a diagnosis bundle.
func BuildDiagnosisPrompt(diag *Diagnosis) string {
	var b strings.Builder
	b.WriteString("You are fixing a managed Juju tool.\n")
	b.WriteString("Return a concise repair proposal with sections: Root Cause, Code Changes, Tests.\n\n")
	b.WriteString("Tool:\n")
	b.WriteString(fmt.Sprintf("- name: %s\n", diag.Metadata.Name))
	b.WriteString(fmt.Sprintf("- package: %s\n", diag.Metadata.Package))
	b.WriteString(fmt.Sprintf("- structure: %s\n", diag.Structure.Summary()))
	if len(diag.Metadata.ImplementationFiles) > 0 {
		b.WriteString("- likely files:\n")
		for _, file := range diag.Metadata.ImplementationFiles {
			b.WriteString("  - " + file + "\n")
		}
	}
	if len(diag.Metadata.RepairHints) > 0 {
		b.WriteString("- repair hints:\n")
		for _, hint := range diag.Metadata.RepairHints {
			b.WriteString("  - " + hint + "\n")
		}
	}
	if repair := diag.Metadata.RepairGlobs(); len(repair) > 0 {
		b.WriteString("- allowed repair globs:\n")
		for _, item := range repair {
			b.WriteString("  - " + item + "\n")
		}
	}

	b.WriteString("\nSpec:\n")
	b.WriteString(diag.Spec)
	b.WriteString("\n\nStructure validation:\n")
	if diag.Structure.Valid {
		b.WriteString("OK\n")
	} else {
		for _, item := range diag.Structure.MissingFiles {
			b.WriteString("- missing file: " + item + "\n")
		}
		for _, item := range diag.Structure.UnexpectedFiles {
			b.WriteString("- unexpected file: " + item + "\n")
		}
		if diag.Structure.MissingUnitTests {
			b.WriteString("- missing unit tests\n")
		}
		for _, item := range diag.Structure.InvalidOwnedGlobs {
			b.WriteString("- invalid owned glob: " + item + "\n")
		}
		for _, item := range diag.Structure.InvalidRepairGlobs {
			b.WriteString("- invalid repair glob: " + item + "\n")
		}
		for _, item := range diag.Structure.Errors {
			b.WriteString("- error: " + item + "\n")
		}
	}
	b.WriteString("\n\nRecent runtime failures:\n")
	if len(diag.Failures) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, failure := range diag.Failures {
			b.WriteString(fmt.Sprintf("- %s call_id=%s cwd=%s\n", failure.RecordedAt.Format(timeLayout), failure.CallID, failure.CWD))
			if len(failure.Arguments) > 0 {
				b.WriteString("  arguments: " + truncateForRecord(string(failure.Arguments), 1200) + "\n")
			}
			if failure.ErrorText != "" {
				b.WriteString("  error: " + truncateForRecord(failure.ErrorText, 2000) + "\n")
			}
		}
	}
	if len(diag.Programs) > 0 {
		b.WriteString("\nRecent synthesized programs:\n")
		for _, program := range diag.Programs {
			b.WriteString(fmt.Sprintf("- %s outcome=%s summary=%s\n", program.ID, program.Outcome, truncateForRecord(program.Summary, 160)))
			if program.Error != "" {
				b.WriteString("  error: " + truncateForRecord(program.Error, 200) + "\n")
			}
		}
	}

	b.WriteString("\nTest runs:\n")
	for _, run := range diag.TestRuns {
		status := "PASS"
		if !run.Passed {
			status = fmt.Sprintf("FAIL(exit=%d)", run.ExitCode)
		}
		b.WriteString(fmt.Sprintf("- [%s] %s %s\n", status, run.Kind, strings.Join(run.Command, " ")))
		if run.Output != "" {
			b.WriteString(run.Output)
			if !strings.HasSuffix(run.Output, "\n") {
				b.WriteString("\n")
			}
		}
	}

	return strings.TrimSpace(b.String())
}

func summarizeDiagnosis(diag *Diagnosis) string {
	failedTests := 0
	for _, run := range diag.TestRuns {
		if !run.Passed {
			failedTests++
		}
	}
	switch {
	case !diag.Structure.Valid && failedTests > 0 && len(diag.Failures) > 0:
		return fmt.Sprintf("Structure validation failed, %d test command(s) failed, and %d recent runtime failure(s) were recorded.", failedTests, len(diag.Failures))
	case !diag.Structure.Valid:
		return "Structure validation failed for the managed tool package."
	case len(diag.Programs) > 0 && len(diag.Failures) > 0:
		return fmt.Sprintf("%d recent runtime failure(s) and %d synthesized fallback program attempt(s) were recorded.", len(diag.Failures), len(diag.Programs))
	case failedTests > 0 && len(diag.Failures) > 0:
		return fmt.Sprintf("%d test command(s) failed and %d recent runtime failure(s) were recorded.", failedTests, len(diag.Failures))
	case failedTests > 0:
		return fmt.Sprintf("%d test command(s) failed. No recent runtime failures were recorded.", failedTests)
	case len(diag.Failures) > 0:
		return fmt.Sprintf("All current tests passed, but %d recent runtime failure(s) were recorded.", len(diag.Failures))
	default:
		return "All current tests passed and no recent runtime failures were recorded."
	}
}

func shouldGenerateProposal(diag *Diagnosis) bool {
	for _, run := range diag.TestRuns {
		if !run.Passed {
			return true
		}
	}
	return len(diag.Failures) > 0
}

const timeLayout = time.RFC3339
