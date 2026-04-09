package composite

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

var unclosedPattern = regexp.MustCompile(`(?i)find(?: where)? (?:instances?|instance) of (?:the )?(?:class )?([A-Za-z_][A-Za-z0-9_]*) .*not closed properly`)
var issueSlicePattern = regexp.MustCompile(`(?i)\b(issue\b|slice\b|only touch\b|focused tests?\b|do not commit\b)`)

func BuildPlan(toolName, cwd, prompt string) *Plan {
	normalized := normalizePrompt(prompt)
	fingerprint := RepoFingerprint(cwd)
	steps := defaultSteps(toolName)
	analyzer := detectAnalyzer(toolName, normalized)
	return &Plan{
		ID:               fmt.Sprintf("%s-%d", toolName, time.Now().UnixNano()),
		Tool:             toolName,
		Cwd:              cwd,
		Prompt:           prompt,
		NormalizedPrompt: normalized,
		RepoFingerprint:  fingerprint,
		CreatedAt:        time.Now(),
		Steps:            steps,
		Analyzer:         analyzer,
	}
}

func normalizePrompt(prompt string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(prompt)), " ")
}

func defaultSteps(toolName string) []domain.CompositePlanStep {
	if toolName == "investigate" {
		return []domain.CompositePlanStep{
			{Title: "Identify target", Objective: "Resolve the symbol or class the request refers to.", Kind: "discovery"},
			{Title: "Collect evidence", Objective: "Gather compact evidence and store large outputs as artifacts.", Kind: "analysis"},
			{Title: "Report findings", Objective: "Return structured findings plus evidence handles.", Kind: "report"},
		}
	}
	return []domain.CompositePlanStep{
		{Title: "Resolve task", Objective: "Resolve exact target files or symbols.", Kind: "discovery"},
		{Title: "Plan change", Objective: "Prepare the smallest implementation plan possible.", Kind: "planning"},
		{Title: "Apply bounded edit", Objective: "If one safe target exists, produce and apply one bounded edit cycle.", Kind: "execution"},
		{Title: "Report outcome", Objective: "Return results, artifacts, and next step.", Kind: "report"},
	}
}

func detectAnalyzer(toolName, normalizedPrompt string) AnalyzerSpec {
	switch toolName {
	case "investigate":
		matches := unclosedPattern.FindStringSubmatch(normalizedPrompt)
		if len(matches) != 2 {
			return AnalyzerSpec{}
		}
		className := matches[1]
		return AnalyzerSpec{
			Kind: AnalyzerKindUnclosedInstances,
			Parameters: map[string]string{
				"class_name": className,
			},
			Steps: []domain.CompositePlanStep{
				{Title: "Scan source files", Objective: fmt.Sprintf("Find source files that instantiate %s.", className), Kind: "scan"},
				{Title: "Compare close usage", Objective: "Check whether close-like calls appear in the same files.", Kind: "analysis"},
				{Title: "Rank suspects", Objective: "Return suspicious locations that likely leak the instance.", Kind: "report"},
			},
		}
	case "implement":
		if !issueSlicePattern.MatchString(normalizedPrompt) {
			return AnalyzerSpec{}
		}
		return AnalyzerSpec{
			Kind: AnalyzerKindIssueSlice,
			Parameters: map[string]string{
				"task": normalizedPrompt,
			},
			Steps: []domain.CompositePlanStep{
				{Title: "Resolve touched files", Objective: "Infer concrete target files or symbols from the issue slice prompt.", Kind: "discovery"},
				{Title: "Draft bounded change plan", Objective: "Produce a compact implementation plan with likely edits and test targets.", Kind: "planning"},
				{Title: "Return plan artifacts", Objective: "Return findings and artifact-backed plan details for the next implementation step.", Kind: "report"},
			},
		}
	default:
		return AnalyzerSpec{}
	}
}

func PlanCacheDir(baseDir string) string {
	return filepath.Join(baseDir, "composite-plans")
}
