package introspect

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

type Snapshot struct {
	ConversationID string
	ModelID        string
	TotalUsage     int
	MessageCount   int
	Context        *domain.Context
}

type Service struct {
	getSnapshot func() Snapshot
	mu          sync.Mutex
	runs        int
	lastFocus   string
	lastAt      time.Time
	replayTurn  int
	replayStats map[string]*ReplayStat
}

type Report struct {
	Focus                   string        `json:"focus"`
	ConversationID          string        `json:"conversation_id"`
	ModelID                 string        `json:"model_id"`
	Summary                 Summary       `json:"summary"`
	TokenSpend              TokenSpend    `json:"token_spend"`
	TopContextItems         []ContextItem `json:"top_context_items"`
	TopReplayCosts          []ReplayItem  `json:"top_replay_costs"`
	OptimizationSuggestions []string      `json:"optimization_suggestions"`
}

type Summary struct {
	CurrentMessageCount        int    `json:"current_message_count"`
	UserMessages               int    `json:"user_messages"`
	AssistantMessages          int    `json:"assistant_messages"`
	SystemMessages             int    `json:"system_messages"`
	ToolResults                int    `json:"tool_results"`
	DroppableMessages          int    `json:"droppable_messages"`
	EstimatedContextTokens     int    `json:"estimated_context_tokens"`
	HistoricalTokensObserved   int    `json:"historical_tokens_observed"`
	ContextRemainingPercent    int    `json:"context_remaining_percent"`
	WarningLevel               string `json:"warning_level"`
	ReplayTrackedItems         int    `json:"replay_tracked_items"`
	ReplayTurns                int    `json:"replay_turns"`
	TotalReplayEstimatedTokens int    `json:"total_replay_estimated_tokens"`
}

type TokenSpend struct {
	AssistantTurnsWithUsage int `json:"assistant_turns_with_usage"`
	PromptTokens            int `json:"prompt_tokens"`
	CompletionTokens        int `json:"completion_tokens"`
	TotalTokens             int `json:"total_tokens"`
	AveragePerAssistantTurn int `json:"average_per_assistant_turn"`
}

type ContextItem struct {
	Index                  int    `json:"index"`
	Kind                   string `json:"kind"`
	Category               string `json:"category"`
	Role                   string `json:"role,omitempty"`
	Source                 string `json:"source,omitempty"`
	EstimatedTokens        int    `json:"estimated_tokens"`
	ActualTokens           int    `json:"actual_tokens,omitempty"`
	Preview                string `json:"preview"`
	ReplayCount            int    `json:"replay_count,omitempty"`
	CumulativeReplayTokens int    `json:"cumulative_replay_tokens,omitempty"`
}

type ReplayStat struct {
	MessageID              string
	Kind                   string
	Category               string
	Role                   string
	Source                 string
	Preview                string
	EstimatedTokens        int
	ReplayCount            int
	CumulativeReplayTokens int
	LastReplayTurn         int
}

type ReplayItem struct {
	MessageID              string `json:"message_id"`
	Kind                   string `json:"kind"`
	Category               string `json:"category"`
	Role                   string `json:"role,omitempty"`
	Source                 string `json:"source,omitempty"`
	EstimatedTokens        int    `json:"estimated_tokens"`
	ReplayCount            int    `json:"replay_count"`
	CumulativeReplayTokens int    `json:"cumulative_replay_tokens"`
	LastReplayTurn         int    `json:"last_replay_turn"`
	Preview                string `json:"preview"`
}

func NewService(getSnapshot func() Snapshot) *Service {
	return &Service{getSnapshot: getSnapshot, replayStats: make(map[string]*ReplayStat)}
}

func (s *Service) Execute(input *IntrospectInput) domain.ToolOutput {
	snapshot := s.getSnapshot()
	if snapshot.Context == nil {
		return domain.NewErrorToolOutput("conversation context is not initialized")
	}

	focus := "all"
	if input != nil && input.Focus != nil && *input.Focus != "" {
		focus = *input.Focus
	}
	topN := 5
	if input != nil && input.TopN != nil && *input.TopN > 0 {
		topN = *input.TopN
	}

	report := buildReport(snapshot, s.snapshotReplayStats(), s.snapshotReplayTurns(), focus, topN)
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("failed to serialize introspection report: %v", err))
	}

	s.mu.Lock()
	s.runs++
	s.lastFocus = focus
	s.lastAt = time.Now()
	s.mu.Unlock()

	return domain.NewTextToolOutput(string(data))
}

func (s *Service) Stats() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runs == 0 {
		return ""
	}
	return fmt.Sprintf("Introspect Tool Status\n  runs           %d\n  replay turns   %d\n  tracked items  %d\n  last focus     %s\n  last run       %s",
		s.runs, s.replayTurn, len(s.replayStats), s.lastFocus, s.lastAt.Format(time.RFC3339))
}

func (s *Service) RecordReplay(ctx *domain.Context) {
	if ctx == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replayTurn++
	for idx, entry := range ctx.Messages {
		key, kind, category, role, source, estimated, prev := classifyEntry(idx, entry)
		stat, ok := s.replayStats[key]
		if !ok {
			stat = &ReplayStat{
				MessageID:       key,
				Kind:            kind,
				Category:        category,
				Role:            role,
				Source:          source,
				EstimatedTokens: estimated,
				Preview:         prev,
			}
			s.replayStats[key] = stat
		}
		stat.ReplayCount++
		stat.CumulativeReplayTokens += estimated
		stat.LastReplayTurn = s.replayTurn
	}
}

func (s *Service) snapshotReplayStats() []ReplayStat {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ReplayStat, 0, len(s.replayStats))
	for _, stat := range s.replayStats {
		out = append(out, *stat)
	}
	return out
}

func (s *Service) ReplayItemsSnapshot() []domain.ReplayAnalyticsItem {
	stats := s.snapshotReplayStats()
	out := make([]domain.ReplayAnalyticsItem, 0, len(stats))
	for _, stat := range stats {
		out = append(out, domain.ReplayAnalyticsItem{
			MessageID:              stat.MessageID,
			Kind:                   stat.Kind,
			Category:               stat.Category,
			Role:                   stat.Role,
			Source:                 stat.Source,
			Preview:                stat.Preview,
			EstimatedTokens:        stat.EstimatedTokens,
			ReplayCount:            stat.ReplayCount,
			CumulativeReplayTokens: stat.CumulativeReplayTokens,
			LastReplayTurn:         stat.LastReplayTurn,
		})
	}
	return out
}

func (s *Service) snapshotReplayTurns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replayTurn
}

func buildReport(snapshot Snapshot, replayStats []ReplayStat, replayTurns int, focus string, topN int) Report {
	report := Report{
		Focus:          focus,
		ConversationID: snapshot.ConversationID,
		ModelID:        snapshot.ModelID,
	}

	var items []ContextItem
	replayByID := make(map[string]ReplayStat, len(replayStats))
	totalReplayEstimated := 0
	for _, stat := range replayStats {
		replayByID[stat.MessageID] = stat
		totalReplayEstimated += stat.CumulativeReplayTokens
	}
	var promptTokens, completionTokens, totalTokens int
	var assistantTurnsWithUsage int

	for idx, entry := range snapshot.Context.Messages {
		key, kind, category, role, source, estimatedTokens, prev := classifyEntry(idx, entry)
		stat := replayByID[key]
		switch {
		case entry.Text != nil:
			item := ContextItem{
				Index:                  idx,
				Kind:                   kind,
				Category:               category,
				Role:                   role,
				EstimatedTokens:        estimatedTokens,
				Preview:                prev,
				ReplayCount:            stat.ReplayCount,
				CumulativeReplayTokens: stat.CumulativeReplayTokens,
			}
			report.Summary.CurrentMessageCount++
			switch entry.Text.Role {
			case domain.RoleSystem:
				report.Summary.SystemMessages++
			case domain.RoleUser:
				report.Summary.UserMessages++
				if entry.Text.Droppable {
					report.Summary.DroppableMessages++
				}
			case domain.RoleAssistant:
				report.Summary.AssistantMessages++
				if entry.Usage != nil {
					item.ActualTokens = entry.Usage.TotalTokenCount()
					promptTokens += entry.Usage.PromptTokens.Value()
					completionTokens += entry.Usage.CompletionTokens.Value()
					totalTokens += entry.Usage.TotalTokenCount()
					assistantTurnsWithUsage++
				}
			}
			report.Summary.EstimatedContextTokens += item.EstimatedTokens
			items = append(items, item)
		case entry.Tool != nil:
			item := ContextItem{
				Index:                  idx,
				Kind:                   kind,
				Category:               category,
				Source:                 source,
				EstimatedTokens:        estimatedTokens,
				Preview:                prev,
				ReplayCount:            stat.ReplayCount,
				CumulativeReplayTokens: stat.CumulativeReplayTokens,
			}
			report.Summary.ToolResults++
			report.Summary.CurrentMessageCount++
			report.Summary.EstimatedContextTokens += item.EstimatedTokens
			items = append(items, item)
		}
	}

	report.Summary.HistoricalTokensObserved = snapshot.TotalUsage
	report.Summary.ContextRemainingPercent = domain.ContextRemainingPercent(report.Summary.EstimatedContextTokens)
	report.Summary.WarningLevel = warningLevelString(domain.GetWarningLevel(report.Summary.EstimatedContextTokens))
	report.Summary.ReplayTrackedItems = len(replayStats)
	report.Summary.ReplayTurns = replayTurns
	report.Summary.TotalReplayEstimatedTokens = totalReplayEstimated
	report.TokenSpend = TokenSpend{
		AssistantTurnsWithUsage: assistantTurnsWithUsage,
		PromptTokens:            promptTokens,
		CompletionTokens:        completionTokens,
		TotalTokens:             totalTokens,
	}
	if assistantTurnsWithUsage > 0 {
		report.TokenSpend.AveragePerAssistantTurn = totalTokens / assistantTurnsWithUsage
	}

	sort.Slice(items, func(i, j int) bool {
		left := items[i].ActualTokens
		if left == 0 {
			left = items[i].EstimatedTokens
		}
		right := items[j].ActualTokens
		if right == 0 {
			right = items[j].EstimatedTokens
		}
		return left > right
	})
	if topN > len(items) {
		topN = len(items)
	}
	report.TopContextItems = items[:topN]
	report.TopReplayCosts = topReplayCosts(replayStats, topN)
	report.OptimizationSuggestions = buildSuggestions(report)
	return report
}

func classifyEntry(idx int, entry domain.MessageEntry) (key, kind, category, role, source string, estimated int, prev string) {
	key = entry.ID
	if key == "" {
		key = fmt.Sprintf("entry-%d", idx)
	}
	switch {
	case entry.Text != nil:
		kind = "message"
		role = string(entry.Text.Role)
		switch entry.Text.Role {
		case domain.RoleSystem:
			category = "system_prompt"
		case domain.RoleUser:
			category = "user_prompt"
		case domain.RoleAssistant:
			category = "assistant_response"
		default:
			category = "message"
		}
		estimated = domain.EstimateTokensFromBytes(len([]byte(entry.Text.Content)))
		prev = preview(entry.Text.Content)
	case entry.Tool != nil:
		kind = "tool_result"
		category = "tool_result"
		source = string(entry.Tool.Name)
		content := flattenToolResult(entry.Tool)
		estimated = domain.EstimateTokensFromBytes(len([]byte(content)))
		prev = preview(content)
	default:
		kind = "unknown"
		category = "unknown"
	}
	return
}

func topReplayCosts(stats []ReplayStat, topN int) []ReplayItem {
	sort.Slice(stats, func(i, j int) bool {
		return stats[i].CumulativeReplayTokens > stats[j].CumulativeReplayTokens
	})
	if topN > len(stats) {
		topN = len(stats)
	}
	out := make([]ReplayItem, 0, topN)
	for _, stat := range stats[:topN] {
		out = append(out, ReplayItem{
			MessageID:              stat.MessageID,
			Kind:                   stat.Kind,
			Category:               stat.Category,
			Role:                   stat.Role,
			Source:                 stat.Source,
			EstimatedTokens:        stat.EstimatedTokens,
			ReplayCount:            stat.ReplayCount,
			CumulativeReplayTokens: stat.CumulativeReplayTokens,
			LastReplayTurn:         stat.LastReplayTurn,
			Preview:                stat.Preview,
		})
	}
	return out
}

func flattenToolResult(result *domain.ToolResult) string {
	if result == nil {
		return ""
	}
	var parts []string
	for _, v := range result.Output.Values {
		if v.Text != nil {
			parts = append(parts, *v.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func preview(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= 120 {
		return s
	}
	return s[:120] + "..."
}

func warningLevelString(level domain.WarningLevel) string {
	switch level {
	case domain.WarningLevelWarn:
		return "warn"
	case domain.WarningLevelError:
		return "error"
	default:
		return "none"
	}
}

func buildSuggestions(report Report) []string {
	var suggestions []string

	if report.Summary.WarningLevel == "error" {
		suggestions = append(suggestions,
			fmt.Sprintf("Estimated live context is high (~%d tokens, %d%% remaining). Compact the conversation soon.",
				report.Summary.EstimatedContextTokens, report.Summary.ContextRemainingPercent))
	} else if report.Summary.WarningLevel == "warn" {
		suggestions = append(suggestions,
			fmt.Sprintf("Context is getting large (~%d tokens). Keep future prompts concise and consider compacting before large tasks.",
				report.Summary.EstimatedContextTokens))
	}

	if report.Summary.DroppableMessages > 0 {
		suggestions = append(suggestions,
			fmt.Sprintf("There are %d droppable user context messages. Prefer replacing large pasted context with focused references or summaries.",
				report.Summary.DroppableMessages))
	}

	if report.Summary.ToolResults > 3 {
		suggestions = append(suggestions,
			fmt.Sprintf("There are %d tool result messages in context. Narrow future reads/searches and avoid returning oversized tool output.",
				report.Summary.ToolResults))
	}

	if len(report.TopReplayCosts) > 0 && report.TopReplayCosts[0].CumulativeReplayTokens >= 3000 {
		item := report.TopReplayCosts[0]
		suggestions = append(suggestions,
			fmt.Sprintf("The highest replay-cost item has been resent %d times for ~%d estimated tokens total. Summarize or trim it.",
				item.ReplayCount, item.CumulativeReplayTokens))
	}

	if report.Summary.TotalReplayEstimatedTokens > report.Summary.EstimatedContextTokens*3 && report.Summary.TotalReplayEstimatedTokens > 0 {
		suggestions = append(suggestions,
			fmt.Sprintf("Historical replay cost is high (~%d estimated tokens replayed). Reduce repeated long context blocks and bulky tool outputs.",
				report.Summary.TotalReplayEstimatedTokens))
	}

	if report.TokenSpend.AveragePerAssistantTurn > 4000 {
		suggestions = append(suggestions,
			fmt.Sprintf("Assistant turns average %d tokens. Ask for tighter responses or fewer exploratory tool calls when possible.",
				report.TokenSpend.AveragePerAssistantTurn))
	}

	largeItems := 0
	for _, item := range report.TopContextItems {
		size := item.ActualTokens
		if size == 0 {
			size = item.EstimatedTokens
		}
		if size >= 1500 {
			largeItems++
		}
	}
	if largeItems > 0 {
		suggestions = append(suggestions,
			fmt.Sprintf("%d of the largest context items are individually large. Reduce repeated long prompts or bulky tool outputs.", largeItems))
	}

	if len(suggestions) == 0 {
		suggestions = append(suggestions, "Current token usage looks healthy. Keep prompts focused and prefer targeted tool calls.")
	}
	return suggestions
}
