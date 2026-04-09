package introspect

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/dkropachev/juju/pkg/domain"
)

type AuditService struct {
	store *domain.SessionStore
}

func NewAuditService(store *domain.SessionStore) *AuditService {
	return &AuditService{store: store}
}

func (s *AuditService) SessionsList(input *SessionsListInput) domain.ToolOutput {
	filter, err := toAnalyticsFilter(input)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	rows, err := s.store.ListAnalyticsSessions(filter)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	return marshalToolOutput(rows)
}

func (s *AuditService) SessionMetricsRead(input *SessionMetricsReadInput) domain.ToolOutput {
	if input == nil || len(input.ConversationIDs) == 0 {
		return domain.NewErrorToolOutput("conversation_ids is required")
	}
	var ids []domain.ConversationID
	for _, raw := range input.ConversationIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			return domain.NewErrorToolOutput(fmt.Sprintf("invalid conversation id: %s", raw))
		}
		ids = append(ids, id)
	}
	rows, err := s.store.GetSessionMetrics(ids)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	type sessionMetrics struct {
		Session domain.SessionAnalyticsSummary `json:"session"`
		Tools   []domain.ToolMetricAggregate   `json:"tools"`
		Turns   []domain.SessionTurnMetric     `json:"turns"`
	}
	var out []sessionMetrics
	for _, row := range rows {
		toolsRows, _ := s.store.GetToolMetrics(row.ConversationID)
		turnRows, _ := s.store.GetSessionTurns(row.ConversationID, 0)
		out = append(out, sessionMetrics{Session: row, Tools: toolsRows, Turns: turnRows})
	}
	return marshalToolOutput(out)
}

func (s *AuditService) ConversationReplayRead(input *ConversationReplayReadInput) domain.ToolOutput {
	if input == nil || input.ConversationID == "" {
		return domain.NewErrorToolOutput("conversation_id is required")
	}
	id, err := uuid.Parse(input.ConversationID)
	if err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("invalid conversation id: %s", input.ConversationID))
	}
	sortBy := "cumulative_replay_tokens"
	if input.SortBy != nil && *input.SortBy != "" {
		sortBy = *input.SortBy
	}
	topN := 20
	if input.TopN != nil && *input.TopN > 0 {
		topN = *input.TopN
	}
	items, err := s.store.GetReplayItems(id, sortBy, topN)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	return marshalToolOutput(items)
}

func (s *AuditService) UsageTimeseriesRead(input *UsageTimeseriesReadInput) domain.ToolOutput {
	bucket := "day"
	days := 30
	var provider, model, cwdContains string
	if input != nil {
		if input.Bucket != nil && *input.Bucket != "" {
			bucket = *input.Bucket
		}
		if input.Days != nil && *input.Days > 0 {
			days = *input.Days
		}
		if input.Provider != nil {
			provider = *input.Provider
		}
		if input.Model != nil {
			model = *input.Model
		}
		if input.CwdContains != nil {
			cwdContains = *input.CwdContains
		}
	}
	rows, err := s.store.GetUsageTimeseries(bucket, days, provider, model, cwdContains)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	return marshalToolOutput(rows)
}

func (s *AuditService) IntrospectCompare(input *IntrospectCompareInput) domain.ToolOutput {
	if input == nil {
		return domain.NewErrorToolOutput("input is required")
	}
	left, err := windowToFilter(input.Left)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	right, err := windowToFilter(input.Right)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	leftAgg, err := s.store.GetUsageAggregate(left)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	rightAgg, err := s.store.GetUsageAggregate(right)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	diff := domain.UsageAggregate{
		Sessions:                   rightAgg.Sessions - leftAgg.Sessions,
		TotalPromptTokens:          rightAgg.TotalPromptTokens - leftAgg.TotalPromptTokens,
		TotalCompletionTokens:      rightAgg.TotalCompletionTokens - leftAgg.TotalCompletionTokens,
		TotalTokens:                rightAgg.TotalTokens - leftAgg.TotalTokens,
		TotalReplayEstimatedTokens: rightAgg.TotalReplayEstimatedTokens - leftAgg.TotalReplayEstimatedTokens,
		CompactionCount:            rightAgg.CompactionCount - leftAgg.CompactionCount,
		AuthRecoveryCount:          rightAgg.AuthRecoveryCount - leftAgg.AuthRecoveryCount,
		ToolCallCount:              rightAgg.ToolCallCount - leftAgg.ToolCallCount,
	}
	return marshalToolOutput(map[string]interface{}{
		"left":  leftAgg,
		"right": rightAgg,
		"diff":  diff,
	})
}

func (s *AuditService) SessionTraceRead(input *SessionTraceReadInput) domain.ToolOutput {
	if input == nil || input.ConversationID == "" {
		return domain.NewErrorToolOutput("conversation_id is required")
	}
	id, err := uuid.Parse(input.ConversationID)
	if err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("invalid conversation id: %s", input.ConversationID))
	}
	maxTurns := 0
	if input.MaxTurns != nil && *input.MaxTurns > 0 {
		maxTurns = *input.MaxTurns
	}
	trace, err := s.store.GetSessionTrace(id, maxTurns)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	return marshalToolOutput(trace)
}

func (s *AuditService) ToolProxyRequestsRead(input *ToolProxyRequestsReadInput) domain.ToolOutput {
	filter, err := toToolProxyFilter(input)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	rows, err := s.store.GetToolProxyRequests(filter)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	return marshalToolOutput(rows)
}

func (s *AuditService) ToolProxyStatsRead(input *ToolProxyStatsReadInput) domain.ToolOutput {
	filter, err := toToolProxyStatsFilter(input)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	stats, err := s.store.GetToolProxyStats(filter)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	return marshalToolOutput(stats)
}

func (s *AuditService) FallbackAttemptsRead(input *FallbackAttemptsReadInput) domain.ToolOutput {
	filter, err := toFallbackFilter(input)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	rows, err := s.store.GetFallbackAttempts(filter)
	if err != nil {
		return domain.NewErrorToolOutput(err.Error())
	}
	return marshalToolOutput(rows)
}

func marshalToolOutput(v interface{}) domain.ToolOutput {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return domain.NewErrorToolOutput(fmt.Sprintf("failed to serialize analytics output: %v", err))
	}
	return domain.NewTextToolOutput(string(data))
}

func toAnalyticsFilter(input *SessionsListInput) (domain.AnalyticsFilter, error) {
	var filter domain.AnalyticsFilter
	if input == nil {
		return filter, nil
	}
	if input.From != nil && *input.From != "" {
		t, err := time.Parse("2006-01-02", *input.From)
		if err != nil {
			return filter, fmt.Errorf("invalid from date: %s", *input.From)
		}
		filter.From = &t
	}
	if input.To != nil && *input.To != "" {
		t, err := time.Parse("2006-01-02", *input.To)
		if err != nil {
			return filter, fmt.Errorf("invalid to date: %s", *input.To)
		}
		end := t.Add(24*time.Hour - time.Nanosecond)
		filter.To = &end
	}
	if input.Provider != nil {
		filter.Provider = *input.Provider
	}
	if input.Model != nil {
		filter.Model = *input.Model
	}
	if input.CwdContains != nil {
		filter.CWDContains = *input.CwdContains
	}
	if input.MinTotalTokens != nil {
		filter.MinTotalTokens = *input.MinTotalTokens
	}
	if input.Limit != nil {
		filter.Limit = *input.Limit
	}
	return filter, nil
}

func windowToFilter(input AuditWindowInput) (domain.AnalyticsFilter, error) {
	var filter domain.AnalyticsFilter
	now := time.Now()
	if input.Days != nil && *input.Days > 0 {
		offset := 0
		if input.OffsetDays != nil {
			offset = *input.OffsetDays
		}
		to := now.AddDate(0, 0, -offset)
		from := to.AddDate(0, 0, -*input.Days)
		filter.From = &from
		filter.To = &to
	}
	if input.From != nil && *input.From != "" {
		t, err := time.Parse("2006-01-02", *input.From)
		if err != nil {
			return filter, fmt.Errorf("invalid left/right from date: %s", *input.From)
		}
		filter.From = &t
	}
	if input.To != nil && *input.To != "" {
		t, err := time.Parse("2006-01-02", *input.To)
		if err != nil {
			return filter, fmt.Errorf("invalid left/right to date: %s", *input.To)
		}
		end := t.Add(24*time.Hour - time.Nanosecond)
		filter.To = &end
	}
	if input.Provider != nil {
		filter.Provider = *input.Provider
	}
	if input.Model != nil {
		filter.Model = *input.Model
	}
	if input.CwdContains != nil {
		filter.CWDContains = *input.CwdContains
	}
	return filter, nil
}

func toToolProxyFilter(input *ToolProxyRequestsReadInput) (domain.ToolProxyRequestFilter, error) {
	filter := domain.ToolProxyRequestFilter{Scope: domain.ToolProxyScopeGlobal}
	if input == nil {
		return filter, nil
	}
	if input.Scope != nil && strings.TrimSpace(*input.Scope) != "" {
		filter.Scope = domain.ToolProxyScope(strings.ToLower(strings.TrimSpace(*input.Scope)))
	}
	if input.ScopeValue != nil {
		filter.ScopeValue = strings.TrimSpace(*input.ScopeValue)
	}
	if input.Limit != nil {
		filter.Limit = *input.Limit
	}
	if input.Status != nil {
		filter.Status = strings.TrimSpace(*input.Status)
	}
	if input.Area != nil {
		filter.Area = strings.TrimSpace(*input.Area)
	}
	switch filter.Scope {
	case domain.ToolProxyScopeGlobal:
	case domain.ToolProxyScopeSession, domain.ToolProxyScopeRepo:
		if filter.ScopeValue == "" {
			return filter, fmt.Errorf("scope_value is required for scope %q", filter.Scope)
		}
	default:
		return filter, fmt.Errorf("invalid scope %q", filter.Scope)
	}
	return filter, nil
}

func toToolProxyStatsFilter(input *ToolProxyStatsReadInput) (domain.ToolProxyRequestFilter, error) {
	if input == nil {
		return domain.ToolProxyRequestFilter{Scope: domain.ToolProxyScopeGlobal}, nil
	}
	return toToolProxyFilter(&ToolProxyRequestsReadInput{
		Scope:      input.Scope,
		ScopeValue: input.ScopeValue,
		Status:     input.Status,
		Area:       input.Area,
	})
}

func toFallbackFilter(input *FallbackAttemptsReadInput) (domain.FallbackAttemptFilter, error) {
	filter := domain.FallbackAttemptFilter{Scope: domain.ToolProxyScopeGlobal}
	if input == nil {
		return filter, nil
	}
	if input.Scope != nil && strings.TrimSpace(*input.Scope) != "" {
		filter.Scope = domain.ToolProxyScope(strings.ToLower(strings.TrimSpace(*input.Scope)))
	}
	if input.ScopeValue != nil {
		filter.ScopeValue = strings.TrimSpace(*input.ScopeValue)
	}
	if input.Limit != nil {
		filter.Limit = *input.Limit
	}
	if input.Layer != nil {
		filter.Layer = strings.TrimSpace(*input.Layer)
	}
	if input.Trigger != nil {
		filter.Trigger = strings.TrimSpace(*input.Trigger)
	}
	if input.Outcome != nil {
		filter.Outcome = strings.TrimSpace(*input.Outcome)
	}
	switch filter.Scope {
	case domain.ToolProxyScopeGlobal:
	case domain.ToolProxyScopeSession, domain.ToolProxyScopeRepo:
		if filter.ScopeValue == "" {
			return filter, fmt.Errorf("scope_value is required for scope %q", filter.Scope)
		}
	default:
		return filter, fmt.Errorf("invalid scope %q", filter.Scope)
	}
	return filter, nil
}
