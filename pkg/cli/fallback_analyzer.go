package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/dkropachev/juju/pkg/domain"
	toolproxyruntime "github.com/dkropachev/juju/pkg/runtime/toolproxy"
	fallbackanalyzertool "github.com/dkropachev/juju/pkg/tools/fallback_analyzer"
)

type fallbackAnalysisReport struct {
	Summary                    string                          `json:"summary"`
	RequestsConsidered         int                             `json:"requests_considered"`
	FallbackAttemptsConsidered int                             `json:"fallback_attempts_considered"`
	Groups                     []fallbackAnalysisGroup         `json:"groups,omitempty"`
	FallbackPatterns           []fallbackAnalysisFallbackGroup `json:"fallback_patterns,omitempty"`
}

type fallbackAnalysisGroup struct {
	Key                 string   `json:"key"`
	Count               int      `json:"count"`
	Status              string   `json:"status,omitempty"`
	Area                string   `json:"area,omitempty"`
	LikelyGapKind       string   `json:"likely_gap_kind,omitempty"`
	RecommendedAction   string   `json:"recommended_action"`
	ClosestCapabilities []string `json:"closest_capabilities,omitempty"`
	Examples            []string `json:"examples,omitempty"`
}

type fallbackAnalysisFallbackGroup struct {
	Key     string `json:"key"`
	Count   int    `json:"count"`
	Layer   string `json:"layer,omitempty"`
	Trigger string `json:"trigger,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Summary string `json:"summary,omitempty"`
}

func (a *App) analyzeToolProxyFailuresTool(ctx context.Context, input *fallbackanalyzertool.Input) (domain.ToolOutput, error) {
	if a.sessionStore == nil {
		return domain.NewErrorToolOutput("Session storage not available."), nil
	}
	scope := domain.ToolProxyScopeSession
	if input != nil && strings.TrimSpace(input.Scope) != "" {
		scope = domain.ToolProxyScope(strings.ToLower(strings.TrimSpace(input.Scope)))
	}
	scopeValue := a.toolProxyScopeValue(scope)
	if input != nil && input.ScopeValue != nil && strings.TrimSpace(*input.ScopeValue) != "" {
		scopeValue = strings.TrimSpace(*input.ScopeValue)
	}
	limit := 50
	if input != nil && input.Limit != nil && *input.Limit > 0 {
		limit = *input.Limit
	}
	reqFilter := domain.ToolProxyRequestFilter{
		Scope:      scope,
		ScopeValue: scopeValue,
		Limit:      limit,
	}
	if input != nil {
		if input.Status != nil {
			reqFilter.Status = strings.TrimSpace(*input.Status)
		}
		if input.Area != nil {
			reqFilter.Area = strings.TrimSpace(*input.Area)
		}
	}
	requests, err := a.sessionStore.GetToolProxyRequests(reqFilter)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error()), nil
	}
	filteredRequests := requests[:0]
	for _, row := range requests {
		if row.Status == "completed" {
			continue
		}
		filteredRequests = append(filteredRequests, row)
	}

	fallbackFilter := domain.FallbackAttemptFilter{
		Scope:      scope,
		ScopeValue: scopeValue,
		Limit:      limit,
	}
	if input != nil {
		if input.Layer != nil {
			fallbackFilter.Layer = strings.TrimSpace(*input.Layer)
		}
		if input.Trigger != nil {
			fallbackFilter.Trigger = strings.TrimSpace(*input.Trigger)
		}
		if input.Outcome != nil {
			fallbackFilter.Outcome = strings.TrimSpace(*input.Outcome)
		}
	}
	fallbackAttempts, err := a.sessionStore.GetFallbackAttempts(fallbackFilter)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error()), nil
	}

	report := buildFallbackAnalysisReport(filteredRequests, fallbackAttempts)
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("marshal analyzer report: %v", err)), nil
	}
	return domain.NewTextToolOutput(string(data)), nil
}

func buildFallbackAnalysisReport(requests []domain.ToolProxyRequestRecord, attempts []domain.FallbackAttempt) fallbackAnalysisReport {
	groupMap := map[string]*fallbackAnalysisGroup{}
	for _, row := range requests {
		var diagnostics toolproxyruntime.Diagnostics
		_ = json.Unmarshal(row.Analysis, &diagnostics)
		likelyGap := ""
		if diagnostics.Failure != nil {
			likelyGap = diagnostics.Failure.LikelyGapKind
		}
		area := firstNonEmpty(strings.TrimSpace(row.Area), diagnostics.NormalizedRequest.Area)
		key := strings.Join([]string{firstNonEmpty(likelyGap, "unknown"), firstNonEmpty(area, "unknown"), firstNonEmpty(strings.TrimSpace(row.Status), "unknown")}, "|")
		group := groupMap[key]
		if group == nil {
			group = &fallbackAnalysisGroup{
				Key:               key,
				Status:            row.Status,
				Area:              area,
				LikelyGapKind:     likelyGap,
				RecommendedAction: recommendedActionForGap(likelyGap),
			}
			groupMap[key] = group
		}
		group.Count++
		if diagnostics.Failure != nil {
			for _, capability := range diagnostics.Failure.ClosestCapabilities {
				if capability != "" && !containsString(group.ClosestCapabilities, capability) {
					group.ClosestCapabilities = append(group.ClosestCapabilities, capability)
				}
			}
		}
		if len(group.Examples) < 3 {
			example := fmt.Sprintf("%s:%d %s", row.ConversationID, row.Sequence, truncate(firstNonEmpty(row.Error, diagnostics.DecisionReason), 100))
			group.Examples = append(group.Examples, example)
		}
	}

	fallbackMap := map[string]*fallbackAnalysisFallbackGroup{}
	for _, attempt := range attempts {
		key := strings.Join([]string{string(attempt.Layer), string(attempt.Trigger), string(attempt.Outcome)}, "|")
		group := fallbackMap[key]
		if group == nil {
			group = &fallbackAnalysisFallbackGroup{
				Key:     key,
				Layer:   string(attempt.Layer),
				Trigger: string(attempt.Trigger),
				Outcome: string(attempt.Outcome),
				Summary: attempt.Summary,
			}
			fallbackMap[key] = group
		}
		group.Count++
	}

	report := fallbackAnalysisReport{
		RequestsConsidered:         len(requests),
		FallbackAttemptsConsidered: len(attempts),
		Summary:                    fmt.Sprintf("Analyzed %d non-success tool_proxy requests and %d fallback attempts.", len(requests), len(attempts)),
	}
	for _, group := range groupMap {
		sort.Strings(group.ClosestCapabilities)
		report.Groups = append(report.Groups, *group)
	}
	sort.Slice(report.Groups, func(i, j int) bool {
		if report.Groups[i].Count == report.Groups[j].Count {
			return report.Groups[i].Key < report.Groups[j].Key
		}
		return report.Groups[i].Count > report.Groups[j].Count
	})
	for _, group := range fallbackMap {
		report.FallbackPatterns = append(report.FallbackPatterns, *group)
	}
	sort.Slice(report.FallbackPatterns, func(i, j int) bool {
		if report.FallbackPatterns[i].Count == report.FallbackPatterns[j].Count {
			return report.FallbackPatterns[i].Key < report.FallbackPatterns[j].Key
		}
		return report.FallbackPatterns[i].Count > report.FallbackPatterns[j].Count
	})
	return report
}

func recommendedActionForGap(kind string) string {
	switch strings.TrimSpace(kind) {
	case "missing_capability":
		return "Review capability descriptions, keywords, and hints; add or broaden a capability if the request is legitimate."
	case "routing_heuristic":
		return "Adjust tool_proxy scoring, disambiguation, or router fallback prompts so near-miss capabilities separate cleanly."
	case "adapter_execution":
		return "Fix adapter execution preconditions or implementation details for the selected capability."
	case "missing_area_tool":
		return "Introduce a new adapter/tool area or extend an existing adapter to cover this class of request."
	case "prompt_shape", "input_invalid":
		return "Tighten prompt normalization and fallback-repair prompts so malformed requests are repaired earlier."
	default:
		return "Inspect stored diagnostics and fallback attempts to classify whether the fix belongs in prompts, capability definitions, routing, or adapters."
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
