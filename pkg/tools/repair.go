package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

type RepairGenerator func(ctx context.Context, prompt string) (*RepairProposal, error)

type RepairPolicy struct {
	IncludeIntegration   bool
	RequireStructurePass bool
	AllowDependencyWrite bool
	RequireChanges       bool
}

type RepairRequest struct {
	ToolName     domain.ToolName
	FailureID    string
	RepoRoot     string
	FailureStore *FailureStore
	RepairStore  *RepairStore
	Generator    RepairGenerator
	Policy       RepairPolicy
}

type RepairResult struct {
	Attempt RepairAttempt
}

func ExecuteRepair(ctx context.Context, registry *Registry, req RepairRequest) (*RepairResult, error) {
	if registry == nil {
		return nil, fmt.Errorf("registry is required")
	}
	meta, ok := registry.GetManaged(req.ToolName)
	if !ok {
		return nil, fmt.Errorf("managed tool %q not found", req.ToolName)
	}
	if err := meta.Validate(); err != nil {
		return nil, err
	}
	if req.Generator == nil {
		return nil, fmt.Errorf("repair generator is required")
	}
	if strings.TrimSpace(req.RepoRoot) == "" {
		return nil, fmt.Errorf("repo root is required")
	}
	if !req.Policy.AllowDependencyWrite {
		meta.DependencyGlobs = nil
	}

	attempt := RepairAttempt{
		ID:              domain.NewNodeID().String(),
		ToolName:        req.ToolName,
		RepoRoot:        req.RepoRoot,
		CreatedAt:       time.Now().UTC(),
		StructureBefore: ValidateManagedToolStructure(req.RepoRoot, meta),
	}
	if req.Policy.RequireStructurePass && !attempt.StructureBefore.Valid {
		attempt.Outcome = RepairOutcomeFailedStructure
		attempt.Error = "structure validation failed before repair"
		attempt.Summary = attempt.StructureBefore.Summary()
		attempt.CompletedAt = time.Now().UTC()
		if req.RepairStore != nil {
			_ = req.RepairStore.Record(attempt)
		}
		return &RepairResult{Attempt: attempt}, fmt.Errorf("managed tool %q violates strict structure rules", req.ToolName)
	}

	var failureIDs []string
	if req.FailureStore != nil {
		if req.FailureID != "" {
			record, err := req.FailureStore.Get(req.FailureID)
			if err == nil && record != nil {
				failureIDs = append(failureIDs, record.ID)
			}
		} else {
			items, err := req.FailureStore.List(FailureFilter{ToolNames: []domain.ToolName{req.ToolName}, Limit: 5})
			if err == nil {
				for _, item := range items {
					failureIDs = append(failureIDs, item.ID)
				}
			}
		}
	}
	attempt.FailureIDs = failureIDs

	diag, err := DiagnoseManagedTool(ctx, registry, req.ToolName, req.FailureStore, DiagnoseOptions{
		RepoRoot:           req.RepoRoot,
		IncludeIntegration: req.Policy.IncludeIntegration,
		FailureLimit:       max(1, len(failureIDs)),
	})
	if err != nil {
		attempt.Outcome = RepairOutcomeFailedModel
		attempt.Error = err.Error()
		attempt.CompletedAt = time.Now().UTC()
		if req.RepairStore != nil {
			_ = req.RepairStore.Record(attempt)
		}
		return &RepairResult{Attempt: attempt}, err
	}

	worktreePath, err := createRepairWorktree(req.RepoRoot, req.ToolName, attempt.ID)
	if err != nil {
		attempt.Outcome = RepairOutcomeFailedApply
		attempt.Error = err.Error()
		attempt.CompletedAt = time.Now().UTC()
		if req.RepairStore != nil {
			_ = req.RepairStore.Record(attempt)
		}
		return &RepairResult{Attempt: attempt}, err
	}
	attempt.WorktreePath = worktreePath

	prompt := buildRepairExecutionPrompt(diag)
	attempt.PromptHash = hashText(prompt)
	proposal, err := req.Generator(ctx, prompt)
	if err != nil {
		attempt.Outcome = RepairOutcomeFailedModel
		attempt.Error = err.Error()
		attempt.CompletedAt = time.Now().UTC()
		if req.RepairStore != nil {
			_ = req.RepairStore.Record(attempt)
		}
		return &RepairResult{Attempt: attempt}, err
	}
	if proposal == nil || len(proposal.Files) == 0 {
		attempt.Outcome = RepairOutcomeNoChanges
		attempt.Summary = "repair proposal returned no file changes"
		attempt.CompletedAt = time.Now().UTC()
		if req.RepairStore != nil {
			_ = req.RepairStore.Record(attempt)
		}
		return &RepairResult{Attempt: attempt}, fmt.Errorf("repair proposal returned no file changes")
	}

	changedFiles := make([]string, 0, len(proposal.Files))
	for _, file := range proposal.Files {
		changedFiles = append(changedFiles, filepath.ToSlash(strings.TrimSpace(file.Path)))
	}
	if err := ValidateRepairPaths(changedFiles, meta); err != nil {
		attempt.Outcome = RepairOutcomeFailedApply
		attempt.Error = err.Error()
		attempt.ChangedFiles = changedFiles
		attempt.CompletedAt = time.Now().UTC()
		if req.RepairStore != nil {
			_ = req.RepairStore.Record(attempt)
		}
		return &RepairResult{Attempt: attempt}, err
	}
	for _, file := range proposal.Files {
		target := filepath.Join(worktreePath, filepath.FromSlash(strings.TrimSpace(file.Path)))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			attempt.Outcome = RepairOutcomeFailedApply
			attempt.Error = err.Error()
			attempt.ChangedFiles = changedFiles
			attempt.CompletedAt = time.Now().UTC()
			if req.RepairStore != nil {
				_ = req.RepairStore.Record(attempt)
			}
			return &RepairResult{Attempt: attempt}, err
		}
		if err := os.WriteFile(target, []byte(file.Content), 0o644); err != nil {
			attempt.Outcome = RepairOutcomeFailedApply
			attempt.Error = err.Error()
			attempt.ChangedFiles = changedFiles
			attempt.CompletedAt = time.Now().UTC()
			if req.RepairStore != nil {
				_ = req.RepairStore.Record(attempt)
			}
			return &RepairResult{Attempt: attempt}, err
		}
	}
	attempt.ChangedFiles = changedFiles

	attempt.StructureAfter = ValidateManagedToolStructure(worktreePath, meta)
	if !attempt.StructureAfter.Valid {
		attempt.Outcome = RepairOutcomeFailedStructure
		attempt.Summary = attempt.StructureAfter.Summary()
		attempt.CompletedAt = time.Now().UTC()
		if req.RepairStore != nil {
			_ = req.RepairStore.Record(attempt)
		}
		return &RepairResult{Attempt: attempt}, fmt.Errorf("structure validation failed after repair")
	}

	testRuns, err := runManagedToolTests(ctx, meta, worktreePath, req.Policy.IncludeIntegration)
	if err != nil {
		attempt.Outcome = RepairOutcomeFailedTests
		attempt.Error = err.Error()
		attempt.TestRuns = testRuns
		attempt.CompletedAt = time.Now().UTC()
		if req.RepairStore != nil {
			_ = req.RepairStore.Record(attempt)
		}
		return &RepairResult{Attempt: attempt}, err
	}
	attempt.TestRuns = testRuns
	for _, run := range testRuns {
		if !run.Passed {
			attempt.Outcome = RepairOutcomeFailedTests
			attempt.Summary = "repair changes did not pass validation harness"
			attempt.CompletedAt = time.Now().UTC()
			if req.RepairStore != nil {
				_ = req.RepairStore.Record(attempt)
			}
			return &RepairResult{Attempt: attempt}, fmt.Errorf("repair changes did not pass validation harness")
		}
	}

	attempt.Outcome = RepairOutcomeValidated
	attempt.Summary = strings.TrimSpace(proposal.Summary)
	if attempt.Summary == "" {
		attempt.Summary = "validated repair worktree created"
	}
	attempt.CompletedAt = time.Now().UTC()
	if req.RepairStore != nil {
		_ = req.RepairStore.Record(attempt)
	}
	return &RepairResult{Attempt: attempt}, nil
}

func buildRepairExecutionPrompt(diag *Diagnosis) string {
	var b strings.Builder
	b.WriteString(BuildDiagnosisPrompt(diag))
	b.WriteString("\n\nReturn JSON only with this shape:\n")
	b.WriteString(`{"summary":"short summary","files":[{"path":"repo/relative/path","content":"complete file content"}]}`)
	b.WriteString("\nRules:\n")
	b.WriteString("- Modify only files within allowed repair globs.\n")
	b.WriteString("- Return complete contents for each changed file.\n")
	b.WriteString("- Do not delete required files.\n")
	b.WriteString("- Keep schema and output invariants intact.\n")
	return b.String()
}

func createRepairWorktree(repoRoot string, toolName domain.ToolName, attemptID string) (string, error) {
	homeDir, _ := os.UserHomeDir()
	baseDir := filepath.Join(homeDir, ".juju", "tool_repairs", "worktrees")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return "", fmt.Errorf("create repair worktree dir: %w", err)
	}
	path := filepath.Join(baseDir, sanitizeWorktreeName(string(toolName))+"-"+attemptID[:8])
	cmd := exec.Command("git", "-C", repoRoot, "worktree", "add", "--detach", path, "HEAD")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("create repair worktree: %s", strings.TrimSpace(string(out)))
	}
	return path, nil
}

func sanitizeWorktreeName(value string) string {
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_")
	return replacer.Replace(value)
}

func hashText(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
