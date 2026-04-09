package composite

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/runtime/artifacts"
	idepkg "github.com/dkropachev/juju/pkg/tools/ide"
)

type SymbolVerifier func(ctx context.Context, symbol, targetFile string) (bool, string, error)

type CommandRunner func(ctx context.Context, cwd, command string) (string, error)

type ExecutorOption func(*Executor)

type Executor struct {
	artifactStore  *artifacts.Store
	symbolVerifier SymbolVerifier
	commandRunner  CommandRunner
}

func WithSymbolVerifier(verifier SymbolVerifier) ExecutorOption {
	return func(e *Executor) {
		e.symbolVerifier = verifier
	}
}

func WithCommandRunner(runner CommandRunner) ExecutorOption {
	return func(e *Executor) {
		if runner != nil {
			e.commandRunner = runner
		}
	}
}

func NewExecutor(store *artifacts.Store, opts ...ExecutorOption) *Executor {
	executor := &Executor{
		artifactStore:  store,
		symbolVerifier: defaultSymbolVerifier,
		commandRunner:  defaultCommandRunner,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(executor)
		}
	}
	return executor
}

func defaultCommandRunner(ctx context.Context, cwd, command string) (string, error) {
	cmd := exec.CommandContext(ctx, "zsh", "-lc", command)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (e *Executor) Execute(ctx context.Context, plan *Plan) (*domain.CompositeResult, bool, error) {
	if plan == nil || plan.Analyzer.Kind == AnalyzerKindNone {
		return nil, false, nil
	}
	switch plan.Analyzer.Kind {
	case AnalyzerKindTargetResolution:
		return e.executeTargetResolution(ctx, plan)
	case AnalyzerKindUnclosedInstances:
		return e.executeUnclosedInstances(ctx, plan)
	case AnalyzerKindIssueSlice:
		return e.executeIssueSlice(ctx, plan)
	case AnalyzerKindVerifyTargets:
		return e.executeVerifyTargets(ctx, plan)
	case AnalyzerKindSymbolLifecycle:
		return e.executeSymbolLifecycle(ctx, plan)
	default:
		return nil, false, nil
	}
}

type resolutionCandidate struct {
	Path      string
	Rel       string
	Base      string
	BaseNoExt string
	Content   string
	Score     int
	Reasons   []string
	IsTest    bool
	Explicit  bool
}

type targetResolution struct {
	CandidateFiles      []string
	TargetFile          string
	VerificationTargets []string
	FallbackReason      string
	Findings            []domain.CompositeFinding
}

var (
	candidatePathPattern   = regexp.MustCompile(`(?:^|[\s` + "`" + `"'(])([A-Za-z0-9_./-]+\.[A-Za-z0-9_]+)`)
	candidateSymbolPattern = regexp.MustCompile(`\b[A-Z][A-Za-z0-9_]+\b`)
	wordPattern            = regexp.MustCompile(`[A-Za-z0-9_./-]+`)
	goPackagePattern       = regexp.MustCompile(`(?m)^package\s+([A-Za-z_][A-Za-z0-9_]*)\s*$`)
)

func defaultSymbolVerifier(ctx context.Context, symbol, targetFile string) (bool, string, error) {
	cwd := "."
	if targetFile != "" {
		cwd = filepath.Dir(targetFile)
	}
	tool := idepkg.NewIDETool(cwd)
	defer tool.Close()
	ok, detail := verifyExpectedSymbol(ctx, tool, cwd, targetFile, symbol)
	return ok, detail, nil
}

func cachedTargetResolution(plan *Plan) targetResolution {
	if plan == nil {
		return targetResolution{}
	}
	return targetResolution{
		CandidateFiles:      append([]string(nil), plan.CandidateFiles...),
		TargetFile:          plan.TargetFile,
		VerificationTargets: append([]string(nil), plan.VerificationTargets...),
		FallbackReason:      plan.FallbackReason,
	}
}

func (e *Executor) executeTargetResolution(ctx context.Context, plan *Plan) (*domain.CompositeResult, bool, error) {
	select {
	case <-ctx.Done():
		return nil, true, ctx.Err()
	default:
	}

	resolution := cachedTargetResolution(plan)
	if len(resolution.CandidateFiles) == 0 && resolution.TargetFile == "" && len(resolution.VerificationTargets) == 0 && resolution.FallbackReason == "" {
		resolution = resolveTargetSelection(plan.Cwd, plan.Prompt)
	}
	applyResolutionToPlan(plan, resolution)

	summary := "Resolved candidate target files for the bounded change."
	if resolution.FallbackReason != "" {
		summary = "Target resolution completed, but no unique primary file was safe enough for bounded auto-edit."
	}
	return &domain.CompositeResult{
		Status:              "completed",
		Tool:                plan.Tool,
		Summary:             summary,
		Plan:                plan.Steps,
		CandidateFiles:      resolution.CandidateFiles,
		TargetFile:          resolution.TargetFile,
		VerificationTargets: resolution.VerificationTargets,
		FallbackReason:      resolution.FallbackReason,
		Findings:            resolution.Findings,
		RecommendedNextStep: "Use the ranked candidate files and primary target selection for the next bounded implementation or verification step.",
	}, true, nil
}

func (e *Executor) executeIssueSlice(ctx context.Context, plan *Plan) (*domain.CompositeResult, bool, error) {
	select {
	case <-ctx.Done():
		return nil, true, ctx.Err()
	default:
	}

	resolution := cachedTargetResolution(plan)
	if len(resolution.CandidateFiles) == 0 && resolution.TargetFile == "" && len(resolution.VerificationTargets) == 0 && resolution.FallbackReason == "" {
		resolution = resolveTargetSelection(plan.Cwd, plan.Prompt)
	}
	applyResolutionToPlan(plan, resolution)

	summary := "Prepared a bounded implementation slice with ranked target candidates."
	if resolution.FallbackReason != "" {
		summary = "Prepared a bounded implementation slice, but no unique primary target was confidently resolved."
	}

	planPayload := map[string]any{
		"prompt":               plan.Prompt,
		"normalized":           plan.NormalizedPrompt,
		"candidate_files":      resolution.CandidateFiles,
		"target_file":          resolution.TargetFile,
		"verification_targets": resolution.VerificationTargets,
		"fallback_reason":      resolution.FallbackReason,
		"steps":                plan.Steps,
		"repo_fingerprint":     plan.RepoFingerprint,
		"analyzer":             plan.Analyzer.Kind,
	}
	data, err := json.MarshalIndent(planPayload, "", "  ")
	if err != nil {
		return nil, true, fmt.Errorf("marshal issue slice artifact: %w", err)
	}

	var artifactRefs []domain.ArtifactRef
	if e.artifactStore != nil {
		ref, refErr := e.artifactStore.PutText(domain.NewConversationID(), "issue-slice-plan", map[string]string{
			"analyzer": string(plan.Analyzer.Kind),
			"tool":     plan.Tool,
		}, string(data))
		if refErr == nil {
			artifactRefs = append(artifactRefs, ref)
			for i := range resolution.Findings {
				resolution.Findings[i].EvidenceHandles = append(resolution.Findings[i].EvidenceHandles, ref.Handle)
			}
		}
	}

	return &domain.CompositeResult{
		Status:              "completed",
		Tool:                plan.Tool,
		Summary:             summary,
		Plan:                plan.Steps,
		CandidateFiles:      resolution.CandidateFiles,
		TargetFile:          resolution.TargetFile,
		VerificationTargets: resolution.VerificationTargets,
		FallbackReason:      resolution.FallbackReason,
		Findings:            resolution.Findings,
		Artifacts:           artifactRefs,
		RecommendedNextStep: "Use the target file and focused verification targets for the bounded implementation step.",
	}, true, nil
}

func (e *Executor) executeVerifyTargets(ctx context.Context, plan *Plan) (*domain.CompositeResult, bool, error) {
	targetFile := strings.TrimSpace(plan.Analyzer.Parameters["target_file"])
	verifyTargets := splitList(plan.Analyzer.Parameters["verification_targets"])
	artifactHandles := splitList(plan.Analyzer.Parameters["artifact_handles"])
	expectedStrings := splitList(plan.Analyzer.Parameters["expected_strings"])
	expectedSymbols := splitList(plan.Analyzer.Parameters["expected_symbols"])

	if targetFile == "" || len(verifyTargets) == 0 {
		resolution := resolveTargetSelection(plan.Cwd, plan.Prompt)
		if targetFile == "" {
			targetFile = resolution.TargetFile
		}
		if len(verifyTargets) == 0 {
			verifyTargets = resolution.VerificationTargets
		}
		applyResolutionToPlan(plan, resolution)
	}

	var (
		checks       []domain.CompositeCheck
		artifactRefs []domain.ArtifactRef
		targetData   []byte
		targetErr    error
	)

	if targetFile != "" {
		targetData, targetErr = os.ReadFile(targetFile)
		checks = append(checks, makeCheck("target_file", targetErr == nil, readableDetail(targetFile, targetErr), nil))
	} else {
		checks = append(checks, domain.CompositeCheck{
			Name:   "target_file",
			Status: "fail",
			Detail: "No primary target file was resolved for verification.",
		})
	}

	for _, verifyTarget := range verifyTargets {
		_, err := os.ReadFile(verifyTarget)
		checks = append(checks, makeCheck(
			"verification_target:"+filepath.Base(verifyTarget),
			err == nil,
			readableDetail(verifyTarget, err),
			nil,
		))
	}

	if e.artifactStore != nil {
		for _, handle := range artifactHandles {
			ref, _, err := e.artifactStore.GetText(handle)
			ok := err == nil
			if ok {
				artifactRefs = append(artifactRefs, ref)
			}
			detail := fmt.Sprintf("Artifact handle %s could not be read.", handle)
			if ok {
				detail = fmt.Sprintf("Artifact handle %s is readable.", handle)
			}
			var handles []string
			if ok {
				handles = []string{handle}
			}
			checks = append(checks, makeCheck("artifact:"+handle, ok, detail, handles))
		}
	} else if len(artifactHandles) > 0 {
		for _, handle := range artifactHandles {
			checks = append(checks, makeCheck("artifact:"+handle, false, fmt.Sprintf("Artifact store is unavailable for %s.", handle), nil))
		}
	}

	targetContent := string(targetData)
	for _, expected := range expectedStrings {
		ok := targetErr == nil && strings.Contains(targetContent, expected)
		detail := fmt.Sprintf("Expected string %q was not found in %s.", expected, targetFile)
		if ok {
			detail = fmt.Sprintf("Expected string %q is present in %s.", expected, targetFile)
		}
		checks = append(checks, makeCheck("expected_string:"+expected, ok, detail, nil))
	}

	if len(expectedSymbols) > 0 {
		if e.symbolVerifier != nil {
			for _, symbol := range expectedSymbols {
				ok, detail, verifyErr := e.symbolVerifier(ctx, symbol, targetFile)
				if verifyErr != nil {
					detail = fmt.Sprintf("Failed to resolve symbol %q via ide: %v", symbol, verifyErr)
					ok = false
				}
				checks = append(checks, makeCheck("expected_symbol:"+symbol, ok, detail, nil))
			}
		} else {
			ideTool := idepkg.NewIDETool(plan.Cwd)
			defer ideTool.Close()
			for _, symbol := range expectedSymbols {
				ok, detail := verifyExpectedSymbol(ctx, ideTool, plan.Cwd, targetFile, symbol)
				checks = append(checks, makeCheck("expected_symbol:"+symbol, ok, detail, nil))
			}
		}
	}

	if cmd := verificationCommand(plan.Cwd, targetFile, verifyTargets); cmd != "" {
		out, err := e.commandRunner(ctx, plan.Cwd, cmd)
		status := "pass"
		detail := fmt.Sprintf("Ran focused verification command: %s", cmd)
		if err != nil {
			status = "fail"
			detail = fmt.Sprintf("Verification command failed: %s", cmd)
		}

		var handles []string
		if e.artifactStore != nil {
			ref, refErr := e.artifactStore.PutText(domain.NewConversationID(), "verify-command", map[string]string{
				"command": cmd,
				"tool":    plan.Tool,
				"status":  status,
			}, strings.TrimSpace(out))
			if refErr == nil {
				artifactRefs = append(artifactRefs, ref)
				handles = []string{ref.Handle}
			}
		}
		checks = append(checks, domain.CompositeCheck{
			Name:            "verification_command",
			Status:          status,
			Detail:          detail,
			ArtifactHandles: handles,
		})
	}

	passCount, failCount := summarizeChecks(checks)
	summary := fmt.Sprintf("Focused verification completed: %d passed, %d failed.", passCount, failCount)
	nextStep := "Review the verification checks and inspect any artifact-backed failures."
	if failCount == 0 {
		nextStep = "Verification checks passed. Proceed with confidence or run broader tests if needed."
	}
	return &domain.CompositeResult{
		Status:              "completed",
		Tool:                plan.Tool,
		Summary:             summary,
		Plan:                plan.Steps,
		CandidateFiles:      plan.CandidateFiles,
		TargetFile:          targetFile,
		VerificationTargets: verifyTargets,
		FallbackReason:      plan.FallbackReason,
		Checks:              checks,
		Artifacts:           artifactRefs,
		RecommendedNextStep: nextStep,
	}, true, nil
}

func (e *Executor) executeUnclosedInstances(ctx context.Context, plan *Plan) (*domain.CompositeResult, bool, error) {
	className := plan.Analyzer.Parameters["class_name"]
	if className == "" {
		return nil, false, fmt.Errorf("missing class_name for analyzer")
	}
	source := generateUnclosedInstancesProgram(className)
	tmpDir, err := os.MkdirTemp("", "juju-composite-*")
	if err != nil {
		return nil, false, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	srcPath := filepath.Join(tmpDir, "main.go")
	if err := os.WriteFile(srcPath, []byte(source), 0600); err != nil {
		return nil, false, fmt.Errorf("write analyzer: %w", err)
	}

	cmd := exec.CommandContext(ctx, "go", "run", srcPath, plan.Cwd)
	cmd.Dir = tmpDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, true, fmt.Errorf("run generated analyzer: %v: %s", err, string(out))
	}

	var payload struct {
		Summary  string                    `json:"summary"`
		Findings []domain.CompositeFinding `json:"findings"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, true, fmt.Errorf("decode analyzer output: %w", err)
	}

	var artifactRefs []domain.ArtifactRef
	if e.artifactStore != nil {
		ref, refErr := e.artifactStore.PutText(domain.NewConversationID(), "generated-analyzer", map[string]string{
			"analyzer": string(plan.Analyzer.Kind),
			"tool":     plan.Tool,
			"class":    className,
		}, string(out))
		if refErr == nil {
			artifactRefs = append(artifactRefs, ref)
			for i := range payload.Findings {
				payload.Findings[i].EvidenceHandles = append(payload.Findings[i].EvidenceHandles, ref.Handle)
			}
		}
	}

	return &domain.CompositeResult{
		Status:              "completed",
		Tool:                plan.Tool,
		Summary:             payload.Summary,
		Plan:                plan.Steps,
		Findings:            payload.Findings,
		Artifacts:           artifactRefs,
		RecommendedNextStep: "Inspect the ranked lifecycle suspects and confirm cleanup handling around the evidence handles.",
	}, true, nil
}

func (e *Executor) executeSymbolLifecycle(ctx context.Context, plan *Plan) (*domain.CompositeResult, bool, error) {
	symbol := plan.Analyzer.Parameters["symbol"]
	if symbol == "" {
		return nil, false, fmt.Errorf("missing symbol for lifecycle analyzer")
	}
	source := generateSymbolLifecycleProgram(symbol)
	tmpDir, err := os.MkdirTemp("", "juju-composite-*")
	if err != nil {
		return nil, false, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	srcPath := filepath.Join(tmpDir, "main.go")
	if err := os.WriteFile(srcPath, []byte(source), 0600); err != nil {
		return nil, false, fmt.Errorf("write analyzer: %w", err)
	}
	cmd := exec.CommandContext(ctx, "go", "run", srcPath, plan.Cwd)
	cmd.Dir = tmpDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, true, fmt.Errorf("run lifecycle analyzer: %v: %s", err, string(out))
	}
	var payload struct {
		Summary  string                    `json:"summary"`
		Findings []domain.CompositeFinding `json:"findings"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, true, fmt.Errorf("decode lifecycle analyzer output: %w", err)
	}
	var artifactRefs []domain.ArtifactRef
	if e.artifactStore != nil {
		ref, refErr := e.artifactStore.PutText(domain.NewConversationID(), "symbol-lifecycle", map[string]string{
			"symbol": symbol,
			"tool":   plan.Tool,
		}, string(out))
		if refErr == nil {
			artifactRefs = append(artifactRefs, ref)
			for i := range payload.Findings {
				payload.Findings[i].EvidenceHandles = append(payload.Findings[i].EvidenceHandles, ref.Handle)
			}
		}
	}
	return &domain.CompositeResult{
		Status:              "completed",
		Tool:                plan.Tool,
		Summary:             payload.Summary,
		Plan:                plan.Steps,
		Findings:            payload.Findings,
		Artifacts:           artifactRefs,
		RecommendedNextStep: "Use the lifecycle findings to narrow the next investigation or implementation step.",
	}, true, nil
}

func resolveTargetSelection(root, prompt string) targetResolution {
	files := collectResolutionCandidates(root)
	explicitRefs := collectExplicitRefs(root, prompt)
	symbols := collectPromptSymbols(prompt)
	terms := collectPromptTerms(prompt)

	for i := range files {
		file := &files[i]
		if _, ok := explicitRefs[file.Path]; ok {
			file.Score += 100
			file.Explicit = true
			file.Reasons = append(file.Reasons, "explicit path")
		}
		if _, ok := explicitRefs[file.Base]; ok {
			file.Score += 80
			file.Explicit = true
			file.Reasons = append(file.Reasons, "basename match")
		}
		for _, symbol := range symbols {
			switch {
			case file.BaseNoExt == symbol:
				file.Score += 40
				file.Reasons = append(file.Reasons, "symbol basename match")
			case strings.Contains(file.Content, "type "+symbol+" ") ||
				strings.Contains(file.Content, "class "+symbol) ||
				strings.Contains(file.Content, "interface "+symbol) ||
				strings.Contains(file.Content, "struct "+symbol):
				file.Score += 24
				file.Reasons = append(file.Reasons, "declares symbol")
			case strings.Contains(file.Content, symbol):
				file.Score += 8
				file.Reasons = append(file.Reasons, "mentions symbol")
			}
		}
		baseTokens := splitCamelTokens(file.BaseNoExt)
		for _, term := range terms {
			if strings.Contains(strings.ToLower(file.Rel), term) {
				file.Score += 4
				file.Reasons = append(file.Reasons, "path term overlap")
			}
			if tokenOverlap([]string{term}, baseTokens) > 0 {
				file.Score += 3
				file.Reasons = append(file.Reasons, "name term overlap")
			}
		}
		if file.IsTest && strings.Contains(strings.ToLower(prompt), "test") {
			file.Score += 6
			file.Reasons = append(file.Reasons, "prompt mentions tests")
		}
	}

	sort.Slice(files, func(i, j int) bool {
		if files[i].Score == files[j].Score {
			return files[i].Path < files[j].Path
		}
		return files[i].Score > files[j].Score
	})

	var candidates []resolutionCandidate
	for _, file := range files {
		if file.Score <= 0 {
			continue
		}
		candidates = append(candidates, file)
		if len(candidates) == 8 {
			break
		}
	}

	result := targetResolution{}
	for _, candidate := range candidates {
		result.CandidateFiles = append(result.CandidateFiles, candidate.Path)
		detail := fmt.Sprintf("Ranked target candidate (score=%d, reasons=%s).", candidate.Score, strings.Join(dedupeStrings(candidate.Reasons), ", "))
		result.Findings = append(result.Findings, domain.CompositeFinding{
			Title:      candidate.Rel,
			Detail:     detail,
			Confidence: resolutionConfidence(candidate.Score),
		})
	}

	result.TargetFile = choosePrimaryTarget(candidates)
	result.VerificationTargets = chooseVerificationTargets(root, result.TargetFile, candidates)
	result.FallbackReason = fallbackReason(result.CandidateFiles, result.TargetFile)
	return result
}

func applyResolutionToPlan(plan *Plan, resolution targetResolution) {
	if plan == nil {
		return
	}
	plan.CandidateFiles = append([]string(nil), resolution.CandidateFiles...)
	plan.TargetFile = resolution.TargetFile
	plan.VerificationTargets = append([]string(nil), resolution.VerificationTargets...)
	plan.FallbackReason = resolution.FallbackReason
	if plan.Analyzer.Parameters == nil {
		plan.Analyzer.Parameters = map[string]string{}
	}
	if len(plan.CandidateFiles) > 0 {
		plan.Analyzer.Parameters["candidate_files"] = strings.Join(plan.CandidateFiles, "\n")
	}
	plan.Analyzer.Parameters["target_file"] = plan.TargetFile
	plan.Analyzer.Parameters["verification_targets"] = strings.Join(plan.VerificationTargets, "\n")
	plan.Analyzer.Parameters["fallback_reason"] = plan.FallbackReason
}

func makeCheck(name string, ok bool, detail string, handles []string) domain.CompositeCheck {
	status := "fail"
	if ok {
		status = "pass"
	}
	return domain.CompositeCheck{
		Name:            name,
		Status:          status,
		Detail:          detail,
		ArtifactHandles: handles,
	}
}

func readableDetail(path string, err error) string {
	if err == nil {
		return fmt.Sprintf("%s exists and is readable.", path)
	}
	return fmt.Sprintf("%s is not readable: %v", path, err)
}

func summarizeChecks(checks []domain.CompositeCheck) (int, int) {
	passes := 0
	failures := 0
	for _, check := range checks {
		if check.Status == "pass" {
			passes++
		} else if check.Status == "fail" {
			failures++
		}
	}
	return passes, failures
}

func verifyExpectedSymbol(ctx context.Context, tool *idepkg.IDETool, cwd, targetFile, symbol string) (bool, string) {
	queries := candidateSymbolQueries(targetFile, symbol)
	lastDetail := fmt.Sprintf("Expected symbol %q could not be resolved.", symbol)
	for _, query := range queries {
		args, _ := json.Marshal(idepkg.Input{Mode: idepkg.ModeSummary, Symbol: query})
		result := tool.Execute(ctx, domain.ToolCallFull{
			Name:      domain.ToolName("ide"),
			Arguments: args,
		})
		if result.Output.IsError || len(result.Output.Values) == 0 || result.Output.Values[0].Text == nil {
			if len(result.Output.Values) > 0 && result.Output.Values[0].Text != nil {
				lastDetail = *result.Output.Values[0].Text
			}
			continue
		}
		var parsed idepkg.Result
		if err := json.Unmarshal([]byte(*result.Output.Values[0].Text), &parsed); err != nil || parsed.Summary == nil {
			continue
		}
		reported := parsed.Summary.File
		absReported := reported
		if !filepath.IsAbs(absReported) {
			absReported = filepath.Join(cwd, reported)
		}
		if targetFile != "" && !sameFilePath(absReported, targetFile) {
			lastDetail = fmt.Sprintf("Resolved symbol %q, but it points to %s instead of %s.", symbol, absReported, targetFile)
			continue
		}
		return true, fmt.Sprintf("Resolved symbol %q at %s:%d.", symbol, absReported, parsed.Summary.Line)
	}
	return false, lastDetail
}

func candidateSymbolQueries(targetFile, symbol string) []string {
	queries := []string{symbol}
	if strings.Contains(symbol, ".") || targetFile == "" || filepath.Ext(targetFile) != ".go" {
		return dedupeStrings(queries)
	}
	data, err := os.ReadFile(targetFile)
	if err != nil {
		return dedupeStrings(queries)
	}
	matches := goPackagePattern.FindStringSubmatch(string(data))
	if len(matches) == 2 {
		queries = append(queries, matches[1]+"."+symbol)
	}
	return dedupeStrings(queries)
}

func verificationCommand(cwd, targetFile string, verifyTargets []string) string {
	for _, verifyTarget := range verifyTargets {
		base := filepath.Base(verifyTarget)
		if strings.HasSuffix(base, "Test.java") {
			testName := strings.TrimSuffix(base, ".java")
			if _, err := os.Stat(filepath.Join(cwd, "pom.xml")); err == nil {
				return fmt.Sprintf("mvn -q -Dtest=%s test", testName)
			}
		}
		if strings.HasSuffix(base, "_test.go") {
			relDir, err := filepath.Rel(cwd, filepath.Dir(verifyTarget))
			if err != nil {
				continue
			}
			pkgPattern := "."
			if relDir != "." {
				pkgPattern = "./" + filepath.ToSlash(relDir)
			}
			return fmt.Sprintf("go test %s", pkgPattern)
		}
	}
	return ""
}

func sameFilePath(left, right string) bool {
	left = filepath.Clean(left)
	right = filepath.Clean(right)
	return left == right
}

func collectResolutionCandidates(root string) []resolutionCandidate {
	var files []resolutionCandidate
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", "target", "build", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".java", ".go", ".kt", ".scala", ".py", ".ts", ".tsx", ".rs":
		default:
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if len(content) > 96*1024 {
			content = content[:96*1024]
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		base := filepath.Base(path)
		files = append(files, resolutionCandidate{
			Path:      path,
			Rel:       rel,
			Base:      base,
			BaseNoExt: strings.TrimSuffix(base, filepath.Ext(base)),
			Content:   string(content),
			IsTest:    isTestFile(path),
		})
		return nil
	})
	return files
}

func collectExplicitRefs(root, prompt string) map[string]struct{} {
	refs := make(map[string]struct{})
	for _, match := range candidatePathPattern.FindAllStringSubmatch(prompt, -1) {
		if len(match) < 2 {
			continue
		}
		ref := match[1]
		if filepath.IsAbs(ref) {
			refs[filepath.Clean(ref)] = struct{}{}
			refs[filepath.Base(ref)] = struct{}{}
			continue
		}
		refs[ref] = struct{}{}
		refs[filepath.Base(ref)] = struct{}{}
		refs[filepath.Join(root, ref)] = struct{}{}
	}
	return refs
}

func collectPromptSymbols(prompt string) []string {
	raw := candidateSymbolPattern.FindAllString(prompt, -1)
	var symbols []string
	for _, symbol := range raw {
		if len(symbol) < 3 {
			continue
		}
		symbols = append(symbols, symbol)
	}
	return dedupeStrings(symbols)
}

func collectPromptTerms(prompt string) []string {
	words := wordPattern.FindAllString(strings.ToLower(prompt), -1)
	ignore := map[string]struct{}{
		"implement": {}, "issue": {}, "slice": {}, "only": {}, "touch": {}, "focused": {},
		"tests": {}, "test": {}, "verify": {}, "target": {}, "artifacts": {}, "symbol": {},
		"strings": {}, "string": {}, "file": {}, "files": {}, "expected": {}, "commit": {},
	}
	var out []string
	for _, word := range words {
		if len(word) < 3 {
			continue
		}
		if _, ok := ignore[word]; ok {
			continue
		}
		out = append(out, word)
	}
	return dedupeStrings(out)
}

func choosePrimaryTarget(candidates []resolutionCandidate) string {
	var mainCandidates []resolutionCandidate
	for _, candidate := range candidates {
		if candidate.IsTest {
			continue
		}
		mainCandidates = append(mainCandidates, candidate)
	}
	if len(mainCandidates) == 0 {
		return ""
	}
	if len(mainCandidates) == 1 {
		return mainCandidates[0].Path
	}
	if mainCandidates[0].Explicit && !mainCandidates[1].Explicit {
		return mainCandidates[0].Path
	}
	if mainCandidates[0].Score > mainCandidates[1].Score {
		return mainCandidates[0].Path
	}
	return ""
}

func chooseVerificationTargets(root, targetFile string, candidates []resolutionCandidate) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, candidate := range candidates {
		if !candidate.IsTest || !candidate.Explicit {
			continue
		}
		out = append(out, candidate.Path)
		seen[candidate.Path] = struct{}{}
		break
	}
	if targetFile != "" {
		for _, inferred := range inferVerificationTargets([]string{targetFile}) {
			if _, ok := seen[inferred]; ok || !fileExists(inferred) {
				continue
			}
			out = append(out, inferred)
			seen[inferred] = struct{}{}
			break
		}
	}
	if len(out) == 0 {
		for _, candidate := range candidates {
			if !candidate.IsTest {
				continue
			}
			if _, ok := seen[candidate.Path]; ok {
				continue
			}
			out = append(out, candidate.Path)
			break
		}
	}
	return out
}

func inferVerificationTargets(files []string) []string {
	var out []string
	for _, file := range files {
		if strings.Contains(file, "/src/main/") {
			testFile := strings.Replace(file, "/src/main/", "/src/test/", 1)
			switch {
			case strings.HasSuffix(testFile, ".java"):
				testFile = strings.TrimSuffix(testFile, ".java") + "Test.java"
			case strings.HasSuffix(testFile, ".go"):
				testFile = strings.TrimSuffix(testFile, ".go") + "_test.go"
			}
			out = append(out, testFile)
		}
		if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
			out = append(out, strings.TrimSuffix(file, ".go")+"_test.go")
		}
	}
	return dedupeStrings(out)
}

func fallbackReason(files []string, targetFile string) string {
	switch {
	case len(files) == 0:
		return "no target file was confidently resolved"
	case targetFile == "":
		return "multiple candidate files remain; bounded auto-edit is unsafe"
	default:
		return ""
	}
}

func resolutionConfidence(score int) string {
	switch {
	case score >= 100:
		return "high"
	case score >= 40:
		return "medium"
	default:
		return "low"
	}
}

func isTestFile(path string) bool {
	lower := strings.ToLower(path)
	return strings.Contains(lower, "/test/") || strings.Contains(lower, "/tests/") ||
		strings.HasSuffix(lower, "_test.go") || strings.HasSuffix(lower, "test.java")
}

func splitList(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, "\n")
	var out []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return dedupeStrings(out)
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
	seen := make(map[string]struct{}, len(values))
	var out []string
	for _, value := range values {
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

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func generateUnclosedInstancesProgram(className string) string {
	return fmt.Sprintf(`package main

import (
  "encoding/json"
  "fmt"
  "os"
  "path/filepath"
  "sort"
  "strings"
)

type Finding struct {
  Title string `+"`json:\"title\"`"+`
  Detail string `+"`json:\"detail\"`"+`
  Confidence string `+"`json:\"confidence,omitempty\"`"+`
}

type rankedFinding struct {
  finding Finding
  score int
}

func main() {
  if len(os.Args) < 2 {
    panic("missing repo root")
  }
  root := os.Args[1]
  className := %q
  constructorNeedles := []string{
    "new " + className + "(",
    className + "(",
  }
  cleanupNeedles := []string{".close(", ".cleanup(", ".dispose(", ".release(", ".shutdown(", ".stop("}

  var ranked []rankedFinding
  _ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
    if err != nil || info == nil || info.IsDir() {
      return nil
    }
    ext := strings.ToLower(filepath.Ext(path))
    switch ext {
    case ".java", ".go", ".kt", ".scala":
    default:
      return nil
    }
    data, err := os.ReadFile(path)
    if err != nil {
      return nil
    }
    text := string(data)
    lower := strings.ToLower(text)
    ctorHits := 0
    for _, needle := range constructorNeedles {
      ctorHits += strings.Count(text, needle)
    }
    if ctorHits == 0 {
      return nil
    }
    cleanupHits := 0
    for _, needle := range cleanupNeedles {
      cleanupHits += strings.Count(lower, needle)
    }
    if cleanupHits >= ctorHits {
      return nil
    }
    rel, _ := filepath.Rel(root, path)
    score := ctorHits*5 - cleanupHits*3
    confidence := "medium"
    if cleanupHits == 0 {
      score += 4
      confidence = "high"
    }
    if strings.Contains(strings.ToLower(rel), "/test/") || strings.HasSuffix(strings.ToLower(rel), "_test.go") {
      score -= 2
      if confidence == "high" {
        confidence = "medium"
      }
    }
    ranked = append(ranked, rankedFinding{
      finding: Finding{
        Title: rel,
        Detail: fmt.Sprintf("constructor-like hits=%%d cleanup-like hits=%%d for %%s", ctorHits, cleanupHits, className),
        Confidence: confidence,
      },
      score: score,
    })
    return nil
  })

  sort.Slice(ranked, func(i, j int) bool {
    if ranked[i].score == ranked[j].score {
      return ranked[i].finding.Title < ranked[j].finding.Title
    }
    return ranked[i].score > ranked[j].score
  })

  findings := make([]Finding, 0, len(ranked))
  for _, item := range ranked {
    findings = append(findings, item.finding)
  }
  summary := fmt.Sprintf("Found %%d suspicious files for %%s that may instantiate without sufficient cleanup.", len(findings), className)
  payload := map[string]any{"summary": summary, "findings": findings}
  out, err := json.MarshalIndent(payload, "", "  ")
  if err != nil {
    panic(err)
  }
  fmt.Println(string(out))
}
`, className)
}

func generateSymbolLifecycleProgram(symbol string) string {
	return fmt.Sprintf(`package main

import (
  "encoding/json"
  "fmt"
  "os"
  "path/filepath"
  "sort"
  "strings"
)

type Finding struct {
  Title string `+"`json:\"title\"`"+`
  Detail string `+"`json:\"detail\"`"+`
  Confidence string `+"`json:\"confidence,omitempty\"`"+`
}

type rankedFinding struct {
  finding Finding
  score int
}

func main() {
  if len(os.Args) < 2 {
    panic("missing repo root")
  }
  root := os.Args[1]
  symbol := %q
  lowerSymbol := strings.ToLower(symbol)
  cleanupNeedles := []string{".close(", ".cleanup(", ".dispose(", ".release(", ".shutdown(", ".stop("}
  createNeedles := []string{"new " + symbol + "(", symbol + "{", symbol + "("}

  var ranked []rankedFinding
  _ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
    if err != nil || info == nil || info.IsDir() {
      return nil
    }
    ext := strings.ToLower(filepath.Ext(path))
    switch ext {
    case ".java", ".go", ".kt", ".scala":
    default:
      return nil
    }
    data, err := os.ReadFile(path)
    if err != nil {
      return nil
    }
    text := string(data)
    lower := strings.ToLower(text)
    mentions := strings.Count(lower, lowerSymbol)
    if mentions == 0 {
      return nil
    }
    createHits := 0
    for _, needle := range createNeedles {
      createHits += strings.Count(text, needle)
    }
    cleanupHits := 0
    for _, needle := range cleanupNeedles {
      cleanupHits += strings.Count(lower, needle)
    }
    rel, _ := filepath.Rel(root, path)
    score := mentions + createHits*3 + cleanupHits*2
    confidence := "low"
    if createHits > 0 && cleanupHits > 0 {
      confidence = "high"
    } else if createHits > 0 || cleanupHits > 0 {
      confidence = "medium"
    }
    if strings.Contains(strings.ToLower(rel), "/test/") || strings.HasSuffix(strings.ToLower(rel), "_test.go") {
      score--
      if confidence == "high" {
        confidence = "medium"
      }
    }
    ranked = append(ranked, rankedFinding{
      finding: Finding{
        Title: rel,
        Detail: fmt.Sprintf("symbol mentions=%%d create-like hits=%%d cleanup-like hits=%%d", mentions, createHits, cleanupHits),
        Confidence: confidence,
      },
      score: score,
    })
    return nil
  })

  sort.Slice(ranked, func(i, j int) bool {
    if ranked[i].score == ranked[j].score {
      return ranked[i].finding.Title < ranked[j].finding.Title
    }
    return ranked[i].score > ranked[j].score
  })

  findings := make([]Finding, 0, len(ranked))
  for _, item := range ranked {
    findings = append(findings, item.finding)
  }
  summary := fmt.Sprintf("Ranked %%d lifecycle-relevant files for %%s.", len(findings), symbol)
  payload := map[string]any{"summary": summary, "findings": findings}
  out, err := json.MarshalIndent(payload, "", "  ")
  if err != nil {
    panic(err)
  }
  fmt.Println(string(out))
}
`, symbol)
}
