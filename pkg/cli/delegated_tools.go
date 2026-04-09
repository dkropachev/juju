package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/orchestrator"
	"github.com/dkropachev/juju/pkg/review"
	"github.com/dkropachev/juju/pkg/runtime/composite"
	runtimefs "github.com/dkropachev/juju/pkg/runtime/fs"
	introspectservice "github.com/dkropachev/juju/pkg/runtime/introspect"
	toolproxyruntime "github.com/dkropachev/juju/pkg/runtime/toolproxy"
	artifacttool "github.com/dkropachev/juju/pkg/tools/artifact"
	"github.com/dkropachev/juju/pkg/tools/delegate"
	tracelifecycle "github.com/dkropachev/juju/pkg/tools/trace_symbol_lifecycle"
	verifytool "github.com/dkropachev/juju/pkg/tools/verify"
)

const delegatedToolOutputTokenBudget = 600
const delegatedForceWriteMarker = "<force_write_pass>"
const delegatedWriteFilesMarker = "<write_candidate_files>"
const delegatedForceTrackedWriteMarker = "<force_tracked_write_pass>"

var xmlAttrPattern = regexp.MustCompile(`([a-zA-Z_]+)="([^"]*)"`)
var structuralCodePattern = regexp.MustCompile(`^\s*(@|package\s+|import\s+|public\s+|private\s+|protected\s+|class\s+|interface\s+|enum\s+|record\s+|func\s+|def\s+|type\s+|const\s+|var\s+|return\b|if\b|for\b|while\b|switch\b|case\b|catch\b|throw\b|throws\b)`)
var camelIdentifierPattern = regexp.MustCompile(`\b[A-Z][a-z0-9]+(?:[A-Z][A-Za-z0-9]+)+\b`)
var pathReferencePattern = regexp.MustCompile(`(?:^|[\s` + "`" + `"'(])([A-Za-z0-9_./-]+\.[A-Za-z0-9_]+)`)
var artifactHandlePattern = regexp.MustCompile(`artifact://[a-f0-9]+`)

func (a *App) availableToolDefinitions() []domain.ToolDefinition {
	if a.config.ToolProxyOnly {
		return a.toolProxyOnlyDefinitions()
	}
	if a.config.AgentToolsOnly {
		return a.delegatingToolDefinitions()
	}
	return a.registeredToolDefinitions()
}

func (a *App) systemInfoBlock() string {
	var block string
	if a.config.AgentToolsOnly {
		block = buildDelegatingSystemInfoBlock(a.env)
	} else {
		block = buildSystemInfoBlock(a.env)
	}
	if a.reviewRuntime != nil && a.reviewRuntime.HasActive() {
		return block + "\n\n" + a.reviewRuntime.SystemPromptBlock()
	}
	return block
}

func (a *App) allToolDefinitions() []domain.ToolDefinition {
	return a.registeredToolDefinitions()
}

func (a *App) toolProxyOnlyDefinitions() []domain.ToolDefinition {
	var defs []domain.ToolDefinition
	for _, td := range a.registeredToolDefinitions() {
		if td.Name == "tool_proxy" {
			defs = append(defs, td)
		}
	}
	return defs
}

func (a *App) registeredToolDefinitions() []domain.ToolDefinition {
	return append([]domain.ToolDefinition(nil), a.toolRegistry.GetDefinitions()...)
}

func (a *App) nonDelegatingToolDefinitions() []domain.ToolDefinition {
	var defs []domain.ToolDefinition
	for _, td := range a.registeredToolDefinitions() {
		if isDelegatingToolName(td.Name) {
			continue
		}
		defs = append(defs, td)
	}
	return defs
}

func (a *App) delegatedInnerToolDefinitions(toolName domain.ToolName) []domain.ToolDefinition {
	all := a.nonDelegatingToolDefinitions()
	allowed := delegatedInnerToolNames(toolName)
	if len(allowed) == 0 {
		return all
	}

	var defs []domain.ToolDefinition
	for _, td := range all {
		if _, ok := allowed[td.Name]; ok {
			defs = append(defs, td)
		}
	}
	return defs
}

func (a *App) delegatingToolDefinitions() []domain.ToolDefinition {
	var defs []domain.ToolDefinition
	for _, td := range a.toolRegistry.GetDefinitions() {
		if isDelegatingToolName(td.Name) {
			defs = append(defs, td)
		}
	}
	return defs
}

func delegatedInnerToolNames(toolName domain.ToolName) map[domain.ToolName]struct{} {
	switch toolName {
	case delegate.InvestigateToolName:
		return toolNameSet(
			"artifact",
			"ide",
			"tool_proxy",
			"verify",
		)
	case delegate.ImplementToolName:
		return toolNameSet(
			"artifact",
			"ide",
			"tool_proxy",
			"verify",
		)
	default:
		return nil
	}
}

func toolNameSet(names ...string) map[domain.ToolName]struct{} {
	out := make(map[domain.ToolName]struct{}, len(names))
	for _, name := range names {
		out[domain.ToolName(name)] = struct{}{}
	}
	return out
}

func isDelegatingToolName(name domain.ToolName) bool {
	return name == delegate.InvestigateToolName || name == delegate.ImplementToolName
}

func (a *App) runDelegatedToolTask(ctx context.Context, toolName domain.ToolName, prompt string) (*delegate.RunResult, error) {
	return a.runDelegatedToolTaskAttempt(ctx, toolName, prompt, 0)
}

func (a *App) runDelegatedToolTaskAttempt(ctx context.Context, toolName domain.ToolName, prompt string, fallbackAttempt int) (*delegate.RunResult, error) {
	agent := delegatedWorkerAgent(toolName, a.env, a.config.ToolProxyStage)
	conv := domain.NewConversation()
	recorder := domain.NewSessionRecorder(conv.ID, a.secrets)
	a.attachRecorderDebug(recorder, string(toolName))
	innerDefs := a.delegatedInnerToolDefinitions(toolName)
	plan := a.loadCompositePlan(toolName, prompt)
	if plan == nil {
		return nil, fmt.Errorf("failed to build composite plan for %s", toolName)
	}
	replayService := introspectservice.NewService(func() introspectservice.Snapshot {
		return introspectservice.Snapshot{
			ModelID:        a.config.ModelID,
			ConversationID: conv.ID.String(),
		}
	})

	conv.Context = &domain.Context{
		Tools:       innerDefs,
		Temperature: agent.Temperature,
		TopP:        agent.TopP,
		TopK:        agent.TopK,
		MaxTokens:   agent.MaxTokens,
	}

	recorder.RecordSessionStart(string(toolName), a.config.ModelID, a.config.BaseURL, a.env.CWD, domain.DetectGitInfo(a.env.CWD))
	recorder.RecordToolDefinitions(innerDefs)
	recorder.RecordContextConfig(agent.Temperature, agent.MaxTokens, agent.TopP, agent.TopK, agent.Reasoning)

	systemPrompt := delegatedWorkerSystemPrompt(toolName, a.env, a.config.ToolProxyStage)
	conv.Context.AppendSystemMessage(systemPrompt)
	recorder.RecordSystemPrompt(domain.RoleSystem, systemPrompt)

	rendered := a.renderDelegatedToolPrompt(toolName, prompt, plan.Steps)
	conv.Context.AppendUserMessage(rendered)
	recorder.RecordUserMessage(prompt, rendered)
	a.persistDelegatedSessionSnapshot(recorder, replayService)

	if !shouldSkipCompositeShortcut(toolName, prompt) {
		if result, handled, err := a.tryExecuteCompositePlan(ctx, plan); handled {
			if result != nil && result.ConversationID == (domain.ConversationID{}) {
				result.ConversationID = conv.ID
			}
			if a.sessionStore != nil {
				rec := recorder.Finish()
				if rec.HasUserMessages() {
					analytics := &domain.SessionAnalytics{
						ReplayItems: replayService.ReplayItemsSnapshot(),
					}
					_ = a.sessionStore.SaveWithAnalytics(rec, analytics)
				}
			}
			return result, err
		}
	}

	collector := &delegatedRunCollector{}
	artifactCollector := &delegatedArtifactCollector{}
	orch := orchestrator.New(orchestrator.Config{
		Provider:        a.prov,
		Conversation:    conv,
		Environment:     a.env,
		ToolDefinitions: innerDefs,
		Agent:           *agent,
		ToolHandler: func(ctx context.Context, tc domain.ToolCallFull) domain.ToolResult {
			if isDelegatingToolName(tc.Name) {
				return domain.NewToolResult(tc.Name, tc.CallID, domain.NewErrorToolOutput("delegating tools are not available inside delegated runs"))
			}
			if _, ok := delegatedInnerToolNames(toolName)[tc.Name]; !ok {
				return domain.NewToolResult(tc.Name, tc.CallID, domain.NewErrorToolOutput(fmt.Sprintf("tool %s is not available in %s runs", tc.Name, toolName)))
			}
			result := a.toolRegistry.Execute(ctx, tc)
			a.recordToolFallbackAttempts(recorder, result, false)
			return a.compressDelegatedToolResult(conv.ID, tc, result, artifactCollector)
		},
		ResponseHandler: collector.Handle,
		Recorder:        recorder,
		FallbackHandler: a.fallbackResolver,
		RequestObserver: func(reqCtx *domain.Context) {
			replayService.RecordReplay(reqCtx)
		},
		Checkpoint: func() {
			a.persistDelegatedSessionSnapshot(recorder, replayService)
		},
	})

	err := orch.Run(ctx)

	if a.sessionStore != nil {
		rec := recorder.Finish()
		if rec.HasUserMessages() {
			analytics := &domain.SessionAnalytics{
				ReplayItems: replayService.ReplayItemsSnapshot(),
			}
			if saveErr := a.sessionStore.SaveWithAnalytics(rec, analytics); saveErr != nil {
				fmt.Fprintf(os.Stderr, "Warning: failed to save delegated session: %v\n", saveErr)
			}
		}
	}

	if err != nil {
		if a.config.Fallback.Enabled && fallbackAttempt < max(1, a.config.Fallback.ToolMaxAttempts) && a.fallbackResolver != nil {
			req := domain.FallbackRequest{
				Layer:      domain.FallbackLayerTool,
				Trigger:    domain.FallbackTriggerToolFailure,
				Attempt:    fallbackAttempt + 1,
				ToolName:   toolName,
				Prompt:     prompt,
				Context:    fmt.Sprintf("%s run failed: %v\nsummary:%s", toolName, err, collector.FinalSummary()),
				AllowWrite: toolName == delegate.ImplementToolName,
			}
			decision, fbErr := a.fallbackResolver(ctx, req)
			attempt := domain.FallbackAttempt{
				Layer:    req.Layer,
				Trigger:  req.Trigger,
				Attempt:  req.Attempt,
				ToolName: req.ToolName,
			}
			if fbErr != nil {
				attempt.Outcome = domain.FallbackOutcomeError
				attempt.Summary = fbErr.Error()
			} else if decision != nil {
				attempt.Outcome = decision.Outcome
				attempt.Summary = firstNonEmpty(decision.Summary, decision.StopReason, "delegated fallback completed")
			} else {
				attempt.Outcome = domain.FallbackOutcomeNoop
				attempt.Summary = "delegated fallback returned no decision"
			}
			a.emitFallbackAttempt(recorder, attempt, false)
			if decision != nil {
				switch decision.Outcome {
				case domain.FallbackOutcomeRetrySameLayer, domain.FallbackOutcomeDecompose:
					if strings.TrimSpace(decision.Prompt) != "" && strings.TrimSpace(decision.Prompt) != strings.TrimSpace(prompt) {
						return a.runDelegatedToolTaskAttempt(ctx, toolName, decision.Prompt, fallbackAttempt+1)
					}
				case domain.FallbackOutcomeStop:
					return nil, fmt.Errorf("%s fallback stopped: %s", toolName, firstNonEmpty(decision.StopReason, decision.Summary))
				}
			}
		}
		return nil, fmt.Errorf("%s run failed: %w", toolName, err)
	}

	summary := collector.FinalSummary()
	if summary == "" {
		summary = "Completed with no textual summary."
	}
	if toolName == delegate.ImplementToolName && strings.TrimSpace(summary) == "Completed with no textual summary." {
		if synth := summarizeWorkingTreeChanges(a.env.CWD); synth != "" {
			summary = synth
		}
	}
	if toolName == delegate.ImplementToolName && collector.SuccessfulWrites() == 0 && !strings.Contains(prompt, delegatedForceWriteMarker) {
		retryPrompt := prompt + "\n\n" + delegatedForceWriteMarker + "\nYou have not made any successful file modifications yet. Continue the implementation now. Do not finish until you either perform at least one real repository write and run validation, or report a concrete blocker that prevented any write."
		if files := collector.ReadFiles(); len(files) > 0 {
			retryPrompt += "\n" + delegatedWriteFilesMarker + "\nPrefer modifying one of these files now:\n- " + strings.Join(files, "\n- ")
		}
		retryPrompt += "\nDo not spend more turns on discovery unless a write attempt fails for a specific reason. Use area=file with action=conditional-write or action=write."
		return a.runDelegatedToolTaskAttempt(ctx, toolName, retryPrompt, fallbackAttempt)
	}
	if toolName == delegate.ImplementToolName && shouldRequireTrackedWrite(prompt) && !strings.Contains(prompt, delegatedForceTrackedWriteMarker) {
		hasTracked, currentStatus := hasTrackedModifications(a.env.CWD)
		if !hasTracked {
			retryPrompt := prompt + "\n\n" + delegatedForceTrackedWriteMarker + "\nThe previous implementation pass did not modify any existing tracked files. Continue now by patching the existing implementation and tests. Creating only new files is insufficient for this issue/story task."
			if files := collector.ReadFiles(); len(files) > 0 {
				retryPrompt += "\nPrefer patching one of these existing files:\n- " + strings.Join(files, "\n- ")
			}
			if currentStatus != "" {
				retryPrompt += "\nCurrent git status:\n" + currentStatus
			}
			retryPrompt += "\nFor existing files, use tool_proxy with area=file, action=conditional-write, constraints.old_string, constraints.new_string, and return=status."
			return a.runDelegatedToolTaskAttempt(ctx, toolName, retryPrompt, fallbackAttempt)
		}
	}
	if toolName == delegate.ImplementToolName && shouldRequireTrackedWrite(prompt) {
		hasTracked, currentStatus := hasTrackedModifications(a.env.CWD)
		if !hasTracked {
			if currentStatus != "" {
				return nil, fmt.Errorf("implement run finished without tracked file modifications; current git status:\n%s", currentStatus)
			}
			return nil, fmt.Errorf("implement run finished without tracked file modifications")
		}
	}
	if toolName == delegate.ImplementToolName {
		if err := a.runPreferredRepoValidation(ctx); err != nil {
			return nil, err
		}
	}

	return &delegate.RunResult{
		ConversationID: conv.ID,
		Summary:        summary,
		TotalTokens:    collector.TotalTokens(),
		ToolCalls:      collector.ToolCalls(),
		Turns:          collector.Turns(),
		Plan:           plan.Steps,
		Findings:       buildDelegatedFindings(summary, artifactCollector.Items()),
		Artifacts:      artifactCollector.Items(),
		NextStep:       delegatedNextStep(toolName, artifactCollector.Items()),
	}, nil
}

func shouldSkipCompositeShortcut(toolName domain.ToolName, prompt string) bool {
	if toolName != delegate.ImplementToolName {
		return false
	}
	return true
}

func shouldRequireTrackedWrite(prompt string) bool {
	lower := strings.ToLower(prompt)
	return len(extractGitHubIssueRefs(prompt)) > 0 ||
		strings.Contains(lower, "issue #") ||
		strings.Contains(lower, "acceptance criteria") ||
		strings.Contains(lower, "user story")
}

func hasTrackedModifications(cwd string) (bool, string) {
	cmd := exec.Command("git", "-C", cwd, "status", "--short")
	out, err := cmd.Output()
	if err != nil {
		return false, ""
	}
	status := strings.TrimSpace(string(out))
	if status == "" {
		return false, ""
	}
	for _, line := range strings.Split(status, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "?? ") {
			continue
		}
		if strings.TrimSpace(line) != "" {
			return true, status
		}
	}
	return false, status
}

func (a *App) runPreferredRepoValidation(ctx context.Context) error {
	commands := preferredValidationCommands(a.repoValidationCommands())
	if len(commands) == 0 {
		return nil
	}
	for _, command := range commands {
		cmd := exec.CommandContext(ctx, a.env.Shell, "-c", command.Command)
		cmd.Dir = a.env.CWD
		out, err := cmd.CombinedOutput()
		if err != nil {
			text := strings.TrimSpace(string(out))
			if text == "" {
				text = err.Error()
			}
			return fmt.Errorf("validation command failed (%s from %s %s/%s): %s", command.Command, command.SourceFile, command.Event, command.Kind, text)
		}
	}
	return nil
}

func preferredValidationCommands(commands []review.RepoValidationCommand) []review.RepoValidationCommand {
	if len(commands) == 0 {
		return nil
	}
	byKind := map[string]review.RepoValidationCommand{}
	for _, event := range []string{"pull_request", "push", "unknown"} {
		for _, kind := range []string{"lint", "compile", "unit"} {
			for _, command := range commands {
				if !command.LocalSafe {
					continue
				}
				if command.Event == event && command.Kind == kind {
					key := event + ":" + kind
					if existing, ok := byKind[key]; !ok || betterValidationCommand(command, existing) {
						byKind[key] = command
					}
				}
			}
		}
	}
	keys := []string{"pull_request:lint", "pull_request:compile", "pull_request:unit", "push:lint", "push:compile", "push:unit", "unknown:lint", "unknown:compile", "unknown:unit"}
	var out []review.RepoValidationCommand
	seen := map[string]struct{}{}
	for _, key := range keys {
		command, ok := byKind[key]
		if !ok {
			continue
		}
		if _, dup := seen[command.Command]; dup {
			continue
		}
		seen[command.Command] = struct{}{}
		out = append(out, command)
	}
	return out
}

func betterValidationCommand(candidate, current review.RepoValidationCommand) bool {
	switch {
	case current.Command == "":
		return true
	case candidate.AvgDurationMs > 0 && current.AvgDurationMs == 0:
		return true
	case candidate.AvgDurationMs > 0 && current.AvgDurationMs > 0 && candidate.AvgDurationMs < current.AvgDurationMs:
		return true
	case candidate.ObservedRuns > current.ObservedRuns && candidate.AvgDurationMs == current.AvgDurationMs:
		return true
	default:
		return false
	}
}

func summarizeWorkingTreeChanges(cwd string) string {
	cmd := exec.Command("git", "-C", cwd, "status", "--short")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	status := strings.TrimSpace(string(out))
	if status == "" {
		return ""
	}
	lines := strings.Split(status, "\n")
	if len(lines) > 8 {
		lines = lines[:8]
	}
	return "Applied repository changes:\n" + strings.Join(lines, "\n")
}

func (a *App) loadCompositePlan(toolName domain.ToolName, prompt string) *composite.Plan {
	if a == nil {
		return nil
	}
	if a.compositeCache == nil {
		return composite.BuildPlan(string(toolName), a.env.CWD, prompt)
	}
	plan := composite.BuildPlan(string(toolName), a.env.CWD, prompt)
	if cached, ok, err := a.compositeCache.Get(string(toolName), plan.NormalizedPrompt, plan.RepoFingerprint); err == nil && ok {
		return cached
	}
	_ = a.compositeCache.Put(plan)
	return plan
}

func (a *App) tryExecuteCompositePlan(ctx context.Context, plan *composite.Plan) (*delegate.RunResult, bool, error) {
	if a == nil || a.compositeExecutor == nil || plan == nil {
		return nil, false, nil
	}
	result, handled, err := a.compositeExecutor.Execute(ctx, plan)
	if err != nil || !handled || result == nil {
		return nil, handled, err
	}
	if a.compositeCache != nil {
		plan.CandidateFiles = append([]string(nil), result.CandidateFiles...)
		plan.TargetFile = result.TargetFile
		plan.VerificationTargets = append([]string(nil), result.VerificationTargets...)
		plan.FallbackReason = result.FallbackReason
		_ = a.compositeCache.Put(plan)
	}
	if plan.Tool == "implement" && result.TargetFile != "" && result.FallbackReason == "" {
		edited, editErr := a.runBoundedImplementEdit(ctx, plan, result)
		if editErr == nil && edited != nil {
			return &delegate.RunResult{
				ConversationID: edited.ConversationID,
				Summary:        edited.Summary,
				TotalTokens:    edited.TotalTokens,
				ToolCalls:      edited.ToolCalls,
				Turns:          edited.Turns,
				Plan:           edited.Plan,
				CandidateFiles: edited.CandidateFiles,
				TargetFile:     edited.TargetFile,
				VerifyTargets:  edited.VerificationTargets,
				FallbackReason: edited.FallbackReason,
				Checks:         edited.Checks,
				Findings:       edited.Findings,
				Artifacts:      edited.Artifacts,
				NextStep:       edited.RecommendedNextStep,
			}, true, nil
		}
		if editErr != nil {
			result.FallbackReason = editErr.Error()
			result.RecommendedNextStep = "Analyzer resolved a target, but bounded edit generation failed. Narrow the prompt or inspect the plan artifact."
		}
	}
	return &delegate.RunResult{
		ConversationID: result.ConversationID,
		Summary:        result.Summary,
		TotalTokens:    result.TotalTokens,
		ToolCalls:      result.ToolCalls,
		Turns:          result.Turns,
		Plan:           result.Plan,
		CandidateFiles: result.CandidateFiles,
		TargetFile:     result.TargetFile,
		VerifyTargets:  result.VerificationTargets,
		FallbackReason: result.FallbackReason,
		Checks:         result.Checks,
		Findings:       result.Findings,
		Artifacts:      result.Artifacts,
		NextStep:       result.RecommendedNextStep,
	}, true, nil
}

type boundedEdit struct {
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
	Reason    string `json:"reason,omitempty"`
}

type boundedEditPlan struct {
	Summary                  string        `json:"summary"`
	Edits                    []boundedEdit `json:"edits"`
	VerificationExpectations []string      `json:"verification_expectations,omitempty"`
}

func (a *App) runBoundedImplementEdit(ctx context.Context, plan *composite.Plan, analyzed *domain.CompositeResult) (*domain.CompositeResult, error) {
	if analyzed.TargetFile == "" || analyzed.FallbackReason != "" {
		fallback := cloneCompositeResult(analyzed)
		fallback.FallbackReason = "missing uniquely resolved target file"
		fallback.RecommendedNextStep = "Analyzer did not resolve one safe target file. Narrow the prompt or inspect the ranked candidates."
		fallback.Checks = append(fallback.Checks, domain.CompositeCheck{
			Name:   "bounded_edit_validation",
			Status: "fail",
			Detail: fallback.FallbackReason,
		})
		return fallback, nil
	}
	content, err := os.ReadFile(analyzed.TargetFile)
	if err != nil {
		return nil, fmt.Errorf("read target file: %w", err)
	}
	_ = a.fsService.Read(&runtimefs.ReadInput{FilePath: analyzed.TargetFile})

	editPlan, usage, err := a.generateBoundedEditPlan(ctx, plan, analyzed, string(content))
	if err != nil {
		fallback := cloneCompositeResult(analyzed)
		fallback.FallbackReason = fmt.Sprintf("bounded edit generation failed: %v", err)
		fallback.RecommendedNextStep = "Analyzer resolved a target, but bounded edit generation failed. Narrow the prompt or inspect the plan artifact."
		fallback.Checks = append(fallback.Checks, domain.CompositeCheck{
			Name:   "bounded_edit_generation",
			Status: "fail",
			Detail: fallback.FallbackReason,
		})
		return fallback, nil
	}
	if err := validateBoundedEditPlan(analyzed, string(content), editPlan); err != nil {
		fallback := cloneCompositeResult(analyzed)
		fallback.FallbackReason = err.Error()
		fallback.RecommendedNextStep = "Analyzer resolved a target, but bounded edit validation failed. Narrow the prompt or inspect the plan artifact."
		fallback.Checks = append(fallback.Checks, domain.CompositeCheck{
			Name:   "bounded_edit_validation",
			Status: "fail",
			Detail: err.Error(),
		})
		return fallback, nil
	}
	finalContent, err := applyBoundedEdits(string(content), editPlan.Edits)
	if err != nil {
		return nil, fmt.Errorf("apply bounded edits in memory: %w", err)
	}
	for _, expected := range expectedBoundedEditStrings(editPlan) {
		if !strings.Contains(finalContent, expected) {
			fallback := cloneCompositeResult(analyzed)
			fallback.FallbackReason = fmt.Sprintf("verification expectation %q was not satisfied by the bounded edit plan", expected)
			fallback.RecommendedNextStep = "Analyzer resolved a target, but the bounded edit expectations were inconsistent. Narrow the prompt or inspect the plan artifact."
			fallback.Checks = append(fallback.Checks, domain.CompositeCheck{
				Name:   "bounded_edit_expectations",
				Status: "fail",
				Detail: fallback.FallbackReason,
			})
			return fallback, nil
		}
	}

	for _, edit := range editPlan.Edits {
		out := a.fsService.Patch(&runtimefs.PatchInput{
			FilePath:  analyzed.TargetFile,
			OldString: edit.OldString,
			NewString: edit.NewString,
		})
		if out.IsError {
			msg := "patch failed"
			if len(out.Values) > 0 && out.Values[0].Text != nil {
				msg = *out.Values[0].Text
			}
			return nil, fmt.Errorf("%s", msg)
		}
	}
	verifyContent, err := os.ReadFile(analyzed.TargetFile)
	if err != nil {
		return nil, fmt.Errorf("verify target file: %w", err)
	}
	appliedContent := string(verifyContent)
	for _, expected := range expectedBoundedEditStrings(editPlan) {
		if !strings.Contains(appliedContent, expected) {
			return nil, fmt.Errorf("verification failed after patch: expected string %q not found", expected)
		}
	}
	if appliedContent != finalContent {
		return nil, fmt.Errorf("verification failed after patch: on-disk content diverged from planned bounded edits")
	}

	findings := append([]domain.CompositeFinding(nil), analyzed.Findings...)
	findings = append(findings, domain.CompositeFinding{
		Title:      filepath.Base(analyzed.TargetFile),
		Detail:     editPlan.Summary,
		Confidence: "medium",
	})

	totalTokens := 0
	if usage != nil {
		totalTokens = usage.TotalTokenCount()
	}
	return &domain.CompositeResult{
		Status:              "completed",
		Tool:                plan.Tool,
		ConversationID:      domain.NewConversationID(),
		Summary:             editPlan.Summary,
		TotalTokens:         totalTokens,
		ToolCalls:           1,
		Turns:               1,
		Plan:                analyzed.Plan,
		CandidateFiles:      analyzed.CandidateFiles,
		TargetFile:          analyzed.TargetFile,
		VerificationTargets: analyzed.VerificationTargets,
		Checks: []domain.CompositeCheck{{
			Name:   "bounded_edit_apply",
			Status: "pass",
			Detail: fmt.Sprintf("Applied %d bounded edits and verified %d expected strings.", len(editPlan.Edits), len(expectedBoundedEditStrings(editPlan))),
		}},
		Findings:            findings,
		Artifacts:           analyzed.Artifacts,
		RecommendedNextStep: "Run the suggested verification targets to confirm the bounded edit.",
	}, nil
}

func cloneCompositeResult(result *domain.CompositeResult) *domain.CompositeResult {
	if result == nil {
		return &domain.CompositeResult{}
	}
	cloned := *result
	cloned.Plan = append([]domain.CompositePlanStep(nil), result.Plan...)
	cloned.CandidateFiles = append([]string(nil), result.CandidateFiles...)
	cloned.VerificationTargets = append([]string(nil), result.VerificationTargets...)
	cloned.Checks = append([]domain.CompositeCheck(nil), result.Checks...)
	cloned.Findings = append([]domain.CompositeFinding(nil), result.Findings...)
	cloned.Artifacts = append([]domain.ArtifactRef(nil), result.Artifacts...)
	return &cloned
}

func (a *App) generateBoundedEditPlan(ctx context.Context, plan *composite.Plan, analyzed *domain.CompositeResult, content string) (*boundedEditPlan, *domain.Usage, error) {
	prompt := buildBoundedEditPrompt(plan, analyzed, content)
	msgs, errs := a.prov.ChatStream(ctx, &domain.Context{
		Messages: []domain.MessageEntry{
			{
				ContextMessage: domain.ContextMessage{Text: &domain.TextMessage{
					Role:    domain.RoleSystem,
					Content: "You generate a safe bounded edit plan as JSON only. Return keys summary, edits, and optional verification_expectations. edits must be a non-empty array of objects with old_string, new_string, and optional reason. Do not include markdown fences.",
				}},
			},
			{
				ContextMessage: domain.ContextMessage{Text: &domain.TextMessage{
					Role:    domain.RoleUser,
					Content: prompt,
				}},
			},
		},
	})
	var contentBuilder strings.Builder
	var usage *domain.Usage
	for msg := range msgs {
		if msg.Content != "" {
			contentBuilder.WriteString(msg.Content)
		}
		if msg.Usage != nil {
			usage = msg.Usage
		}
	}
	select {
	case err := <-errs:
		if err != nil {
			return nil, nil, fmt.Errorf("generate bounded edit plan: %w", err)
		}
	default:
	}
	var out boundedEditPlan
	raw := strings.TrimSpace(contentBuilder.String())
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, usage, fmt.Errorf("decode bounded edit JSON: %w: %s", err, raw)
	}
	return &out, usage, nil
}

func buildBoundedEditPrompt(plan *composite.Plan, analyzed *domain.CompositeResult, content string) string {
	var b strings.Builder
	b.WriteString("Task:\n")
	b.WriteString(plan.Prompt)
	b.WriteString("\n\nTarget file:\n")
	b.WriteString(analyzed.TargetFile)
	b.WriteString("\n\nCurrent content:\n")
	b.WriteString(content)
	if len(analyzed.Artifacts) > 0 {
		b.WriteString("\n\nArtifacts:\n")
		for _, artifact := range analyzed.Artifacts {
			b.WriteString("- ")
			b.WriteString(artifact.Handle)
			if artifact.Summary != "" {
				b.WriteString(": ")
				b.WriteString(artifact.Summary)
			}
			b.WriteByte('\n')
		}
	}
	if len(analyzed.VerificationTargets) > 0 {
		b.WriteString("\nVerification targets:\n")
		for _, target := range analyzed.VerificationTargets {
			b.WriteString("- ")
			b.WriteString(target)
			b.WriteByte('\n')
		}
	}
	b.WriteString("\nConstraints:\n")
	b.WriteString("- Edit only the target file.\n")
	b.WriteString("- Produce the smallest safe edit set.\n")
	b.WriteString("- Each old_string must match exactly one location in the current content.\n")
	b.WriteString("- Return JSON only with keys summary, edits, and optional verification_expectations.\n")
	return b.String()
}

func (a *App) runUnclosedInstancesComposite(ctx context.Context, className string) (*domain.CompositeResult, error) {
	if a == nil || a.compositeExecutor == nil {
		return nil, fmt.Errorf("composite executor is not available")
	}
	plan := composite.BuildPlan("find_unclosed_instances", a.env.CWD, fmt.Sprintf("find where instance of %s is not closed properly", className))
	plan.Tool = "find_unclosed_instances"
	plan.Analyzer = composite.AnalyzerSpec{
		Kind: composite.AnalyzerKindUnclosedInstances,
		Parameters: map[string]string{
			"class_name": className,
		},
	}
	plan.Steps = []domain.CompositePlanStep{
		{Title: "Scan constructors", Objective: fmt.Sprintf("Find source files that instantiate %s.", className), Kind: "scan"},
		{Title: "Check close handling", Objective: "Compare constructor-like and close-like usage patterns.", Kind: "analysis"},
		{Title: "Return suspects", Objective: "Return suspicious files and artifact-backed evidence.", Kind: "report"},
	}
	result, handled, err := a.compositeExecutor.Execute(ctx, plan)
	if err != nil {
		return nil, err
	}
	if !handled || result == nil {
		return nil, fmt.Errorf("no analyzer available for %s", className)
	}
	result.Tool = "find_unclosed_instances"
	return result, nil
}

func (a *App) runTraceSymbolLifecycleComposite(ctx context.Context, symbol string) (*domain.CompositeResult, error) {
	if a == nil || a.compositeExecutor == nil {
		return nil, fmt.Errorf("composite executor is not available")
	}
	plan := composite.BuildPlan("trace_symbol_lifecycle", a.env.CWD, fmt.Sprintf("trace lifecycle of symbol %s", symbol))
	plan.Tool = "trace_symbol_lifecycle"
	plan.Analyzer = composite.AnalyzerSpec{
		Kind: composite.AnalyzerKindSymbolLifecycle,
		Parameters: map[string]string{
			"symbol": symbol,
		},
	}
	plan.Steps = []domain.CompositePlanStep{
		{Title: "Find lifecycle sites", Objective: fmt.Sprintf("Find constructors, use sites, and close/dispose patterns for %s.", symbol), Kind: "scan"},
		{Title: "Rank lifecycle evidence", Objective: "Return suspicious lifecycle files and evidence.", Kind: "analysis"},
		{Title: "Report lifecycle", Objective: "Return lifecycle findings and artifact handles.", Kind: "report"},
	}
	result, handled, err := a.compositeExecutor.Execute(ctx, plan)
	if err != nil {
		return nil, err
	}
	if !handled || result == nil {
		return nil, fmt.Errorf("no analyzer available for %s", symbol)
	}
	result.Tool = string(tracelifecycle.ToolName)
	return result, nil
}

func (a *App) runVerifyComposite(ctx context.Context, input *verifytool.Input) (*domain.CompositeResult, error) {
	if a == nil || a.compositeExecutor == nil {
		return nil, fmt.Errorf("composite executor is not available")
	}
	prompt := buildVerifyPrompt(input)
	plan := composite.BuildPlan("verify", a.env.CWD, prompt)
	plan.Tool = "verify"
	plan.Analyzer = composite.AnalyzerSpec{
		Kind: composite.AnalyzerKindVerifyTargets,
		Parameters: map[string]string{
			"target_file":          input.TargetFile,
			"verification_targets": strings.Join(input.VerificationTargets, "\n"),
			"artifact_handles":     strings.Join(input.ArtifactHandles, "\n"),
			"expected_strings":     strings.Join(input.ExpectedStrings, "\n"),
			"expected_symbols":     strings.Join(input.ExpectedSymbols, "\n"),
		},
	}
	plan.Steps = []domain.CompositePlanStep{
		{Title: "Check target", Objective: "Confirm the primary target file exists and is readable.", Kind: "verification"},
		{Title: "Run focused verification", Objective: "Check expected strings, expected symbols, and focused test targets using artifact-backed evidence.", Kind: "verification"},
		{Title: "Report verdict", Objective: "Return compact verification findings and evidence handles.", Kind: "report"},
	}
	result, handled, err := a.compositeExecutor.Execute(ctx, plan)
	if err != nil {
		return nil, err
	}
	if !handled || result == nil {
		return nil, fmt.Errorf("no verify analyzer available")
	}
	result.Tool = string(verifytool.ToolName)
	return result, nil
}

func buildVerifyPrompt(input *verifytool.Input) string {
	var b strings.Builder
	if input.TargetFile != "" {
		b.WriteString("verify target ")
		b.WriteString(input.TargetFile)
	}
	if len(input.VerificationTargets) > 0 {
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		b.WriteString("verification targets: ")
		b.WriteString(strings.Join(input.VerificationTargets, ", "))
	}
	if len(input.ArtifactHandles) > 0 {
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		b.WriteString("artifacts: ")
		b.WriteString(strings.Join(input.ArtifactHandles, ", "))
	}
	if len(input.ExpectedStrings) > 0 {
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		b.WriteString("expected strings: ")
		b.WriteString(strings.Join(input.ExpectedStrings, ", "))
	}
	if len(input.ExpectedSymbols) > 0 {
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		b.WriteString("expected symbols: ")
		b.WriteString(strings.Join(input.ExpectedSymbols, ", "))
	}
	return b.String()
}

type boundedEditSpan struct {
	start int
	end   int
}

func validateBoundedEditPlan(analyzed *domain.CompositeResult, content string, editPlan *boundedEditPlan) error {
	if analyzed == nil || analyzed.TargetFile == "" || analyzed.FallbackReason != "" {
		return fmt.Errorf("missing uniquely resolved target file")
	}
	if editPlan == nil || len(editPlan.Edits) == 0 {
		return fmt.Errorf("model did not produce any bounded edits")
	}

	spans := make([]boundedEditSpan, 0, len(editPlan.Edits))
	for i, edit := range editPlan.Edits {
		if strings.TrimSpace(edit.OldString) == "" || strings.TrimSpace(edit.NewString) == "" {
			return fmt.Errorf("edit %d is empty", i+1)
		}
		if edit.OldString == edit.NewString {
			return fmt.Errorf("edit %d has identical old/new strings", i+1)
		}
		if strings.Count(content, edit.OldString) != 1 {
			return fmt.Errorf("edit %d does not resolve uniquely in target file", i+1)
		}
		start := strings.Index(content, edit.OldString)
		spans = append(spans, boundedEditSpan{start: start, end: start + len(edit.OldString)})
	}

	sort.Slice(spans, func(i, j int) bool {
		return spans[i].start < spans[j].start
	})
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end {
			return fmt.Errorf("bounded edit plan contains overlapping edits")
		}
	}
	return nil
}

func applyBoundedEdits(content string, edits []boundedEdit) (string, error) {
	updated := content
	for i, edit := range edits {
		if strings.Count(updated, edit.OldString) != 1 {
			return "", fmt.Errorf("edit %d no longer resolves uniquely during sequential apply", i+1)
		}
		updated = strings.Replace(updated, edit.OldString, edit.NewString, 1)
	}
	return updated, nil
}

func expectedBoundedEditStrings(plan *boundedEditPlan) []string {
	seen := make(map[string]struct{}, len(plan.Edits)+len(plan.VerificationExpectations))
	var out []string
	for _, edit := range plan.Edits {
		if edit.NewString == "" {
			continue
		}
		if _, ok := seen[edit.NewString]; ok {
			continue
		}
		seen[edit.NewString] = struct{}{}
		out = append(out, edit.NewString)
	}
	for _, expected := range plan.VerificationExpectations {
		expected = strings.TrimSpace(expected)
		if expected == "" {
			continue
		}
		if _, ok := seen[expected]; ok {
			continue
		}
		seen[expected] = struct{}{}
		out = append(out, expected)
	}
	return out
}

func (a *App) readArtifactTool(input *artifacttool.Input) (domain.ToolOutput, error) {
	if a == nil || a.artifactStore == nil {
		return domain.NewErrorToolOutput("artifact store is not available"), nil
	}
	mode := input.Mode
	if mode == "" {
		mode = "summary"
	}
	switch mode {
	case "summary", "metadata":
		ref, _, err := a.artifactStore.GetText(input.Handle)
		if err != nil {
			return domain.NewErrorToolOutput(err.Error()), nil
		}
		out, err := json.MarshalIndent(ref, "", "  ")
		if err != nil {
			return domain.NewErrorToolOutput(err.Error()), nil
		}
		return domain.NewTextToolOutput(string(out)), nil
	case "slice":
		head := 6
		tail := 4
		if input.HeadLines != nil && *input.HeadLines > 0 {
			head = *input.HeadLines
		}
		if input.TailLines != nil && *input.TailLines > 0 {
			tail = *input.TailLines
		}
		ref, excerpt, err := a.artifactStore.ReadSlice(input.Handle, head, tail)
		if err != nil {
			return domain.NewErrorToolOutput(err.Error()), nil
		}
		payload := map[string]any{
			"artifact": ref,
			"excerpt":  excerpt,
		}
		out, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return domain.NewErrorToolOutput(err.Error()), nil
		}
		return domain.NewTextToolOutput(string(out)), nil
	default:
		return domain.NewErrorToolOutput(fmt.Sprintf("unknown artifact mode: %s", mode)), nil
	}
}

func (a *App) persistDelegatedSessionSnapshot(recorder *domain.SessionRecorder, replayService *introspectservice.Service) {
	if a.sessionStore == nil || recorder == nil {
		return
	}
	rec := recorder.Snapshot()
	if rec == nil || !rec.HasUserMessages() {
		return
	}
	analytics := &domain.SessionAnalytics{}
	if replayService != nil {
		analytics.ReplayItems = replayService.ReplayItemsSnapshot()
	}
	if err := a.sessionStore.SaveWithAnalytics(rec, analytics); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to persist delegated checkpoint: %v\n", err)
	}
}

func (a *App) initialToolChoiceForPrompt(userInput string) *domain.ToolChoice {
	lower := strings.ToLower(strings.TrimSpace(userInput))
	if a.config.ToolProxyOnly {
		choice := domain.ToolChoice("tool_proxy")
		return &choice
	}
	switch {
	case lower == "implement" || strings.HasPrefix(lower, "implement "):
		choice := domain.ToolChoice(delegate.ImplementToolName)
		return &choice
	case lower == "investigate" || strings.HasPrefix(lower, "investigate "):
		choice := domain.ToolChoice(delegate.InvestigateToolName)
		return &choice
	case !a.config.AgentToolsOnly:
		return nil
	}

	switch classifyDelegatedPrompt(userInput) {
	case delegate.ImplementToolName:
		choice := domain.ToolChoice(delegate.ImplementToolName)
		return &choice
	case delegate.InvestigateToolName:
		choice := domain.ToolChoice(delegate.InvestigateToolName)
		return &choice
	default:
		return nil
	}
}

func delegatedWorkerAgent(toolName domain.ToolName, env domain.Environment, toolProxyStage string) *domain.Agent {
	maxRequests := 6
	if toolName == delegate.ImplementToolName {
		maxRequests = 80
	}
	maxFailures := 3
	return &domain.Agent{
		ID:                    string(toolName),
		SystemPrompt:          delegatedWorkerSystemPrompt(toolName, env, toolProxyStage),
		MaxRequestsPerTurn:    &maxRequests,
		MaxToolFailurePerTurn: &maxFailures,
	}
}

func delegatedCoordinatorAgent(env domain.Environment) *domain.Agent {
	maxRequests := 100
	maxFailures := 3
	systemPrompt := `You are Juju's coordinator agent.

You only have two tools available at the top level:
- investigate: use it for debugging, codebase exploration, reading, tracing, and root-cause analysis
- implement: use it for code changes, commands, tests, and validation

Each delegated tool call runs in its own private context with the full Juju toolset. Use that to keep the main conversation compact.

Operating rules:
- If the user asked for edits, fixes, implementation, commands, tests, or validation, call implement first.
- If the location is unclear, you may use investigate once before the first implement call. Do not chain multiple investigate calls before the first implement unless the previous investigate explicitly failed to locate the target.
- Use investigate first for read-only lookup, debugging, tracing, or architecture questions.
- After the first successful implement call, prefer continuing with implement instead of switching back to investigate unless a new blocker appears.
- Keep delegated prompts specific and concise.
- Synthesize delegated results for the user instead of dumping raw tool output.
- Never pretend you inspected or changed something unless a delegated run actually did it.`

	return &domain.Agent{
		ID:                    "juju",
		Title:                 "Coordinate work through delegated tool runs",
		Description:           "Coordinator agent that keeps the top-level context small by delegating exploration and implementation into isolated runs.",
		SystemPrompt:          systemPrompt,
		MaxToolFailurePerTurn: &maxFailures,
		MaxRequestsPerTurn:    &maxRequests,
	}
}

func delegatedWorkerSystemPrompt(toolName domain.ToolName, env domain.Environment, toolProxyStage string) string {
	var b strings.Builder
	stage := toolproxyruntime.NormalizeStage(toolProxyStage)
	switch toolName {
	case delegate.InvestigateToolName:
		b.WriteString("You are Juju's private investigation worker. You are answering another AI agent, not the end user.\n")
		b.WriteString("Use the available tools to gather evidence efficiently, keep the run focused, and avoid lasting repository changes.\n")
		b.WriteString("Return a concise final summary with findings, concrete evidence, and recommended next steps.\n")
	case delegate.ImplementToolName:
		b.WriteString("You are Juju's private implementation worker. You are answering another AI agent, not the end user.\n")
		b.WriteString("You may investigate, edit files, and run validation. Keep the run focused on the requested task.\n")
		b.WriteString("If the request is to implement, fix, or change behavior, do the code changes and validation in this run. Do not stop at planning or analysis unless you hit a real blocker such as missing credentials, missing files, failing infrastructure, or conflicting local changes.\n")
		b.WriteString("A run that only describes hypothetical edits is incomplete. Before finishing, either perform at least one real file modification or report a concrete blocker that prevented any write.\n")
		b.WriteString("For repository edits, use tool_proxy with area=file and action=conditional-write (or action=write when creating a new file). Do not use area=code for file modifications. Follow edits with validation.\n")
		if stage.AtLeast(toolproxyruntime.StagePrompt) {
			b.WriteString("When you need context from multiple files, gather them in one step instead of ping-ponging across repeated single-file reads.\n")
			b.WriteString("For file reads, prefer exact file paths, default to full content reads, and avoid rereading the same file in the same run unless a write changed it.\n")
			b.WriteString("Do not pass directories to file reads. Use a tree-style read for directories and use search only when you have an actual pattern.\n")
		}
		if stage.AtLeast(toolproxyruntime.StageBatch) {
			b.WriteString("For multiple file reads, prefer tool_proxy area=file action=read with constraints.paths=[...] so the runtime can bundle them.\n")
		}
		b.WriteString("For an existing file edit, call tool_proxy like this:\n")
		b.WriteString("- area=file\n- action=conditional-write\n- where=<existing file path>\n- constraints.old_string=<exact current snippet>\n- constraints.new_string=<replacement snippet>\n- return=status\n")
		b.WriteString("For a new file, call tool_proxy like this:\n")
		b.WriteString("- area=file\n- action=write\n- where=<new file path>\n- what=<full file contents>\n- return=status\n")
		b.WriteString("When working from an issue or story, prioritize patching existing implementation files and tests before adding any new file.\n")
		b.WriteString("Return a concise final summary with what changed, what was verified, and any remaining risks.\n")
	default:
		b.WriteString("You are Juju's private delegated worker. You are answering another AI agent, not the end user.\n")
	}
	b.WriteString(fmt.Sprintf("Working directory: %s\n", env.CWD))
	b.WriteString(fmt.Sprintf("Operating system: %s\n", env.OS))
	b.WriteString(fmt.Sprintf("Default shell: %s\n", env.Shell))
	b.WriteString("Keep intermediate narration minimal. Use tools instead of guessing.")
	return b.String()
}

func buildDelegatingSystemInfoBlock(env domain.Environment) string {
	var b strings.Builder
	b.WriteString("<system_information>\n")
	b.WriteString(fmt.Sprintf("<operating_system>%s</operating_system>\n", env.OS))
	b.WriteString(fmt.Sprintf("<current_working_directory>%s</current_working_directory>\n", env.CWD))
	b.WriteString(fmt.Sprintf("<default_shell>%s</default_shell>\n", env.Shell))
	b.WriteString(fmt.Sprintf("<home_directory>%s</home_directory>\n", env.HomeDir))
	b.WriteString("</system_information>\n\n")

	b.WriteString(`<tool_usage_instructions>
- You only have the ` + "`investigate`" + ` and ` + "`implement`" + ` tools.
- Use ` + "`investigate`" + ` for analysis, tracing, debugging, reading, and high-signal research.
- Use ` + "`implement`" + ` for edits, commands, tests, and validation.
- For edit/fix/change requests, start with ` + "`implement`" + `.
- Use at most one ` + "`investigate`" + ` before the first ` + "`implement`" + ` call unless the first investigation could not locate the target.
- Each delegated tool call has a separate private context and access to the full Juju toolset.
- Keep delegated prompts short, concrete, and outcome-oriented.
</tool_usage_instructions>

`)

	b.WriteString(`<non_negotiable_rules>
- Synthesize delegated results for the user; do not paste raw delegated XML unless necessary.
- Cite code references using ` + "`filepath:startLine`" + ` or ` + "`filepath:startLine-endLine`" + ` when relevant.
- Do only the requested work and keep the response concise.
</non_negotiable_rules>`)
	return b.String()
}

func classifyDelegatedPrompt(userInput string) domain.ToolName {
	lower := strings.ToLower(strings.TrimSpace(userInput))
	if lower == "" {
		return ""
	}

	editKeywords := []string{
		"fix", "edit", "change", "modify", "update", "replace",
		"rename", "delete", "remove", "create", "write", "patch",
		"add ", "implement", "refactor", "run test", "run tests",
	}
	for _, keyword := range editKeywords {
		if strings.Contains(lower, keyword) {
			return delegate.ImplementToolName
		}
	}

	for _, token := range strings.Fields(userInput) {
		trimmed := strings.Trim(token, "\"'.,:;()[]{}")
		if filepath.IsAbs(trimmed) {
			return delegate.ImplementToolName
		}
	}

	investigateKeywords := []string{
		"which", "what", "where", "why", "trace", "inspect",
		"investigate", "find", "search", "read-only", "explain",
		"understand", "summarize", "analyze",
	}
	for _, keyword := range investigateKeywords {
		if strings.Contains(lower, keyword) {
			return delegate.InvestigateToolName
		}
	}

	return ""
}

func (a *App) compressDelegatedToolResult(conversationID domain.ConversationID, tc domain.ToolCallFull, result domain.ToolResult, collector *delegatedArtifactCollector) domain.ToolResult {
	if tc.Name == "tool_proxy" {
		return result
	}
	if len(result.Output.Values) == 0 {
		return result
	}

	compressed := result
	for i, value := range compressed.Output.Values {
		if value.Text == nil {
			continue
		}
		if summary, artifactRef, changed := a.summarizeDelegatedToolText(conversationID, tc.Name, *value.Text); changed {
			compressed.Output.Values[i].Text = &summary
			if collector != nil && artifactRef.Handle != "" {
				collector.Record(artifactRef)
			}
		}
	}
	return compressed
}

func (a *App) summarizeDelegatedToolText(conversationID domain.ConversationID, toolName domain.ToolName, text string) (string, domain.ArtifactRef, bool) {
	estimated := domain.EstimateTokensFromBytes(len([]byte(text)))
	if estimated <= delegatedToolOutputTokenBudget {
		return text, domain.ArtifactRef{}, false
	}

	var artifactRef domain.ArtifactRef
	if a != nil && a.artifactStore != nil {
		ref, err := a.artifactStore.PutText(conversationID, string(toolName), map[string]string{
			"tool": string(toolName),
		}, text)
		if err == nil {
			artifactRef = ref
		}
	}

	switch toolName {
	case "read":
		return summarizeReadToolText(text, artifactRef, estimated), artifactRef, true
	case "shell":
		return summarizeCommandToolText("shell", text, artifactRef, estimated), artifactRef, true
	case "git":
		return summarizeCommandToolText("git", text, artifactRef, estimated), artifactRef, true
	case "fs_search":
		return summarizeSearchToolText(text, artifactRef, estimated), artifactRef, true
	default:
		return summarizeGenericToolText(string(toolName), text, artifactRef, estimated, "Output was compressed for context efficiency. Re-run the tool with a narrower scope if more detail is needed."), artifactRef, true
	}
}

func summarizeReadToolText(text string, artifact domain.ArtifactRef, estimated int) string {
	path := extractXMLAttr(text, "path")
	displayLines := extractXMLAttr(text, "display_lines")
	totalLines := extractXMLAttr(text, "total_lines")
	body := extractTagBody(text, "file")
	outline := buildReadOutline(body)
	excerpt := compressByLines(body, 4, 4)

	var b strings.Builder
	b.WriteString("<delegated_tool_result_summary tool=\"read\"")
	b.WriteString(fmt.Sprintf(" original_estimated_tokens=\"%d\"", estimated))
	if path != "" {
		b.WriteString(fmt.Sprintf(" path=\"%s\"", escapeXML(path)))
	}
	if displayLines != "" {
		b.WriteString(fmt.Sprintf(" display_lines=\"%s\"", escapeXML(displayLines)))
	}
	if totalLines != "" {
		b.WriteString(fmt.Sprintf(" total_lines=\"%s\"", escapeXML(totalLines)))
	}
	b.WriteString(">\n")
	if outline != "" {
		b.WriteString("  <outline>\n")
		b.WriteString(indentBlock(outline, "    "))
		b.WriteString("\n  </outline>\n")
	}
	appendArtifactRef(&b, artifact)
	b.WriteString("  <excerpt>\n")
	b.WriteString(indentBlock(excerpt, "    "))
	b.WriteString("\n  </excerpt>\n")
	b.WriteString("  <guidance>Output was compressed. Use the outline to choose a narrow line range to reread if you need implementation details.</guidance>\n")
	b.WriteString("</delegated_tool_result_summary>")
	return b.String()
}

func summarizeCommandToolText(kind, text string, artifact domain.ArtifactRef, estimated int) string {
	command := extractXMLAttr(text, "command")
	exitCode := extractXMLAttr(text, "exit_code")
	stdout := extractTagBody(text, "stdout")
	stderr := extractTagBody(text, "stderr")

	var pieces []string
	if stdout != "" {
		pieces = append(pieces, "[stdout]\n"+summarizeCommandStream(stdout))
	}
	if stderr != "" {
		pieces = append(pieces, "[stderr]\n"+summarizeCommandStream(stderr))
	}
	excerpt := strings.Join(pieces, "\n")

	var b strings.Builder
	b.WriteString(fmt.Sprintf("<delegated_tool_result_summary tool=\"%s\" original_estimated_tokens=\"%d\"", kind, estimated))
	if command != "" {
		b.WriteString(fmt.Sprintf(" command=\"%s\"", escapeXML(command)))
	}
	if exitCode != "" {
		b.WriteString(fmt.Sprintf(" exit_code=\"%s\"", escapeXML(exitCode)))
	}
	b.WriteString(">\n")
	if excerpt != "" {
		b.WriteString("  <excerpt>\n")
		b.WriteString(indentBlock(excerpt, "    "))
		b.WriteString("\n  </excerpt>\n")
	}
	appendArtifactRef(&b, artifact)
	b.WriteString("  <guidance>Output was compressed. Re-run a narrower command or pipe to grep/head/tail if specific details are needed.</guidance>\n")
	b.WriteString("</delegated_tool_result_summary>")
	return b.String()
}

func summarizeSearchToolText(text string, artifact domain.ArtifactRef, estimated int) string {
	grouped := summarizeSearchMatches(text)
	if grouped == "" {
		grouped = compressByLines(text, 10, 6)
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("<delegated_tool_result_summary tool=\"fs_search\" original_estimated_tokens=\"%d\">\n", estimated))
	b.WriteString("  <matches>\n")
	b.WriteString(indentBlock(grouped, "    "))
	b.WriteString("\n  </matches>\n")
	appendArtifactRef(&b, artifact)
	b.WriteString("  <guidance>Search output was compressed. Pick one candidate file/path from the matches and rerun a narrower search or read.</guidance>\n")
	b.WriteString("</delegated_tool_result_summary>")
	return b.String()
}

func summarizeGenericToolText(toolName, text string, artifact domain.ArtifactRef, estimated int, guidance string) string {
	excerpt := compressByLines(text, 12, 8)
	var b strings.Builder
	b.WriteString(fmt.Sprintf("<delegated_tool_result_summary tool=\"%s\" original_estimated_tokens=\"%d\">\n", escapeXML(toolName), estimated))
	appendArtifactRef(&b, artifact)
	b.WriteString("  <excerpt>\n")
	b.WriteString(indentBlock(excerpt, "    "))
	b.WriteString("\n  </excerpt>\n")
	b.WriteString(fmt.Sprintf("  <guidance>%s</guidance>\n", guidance))
	b.WriteString("</delegated_tool_result_summary>")
	return b.String()
}

func appendArtifactRef(b *strings.Builder, artifact domain.ArtifactRef) {
	if artifact.Handle == "" {
		return
	}
	b.WriteString(fmt.Sprintf("  <artifact handle=\"%s\" kind=\"%s\" bytes=\"%d\" />\n",
		escapeXML(artifact.Handle), escapeXML(artifact.Kind), artifact.ByteCount))
}

func compressByLines(text string, headCount, tailCount int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) <= headCount+tailCount+1 {
		return strings.TrimSpace(text)
	}

	var out []string
	out = append(out, lines[:headCount]...)
	out = append(out, fmt.Sprintf("... [%d lines omitted] ...", len(lines)-headCount-tailCount))
	out = append(out, lines[len(lines)-tailCount:]...)
	return strings.Join(out, "\n")
}

type numberedLine struct {
	Num  int
	Text string
}

func buildReadOutline(body string) string {
	numbered := parseNumberedLines(body)
	if len(numbered) == 0 {
		return compressByLines(body, 6, 4)
	}

	selected := map[int]numberedLine{}
	add := func(line numberedLine) {
		if len(strings.TrimSpace(line.Text)) == 0 {
			return
		}
		selected[line.Num] = line
	}

	for _, line := range numbered[:minInt(3, len(numbered))] {
		add(line)
	}
	for _, line := range numbered[maxInt(0, len(numbered)-3):] {
		add(line)
	}

	structuralAdded := 0
	for _, line := range numbered {
		if structuralAdded >= 10 {
			break
		}
		if isStructuralCodeLine(line.Text) {
			add(line)
			structuralAdded++
		}
	}

	for _, line := range sparseNumberedAnchors(numbered, 6) {
		add(line)
	}

	keys := make([]int, 0, len(selected))
	for key := range selected {
		keys = append(keys, key)
	}
	sort.Ints(keys)

	var lines []string
	for _, key := range keys {
		lines = append(lines, fmt.Sprintf("%d:%s", selected[key].Num, selected[key].Text))
	}
	return strings.Join(lines, "\n")
}

func parseNumberedLines(body string) []numberedLine {
	rawLines := strings.Split(strings.TrimSpace(body), "\n")
	out := make([]numberedLine, 0, len(rawLines))
	for _, raw := range rawLines {
		colon := strings.IndexByte(raw, ':')
		if colon <= 0 {
			continue
		}
		num, err := strconv.Atoi(raw[:colon])
		if err != nil {
			continue
		}
		out = append(out, numberedLine{
			Num:  num,
			Text: strings.TrimSpace(raw[colon+1:]),
		})
	}
	return out
}

func sparseNumberedAnchors(lines []numberedLine, count int) []numberedLine {
	if len(lines) == 0 || count <= 0 {
		return nil
	}
	if len(lines) <= count {
		return append([]numberedLine(nil), lines...)
	}

	out := make([]numberedLine, 0, count)
	lastIdx := -1
	for i := 1; i <= count; i++ {
		idx := i * (len(lines) - 1) / (count + 1)
		if idx == lastIdx || idx < 0 || idx >= len(lines) {
			continue
		}
		out = append(out, lines[idx])
		lastIdx = idx
	}
	return out
}

func isStructuralCodeLine(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	return structuralCodePattern.MatchString(line) ||
		strings.Contains(line, "Logger") ||
		strings.Contains(line, "nextAsURI") ||
		strings.Contains(line, "Affinity") ||
		strings.Contains(line, "Resolver") ||
		strings.Contains(line, "Interceptor")
}

func summarizeCommandStream(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 0 {
		return ""
	}

	var interesting []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if looksLikePathLine(trimmed) || looksLikeErrorLine(trimmed) || looksLikeStatusLine(trimmed) {
			interesting = append(interesting, trimmed)
		}
	}

	base := lines
	if len(interesting) > 0 {
		base = interesting
	}
	return compressByLines(strings.Join(base, "\n"), 12, 8)
}

func summarizeSearchMatches(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 0 {
		return ""
	}

	type matchInfo struct {
		Path    string
		Samples []string
	}
	var groups []matchInfo
	indexByPath := map[string]int{}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		path := detectSearchPath(trimmed)
		if path == "" {
			path = trimmed
		}
		idx, ok := indexByPath[path]
		if !ok {
			indexByPath[path] = len(groups)
			groups = append(groups, matchInfo{Path: path})
			idx = len(groups) - 1
		}
		if len(groups[idx].Samples) < 2 {
			groups[idx].Samples = append(groups[idx].Samples, trimmed)
		}
		if len(groups) >= 10 && len(groups[idx].Samples) >= 2 {
			continue
		}
	}

	var out []string
	maxGroups := minInt(8, len(groups))
	for i := 0; i < maxGroups; i++ {
		group := groups[i]
		out = append(out, group.Path)
		for _, sample := range group.Samples {
			if sample == group.Path {
				continue
			}
			out = append(out, "  "+sample)
		}
	}
	if len(groups) > maxGroups {
		out = append(out, fmt.Sprintf("... [%d additional candidate files omitted] ...", len(groups)-maxGroups))
	}
	return strings.Join(out, "\n")
}

func detectSearchPath(line string) string {
	for i := 0; i < len(line); i++ {
		if line[i] != '/' {
			continue
		}
		j := i
		for j < len(line) && line[j] != ':' && line[j] != ' ' && line[j] != '\t' {
			j++
		}
		return line[i:j]
	}
	return ""
}

func looksLikePathLine(line string) bool {
	return strings.HasPrefix(line, "/") || strings.Contains(line, ".java") || strings.Contains(line, ".go") || strings.Contains(line, ".txt")
}

func looksLikeErrorLine(line string) bool {
	lower := strings.ToLower(line)
	return strings.Contains(lower, "error") ||
		strings.Contains(lower, "exception") ||
		strings.Contains(lower, "failed") ||
		strings.Contains(lower, "no such file")
}

func looksLikeStatusLine(line string) bool {
	lower := strings.ToLower(line)
	return strings.Contains(lower, "warning") ||
		strings.Contains(lower, "info") ||
		strings.Contains(lower, "debug") ||
		strings.Contains(lower, "matches")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func extractTagBody(text, tag string) string {
	startMarker := "<" + tag
	start := strings.Index(text, startMarker)
	if start == -1 {
		return ""
	}
	afterStart := strings.Index(text[start:], ">")
	if afterStart == -1 {
		return ""
	}
	start += afterStart + 1
	endMarker := "</" + tag + ">"
	end := strings.Index(text[start:], endMarker)
	if end == -1 {
		return strings.TrimSpace(text[start:])
	}
	return strings.TrimSpace(text[start : start+end])
}

func extractXMLAttr(text, attr string) string {
	headerEnd := strings.Index(text, ">")
	if headerEnd == -1 {
		headerEnd = len(text)
	}
	header := text[:headerEnd]
	for _, match := range xmlAttrPattern.FindAllStringSubmatch(header, -1) {
		if len(match) == 3 && match[1] == attr {
			return match[2]
		}
	}
	return ""
}

func indentBlock(text, indent string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = indent + line
	}
	return strings.Join(lines, "\n")
}

func escapeXML(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	)
	return replacer.Replace(s)
}

func (a *App) normalizeDelegatedPrompt(prompt string) string {
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return prompt
	}

	hints := buildDelegatedPromptHints(prompt, cwd)
	if len(hints) == 0 {
		return prompt
	}

	var b strings.Builder
	b.WriteString(prompt)
	b.WriteString("\n\n<normalized_file_hints>\n")
	for _, hint := range hints {
		b.WriteString("- ")
		b.WriteString(hint)
		b.WriteByte('\n')
	}
	b.WriteString("</normalized_file_hints>")
	return b.String()
}

func (a *App) artifactContextBlock(prompt string) string {
	if a == nil || a.artifactStore == nil {
		return ""
	}
	handles := artifactHandlePattern.FindAllString(prompt, -1)
	handles = dedupeStrings(handles)
	if len(handles) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("<artifact_context>\n")
	for _, handle := range handles {
		ref, excerpt, err := a.artifactStore.ReadSlice(handle, 6, 4)
		if err != nil {
			b.WriteString(fmt.Sprintf("  <artifact handle=\"%s\" error=\"%s\" />\n", escapeXML(handle), escapeXML(err.Error())))
			continue
		}
		b.WriteString(fmt.Sprintf("  <artifact handle=\"%s\" kind=\"%s\">\n", escapeXML(ref.Handle), escapeXML(ref.Kind)))
		if ref.Summary != "" {
			b.WriteString(fmt.Sprintf("    <summary>%s</summary>\n", escapeXML(ref.Summary)))
		}
		if excerpt != "" {
			b.WriteString("    <excerpt>\n")
			b.WriteString(indentBlock(excerpt, "      "))
			b.WriteString("\n    </excerpt>\n")
		}
		b.WriteString("  </artifact>\n")
	}
	b.WriteString("</artifact_context>")
	return b.String()
}

func buildDelegatedPromptHints(prompt, cwd string) []string {
	paths, classes := collectPromptReferences(prompt)
	if len(paths) == 0 && len(classes) == 0 {
		return nil
	}

	files := collectSourceFiles(cwd)
	if len(files) == 0 {
		return nil
	}
	anchors := existingAnchorTerms(classes, files)

	var hints []string
	for _, ref := range paths {
		if fileExists(ref) || fileExists(filepath.Join(cwd, ref)) {
			continue
		}
		if replacement := findReplacementForPath(ref, files); replacement != "" {
			hints = append(hints, fmt.Sprintf("%s -> likely current file %s", ref, replacement))
		}
	}
	for _, className := range classes {
		if classExists(className, files) {
			continue
		}
		if replacement, reason := findReplacementForClass(className, anchors, files); replacement != "" {
			if reason != "" {
				hints = append(hints, fmt.Sprintf("%s -> likely current file %s (%s)", className, replacement, reason))
			} else {
				hints = append(hints, fmt.Sprintf("%s -> likely current file %s", className, replacement))
			}
		}
	}

	return dedupeStrings(hints)
}

func collectPromptReferences(prompt string) ([]string, []string) {
	pathSet := map[string]struct{}{}
	for _, match := range pathReferencePattern.FindAllStringSubmatch(prompt, -1) {
		if len(match) >= 2 {
			pathSet[match[1]] = struct{}{}
		}
	}
	var paths []string
	for path := range pathSet {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	classSet := map[string]struct{}{}
	for _, className := range camelIdentifierPattern.FindAllString(prompt, -1) {
		classSet[className] = struct{}{}
	}
	var classes []string
	for className := range classSet {
		classes = append(classes, className)
	}
	sort.Strings(classes)

	return paths, classes
}

type sourceFileInfo struct {
	Path      string
	Base      string
	BaseNoExt string
	Content   string
}

func collectSourceFiles(root string) []sourceFileInfo {
	var files []sourceFileInfo
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "target", "build", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".java", ".go", ".py", ".ts", ".tsx", ".rs", ".kt", ".scala":
		default:
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if len(content) > 128*1024 {
			content = content[:128*1024]
		}
		base := filepath.Base(path)
		files = append(files, sourceFileInfo{
			Path:      path,
			Base:      base,
			BaseNoExt: strings.TrimSuffix(base, filepath.Ext(base)),
			Content:   string(content),
		})
		return nil
	})
	return files
}

func existingAnchorTerms(classes []string, files []sourceFileInfo) []string {
	var out []string
	for _, className := range classes {
		if classExists(className, files) {
			out = append(out, className)
		}
	}
	return dedupeStrings(out)
}

func classExists(name string, files []sourceFileInfo) bool {
	for _, file := range files {
		if file.BaseNoExt == name || strings.Contains(file.Content, "class "+name) || strings.Contains(file.Content, "interface "+name) {
			return true
		}
	}
	return false
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func findReplacementForPath(ref string, files []sourceFileInfo) string {
	base := filepath.Base(ref)
	for _, file := range files {
		if file.Base == base {
			return file.Path
		}
	}
	return ""
}

func findReplacementForClass(name string, anchors []string, files []sourceFileInfo) (string, string) {
	type candidate struct {
		path   string
		score  int
		reason string
	}
	var best candidate
	nameTokens := splitCamelTokens(name)
	for _, file := range files {
		score := 0
		reasons := []string{}
		overlap := tokenOverlap(nameTokens, splitCamelTokens(file.BaseNoExt))
		if overlap > 0 {
			score += overlap * 3
			reasons = append(reasons, "token overlap")
		}
		for _, anchor := range anchors {
			if strings.Contains(file.Content, anchor) {
				score += 4
				reasons = append(reasons, "mentions "+anchor)
			}
		}
		if strings.HasSuffix(name, "Interceptor") && strings.Contains(strings.ToLower(file.BaseNoExt), "interceptor") {
			score += 2
		}
		if score > best.score {
			best = candidate{
				path:   file.Path,
				score:  score,
				reason: strings.Join(dedupeStrings(reasons), ", "),
			}
		}
	}
	if best.score < 4 {
		return "", ""
	}
	return best.path, best.reason
}

func splitCamelTokens(s string) []string {
	var tokens []string
	var current []rune
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' && len(current) > 0 {
			tokens = append(tokens, strings.ToLower(string(current)))
			current = current[:0]
		}
		current = append(current, r)
	}
	if len(current) > 0 {
		tokens = append(tokens, strings.ToLower(string(current)))
	}
	return tokens
}

func tokenOverlap(left, right []string) int {
	rightSet := make(map[string]struct{}, len(right))
	for _, token := range right {
		rightSet[token] = struct{}{}
	}
	score := 0
	for _, token := range left {
		if _, ok := rightSet[token]; ok {
			score++
		}
	}
	return score
}

func dedupeStrings(values []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func buildDelegatedPlan(toolName domain.ToolName, prompt string) []domain.CompositePlanStep {
	switch toolName {
	case delegate.InvestigateToolName:
		return []domain.CompositePlanStep{
			{Title: "Identify target", Objective: "Resolve the symbol/file/path that best matches the request.", Kind: "discovery"},
			{Title: "Gather evidence", Objective: "Use minimal tool calls to gather evidence and store bulky outputs as artifacts.", Kind: "analysis"},
			{Title: "Conclude", Objective: "Return concise findings plus evidence handles and a recommended next step.", Kind: "report"},
		}
	case delegate.ImplementToolName:
		return []domain.CompositePlanStep{
			{Title: "Resolve target", Objective: "Resolve the exact file or symbol to change, using hints and artifacts first.", Kind: "discovery"},
			{Title: "Edit code", Objective: "Apply the smallest concrete code changes needed to satisfy the request.", Kind: "implementation"},
			{Title: "Validate", Objective: "Run focused verification for the touched files and stop once you have a credible result.", Kind: "validation"},
			{Title: "Summarize", Objective: "Return what changed, what was verified, and any remaining risks.", Kind: "report"},
		}
	default:
		return []domain.CompositePlanStep{{Title: "Handle task", Objective: strings.TrimSpace(prompt), Kind: "generic"}}
	}
}

func (a *App) renderDelegatedToolPrompt(toolName domain.ToolName, prompt string, plan []domain.CompositePlanStep) string {
	prompt = strings.TrimSpace(prompt)
	prompt = a.normalizeDelegatedPrompt(prompt)
	currentDate := time.Now().Format("2006-01-02")

	var b strings.Builder
	b.WriteString("<delegated_task>\n")
	b.WriteString(fmt.Sprintf("<tool>%s</tool>\n", toolName))
	b.WriteString(fmt.Sprintf("<prompt>%s</prompt>\n", prompt))
	if len(plan) > 0 {
		b.WriteString("<plan>\n")
		for _, step := range plan {
			b.WriteString(fmt.Sprintf("  <step kind=\"%s\"><title>%s</title><objective>%s</objective></step>\n",
				escapeXML(step.Kind), escapeXML(step.Title), escapeXML(step.Objective)))
		}
		b.WriteString("</plan>\n")
	}
	if contextBlock := a.artifactContextBlock(prompt); contextBlock != "" {
		b.WriteString(contextBlock)
		b.WriteByte('\n')
	}
	b.WriteString("</delegated_task>\n")
	b.WriteString(fmt.Sprintf("<system_date>%s</system_date>", currentDate))
	return b.String()
}

type delegatedRunCollector struct {
	mu               sync.Mutex
	currentTurn      strings.Builder
	finalSummary     string
	totalTokens      int
	toolCalls        int
	turns            int
	writeActions     int
	successfulWrites int
	readFiles        []string
	pendingWrites    map[string]bool
}

type delegatedArtifactCollector struct {
	mu    sync.Mutex
	items []domain.ArtifactRef
}

func (c *delegatedArtifactCollector) Record(ref domain.ArtifactRef) {
	if ref.Handle == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, existing := range c.items {
		if existing.Handle == ref.Handle {
			return
		}
	}
	c.items = append(c.items, ref)
}

func (c *delegatedArtifactCollector) Items() []domain.ArtifactRef {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]domain.ArtifactRef, len(c.items))
	copy(out, c.items)
	return out
}

func buildDelegatedFindings(summary string, artifacts []domain.ArtifactRef) []domain.CompositeFinding {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return nil
	}
	finding := domain.CompositeFinding{
		Title:      "Composite result",
		Detail:     summary,
		Confidence: "medium",
	}
	for _, artifact := range artifacts {
		finding.EvidenceHandles = append(finding.EvidenceHandles, artifact.Handle)
	}
	return []domain.CompositeFinding{finding}
}

func delegatedNextStep(toolName domain.ToolName, artifacts []domain.ArtifactRef) string {
	if len(artifacts) == 0 {
		if toolName == delegate.InvestigateToolName {
			return "If more detail is needed, rerun investigate with a narrower prompt."
		}
		return ""
	}
	if toolName == delegate.InvestigateToolName {
		return "Use the artifact handles to drive a narrower follow-up investigation or hand them to implement."
	}
	return "Use the artifact handles only if implementation needs more evidence from the delegated run."
}

func (c *delegatedRunCollector) Handle(resp domain.ChatResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if resp.TaskMessage != nil {
		if resp.TaskMessage.Content != "" {
			c.currentTurn.WriteString(resp.TaskMessage.Content)
		}
		if resp.TaskMessage.Usage != nil {
			c.totalTokens += resp.TaskMessage.Usage.TotalTokenCount()
		}
		if resp.TaskMessage.FinishReason != nil {
			c.turns++
			text := strings.TrimSpace(c.currentTurn.String())
			if text != "" {
				c.finalSummary = text
			}
			c.currentTurn.Reset()
		}
	}

	if resp.ToolCallStart != nil {
		c.toolCalls++
		callID := ""
		if resp.ToolCallStart.ToolCall.CallID != nil {
			callID = *resp.ToolCallStart.ToolCall.CallID
		}
		if isWriteLikeToolCall(resp.ToolCallStart.ToolCall) {
			c.writeActions++
			if callID != "" {
				if c.pendingWrites == nil {
					c.pendingWrites = map[string]bool{}
				}
				c.pendingWrites[callID] = true
			}
		}
		if path := readLikeToolCallPath(resp.ToolCallStart.ToolCall); path != "" {
			c.recordReadFile(path)
		}
	}
	if resp.ToolCallEnd != nil {
		callID := ""
		if resp.ToolCallEnd.Result.CallID != nil {
			callID = *resp.ToolCallEnd.Result.CallID
		}
		if callID != "" && c.pendingWrites[callID] {
			delete(c.pendingWrites, callID)
			if toolCallWriteSucceeded(resp.ToolCallEnd.Result) {
				c.successfulWrites++
			}
		}
	}
}

func (c *delegatedRunCollector) FinalSummary() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finalSummary != "" {
		return c.finalSummary
	}
	return strings.TrimSpace(c.currentTurn.String())
}

func (c *delegatedRunCollector) TotalTokens() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.totalTokens
}

func (c *delegatedRunCollector) ToolCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.toolCalls
}

func (c *delegatedRunCollector) Turns() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turns
}

func (c *delegatedRunCollector) WriteActions() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeActions
}

func (c *delegatedRunCollector) SuccessfulWrites() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.successfulWrites
}

func (c *delegatedRunCollector) ReadFiles() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.readFiles))
	copy(out, c.readFiles)
	return out
}

func (c *delegatedRunCollector) recordReadFile(path string) {
	if path == "" {
		return
	}
	for _, existing := range c.readFiles {
		if existing == path {
			return
		}
	}
	c.readFiles = append(c.readFiles, path)
}

func isWriteLikeToolCall(tc domain.ToolCallFull) bool {
	switch tc.Name {
	case "tool_proxy":
		var input struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal(tc.Arguments, &input); err == nil {
			action := strings.ToLower(strings.TrimSpace(input.Action))
			return action == "write" || action == "conditional-write"
		}
	case "ide":
		var input struct {
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal(tc.Arguments, &input); err == nil {
			switch strings.ToLower(strings.TrimSpace(input.Mode)) {
			case "rename", "code_action", "format":
				return true
			}
		}
	}
	return false
}

func readLikeToolCallPath(tc domain.ToolCallFull) string {
	if tc.Name != "tool_proxy" {
		return ""
	}
	var input struct {
		Area   string `json:"area"`
		Action string `json:"action"`
		Where  string `json:"where"`
	}
	if err := json.Unmarshal(tc.Arguments, &input); err != nil {
		return ""
	}
	if strings.ToLower(strings.TrimSpace(input.Area)) == "file" && strings.ToLower(strings.TrimSpace(input.Action)) == "read" {
		return strings.TrimSpace(input.Where)
	}
	return ""
}

func toolCallWriteSucceeded(result domain.ToolResult) bool {
	if result.Output.IsError {
		return false
	}
	if len(result.Output.Values) == 0 || result.Output.Values[0].Text == nil {
		return true
	}
	text := strings.ToLower(*result.Output.Values[0].Text)
	if strings.Contains(text, "\"status\": \"failed\"") || strings.Contains(text, "\"status\": \"no_match\"") || strings.Contains(text, "\"error\"") {
		return false
	}
	return true
}
