package domain

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

// SessionStore handles reading and writing session recordings to a SQLite database.
type SessionStore struct {
	db *sql.DB
}

// NewSessionStore opens (or creates) a SQLite database at dir/sessions.db.
func NewSessionStore(dir string) (*SessionStore, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create session dir: %w", err)
	}

	dbPath := filepath.Join(dir, "sessions.db")
	db, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	// Set connection pool to 1 for SQLite (it doesn't support concurrent writers)
	db.SetMaxOpenConns(1)

	s := &SessionStore{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *SessionStore) Close() error {
	return s.db.Close()
}

func (s *SessionStore) migrate() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS sessions (
			conversation_id TEXT PRIMARY KEY,
			version         INTEGER NOT NULL DEFAULT 1,
			created_at      TEXT    NOT NULL,
			agent_id        TEXT    NOT NULL DEFAULT '',
			model           TEXT    NOT NULL DEFAULT '',
			provider_url    TEXT    NOT NULL DEFAULT '',
			cwd             TEXT    NOT NULL DEFAULT '',
			first_user_msg  TEXT    NOT NULL DEFAULT ''
		);

		CREATE TABLE IF NOT EXISTS events (
			id              INTEGER PRIMARY KEY AUTOINCREMENT,
			conversation_id TEXT    NOT NULL,
			seq             INTEGER NOT NULL,
			ts              TEXT    NOT NULL,
			type            TEXT    NOT NULL,
			data            TEXT    NOT NULL,
			FOREIGN KEY (conversation_id) REFERENCES sessions(conversation_id) ON DELETE CASCADE
		);

		CREATE INDEX IF NOT EXISTS idx_events_conv_seq
			ON events(conversation_id, seq);

		CREATE INDEX IF NOT EXISTS idx_events_conv_type
			ON events(conversation_id, type);

		CREATE TABLE IF NOT EXISTS session_stats (
			conversation_id TEXT PRIMARY KEY,
			ended_at TEXT NOT NULL DEFAULT '',
			provider_url TEXT NOT NULL DEFAULT '',
			cwd TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			total_prompt_tokens INTEGER NOT NULL DEFAULT 0,
			total_completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			total_replay_estimated_tokens INTEGER NOT NULL DEFAULT 0,
			compaction_count INTEGER NOT NULL DEFAULT 0,
			auth_recovery_count INTEGER NOT NULL DEFAULT 0,
			tool_call_count INTEGER NOT NULL DEFAULT 0,
			user_message_count INTEGER NOT NULL DEFAULT 0,
			assistant_message_count INTEGER NOT NULL DEFAULT 0,
			tool_result_count INTEGER NOT NULL DEFAULT 0,
			FOREIGN KEY (conversation_id) REFERENCES sessions(conversation_id) ON DELETE CASCADE
		);

		CREATE TABLE IF NOT EXISTS session_turns (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conversation_id TEXT NOT NULL,
			turn_index INTEGER NOT NULL,
			request_index INTEGER NOT NULL,
			started_at TEXT NOT NULL DEFAULT '',
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			message_count INTEGER NOT NULL DEFAULT 0,
			tool_calls INTEGER NOT NULL DEFAULT 0,
			retries INTEGER NOT NULL DEFAULT 0,
			failed INTEGER NOT NULL DEFAULT 0,
			failure_kind TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (conversation_id) REFERENCES sessions(conversation_id) ON DELETE CASCADE
		);

		CREATE INDEX IF NOT EXISTS idx_session_turns_conv_turn
			ON session_turns(conversation_id, turn_index, request_index);

		CREATE TABLE IF NOT EXISTS replay_items (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conversation_id TEXT NOT NULL,
			message_id TEXT NOT NULL,
			kind TEXT NOT NULL DEFAULT '',
			category TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			preview TEXT NOT NULL DEFAULT '',
			estimated_tokens INTEGER NOT NULL DEFAULT 0,
			replay_count INTEGER NOT NULL DEFAULT 0,
			cumulative_replay_tokens INTEGER NOT NULL DEFAULT 0,
			last_replay_turn INTEGER NOT NULL DEFAULT 0,
			FOREIGN KEY (conversation_id) REFERENCES sessions(conversation_id) ON DELETE CASCADE
		);

		CREATE INDEX IF NOT EXISTS idx_replay_items_conv_cost
			ON replay_items(conversation_id, cumulative_replay_tokens DESC);

		CREATE TABLE IF NOT EXISTS tool_metrics (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conversation_id TEXT NOT NULL,
			tool_name TEXT NOT NULL,
			calls INTEGER NOT NULL DEFAULT 0,
			errors INTEGER NOT NULL DEFAULT 0,
			total_duration_ms INTEGER NOT NULL DEFAULT 0,
			output_estimated_tokens INTEGER NOT NULL DEFAULT 0,
			FOREIGN KEY (conversation_id) REFERENCES sessions(conversation_id) ON DELETE CASCADE
		);

		CREATE INDEX IF NOT EXISTS idx_tool_metrics_conv_tool
			ON tool_metrics(conversation_id, tool_name);

		CREATE TABLE IF NOT EXISTS tool_proxy_requests (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conversation_id TEXT NOT NULL,
			seq INTEGER NOT NULL,
			created_at TEXT NOT NULL,
			cwd TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			action_text TEXT NOT NULL DEFAULT '',
			where_text TEXT NOT NULL DEFAULT '',
			what_text TEXT NOT NULL DEFAULT '',
			return_text TEXT NOT NULL DEFAULT '',
			query_text TEXT NOT NULL DEFAULT '',
			constraints_json TEXT NOT NULL DEFAULT '',
			analysis_json TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT '',
			adapter TEXT NOT NULL DEFAULT '',
			capability_id TEXT NOT NULL DEFAULT '',
			confidence INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_text TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (conversation_id) REFERENCES sessions(conversation_id) ON DELETE CASCADE
		);

		CREATE UNIQUE INDEX IF NOT EXISTS idx_tool_proxy_requests_conv_seq
			ON tool_proxy_requests(conversation_id, seq);

		CREATE INDEX IF NOT EXISTS idx_tool_proxy_requests_created
			ON tool_proxy_requests(created_at DESC);

		CREATE INDEX IF NOT EXISTS idx_tool_proxy_requests_cwd_created
			ON tool_proxy_requests(cwd, created_at DESC);

		CREATE TABLE IF NOT EXISTS fallback_attempts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conversation_id TEXT NOT NULL,
			seq INTEGER NOT NULL,
			created_at TEXT NOT NULL,
			cwd TEXT NOT NULL DEFAULT '',
			layer TEXT NOT NULL DEFAULT '',
			trigger TEXT NOT NULL DEFAULT '',
			attempt INTEGER NOT NULL DEFAULT 0,
			tool_name TEXT NOT NULL DEFAULT '',
			outcome TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			details_json TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (conversation_id) REFERENCES sessions(conversation_id) ON DELETE CASCADE
		);

		CREATE UNIQUE INDEX IF NOT EXISTS idx_fallback_attempts_conv_seq
			ON fallback_attempts(conversation_id, seq);

		CREATE INDEX IF NOT EXISTS idx_fallback_attempts_created
			ON fallback_attempts(created_at DESC);

		CREATE INDEX IF NOT EXISTS idx_fallback_attempts_cwd_created
			ON fallback_attempts(cwd, created_at DESC);

		CREATE TABLE IF NOT EXISTS analytics_benchmarks (
			id TEXT PRIMARY KEY,
			created_at TEXT NOT NULL,
			repo TEXT NOT NULL DEFAULT '',
			mode TEXT NOT NULL DEFAULT '',
			left_provider TEXT NOT NULL DEFAULT '',
			left_model TEXT NOT NULL DEFAULT '',
			right_provider TEXT NOT NULL DEFAULT '',
			right_model TEXT NOT NULL DEFAULT '',
			judge_provider TEXT NOT NULL DEFAULT '',
			judge_model TEXT NOT NULL DEFAULT '',
			case_count INTEGER NOT NULL DEFAULT 0,
			left_successes INTEGER NOT NULL DEFAULT 0,
			right_successes INTEGER NOT NULL DEFAULT 0,
			left_failures INTEGER NOT NULL DEFAULT 0,
			right_failures INTEGER NOT NULL DEFAULT 0,
			left_wins INTEGER NOT NULL DEFAULT 0,
			right_wins INTEGER NOT NULL DEFAULT 0,
			ties INTEGER NOT NULL DEFAULT 0,
			details_json TEXT NOT NULL DEFAULT '{}'
		);

		CREATE INDEX IF NOT EXISTS idx_analytics_benchmarks_repo_created
			ON analytics_benchmarks(repo, created_at DESC);

		CREATE INDEX IF NOT EXISTS idx_analytics_benchmarks_models_created
			ON analytics_benchmarks(left_provider, left_model, right_provider, right_model, created_at DESC);
	`)
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`ALTER TABLE tool_proxy_requests ADD COLUMN action_text TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return err
		}
	}
	if _, err := s.db.Exec(`ALTER TABLE tool_proxy_requests ADD COLUMN analysis_json TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return err
		}
	}
	return nil
}

// Save writes a complete session recording to the database in a single transaction.
func (s *SessionStore) Save(rec *SessionRecording) error {
	return s.SaveWithAnalytics(rec, nil)
}

// SaveWithAnalytics writes a complete session recording and optional analytics in a single transaction.
func (s *SessionStore) SaveWithAnalytics(rec *SessionRecording, analytics *SessionAnalytics) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Extract metadata from events for the sessions table
	agentID, model, providerURL, cwd := "", "", "", ""
	firstUserMsg := ""
	createdAt := rec.CreatedAt
	for _, event := range rec.Events {
		switch event.Type {
		case EventSessionStart:
			// Use the session_start event timestamp as the real creation time
			createdAt = event.Timestamp
			var d SessionStartData
			if json.Unmarshal(event.Data, &d) == nil {
				agentID = d.AgentID
				model = d.Model
				providerURL = d.ProviderURL
				cwd = d.CWD
			}
		case EventUserMessage:
			if firstUserMsg == "" {
				var d SessionUserMessageData
				if json.Unmarshal(event.Data, &d) == nil {
					firstUserMsg = d.RawInput
					if len(firstUserMsg) > 200 {
						firstUserMsg = firstUserMsg[:200] + "..."
					}
				}
			}
		}
	}

	// Upsert session row
	_, err = tx.Exec(`
		INSERT INTO sessions (conversation_id, version, created_at, agent_id, model, provider_url, cwd, first_user_msg)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(conversation_id) DO UPDATE SET
			version        = excluded.version,
			created_at     = excluded.created_at,
			agent_id       = excluded.agent_id,
			model          = excluded.model,
			provider_url   = excluded.provider_url,
			cwd            = excluded.cwd,
			first_user_msg = excluded.first_user_msg
	`, rec.ConversationID.String(), rec.Version, createdAt.Format(time.RFC3339Nano),
		agentID, model, providerURL, cwd, firstUserMsg)
	if err != nil {
		return fmt.Errorf("upsert session: %w", err)
	}

	// Delete existing events for this conversation (overwrite semantics)
	_, err = tx.Exec(`DELETE FROM events WHERE conversation_id = ?`, rec.ConversationID.String())
	if err != nil {
		return fmt.Errorf("delete old events: %w", err)
	}

	// Insert all events
	stmt, err := tx.Prepare(`
		INSERT INTO events (conversation_id, seq, ts, type, data)
		VALUES (?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare insert: %w", err)
	}
	defer stmt.Close()

	for _, event := range rec.Events {
		dataStr := string(event.Data)
		_, err = stmt.Exec(
			rec.ConversationID.String(),
			event.Sequence,
			event.Timestamp.Format(time.RFC3339Nano),
			string(event.Type),
			dataStr,
		)
		if err != nil {
			return fmt.Errorf("insert event %d: %w", event.Sequence, err)
		}
	}

	if err := s.saveAnalyticsTx(tx, rec, analytics); err != nil {
		return err
	}

	return tx.Commit()
}

// AppendEvent adds a single event to an existing session.
// Creates the session row if it doesn't exist.
func (s *SessionStore) AppendEvent(convID ConversationID, event SessionEvent) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Ensure session row exists (use event timestamp as default created_at)
	_, err = tx.Exec(`
		INSERT OR IGNORE INTO sessions (conversation_id, version, created_at)
		VALUES (?, 1, ?)
	`, convID.String(), event.Timestamp.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("ensure session: %w", err)
	}

	// Update session metadata from event if applicable
	switch event.Type {
	case EventSessionStart:
		var d SessionStartData
		if json.Unmarshal(event.Data, &d) == nil {
			_, _ = tx.Exec(`
				UPDATE sessions SET agent_id = ?, model = ?, provider_url = ?, cwd = ?, created_at = ?
				WHERE conversation_id = ?
			`, d.AgentID, d.Model, d.ProviderURL, d.CWD, event.Timestamp.Format(time.RFC3339Nano), convID.String())
		}
	case EventUserMessage:
		var d SessionUserMessageData
		if json.Unmarshal(event.Data, &d) == nil {
			_, _ = tx.Exec(`
				UPDATE sessions SET first_user_msg = ?
				WHERE conversation_id = ? AND first_user_msg = ''
			`, d.RawInput, convID.String())
		}
	}

	dataStr := string(event.Data)
	_, err = tx.Exec(`
		INSERT INTO events (conversation_id, seq, ts, type, data)
		VALUES (?, ?, ?, ?, ?)
	`, convID.String(), event.Sequence, event.Timestamp.Format(time.RFC3339Nano),
		string(event.Type), dataStr)
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}

	return tx.Commit()
}

// Load reads a complete session recording from the database.
func (s *SessionStore) Load(convID ConversationID) (*SessionRecording, error) {
	// Load session metadata
	var versionInt int
	var createdAtStr string
	err := s.db.QueryRow(`
		SELECT version, created_at FROM sessions WHERE conversation_id = ?
	`, convID.String()).Scan(&versionInt, &createdAtStr)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("session not found: %s", convID)
		}
		return nil, fmt.Errorf("query session: %w", err)
	}

	createdAt, _ := time.Parse(time.RFC3339Nano, createdAtStr)

	// Load events
	rows, err := s.db.Query(`
		SELECT seq, ts, type, data FROM events
		WHERE conversation_id = ?
		ORDER BY seq ASC
	`, convID.String())
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	defer rows.Close()

	var events []SessionEvent
	for rows.Next() {
		var seq int
		var tsStr, eventType, dataStr string
		if err := rows.Scan(&seq, &tsStr, &eventType, &dataStr); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		events = append(events, SessionEvent{
			Sequence:  seq,
			Timestamp: ts,
			Type:      SessionEventType(eventType),
			Data:      json.RawMessage(dataStr),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate events: %w", err)
	}

	return &SessionRecording{
		Version:        versionInt,
		ConversationID: convID,
		CreatedAt:      createdAt,
		Events:         events,
	}, nil
}

// List returns summaries of all stored sessions, newest first.
func (s *SessionStore) List() ([]SessionSummary, error) {
	rows, err := s.db.Query(`
		SELECT s.conversation_id, s.created_at, s.first_user_msg,
			   COUNT(e.id) AS event_count
		FROM sessions s
		LEFT JOIN events e ON e.conversation_id = s.conversation_id
		GROUP BY s.conversation_id
		ORDER BY s.created_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("query sessions: %w", err)
	}
	defer rows.Close()

	var summaries []SessionSummary
	for rows.Next() {
		var convIDStr, createdAtStr, firstMsg string
		var eventCount int
		if err := rows.Scan(&convIDStr, &createdAtStr, &firstMsg, &eventCount); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}

		convID, err := uuid.Parse(convIDStr)
		if err != nil {
			continue // skip corrupt entries
		}
		createdAt, _ := time.Parse(time.RFC3339Nano, createdAtStr)

		summaries = append(summaries, SessionSummary{
			ConversationID: convID,
			CreatedAt:      createdAt,
			EventCount:     eventCount,
			FirstUserMsg:   firstMsg,
		})
	}
	return summaries, rows.Err()
}

// Delete removes a session and all its events.
func (s *SessionStore) Delete(convID ConversationID) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`DELETE FROM events WHERE conversation_id = ?`, convID.String())
	if err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM sessions WHERE conversation_id = ?`, convID.String())
	if err != nil {
		return err
	}
	return tx.Commit()
}

// QueryEventsByType returns all events of a specific type for a session.
func (s *SessionStore) QueryEventsByType(convID ConversationID, eventType SessionEventType) ([]SessionEvent, error) {
	rows, err := s.db.Query(`
		SELECT seq, ts, type, data FROM events
		WHERE conversation_id = ? AND type = ?
		ORDER BY seq ASC
	`, convID.String(), string(eventType))
	if err != nil {
		return nil, fmt.Errorf("query events by type: %w", err)
	}
	defer rows.Close()

	var events []SessionEvent
	for rows.Next() {
		var seq int
		var tsStr, evtType, dataStr string
		if err := rows.Scan(&seq, &tsStr, &evtType, &dataStr); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		events = append(events, SessionEvent{
			Sequence:  seq,
			Timestamp: ts,
			Type:      SessionEventType(evtType),
			Data:      json.RawMessage(dataStr),
		})
	}
	return events, rows.Err()
}

func (s *SessionStore) ListAnalyticsSessions(filter AnalyticsFilter) ([]SessionAnalyticsSummary, error) {
	query := `
		SELECT s.conversation_id, s.created_at, ss.ended_at, ss.cwd, ss.provider_url, ss.model,
		       s.first_user_msg, ss.total_prompt_tokens, ss.total_completion_tokens, ss.total_tokens,
		       ss.total_replay_estimated_tokens, ss.compaction_count, ss.auth_recovery_count,
		       ss.tool_call_count, ss.user_message_count, ss.assistant_message_count, ss.tool_result_count
		FROM sessions s
		LEFT JOIN session_stats ss ON ss.conversation_id = s.conversation_id
	`
	where, args := buildAnalyticsWhere(filter)
	if where != "" {
		query += " WHERE " + where
	}
	query += " ORDER BY s.created_at DESC"
	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", filter.Limit)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query analytics sessions: %w", err)
	}
	defer rows.Close()

	var out []SessionAnalyticsSummary
	for rows.Next() {
		var convIDStr, createdAtStr, endedAtStr, cwd, providerURL, model, firstMsg string
		var totalPrompt, totalCompletion, totalTokens, replayTokens, compactCount, authCount int
		var toolCalls, userMsgs, assistantMsgs, toolResults int
		if err := rows.Scan(&convIDStr, &createdAtStr, &endedAtStr, &cwd, &providerURL, &model, &firstMsg,
			&totalPrompt, &totalCompletion, &totalTokens, &replayTokens, &compactCount, &authCount,
			&toolCalls, &userMsgs, &assistantMsgs, &toolResults); err != nil {
			return nil, fmt.Errorf("scan analytics session: %w", err)
		}
		convID, err := uuid.Parse(convIDStr)
		if err != nil {
			continue
		}
		createdAt, _ := time.Parse(time.RFC3339Nano, createdAtStr)
		var endedAt *time.Time
		if endedAtStr != "" {
			if t, err := time.Parse(time.RFC3339Nano, endedAtStr); err == nil {
				endedAt = &t
			}
		}
		out = append(out, SessionAnalyticsSummary{
			ConversationID:             convID,
			CreatedAt:                  createdAt,
			EndedAt:                    endedAt,
			CWD:                        cwd,
			Provider:                   providerURL,
			Model:                      model,
			FirstUserMsg:               firstMsg,
			TotalPromptTokens:          totalPrompt,
			TotalCompletionTokens:      totalCompletion,
			TotalTokens:                totalTokens,
			TotalReplayEstimatedTokens: replayTokens,
			CompactionCount:            compactCount,
			AuthRecoveryCount:          authCount,
			ToolCallCount:              toolCalls,
			UserMessageCount:           userMsgs,
			AssistantMessageCount:      assistantMsgs,
			ToolResultCount:            toolResults,
		})
	}
	return out, rows.Err()
}

func (s *SessionStore) GetSessionMetrics(convIDs []ConversationID) ([]SessionAnalyticsSummary, error) {
	if len(convIDs) == 0 {
		return nil, nil
	}
	placeholders := make([]string, 0, len(convIDs))
	args := make([]interface{}, 0, len(convIDs))
	for _, id := range convIDs {
		placeholders = append(placeholders, "?")
		args = append(args, id.String())
	}
	query := `
		SELECT s.conversation_id, s.created_at, ss.ended_at, ss.cwd, ss.provider_url, ss.model,
		       s.first_user_msg, ss.total_prompt_tokens, ss.total_completion_tokens, ss.total_tokens,
		       ss.total_replay_estimated_tokens, ss.compaction_count, ss.auth_recovery_count,
		       ss.tool_call_count, ss.user_message_count, ss.assistant_message_count, ss.tool_result_count
		FROM sessions s
		LEFT JOIN session_stats ss ON ss.conversation_id = s.conversation_id
		WHERE s.conversation_id IN (` + strings.Join(placeholders, ",") + `)
	`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query session metrics: %w", err)
	}
	defer rows.Close()
	var out []SessionAnalyticsSummary
	for rows.Next() {
		var convIDStr, createdAtStr, endedAtStr, cwd, providerURL, model, firstMsg string
		var totalPrompt, totalCompletion, totalTokens, replayTokens, compactCount, authCount int
		var toolCalls, userMsgs, assistantMsgs, toolResults int
		if err := rows.Scan(&convIDStr, &createdAtStr, &endedAtStr, &cwd, &providerURL, &model, &firstMsg,
			&totalPrompt, &totalCompletion, &totalTokens, &replayTokens, &compactCount, &authCount,
			&toolCalls, &userMsgs, &assistantMsgs, &toolResults); err != nil {
			return nil, fmt.Errorf("scan session metrics: %w", err)
		}
		convID, _ := uuid.Parse(convIDStr)
		createdAt, _ := time.Parse(time.RFC3339Nano, createdAtStr)
		var endedAt *time.Time
		if endedAtStr != "" {
			if t, err := time.Parse(time.RFC3339Nano, endedAtStr); err == nil {
				endedAt = &t
			}
		}
		out = append(out, SessionAnalyticsSummary{
			ConversationID:             convID,
			CreatedAt:                  createdAt,
			EndedAt:                    endedAt,
			CWD:                        cwd,
			Provider:                   providerURL,
			Model:                      model,
			FirstUserMsg:               firstMsg,
			TotalPromptTokens:          totalPrompt,
			TotalCompletionTokens:      totalCompletion,
			TotalTokens:                totalTokens,
			TotalReplayEstimatedTokens: replayTokens,
			CompactionCount:            compactCount,
			AuthRecoveryCount:          authCount,
			ToolCallCount:              toolCalls,
			UserMessageCount:           userMsgs,
			AssistantMessageCount:      assistantMsgs,
			ToolResultCount:            toolResults,
		})
	}
	return out, rows.Err()
}

func (s *SessionStore) GetReplayItems(convID ConversationID, sortBy string, topN int) ([]ReplayAnalyticsItem, error) {
	order := "cumulative_replay_tokens DESC"
	if sortBy == "replay_count" {
		order = "replay_count DESC, cumulative_replay_tokens DESC"
	}
	query := `
		SELECT message_id, kind, category, role, source, preview,
		       estimated_tokens, replay_count, cumulative_replay_tokens, last_replay_turn
		FROM replay_items
		WHERE conversation_id = ?
		ORDER BY ` + order
	if topN > 0 {
		query += fmt.Sprintf(" LIMIT %d", topN)
	}
	rows, err := s.db.Query(query, convID.String())
	if err != nil {
		return nil, fmt.Errorf("query replay items: %w", err)
	}
	defer rows.Close()
	var out []ReplayAnalyticsItem
	for rows.Next() {
		var item ReplayAnalyticsItem
		if err := rows.Scan(&item.MessageID, &item.Kind, &item.Category, &item.Role, &item.Source, &item.Preview,
			&item.EstimatedTokens, &item.ReplayCount, &item.CumulativeReplayTokens, &item.LastReplayTurn); err != nil {
			return nil, fmt.Errorf("scan replay item: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *SessionStore) GetUsageTimeseries(bucket string, days int, provider, model, cwdContains string) ([]UsageTimeseriesBucket, error) {
	groupExpr := "strftime('%Y-%m-%d', s.created_at)"
	if bucket == "week" {
		groupExpr = "strftime('%Y-W%W', s.created_at)"
	}
	query := `
		SELECT ` + groupExpr + ` AS bucket_date, ss.provider_url, ss.model,
		       COUNT(*) AS sessions,
		       COALESCE(SUM(ss.total_prompt_tokens), 0),
		       COALESCE(SUM(ss.total_completion_tokens), 0),
		       COALESCE(SUM(ss.total_tokens), 0),
		       COALESCE(SUM(ss.total_replay_estimated_tokens), 0),
		       COALESCE(SUM(ss.compaction_count), 0),
		       COALESCE(SUM(ss.auth_recovery_count), 0)
		FROM sessions s
		LEFT JOIN session_stats ss ON ss.conversation_id = s.conversation_id
	`
	filter := AnalyticsFilter{Provider: provider, Model: model, CWDContains: cwdContains}
	if days > 0 {
		from := time.Now().AddDate(0, 0, -days)
		filter.From = &from
	}
	where, args := buildAnalyticsWhere(filter)
	if where != "" {
		query += " WHERE " + where
	}
	query += " GROUP BY bucket_date, ss.provider_url, ss.model ORDER BY bucket_date ASC"
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query usage timeseries: %w", err)
	}
	defer rows.Close()
	var out []UsageTimeseriesBucket
	for rows.Next() {
		var b UsageTimeseriesBucket
		if err := rows.Scan(&b.BucketDate, &b.Provider, &b.Model, &b.Sessions,
			&b.TotalPromptTokens, &b.TotalCompletionTokens, &b.TotalTokens,
			&b.TotalReplayEstimatedTokens, &b.CompactionCount, &b.AuthRecoveryCount); err != nil {
			return nil, fmt.Errorf("scan usage bucket: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *SessionStore) GetUsageAggregate(filter AnalyticsFilter) (UsageAggregate, error) {
	query := `
		SELECT COUNT(*),
		       COALESCE(SUM(ss.total_prompt_tokens), 0),
		       COALESCE(SUM(ss.total_completion_tokens), 0),
		       COALESCE(SUM(ss.total_tokens), 0),
		       COALESCE(SUM(ss.total_replay_estimated_tokens), 0),
		       COALESCE(SUM(ss.compaction_count), 0),
		       COALESCE(SUM(ss.auth_recovery_count), 0),
		       COALESCE(SUM(ss.tool_call_count), 0)
		FROM sessions s
		LEFT JOIN session_stats ss ON ss.conversation_id = s.conversation_id
	`
	where, args := buildAnalyticsWhere(filter)
	if where != "" {
		query += " WHERE " + where
	}
	var out UsageAggregate
	err := s.db.QueryRow(query, args...).Scan(&out.Sessions, &out.TotalPromptTokens, &out.TotalCompletionTokens,
		&out.TotalTokens, &out.TotalReplayEstimatedTokens, &out.CompactionCount, &out.AuthRecoveryCount, &out.ToolCallCount)
	if err != nil {
		return out, fmt.Errorf("query usage aggregate: %w", err)
	}
	return out, nil
}

func (s *SessionStore) SaveAnalyticsBenchmark(run *AnalyticsBenchmarkRun) error {
	if run == nil {
		return fmt.Errorf("analytics benchmark is required")
	}
	details, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("marshal analytics benchmark: %w", err)
	}
	summary := run.Summary
	if summary.ID == "" {
		return fmt.Errorf("analytics benchmark id is required")
	}
	if summary.CreatedAt.IsZero() {
		summary.CreatedAt = time.Now()
	}
	_, err = s.db.Exec(`
		INSERT INTO analytics_benchmarks (
			id, created_at, repo, mode, left_provider, left_model, right_provider, right_model,
			judge_provider, judge_model, case_count, left_successes, right_successes,
			left_failures, right_failures, left_wins, right_wins, ties, details_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			created_at = excluded.created_at,
			repo = excluded.repo,
			mode = excluded.mode,
			left_provider = excluded.left_provider,
			left_model = excluded.left_model,
			right_provider = excluded.right_provider,
			right_model = excluded.right_model,
			judge_provider = excluded.judge_provider,
			judge_model = excluded.judge_model,
			case_count = excluded.case_count,
			left_successes = excluded.left_successes,
			right_successes = excluded.right_successes,
			left_failures = excluded.left_failures,
			right_failures = excluded.right_failures,
			left_wins = excluded.left_wins,
			right_wins = excluded.right_wins,
			ties = excluded.ties,
			details_json = excluded.details_json
	`, summary.ID, summary.CreatedAt.Format(time.RFC3339Nano), summary.Repo, summary.Mode,
		summary.LeftProvider, summary.LeftModel, summary.RightProvider, summary.RightModel,
		summary.JudgeProvider, summary.JudgeModel, summary.CaseCount, summary.LeftSuccesses,
		summary.RightSuccesses, summary.LeftFailures, summary.RightFailures, summary.LeftWins,
		summary.RightWins, summary.Ties, string(details))
	if err != nil {
		return fmt.Errorf("save analytics benchmark: %w", err)
	}
	return nil
}

func (s *SessionStore) ListAnalyticsBenchmarks(filter AnalyticsBenchmarkFilter) ([]AnalyticsBenchmarkSummary, error) {
	query := `
		SELECT id, created_at, repo, mode, left_provider, left_model, right_provider, right_model,
		       judge_provider, judge_model, case_count, left_successes, right_successes,
		       left_failures, right_failures, left_wins, right_wins, ties
		FROM analytics_benchmarks
	`
	var where []string
	var args []interface{}
	if strings.TrimSpace(filter.Repo) != "" {
		where = append(where, "repo = ?")
		args = append(args, strings.TrimSpace(filter.Repo))
	}
	if strings.TrimSpace(filter.Provider) != "" {
		where = append(where, "(left_provider = ? OR right_provider = ?)")
		args = append(args, filter.Provider, filter.Provider)
	}
	if strings.TrimSpace(filter.Model) != "" {
		where = append(where, "(left_model = ? OR right_model = ?)")
		args = append(args, filter.Model, filter.Model)
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY created_at DESC"
	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", filter.Limit)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query analytics benchmarks: %w", err)
	}
	defer rows.Close()
	var out []AnalyticsBenchmarkSummary
	for rows.Next() {
		var item AnalyticsBenchmarkSummary
		var createdAt string
		if err := rows.Scan(&item.ID, &createdAt, &item.Repo, &item.Mode, &item.LeftProvider, &item.LeftModel,
			&item.RightProvider, &item.RightModel, &item.JudgeProvider, &item.JudgeModel, &item.CaseCount,
			&item.LeftSuccesses, &item.RightSuccesses, &item.LeftFailures, &item.RightFailures,
			&item.LeftWins, &item.RightWins, &item.Ties); err != nil {
			return nil, fmt.Errorf("scan analytics benchmark: %w", err)
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *SessionStore) GetAnalyticsBenchmark(id string) (*AnalyticsBenchmarkRun, error) {
	var details string
	if err := s.db.QueryRow(`SELECT details_json FROM analytics_benchmarks WHERE id = ?`, id).Scan(&details); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("query analytics benchmark: %w", err)
	}
	var run AnalyticsBenchmarkRun
	if err := json.Unmarshal([]byte(details), &run); err != nil {
		return nil, fmt.Errorf("decode analytics benchmark: %w", err)
	}
	return &run, nil
}

func (s *SessionStore) GetToolMetrics(convID ConversationID) ([]ToolMetricAggregate, error) {
	rows, err := s.db.Query(`
		SELECT tool_name, calls, errors, total_duration_ms, output_estimated_tokens
		FROM tool_metrics
		WHERE conversation_id = ?
		ORDER BY tool_name ASC
	`, convID.String())
	if err != nil {
		return nil, fmt.Errorf("query tool metrics: %w", err)
	}
	defer rows.Close()
	var out []ToolMetricAggregate
	for rows.Next() {
		var tm ToolMetricAggregate
		tm.ConversationID = convID
		if err := rows.Scan(&tm.ToolName, &tm.Calls, &tm.Errors, &tm.TotalDurationMs, &tm.OutputEstimatedTokens); err != nil {
			return nil, fmt.Errorf("scan tool metric: %w", err)
		}
		out = append(out, tm)
	}
	return out, rows.Err()
}

func (s *SessionStore) GetToolProxyRequests(filter ToolProxyRequestFilter) ([]ToolProxyRequestRecord, error) {
	where, args := buildToolProxyWhere(filter)
	query := `
		SELECT conversation_id, seq, created_at, cwd, source, action_text, where_text, what_text, return_text,
		       query_text, constraints_json, analysis_json, status, adapter, capability_id, confidence, duration_ms, error_text
		FROM tool_proxy_requests
	`
	if where != "" {
		query += " WHERE " + where
	}
	query += " ORDER BY created_at DESC, seq DESC"
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	query += fmt.Sprintf(" LIMIT %d", limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query tool proxy requests: %w", err)
	}
	defer rows.Close()

	var out []ToolProxyRequestRecord
	for rows.Next() {
		var item ToolProxyRequestRecord
		var convIDStr, createdAt string
		var analysisText string
		if err := rows.Scan(&convIDStr, &item.Sequence, &createdAt, &item.CWD, &item.Area, &item.Action, &item.Where,
			&item.What, &item.Return, &item.Query, &item.Constraints, &analysisText, &item.Status, &item.Adapter,
			&item.CapabilityID, &item.Confidence, &item.DurationMs, &item.Error); err != nil {
			return nil, fmt.Errorf("scan tool proxy request: %w", err)
		}
		item.ConversationID, _ = uuid.Parse(convIDStr)
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		if strings.TrimSpace(analysisText) != "" {
			item.Analysis = json.RawMessage(analysisText)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *SessionStore) GetToolProxyStats(filter ToolProxyRequestFilter) (*ToolProxyStats, error) {
	where, args := buildToolProxyWhere(filter)
	query := `
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN status = 'completed' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN status = 'no_match' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN status = 'ambiguous' THEN 1 ELSE 0 END), 0),
		       COALESCE(AVG(CASE WHEN confidence > 0 THEN confidence END), 0),
		       COALESCE(AVG(CASE WHEN duration_ms > 0 THEN duration_ms END), 0)
		FROM tool_proxy_requests
	`
	if where != "" {
		query += " WHERE " + where
	}

	stats := &ToolProxyStats{
		Scope:        filter.Scope,
		ScopeValue:   filter.ScopeValue,
		ByArea:       map[string]int{},
		ByAction:     map[string]int{},
		ByAdapter:    map[string]int{},
		ByCapability: map[string]int{},
	}
	if err := s.db.QueryRow(query, args...).Scan(&stats.TotalRequests, &stats.CompletedRequests, &stats.FailedRequests,
		&stats.NoMatchRequests, &stats.AmbiguousRequests, &stats.AverageConfidence, &stats.AverageDurationMs); err != nil {
		return nil, fmt.Errorf("query tool proxy stats: %w", err)
	}

	if err := s.populateToolProxyBreakdown(stats.ByArea, "source", where, args); err != nil {
		return nil, err
	}
	if err := s.populateToolProxyBreakdown(stats.ByAction, "action_text", where, args); err != nil {
		return nil, err
	}
	if err := s.populateToolProxyBreakdown(stats.ByAdapter, "adapter", where, args); err != nil {
		return nil, err
	}
	if err := s.populateToolProxyBreakdown(stats.ByCapability, "capability_id", where, args); err != nil {
		return nil, err
	}
	return stats, nil
}

func (s *SessionStore) GetFallbackAttempts(filter FallbackAttemptFilter) ([]FallbackAttempt, error) {
	where, args := buildFallbackWhere(filter)
	query := `
		SELECT conversation_id, seq, created_at, cwd, layer, trigger, attempt, tool_name, outcome, summary, details_json
		FROM fallback_attempts
	`
	if where != "" {
		query += " WHERE " + where
	}
	query += " ORDER BY created_at DESC, seq DESC"
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	query += fmt.Sprintf(" LIMIT %d", limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query fallback attempts: %w", err)
	}
	defer rows.Close()

	var out []FallbackAttempt
	for rows.Next() {
		var item FallbackAttempt
		var convIDStr, createdAt string
		var layer, trigger, toolName, outcome, details string
		if err := rows.Scan(&convIDStr, &item.Sequence, &createdAt, &item.CWD, &layer, &trigger, &item.Attempt, &toolName, &outcome, &item.Summary, &details); err != nil {
			return nil, fmt.Errorf("scan fallback attempt: %w", err)
		}
		item.ConversationID, _ = uuid.Parse(convIDStr)
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		item.Layer = FallbackLayer(layer)
		item.Trigger = FallbackTrigger(trigger)
		item.ToolName = ToolName(toolName)
		item.Outcome = FallbackOutcome(outcome)
		if strings.TrimSpace(details) != "" {
			item.Details = json.RawMessage(details)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *SessionStore) GetFallbackAttempt(convID ConversationID, seq int) (*FallbackAttempt, error) {
	row := s.db.QueryRow(`
		SELECT conversation_id, seq, created_at, cwd, layer, trigger, attempt, tool_name, outcome, summary, details_json
		FROM fallback_attempts
		WHERE conversation_id = ? AND seq = ?
	`, convID.String(), seq)
	var item FallbackAttempt
	var convIDStr, createdAt string
	var layer, trigger, toolName, outcome, details string
	if err := row.Scan(&convIDStr, &item.Sequence, &createdAt, &item.CWD, &layer, &trigger, &item.Attempt, &toolName, &outcome, &item.Summary, &details); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("query fallback attempt: %w", err)
	}
	item.ConversationID, _ = uuid.Parse(convIDStr)
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	item.Layer = FallbackLayer(layer)
	item.Trigger = FallbackTrigger(trigger)
	item.ToolName = ToolName(toolName)
	item.Outcome = FallbackOutcome(outcome)
	if strings.TrimSpace(details) != "" {
		item.Details = json.RawMessage(details)
	}
	return &item, nil
}

func (s *SessionStore) populateToolProxyBreakdown(target map[string]int, column, where string, args []interface{}) error {
	query := fmt.Sprintf(`SELECT %s, COUNT(*) FROM tool_proxy_requests`, column)
	if where != "" {
		query += " WHERE " + where
	}
	query += fmt.Sprintf(" GROUP BY %s ORDER BY COUNT(*) DESC, %s ASC", column, column)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return fmt.Errorf("query tool proxy %s breakdown: %w", column, err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var count int
		if err := rows.Scan(&key, &count); err != nil {
			return fmt.Errorf("scan tool proxy %s breakdown: %w", column, err)
		}
		if strings.TrimSpace(key) == "" {
			continue
		}
		target[key] = count
	}
	return rows.Err()
}

func buildToolProxyWhere(filter ToolProxyRequestFilter) (string, []interface{}) {
	scope := filter.Scope
	if scope == "" {
		scope = ToolProxyScopeSession
	}
	var where []string
	var args []interface{}
	switch scope {
	case ToolProxyScopeSession:
		if strings.TrimSpace(filter.ScopeValue) != "" {
			where = append(where, "conversation_id = ?")
			args = append(args, strings.TrimSpace(filter.ScopeValue))
		}
	case ToolProxyScopeRepo:
		if strings.TrimSpace(filter.ScopeValue) != "" {
			where = append(where, "cwd = ?")
			args = append(args, strings.TrimSpace(filter.ScopeValue))
		}
	case ToolProxyScopeGlobal:
	default:
	}
	if strings.TrimSpace(filter.Status) != "" {
		where = append(where, "status = ?")
		args = append(args, strings.TrimSpace(filter.Status))
	}
	if strings.TrimSpace(filter.Area) != "" {
		where = append(where, "source = ?")
		args = append(args, strings.TrimSpace(filter.Area))
	}
	return strings.Join(where, " AND "), args
}

func buildFallbackWhere(filter FallbackAttemptFilter) (string, []interface{}) {
	scope := filter.Scope
	if scope == "" {
		scope = ToolProxyScopeSession
	}
	var where []string
	var args []interface{}
	switch scope {
	case ToolProxyScopeSession:
		if strings.TrimSpace(filter.ScopeValue) != "" {
			where = append(where, "conversation_id = ?")
			args = append(args, strings.TrimSpace(filter.ScopeValue))
		}
	case ToolProxyScopeRepo:
		if strings.TrimSpace(filter.ScopeValue) != "" {
			where = append(where, "cwd = ?")
			args = append(args, strings.TrimSpace(filter.ScopeValue))
		}
	case ToolProxyScopeGlobal:
	default:
	}
	if strings.TrimSpace(filter.Layer) != "" {
		where = append(where, "layer = ?")
		args = append(args, strings.TrimSpace(filter.Layer))
	}
	if strings.TrimSpace(filter.Trigger) != "" {
		where = append(where, "trigger = ?")
		args = append(args, strings.TrimSpace(filter.Trigger))
	}
	if strings.TrimSpace(filter.Outcome) != "" {
		where = append(where, "outcome = ?")
		args = append(args, strings.TrimSpace(filter.Outcome))
	}
	return strings.Join(where, " AND "), args
}

func (s *SessionStore) GetSessionTurns(convID ConversationID, maxTurns int) ([]SessionTurnMetric, error) {
	query := `
		SELECT turn_index, request_index, started_at, prompt_tokens, completion_tokens,
		       total_tokens, message_count, tool_calls, retries, failed, failure_kind
		FROM session_turns
		WHERE conversation_id = ?
		ORDER BY request_index ASC
	`
	if maxTurns > 0 {
		query += fmt.Sprintf(" LIMIT %d", maxTurns)
	}
	rows, err := s.db.Query(query, convID.String())
	if err != nil {
		return nil, fmt.Errorf("query session turns: %w", err)
	}
	defer rows.Close()
	var out []SessionTurnMetric
	for rows.Next() {
		var tm SessionTurnMetric
		var startedAt string
		var failed int
		tm.ConversationID = convID
		if err := rows.Scan(&tm.TurnIndex, &tm.RequestIndex, &startedAt, &tm.PromptTokens, &tm.CompletionTokens,
			&tm.TotalTokens, &tm.MessageCount, &tm.ToolCalls, &tm.Retries, &failed, &tm.FailureKind); err != nil {
			return nil, fmt.Errorf("scan session turn: %w", err)
		}
		if startedAt != "" {
			if t, err := time.Parse(time.RFC3339Nano, startedAt); err == nil {
				tm.StartedAt = &t
			}
		}
		tm.Failed = failed != 0
		out = append(out, tm)
	}
	return out, rows.Err()
}

func (s *SessionStore) GetSessionTrace(convID ConversationID, maxTurns int) (*SessionTrace, error) {
	rec, err := s.Load(convID)
	if err != nil {
		return nil, err
	}
	trace := &SessionTrace{
		ConversationID: convID,
		CreatedAt:      rec.CreatedAt,
	}
	llmCount := 0
	for _, event := range rec.Events {
		preview := ""
		switch event.Type {
		case EventUserMessage:
			var d SessionUserMessageData
			if json.Unmarshal(event.Data, &d) == nil {
				preview = d.RawInput
			}
		case EventLLMResponseDone:
			llmCount++
			if maxTurns > 0 && llmCount > maxTurns {
				break
			}
			var d LLMResponseDoneData
			if json.Unmarshal(event.Data, &d) == nil {
				preview = d.Content
			}
		case EventToolCallStart:
			var d ToolCallStartData
			if json.Unmarshal(event.Data, &d) == nil {
				preview = string(d.ToolCall.Name)
			}
		case EventToolCallEnd:
			var d ToolCallEndData
			if json.Unmarshal(event.Data, &d) == nil {
				preview = string(d.Result.Name)
			}
		case EventRetryAttempt:
			var d RetryAttemptData
			if json.Unmarshal(event.Data, &d) == nil {
				preview = d.Cause
			}
		case EventInterrupt:
			var d InterruptData
			if json.Unmarshal(event.Data, &d) == nil {
				preview = d.Reason
			}
		}
		trace.Events = append(trace.Events, SessionTraceEvent{
			Sequence:  event.Sequence,
			Timestamp: event.Timestamp,
			Type:      string(event.Type),
			Preview:   trimPreview(preview),
		})
	}
	return trace, nil
}

func buildAnalyticsWhere(filter AnalyticsFilter) (string, []interface{}) {
	var where []string
	var args []interface{}
	if filter.From != nil {
		where = append(where, "s.created_at >= ?")
		args = append(args, filter.From.Format(time.RFC3339Nano))
	}
	if filter.To != nil {
		where = append(where, "s.created_at <= ?")
		args = append(args, filter.To.Format(time.RFC3339Nano))
	}
	if filter.Provider != "" {
		where = append(where, "ss.provider_url LIKE ?")
		args = append(args, "%"+filter.Provider+"%")
	}
	if filter.Model != "" {
		where = append(where, "ss.model = ?")
		args = append(args, filter.Model)
	}
	if filter.CWDContains != "" {
		where = append(where, "ss.cwd LIKE ?")
		args = append(args, "%"+filter.CWDContains+"%")
	}
	if filter.MinTotalTokens > 0 {
		where = append(where, "ss.total_tokens >= ?")
		args = append(args, filter.MinTotalTokens)
	}
	return strings.Join(where, " AND "), args
}

func trimPreview(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= 160 {
		return s
	}
	return s[:160] + "..."
}

type derivedSessionStats struct {
	EndedAt                    time.Time
	ProviderURL                string
	CWD                        string
	Model                      string
	TotalPromptTokens          int
	TotalCompletionTokens      int
	TotalTokens                int
	TotalReplayEstimatedTokens int
	CompactionCount            int
	AuthRecoveryCount          int
	ToolCallCount              int
	UserMessageCount           int
	AssistantMessageCount      int
	ToolResultCount            int
}

type derivedToolProxyRequest struct {
	ConversationID ConversationID
	Sequence       int
	CreatedAt      time.Time
	CWD            string
	Area           string
	Action         string
	Where          string
	What           string
	Return         string
	Query          string
	Constraints    string
	Analysis       string
	Status         string
	Adapter        string
	CapabilityID   string
	Confidence     int
	DurationMs     int
	Error          string
}

func (s *SessionStore) saveAnalyticsTx(tx *sql.Tx, rec *SessionRecording, analytics *SessionAnalytics) error {
	stats, turns, tools, proxyRequests, fallbackAttempts := deriveAnalytics(rec, analytics)

	_, err := tx.Exec(`DELETE FROM session_stats WHERE conversation_id = ?`, rec.ConversationID.String())
	if err != nil {
		return fmt.Errorf("delete session_stats: %w", err)
	}
	_, err = tx.Exec(`DELETE FROM session_turns WHERE conversation_id = ?`, rec.ConversationID.String())
	if err != nil {
		return fmt.Errorf("delete session_turns: %w", err)
	}
	_, err = tx.Exec(`DELETE FROM replay_items WHERE conversation_id = ?`, rec.ConversationID.String())
	if err != nil {
		return fmt.Errorf("delete replay_items: %w", err)
	}
	_, err = tx.Exec(`DELETE FROM tool_metrics WHERE conversation_id = ?`, rec.ConversationID.String())
	if err != nil {
		return fmt.Errorf("delete tool_metrics: %w", err)
	}
	_, err = tx.Exec(`DELETE FROM tool_proxy_requests WHERE conversation_id = ?`, rec.ConversationID.String())
	if err != nil {
		return fmt.Errorf("delete tool_proxy_requests: %w", err)
	}
	_, err = tx.Exec(`DELETE FROM fallback_attempts WHERE conversation_id = ?`, rec.ConversationID.String())
	if err != nil {
		return fmt.Errorf("delete fallback_attempts: %w", err)
	}

	endedAt := ""
	if !stats.EndedAt.IsZero() {
		endedAt = stats.EndedAt.Format(time.RFC3339Nano)
	}
	_, err = tx.Exec(`
		INSERT INTO session_stats (
			conversation_id, ended_at, provider_url, cwd, model,
			total_prompt_tokens, total_completion_tokens, total_tokens,
			total_replay_estimated_tokens, compaction_count, auth_recovery_count,
			tool_call_count, user_message_count, assistant_message_count, tool_result_count
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, rec.ConversationID.String(), endedAt, stats.ProviderURL, stats.CWD, stats.Model,
		stats.TotalPromptTokens, stats.TotalCompletionTokens, stats.TotalTokens,
		stats.TotalReplayEstimatedTokens, stats.CompactionCount, stats.AuthRecoveryCount,
		stats.ToolCallCount, stats.UserMessageCount, stats.AssistantMessageCount, stats.ToolResultCount)
	if err != nil {
		return fmt.Errorf("insert session_stats: %w", err)
	}

	for _, turn := range turns {
		startedAt := ""
		if turn.StartedAt != nil {
			startedAt = turn.StartedAt.Format(time.RFC3339Nano)
		}
		_, err = tx.Exec(`
			INSERT INTO session_turns (
				conversation_id, turn_index, request_index, started_at,
				prompt_tokens, completion_tokens, total_tokens, message_count,
				tool_calls, retries, failed, failure_kind
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, rec.ConversationID.String(), turn.TurnIndex, turn.RequestIndex, startedAt,
			turn.PromptTokens, turn.CompletionTokens, turn.TotalTokens, turn.MessageCount,
			turn.ToolCalls, turn.Retries, boolToInt(turn.Failed), turn.FailureKind)
		if err != nil {
			return fmt.Errorf("insert session_turns: %w", err)
		}
	}

	if analytics != nil {
		for _, item := range analytics.ReplayItems {
			_, err = tx.Exec(`
				INSERT INTO replay_items (
					conversation_id, message_id, kind, category, role, source, preview,
					estimated_tokens, replay_count, cumulative_replay_tokens, last_replay_turn
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, rec.ConversationID.String(), item.MessageID, item.Kind, item.Category, item.Role, item.Source, item.Preview,
				item.EstimatedTokens, item.ReplayCount, item.CumulativeReplayTokens, item.LastReplayTurn)
			if err != nil {
				return fmt.Errorf("insert replay_items: %w", err)
			}
		}
	}

	for _, tool := range tools {
		_, err = tx.Exec(`
			INSERT INTO tool_metrics (
				conversation_id, tool_name, calls, errors, total_duration_ms, output_estimated_tokens
			) VALUES (?, ?, ?, ?, ?, ?)
		`, rec.ConversationID.String(), tool.ToolName, tool.Calls, tool.Errors, tool.TotalDurationMs, tool.OutputEstimatedTokens)
		if err != nil {
			return fmt.Errorf("insert tool_metrics: %w", err)
		}
	}

	for _, req := range proxyRequests {
		_, err = tx.Exec(`
			INSERT INTO tool_proxy_requests (
				conversation_id, seq, created_at, cwd, source, action_text, where_text, what_text, return_text,
				query_text, constraints_json, analysis_json, status, adapter, capability_id, confidence, duration_ms, error_text
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, req.ConversationID.String(), req.Sequence, req.CreatedAt.Format(time.RFC3339Nano), req.CWD,
			req.Area, req.Action, req.Where, req.What, req.Return, req.Query, req.Constraints, req.Analysis, req.Status,
			req.Adapter, req.CapabilityID, req.Confidence, req.DurationMs, req.Error)
		if err != nil {
			return fmt.Errorf("insert tool_proxy_request: %w", err)
		}
	}

	for _, attempt := range fallbackAttempts {
		_, err = tx.Exec(`
			INSERT INTO fallback_attempts (
				conversation_id, seq, created_at, cwd, layer, trigger, attempt, tool_name, outcome, summary, details_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, attempt.ConversationID.String(), attempt.Sequence, attempt.CreatedAt.Format(time.RFC3339Nano), attempt.CWD,
			string(attempt.Layer), string(attempt.Trigger), attempt.Attempt, string(attempt.ToolName), string(attempt.Outcome), attempt.Summary, jsonString(attempt.Details))
		if err != nil {
			return fmt.Errorf("insert fallback_attempt: %w", err)
		}
	}

	return nil
}

func deriveAnalytics(rec *SessionRecording, analytics *SessionAnalytics) (derivedSessionStats, []SessionTurnMetric, []ToolMetricAggregate, []derivedToolProxyRequest, []FallbackAttempt) {
	var stats derivedSessionStats
	if analytics != nil {
		stats.CompactionCount = analytics.CompactionCount
		stats.AuthRecoveryCount = analytics.AuthRecoveryCount
		for _, item := range analytics.ReplayItems {
			stats.TotalReplayEstimatedTokens += item.CumulativeReplayTokens
		}
	}

	var turns []SessionTurnMetric
	var proxyRequests []derivedToolProxyRequest
	var fallbackAttempts []FallbackAttempt
	currentTurn := SessionTurnMetric{}
	hasCurrentTurn := false
	requestIndex := 0
	toolAgg := map[string]*ToolMetricAggregate{}

	for _, event := range rec.Events {
		switch event.Type {
		case EventSessionStart:
			var d SessionStartData
			if json.Unmarshal(event.Data, &d) == nil {
				stats.ProviderURL = d.ProviderURL
				stats.CWD = d.CWD
				stats.Model = d.Model
			}
		case EventUserMessage:
			stats.UserMessageCount++
		case EventLLMRequestStart:
			var d LLMRequestStartData
			if json.Unmarshal(event.Data, &d) == nil {
				requestIndex++
				currentTurn = SessionTurnMetric{
					ConversationID: rec.ConversationID,
					TurnIndex:      d.Turn,
					RequestIndex:   requestIndex,
					MessageCount:   d.MessageCount,
				}
				ts := event.Timestamp
				currentTurn.StartedAt = &ts
				hasCurrentTurn = true
			}
		case EventRetryAttempt:
			if hasCurrentTurn {
				currentTurn.Retries++
				if currentTurn.FailureKind == "" {
					var d RetryAttemptData
					if json.Unmarshal(event.Data, &d) == nil {
						currentTurn.FailureKind = d.Cause
					}
				}
			}
		case EventLLMResponseDone:
			var d LLMResponseDoneData
			if json.Unmarshal(event.Data, &d) == nil {
				stats.AssistantMessageCount++
				if d.Usage != nil {
					stats.TotalPromptTokens += d.Usage.PromptTokens.Value()
					stats.TotalCompletionTokens += d.Usage.CompletionTokens.Value()
					stats.TotalTokens += d.Usage.TotalTokenCount()
					if hasCurrentTurn {
						currentTurn.PromptTokens += d.Usage.PromptTokens.Value()
						currentTurn.CompletionTokens += d.Usage.CompletionTokens.Value()
						currentTurn.TotalTokens += d.Usage.TotalTokenCount()
					}
				}
				if hasCurrentTurn {
					currentTurn.ToolCalls = len(d.ToolCalls)
				}
			}
		case EventToolCallStart:
			stats.ToolCallCount++
		case EventToolCallEnd:
			stats.ToolResultCount++
			var d ToolCallEndData
			if json.Unmarshal(event.Data, &d) == nil {
				if proxyReq, ok := deriveToolProxyRequest(rec.ConversationID, event.Sequence, event.Timestamp, stats.CWD, d); ok {
					proxyRequests = append(proxyRequests, proxyReq)
				}
				name := string(d.ToolCall.Name)
				agg := toolAgg[name]
				if agg == nil {
					agg = &ToolMetricAggregate{ConversationID: rec.ConversationID, ToolName: name}
					toolAgg[name] = agg
				}
				agg.Calls++
				if d.Result.Output.IsError {
					agg.Errors++
				}
				agg.TotalDurationMs += int(d.Duration.Milliseconds())
				agg.OutputEstimatedTokens += domainEstimateToolOutputTokens(d.Result)
			}
		case EventFallbackAttempt:
			var d FallbackAttemptData
			if json.Unmarshal(event.Data, &d) == nil {
				fallbackAttempts = append(fallbackAttempts, FallbackAttempt{
					ConversationID: rec.ConversationID,
					Sequence:       event.Sequence,
					CreatedAt:      event.Timestamp,
					CWD:            stats.CWD,
					Layer:          d.Layer,
					Trigger:        d.Trigger,
					Attempt:        d.Attempt,
					ToolName:       d.ToolName,
					Outcome:        d.Outcome,
					Summary:        d.Summary,
					Details:        d.Details,
				})
			}
		case EventTurnComplete:
			var d TurnCompleteData
			if json.Unmarshal(event.Data, &d) == nil && hasCurrentTurn {
				currentTurn.ToolCalls = d.ToolCalls
				currentTurn.Failed = d.ToolErrors > 0 && !d.IsComplete
				turns = append(turns, currentTurn)
				hasCurrentTurn = false
			}
		case EventSessionEnd:
			stats.EndedAt = event.Timestamp
		}
	}
	if hasCurrentTurn {
		turns = append(turns, currentTurn)
	}

	var toolsOut []ToolMetricAggregate
	for _, agg := range toolAgg {
		toolsOut = append(toolsOut, *agg)
	}
	sort.Slice(toolsOut, func(i, j int) bool { return toolsOut[i].ToolName < toolsOut[j].ToolName })

	return stats, turns, toolsOut, proxyRequests, fallbackAttempts
}

func domainEstimateToolOutputTokens(result ToolResult) int {
	total := 0
	for _, v := range result.Output.Values {
		if v.Text != nil {
			total += EstimateTokensFromBytes(len([]byte(*v.Text)))
		}
	}
	return total
}

func deriveToolProxyRequest(convID ConversationID, seq int, ts time.Time, cwd string, data ToolCallEndData) (derivedToolProxyRequest, bool) {
	if data.ToolCall.Name != ToolName("tool_proxy") {
		return derivedToolProxyRequest{}, false
	}

	req := derivedToolProxyRequest{
		ConversationID: convID,
		Sequence:       seq,
		CreatedAt:      ts,
		CWD:            cwd,
		DurationMs:     int(data.Duration.Milliseconds()),
		Status:         "failed",
	}

	var input struct {
		Query       string          `json:"query"`
		Area        string          `json:"area"`
		Action      string          `json:"action"`
		Where       string          `json:"where"`
		What        string          `json:"what"`
		Return      string          `json:"return"`
		Constraints json.RawMessage `json:"constraints"`
	}
	if err := json.Unmarshal(data.ToolCall.Arguments, &input); err == nil {
		req.Query = strings.TrimSpace(input.Query)
		req.Area = strings.TrimSpace(input.Area)
		req.Action = strings.TrimSpace(input.Action)
		req.Where = strings.TrimSpace(input.Where)
		req.What = strings.TrimSpace(input.What)
		req.Return = strings.TrimSpace(input.Return)
		if len(input.Constraints) > 0 && string(input.Constraints) != "null" {
			req.Constraints = string(input.Constraints)
		}
	}

	if text, ok := firstToolText(data.Result.Output); ok {
		var output struct {
			Status       string `json:"status"`
			Adapter      string `json:"adapter"`
			CapabilityID string `json:"capability_id"`
			Confidence   int    `json:"confidence"`
			Request      struct {
				Area        string          `json:"area"`
				Action      string          `json:"action"`
				Where       string          `json:"where"`
				What        string          `json:"what"`
				Return      string          `json:"return"`
				Query       string          `json:"query"`
				Constraints json.RawMessage `json:"constraints"`
			} `json:"request"`
			Diagnostics json.RawMessage `json:"diagnostics"`
			Error       *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(text), &output) == nil && output.Status != "" {
			req.Status = output.Status
			req.Adapter = output.Adapter
			req.CapabilityID = output.CapabilityID
			req.Confidence = output.Confidence
			if req.Area == "" {
				req.Area = strings.TrimSpace(output.Request.Area)
			}
			if req.Action == "" {
				req.Action = strings.TrimSpace(output.Request.Action)
			}
			if req.Where == "" {
				req.Where = strings.TrimSpace(output.Request.Where)
			}
			if req.What == "" {
				req.What = strings.TrimSpace(output.Request.What)
			}
			if req.Return == "" {
				req.Return = strings.TrimSpace(output.Request.Return)
			}
			if req.Query == "" {
				req.Query = strings.TrimSpace(output.Request.Query)
			}
			if req.Constraints == "" && len(output.Request.Constraints) > 0 && string(output.Request.Constraints) != "null" {
				req.Constraints = string(output.Request.Constraints)
			}
			if len(output.Diagnostics) > 0 && string(output.Diagnostics) != "null" {
				req.Analysis = string(output.Diagnostics)
			}
			if output.Error != nil {
				req.Error = trimPreview(output.Error.Message)
			}
		} else if data.Result.Output.IsError {
			req.Error = trimPreview(text)
		}
	}

	if req.Status == "" {
		req.Status = "failed"
	}
	if req.Query != "" {
		area, action, where, what, ret := parseToolProxyQuery(req.Query)
		if req.Area == "" {
			req.Area = area
		}
		if req.Action == "" {
			req.Action = action
		}
		if req.Where == "" {
			req.Where = where
		}
		if req.What == "" {
			req.What = what
		}
		if req.Return == "" {
			req.Return = ret
		}
	}

	return req, true
}

func jsonString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	return string(raw)
}

func firstToolText(output ToolOutput) (string, bool) {
	for _, value := range output.Values {
		if value.Text != nil {
			return *value.Text, true
		}
	}
	return "", false
}

func parseToolProxyQuery(query string) (string, string, string, string, string) {
	query = strings.TrimSpace(query)
	lower := strings.ToLower(query)
	if !strings.HasPrefix(lower, "get ") {
		return "", "", "", "", ""
	}
	actionIdx := strings.Index(lower, " action:")
	whatIdx := strings.Index(lower, " what:")
	returnIdx := strings.Index(lower, " return:")
	if actionIdx < 0 || whatIdx < 0 || returnIdx < 0 || actionIdx <= 4 || whatIdx <= actionIdx || returnIdx <= whatIdx {
		return "", "", "", "", ""
	}
	head := strings.TrimSpace(query[len("get "):actionIdx])
	action := strings.TrimSpace(query[actionIdx+len(" action:") : whatIdx])
	what := strings.TrimSpace(query[whatIdx+len(" what:") : returnIdx])
	ret := strings.TrimSpace(query[returnIdx+len(" return:"):])
	fields := strings.Fields(head)
	if len(fields) == 0 {
		return "", action, "", what, ret
	}
	source := strings.TrimPrefix(strings.ToLower(fields[0]), "area:")
	where := strings.TrimSpace(head[len(fields[0]):])
	switch source {
	case "code", "file", "github", "web":
		return source, action, where, what, ret
	default:
		return "", action, where, what, ret
	}
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// SessionSummary is a brief overview of a stored session.
type SessionSummary struct {
	ConversationID ConversationID `json:"conversation_id"`
	CreatedAt      time.Time      `json:"created_at"`
	EventCount     int            `json:"event_count"`
	FirstUserMsg   string         `json:"first_user_msg,omitempty"`
}
