package review

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	_ "modernc.org/sqlite"
)

const (
	scopeUser    = "user"
	scopeRepo    = "repo"
	scopeBranch  = "branch"
	scopeSession = "session"

	groupTotal     = "total"
	groupStage     = "stage"
	groupPath      = "path"
	groupComponent = "component"
	groupLogic     = "logic"
	groupReason    = "reason"
)

type SpendEvent struct {
	Stage     string
	Component string
	Logic     string
	ModelID   string
	Usage     *domain.Usage
	Paths     map[string]*domain.Usage
	RepoKey   string
	Branch    string
	Session   string
	At        time.Time
	Latency   time.Duration
	Failed    bool
	Retries   int
	Reason    string
}

type UsageStore struct {
	repoDB   *sql.DB
	globalDB *sql.DB
}

func NewUsageStore(baseCacheDir string) (*UsageStore, error) {
	parent := filepath.Dir(baseCacheDir)
	repoDB, err := openUsageDB(filepath.Join(baseCacheDir, "usage.db"))
	if err != nil {
		return nil, err
	}
	globalDB, err := openUsageDB(filepath.Join(parent, "global-usage.db"))
	if err != nil {
		_ = repoDB.Close()
		return nil, err
	}
	return &UsageStore{repoDB: repoDB, globalDB: globalDB}, nil
}

func (s *UsageStore) Close() error {
	if s == nil {
		return nil
	}
	var firstErr error
	if s.repoDB != nil {
		if err := s.repoDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.globalDB != nil {
		if err := s.globalDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func openUsageDB(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create usage db dir: %w", err)
	}
	db, err := sql.Open("sqlite", path+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open usage db %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA synchronous = NORMAL`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure usage db %s: %w", path, err)
	}
	if err := migrateUsageDB(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate usage db %s: %w", path, err)
	}
	return db, nil
}

func migrateUsageDB(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS usage_totals (
			scope TEXT PRIMARY KEY,
			runs INTEGER NOT NULL DEFAULT 0,
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			failures INTEGER NOT NULL DEFAULT 0,
			retries INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			unknown_cost_runs INTEGER NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			max_latency_ms INTEGER NOT NULL DEFAULT 0,
			last_model TEXT NOT NULL DEFAULT '',
			last_updated_at TEXT NOT NULL DEFAULT ''
		);

		CREATE TABLE IF NOT EXISTS usage_stage_totals (
			stage TEXT PRIMARY KEY,
			runs INTEGER NOT NULL DEFAULT 0,
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			failures INTEGER NOT NULL DEFAULT 0,
			retries INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			unknown_cost_runs INTEGER NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			max_latency_ms INTEGER NOT NULL DEFAULT 0,
			last_model TEXT NOT NULL DEFAULT '',
			last_updated_at TEXT NOT NULL DEFAULT ''
		);

		CREATE TABLE IF NOT EXISTS usage_path_totals (
			path_key TEXT PRIMARY KEY,
			runs INTEGER NOT NULL DEFAULT 0,
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			failures INTEGER NOT NULL DEFAULT 0,
			retries INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			unknown_cost_runs INTEGER NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			max_latency_ms INTEGER NOT NULL DEFAULT 0,
			last_model TEXT NOT NULL DEFAULT '',
			last_updated_at TEXT NOT NULL DEFAULT ''
		);

		CREATE TABLE IF NOT EXISTS usage_scope_breakdowns (
			scope_kind TEXT NOT NULL,
			scope_value TEXT NOT NULL,
			group_kind TEXT NOT NULL,
			group_key TEXT NOT NULL,
			requests INTEGER NOT NULL DEFAULT 0,
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			failures INTEGER NOT NULL DEFAULT 0,
			retries INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			unknown_cost_runs INTEGER NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			max_latency_ms INTEGER NOT NULL DEFAULT 0,
			last_model TEXT NOT NULL DEFAULT '',
			last_updated_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (scope_kind, scope_value, group_kind, group_key)
		);

		CREATE TABLE IF NOT EXISTS usage_latency_samples (
			scope_kind TEXT NOT NULL,
			scope_value TEXT NOT NULL,
			group_kind TEXT NOT NULL,
			group_key TEXT NOT NULL,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL DEFAULT ''
		);

		CREATE TABLE IF NOT EXISTS usage_scope_events (
			scope_kind TEXT NOT NULL,
			scope_value TEXT NOT NULL,
			group_kind TEXT NOT NULL,
			group_key TEXT NOT NULL,
			requests INTEGER NOT NULL DEFAULT 0,
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			completion_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens INTEGER NOT NULL DEFAULT 0,
			failures INTEGER NOT NULL DEFAULT 0,
			retries INTEGER NOT NULL DEFAULT 0,
			cost_usd REAL NOT NULL DEFAULT 0,
			unknown_cost_runs INTEGER NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			max_latency_ms INTEGER NOT NULL DEFAULT 0,
			last_model TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT ''
		);
	`)
	if err != nil {
		return err
	}
	for _, stmt := range []string{
		`ALTER TABLE usage_totals ADD COLUMN failures INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_totals ADD COLUMN retries INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_totals ADD COLUMN latency_ms INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_totals ADD COLUMN max_latency_ms INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_stage_totals ADD COLUMN failures INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_stage_totals ADD COLUMN retries INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_stage_totals ADD COLUMN latency_ms INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_stage_totals ADD COLUMN max_latency_ms INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_path_totals ADD COLUMN failures INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_path_totals ADD COLUMN retries INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_path_totals ADD COLUMN latency_ms INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_path_totals ADD COLUMN max_latency_ms INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_scope_breakdowns ADD COLUMN failures INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_scope_breakdowns ADD COLUMN retries INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_scope_breakdowns ADD COLUMN latency_ms INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_scope_breakdowns ADD COLUMN max_latency_ms INTEGER NOT NULL DEFAULT 0`,
	} {
		if _, alterErr := db.Exec(stmt); alterErr != nil && !strings.Contains(strings.ToLower(alterErr.Error()), "duplicate column") {
			return alterErr
		}
	}
	return nil
}

func (s *UsageStore) Record(stage, modelID string, usage *domain.Usage) error {
	if s == nil || usage == nil {
		return nil
	}
	if err := updateLegacyUsageDB(s.repoDB, stage, modelID, usage); err != nil {
		return err
	}
	if err := updateLegacyUsageDB(s.globalDB, stage, modelID, usage); err != nil {
		return err
	}
	return nil
}

func (s *UsageStore) RecordPaths(stage, modelID string, pathUsage map[string]*domain.Usage) error {
	if s == nil || len(pathUsage) == 0 {
		return nil
	}
	if err := updateLegacyUsagePathDB(s.repoDB, stage, modelID, pathUsage); err != nil {
		return err
	}
	if err := updateLegacyUsagePathDB(s.globalDB, stage, modelID, pathUsage); err != nil {
		return err
	}
	return nil
}

func (s *UsageStore) RecordEvent(event SpendEvent) error {
	if s == nil {
		return nil
	}
	if event.At.IsZero() {
		event.At = time.Now()
	}
	usage := event.Usage
	if usage == nil {
		usage = &domain.Usage{}
	}
	event.Usage = usage
	if err := s.Record(event.Stage, event.ModelID, event.Usage); err != nil {
		return err
	}
	if len(event.Paths) > 0 {
		if err := s.RecordPaths(event.Stage, event.ModelID, event.Paths); err != nil {
			return err
		}
	}
	scopes := spendEventScopes(event)
	if len(scopes) == 0 {
		return nil
	}
	if err := updateScopedUsageDB(s.repoDB, event, scopes); err != nil {
		return err
	}
	if err := updateScopedUsageDB(s.globalDB, event, scopes); err != nil {
		return err
	}
	return nil
}

func (s *UsageStore) Summary(lastRun SpendReport, repoKey, branch, session string) (SpendSummary, error) {
	return s.SummarySince(lastRun, repoKey, branch, session, time.Time{})
}

func (s *UsageStore) SummarySince(lastRun SpendReport, repoKey, branch, session string, since time.Time) (SpendSummary, error) {
	repoReport, err := readScopeReport(s.repoDB, scopeRepo, repoKey)
	if err != nil {
		return SpendSummary{}, err
	}
	userReport, err := readScopeReport(s.globalDB, scopeUser, "self")
	if err != nil {
		return SpendSummary{}, err
	}
	branchReport, err := readScopeReport(s.repoDB, scopeBranch, branch)
	if err != nil {
		return SpendSummary{}, err
	}
	sessionReport, err := readScopeReport(s.repoDB, scopeSession, session)
	if err != nil {
		return SpendSummary{}, err
	}
	if !since.IsZero() {
		repoReport, err = readScopeReportSince(s.repoDB, scopeRepo, repoKey, since)
		if err != nil {
			return SpendSummary{}, err
		}
		userReport, err = readScopeReportSince(s.globalDB, scopeUser, "self", since)
		if err != nil {
			return SpendSummary{}, err
		}
		branchReport, err = readScopeReportSince(s.repoDB, scopeBranch, branch, since)
		if err != nil {
			return SpendSummary{}, err
		}
		sessionReport, err = readScopeReportSince(s.repoDB, scopeSession, session, since)
		if err != nil {
			return SpendSummary{}, err
		}
	}
	if repoReport.Total.Requests == 0 && len(repoReport.ByStage) == 0 && len(repoReport.ByPath) == 0 {
		repoReport, err = readLegacyUsageReport(s.repoDB)
		if err != nil {
			return SpendSummary{}, err
		}
	}
	if userReport.Total.Requests == 0 && len(userReport.ByStage) == 0 && len(userReport.ByPath) == 0 {
		userReport, err = readLegacyUsageReport(s.globalDB)
		if err != nil {
			return SpendSummary{}, err
		}
	}
	return SpendSummary{
		LastRun:  lastRun,
		Session:  sessionReport,
		Branch:   branchReport,
		Repo:     repoReport,
		User:     userReport,
		Combined: userReport,
	}, nil
}

func readScopeReportSince(db *sql.DB, scopeKind, scopeValue string, since time.Time) (SpendReport, error) {
	report := SpendReport{
		ByStage:     map[string]SpendTotals{},
		ByPath:      map[string]SpendTotals{},
		ByComponent: map[string]SpendTotals{},
		ByLogic:     map[string]SpendTotals{},
		ByReason:    map[string]SpendTotals{},
	}
	if strings.TrimSpace(scopeValue) == "" || since.IsZero() {
		return report, nil
	}
	rows, err := db.Query(`
		SELECT group_kind, group_key,
			SUM(requests), SUM(prompt_tokens), SUM(completion_tokens), SUM(total_tokens),
			SUM(failures), SUM(retries), SUM(cost_usd), SUM(unknown_cost_runs),
			SUM(latency_ms), MAX(max_latency_ms), MAX(last_model), MAX(created_at)
		FROM usage_scope_events
		WHERE scope_kind = ? AND scope_value = ? AND created_at >= ?
		GROUP BY group_kind, group_key
	`, scopeKind, scopeValue, since.Format(time.RFC3339Nano))
	if err != nil {
		return SpendReport{}, fmt.Errorf("read scoped usage since: %w", err)
	}
	defer rows.Close()
	sampleMap := map[string][]int64{}
	for rows.Next() {
		var groupKind, groupKey, updated string
		var totals SpendTotals
		if err := rows.Scan(
			&groupKind,
			&groupKey,
			&totals.Requests,
			&totals.PromptTokens,
			&totals.CompletionTokens,
			&totals.TotalTokens,
			&totals.Failures,
			&totals.Retries,
			&totals.CostUSD,
			&totals.UnknownCostRuns,
			&totals.LatencyMS,
			&totals.MaxLatencyMS,
			&totals.LastModel,
			&updated,
		); err != nil {
			return SpendReport{}, fmt.Errorf("scan scoped usage since: %w", err)
		}
		totals.Runs = totals.Requests
		if updated != "" {
			totals.LastUpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		}
		switch groupKind {
		case groupTotal:
			report.Total = totals
		case groupStage:
			report.ByStage[groupKey] = totals
		case groupPath:
			report.ByPath[groupKey] = totals
		case groupComponent:
			report.ByComponent[groupKey] = totals
		case groupLogic:
			report.ByLogic[groupKey] = totals
		case groupReason:
			report.ByReason[groupKey] = totals
		}
		sampleMap[groupKind+"\x00"+groupKey] = nil
	}
	if err := rows.Err(); err != nil {
		return SpendReport{}, fmt.Errorf("iterate scoped usage since: %w", err)
	}
	if err := applyLatencyPercentilesSince(db, scopeKind, scopeValue, since, &report); err != nil {
		return SpendReport{}, err
	}
	return report, nil
}

func spendEventScopes(event SpendEvent) map[string]string {
	out := map[string]string{scopeUser: "self"}
	if strings.TrimSpace(event.RepoKey) != "" {
		out[scopeRepo] = strings.TrimSpace(event.RepoKey)
	}
	if strings.TrimSpace(event.Branch) != "" {
		out[scopeBranch] = strings.TrimSpace(event.Branch)
	}
	if strings.TrimSpace(event.Session) != "" {
		out[scopeSession] = strings.TrimSpace(event.Session)
	}
	return out
}

func updateScopedUsageDB(db *sql.DB, event SpendEvent, scopes map[string]string) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin scoped usage tx: %w", err)
	}
	defer tx.Rollback()
	for scopeKind, scopeValue := range scopes {
		if err := upsertScopedUsageWithEvent(tx, scopeKind, scopeValue, groupTotal, "all", event.ModelID, event.Usage, event); err != nil {
			return err
		}
		if err := insertScopedEvent(tx, scopeKind, scopeValue, groupTotal, "all", event.ModelID, event.Usage, event); err != nil {
			return err
		}
		if event.Latency > 0 {
			if err := insertLatencySample(tx, scopeKind, scopeValue, groupTotal, "all", event.Latency); err != nil {
				return err
			}
		}
		if event.Stage != "" {
			if err := upsertScopedUsageWithEvent(tx, scopeKind, scopeValue, groupStage, event.Stage, event.ModelID, event.Usage, event); err != nil {
				return err
			}
			if err := insertScopedEvent(tx, scopeKind, scopeValue, groupStage, event.Stage, event.ModelID, event.Usage, event); err != nil {
				return err
			}
			if event.Latency > 0 {
				if err := insertLatencySample(tx, scopeKind, scopeValue, groupStage, event.Stage, event.Latency); err != nil {
					return err
				}
			}
		}
		if event.Component != "" {
			if err := upsertScopedUsageWithEvent(tx, scopeKind, scopeValue, groupComponent, event.Component, event.ModelID, event.Usage, event); err != nil {
				return err
			}
			if err := insertScopedEvent(tx, scopeKind, scopeValue, groupComponent, event.Component, event.ModelID, event.Usage, event); err != nil {
				return err
			}
			if event.Latency > 0 {
				if err := insertLatencySample(tx, scopeKind, scopeValue, groupComponent, event.Component, event.Latency); err != nil {
					return err
				}
			}
		}
		if event.Logic != "" {
			if err := upsertScopedUsageWithEvent(tx, scopeKind, scopeValue, groupLogic, event.Logic, event.ModelID, event.Usage, event); err != nil {
				return err
			}
			if err := insertScopedEvent(tx, scopeKind, scopeValue, groupLogic, event.Logic, event.ModelID, event.Usage, event); err != nil {
				return err
			}
			if event.Latency > 0 {
				if err := insertLatencySample(tx, scopeKind, scopeValue, groupLogic, event.Logic, event.Latency); err != nil {
					return err
				}
			}
		}
		if event.Reason != "" {
			if err := upsertScopedUsageWithEvent(tx, scopeKind, scopeValue, groupReason, event.Reason, event.ModelID, event.Usage, event); err != nil {
				return err
			}
			if err := insertScopedEvent(tx, scopeKind, scopeValue, groupReason, event.Reason, event.ModelID, event.Usage, event); err != nil {
				return err
			}
			if event.Latency > 0 {
				if err := insertLatencySample(tx, scopeKind, scopeValue, groupReason, event.Reason, event.Latency); err != nil {
					return err
				}
			}
		}
		for path, usage := range event.Paths {
			if usage == nil {
				continue
			}
			pathKey := path
			if event.Stage != "" {
				pathKey = event.Stage + ":" + path
			}
			if err := upsertScopedUsageWithEvent(tx, scopeKind, scopeValue, groupPath, pathKey, event.ModelID, usage, event); err != nil {
				return err
			}
			if err := insertScopedEvent(tx, scopeKind, scopeValue, groupPath, pathKey, event.ModelID, usage, event); err != nil {
				return err
			}
			if event.Latency > 0 {
				if err := insertLatencySample(tx, scopeKind, scopeValue, groupPath, pathKey, event.Latency); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

func insertScopedEvent(tx *sql.Tx, scopeKind, scopeValue, groupKind, groupKey, modelID string, usage *domain.Usage, event SpendEvent) error {
	cost, unknown := usageCostValue(modelID, usage)
	latencyMS := event.Latency.Milliseconds()
	failures := 0
	if event.Failed {
		failures = 1
	}
	createdAt := event.At
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	_, err := tx.Exec(`
		INSERT INTO usage_scope_events (
			scope_kind, scope_value, group_kind, group_key, requests, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, created_at
		) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, scopeKind, scopeValue, groupKind, groupKey, usage.PromptTokens.Value(), usage.CompletionTokens.Value(), usage.TotalTokenCount(), failures, event.Retries, cost, unknown, latencyMS, latencyMS, modelID, createdAt.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("insert scoped event: %w", err)
	}
	return nil
}

func insertLatencySample(tx *sql.Tx, scopeKind, scopeValue, groupKind, groupKey string, latency time.Duration) error {
	_, err := tx.Exec(`
		INSERT INTO usage_latency_samples (
			scope_kind, scope_value, group_kind, group_key, latency_ms, created_at
		) VALUES (?, ?, ?, ?, ?, ?)
	`, scopeKind, scopeValue, groupKind, groupKey, latency.Milliseconds(), time.Now().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("insert latency sample: %w", err)
	}
	return nil
}

func upsertScopedUsage(tx *sql.Tx, scopeKind, scopeValue, groupKind, groupKey, modelID string, usage *domain.Usage) error {
	return upsertScopedUsageWithEvent(tx, scopeKind, scopeValue, groupKind, groupKey, modelID, usage, SpendEvent{})
}

func upsertScopedUsageWithEvent(tx *sql.Tx, scopeKind, scopeValue, groupKind, groupKey, modelID string, usage *domain.Usage, event SpendEvent) error {
	cost, unknown := usageCostValue(modelID, usage)
	latencyMS := event.Latency.Milliseconds()
	failures := 0
	if event.Failed {
		failures = 1
	}
	_, err := tx.Exec(`
		INSERT INTO usage_scope_breakdowns (
			scope_kind, scope_value, group_kind, group_key, requests, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, last_updated_at
		) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope_kind, scope_value, group_kind, group_key) DO UPDATE SET
			requests = usage_scope_breakdowns.requests + excluded.requests,
			prompt_tokens = usage_scope_breakdowns.prompt_tokens + excluded.prompt_tokens,
			completion_tokens = usage_scope_breakdowns.completion_tokens + excluded.completion_tokens,
			total_tokens = usage_scope_breakdowns.total_tokens + excluded.total_tokens,
			failures = usage_scope_breakdowns.failures + excluded.failures,
			retries = usage_scope_breakdowns.retries + excluded.retries,
			cost_usd = usage_scope_breakdowns.cost_usd + excluded.cost_usd,
			unknown_cost_runs = usage_scope_breakdowns.unknown_cost_runs + excluded.unknown_cost_runs,
			latency_ms = usage_scope_breakdowns.latency_ms + excluded.latency_ms,
			max_latency_ms = CASE WHEN excluded.max_latency_ms > usage_scope_breakdowns.max_latency_ms THEN excluded.max_latency_ms ELSE usage_scope_breakdowns.max_latency_ms END,
			last_model = excluded.last_model,
			last_updated_at = excluded.last_updated_at
	`, scopeKind, scopeValue, groupKind, groupKey, usage.PromptTokens.Value(), usage.CompletionTokens.Value(), usage.TotalTokenCount(), failures, event.Retries, cost, unknown, latencyMS, latencyMS, modelID, time.Now().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("upsert scoped usage: %w", err)
	}
	return nil
}

func readScopeReport(db *sql.DB, scopeKind, scopeValue string) (SpendReport, error) {
	report := SpendReport{
		ByStage:     map[string]SpendTotals{},
		ByPath:      map[string]SpendTotals{},
		ByComponent: map[string]SpendTotals{},
		ByLogic:     map[string]SpendTotals{},
		ByReason:    map[string]SpendTotals{},
	}
	if strings.TrimSpace(scopeValue) == "" {
		return report, nil
	}
	rows, err := db.Query(`
		SELECT group_kind, group_key, requests, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, last_updated_at
		FROM usage_scope_breakdowns
		WHERE scope_kind = ? AND scope_value = ?
	`, scopeKind, scopeValue)
	if err != nil {
		return SpendReport{}, fmt.Errorf("read scoped usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var groupKind, groupKey, updated string
		var totals SpendTotals
		if err := rows.Scan(
			&groupKind,
			&groupKey,
			&totals.Requests,
			&totals.PromptTokens,
			&totals.CompletionTokens,
			&totals.TotalTokens,
			&totals.Failures,
			&totals.Retries,
			&totals.CostUSD,
			&totals.UnknownCostRuns,
			&totals.LatencyMS,
			&totals.MaxLatencyMS,
			&totals.LastModel,
			&updated,
		); err != nil {
			return SpendReport{}, fmt.Errorf("scan scoped usage: %w", err)
		}
		totals.Runs = totals.Requests
		if updated != "" {
			totals.LastUpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		}
		switch groupKind {
		case groupTotal:
			report.Total = totals
		case groupStage:
			report.ByStage[groupKey] = totals
		case groupPath:
			report.ByPath[groupKey] = totals
		case groupComponent:
			report.ByComponent[groupKey] = totals
		case groupLogic:
			report.ByLogic[groupKey] = totals
		case groupReason:
			report.ByReason[groupKey] = totals
		}
	}
	if err := rows.Err(); err != nil {
		return SpendReport{}, fmt.Errorf("iterate scoped usage: %w", err)
	}
	if err := applyLatencyPercentiles(db, scopeKind, scopeValue, &report); err != nil {
		return SpendReport{}, err
	}
	return report, nil
}

func applyLatencyPercentiles(db *sql.DB, scopeKind, scopeValue string, report *SpendReport) error {
	rows, err := db.Query(`
		SELECT group_kind, group_key, latency_ms
		FROM usage_latency_samples
		WHERE scope_kind = ? AND scope_value = ?
	`, scopeKind, scopeValue)
	if err != nil {
		return fmt.Errorf("read latency samples: %w", err)
	}
	defer rows.Close()
	samples := map[string][]int64{}
	for rows.Next() {
		var groupKind, groupKey string
		var latency int64
		if err := rows.Scan(&groupKind, &groupKey, &latency); err != nil {
			return fmt.Errorf("scan latency sample: %w", err)
		}
		key := groupKind + "\x00" + groupKey
		samples[key] = append(samples[key], latency)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate latency samples: %w", err)
	}
	for key, values := range samples {
		groupKind, groupKey, _ := strings.Cut(key, "\x00")
		p50 := percentileLatency(values, 0.50)
		p95 := percentileLatency(values, 0.95)
		switch groupKind {
		case groupTotal:
			report.Total.P50LatencyMS = p50
			report.Total.P95LatencyMS = p95
		case groupStage:
			totals := report.ByStage[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByStage[groupKey] = totals
		case groupPath:
			totals := report.ByPath[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByPath[groupKey] = totals
		case groupComponent:
			totals := report.ByComponent[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByComponent[groupKey] = totals
		case groupLogic:
			totals := report.ByLogic[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByLogic[groupKey] = totals
		case groupReason:
			totals := report.ByReason[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByReason[groupKey] = totals
		}
	}
	return nil
}

func applyLatencyPercentilesSince(db *sql.DB, scopeKind, scopeValue string, since time.Time, report *SpendReport) error {
	rows, err := db.Query(`
		SELECT group_kind, group_key, latency_ms
		FROM usage_scope_events
		WHERE scope_kind = ? AND scope_value = ? AND created_at >= ?
	`, scopeKind, scopeValue, since.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("read latency samples since: %w", err)
	}
	defer rows.Close()
	samples := map[string][]int64{}
	for rows.Next() {
		var groupKind, groupKey string
		var latency int64
		if err := rows.Scan(&groupKind, &groupKey, &latency); err != nil {
			return fmt.Errorf("scan latency sample since: %w", err)
		}
		key := groupKind + "\x00" + groupKey
		samples[key] = append(samples[key], latency)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate latency samples since: %w", err)
	}
	for key, values := range samples {
		groupKind, groupKey, _ := strings.Cut(key, "\x00")
		p50 := percentileLatency(values, 0.50)
		p95 := percentileLatency(values, 0.95)
		switch groupKind {
		case groupTotal:
			report.Total.P50LatencyMS = p50
			report.Total.P95LatencyMS = p95
		case groupStage:
			totals := report.ByStage[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByStage[groupKey] = totals
		case groupPath:
			totals := report.ByPath[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByPath[groupKey] = totals
		case groupComponent:
			totals := report.ByComponent[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByComponent[groupKey] = totals
		case groupLogic:
			totals := report.ByLogic[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByLogic[groupKey] = totals
		case groupReason:
			totals := report.ByReason[groupKey]
			totals.P50LatencyMS = p50
			totals.P95LatencyMS = p95
			report.ByReason[groupKey] = totals
		}
	}
	return nil
}

func percentileLatency(values []int64, pct float64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := int(float64(len(sorted)-1) * pct)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func updateLegacyUsageDB(db *sql.DB, stage, modelID string, usage *domain.Usage) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin usage tx: %w", err)
	}
	defer tx.Rollback()
	if err := upsertUsageTotal(tx, "all", modelID, usage); err != nil {
		return err
	}
	if err := upsertUsageStage(tx, stage, modelID, usage); err != nil {
		return err
	}
	return tx.Commit()
}

func updateLegacyUsagePathDB(db *sql.DB, stage, modelID string, pathUsage map[string]*domain.Usage) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin usage path tx: %w", err)
	}
	defer tx.Rollback()
	for path, usage := range pathUsage {
		if usage == nil {
			continue
		}
		if err := upsertUsagePath(tx, stage+":"+path, modelID, usage); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func upsertUsageTotal(tx *sql.Tx, scope, modelID string, usage *domain.Usage) error {
	cost, unknown := usageCostValue(modelID, usage)
	_, err := tx.Exec(`
		INSERT INTO usage_totals (
			scope, runs, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, last_updated_at
		) VALUES (?, 1, ?, ?, ?, 0, 0, ?, ?, 0, 0, ?, ?)
		ON CONFLICT(scope) DO UPDATE SET
			runs = usage_totals.runs + 1,
			prompt_tokens = usage_totals.prompt_tokens + excluded.prompt_tokens,
			completion_tokens = usage_totals.completion_tokens + excluded.completion_tokens,
			total_tokens = usage_totals.total_tokens + excluded.total_tokens,
			failures = usage_totals.failures + excluded.failures,
			retries = usage_totals.retries + excluded.retries,
			cost_usd = usage_totals.cost_usd + excluded.cost_usd,
			unknown_cost_runs = usage_totals.unknown_cost_runs + excluded.unknown_cost_runs,
			latency_ms = usage_totals.latency_ms + excluded.latency_ms,
			max_latency_ms = CASE WHEN excluded.max_latency_ms > usage_totals.max_latency_ms THEN excluded.max_latency_ms ELSE usage_totals.max_latency_ms END,
			last_model = excluded.last_model,
			last_updated_at = excluded.last_updated_at
	`, scope, usage.PromptTokens.Value(), usage.CompletionTokens.Value(), usage.TotalTokenCount(), cost, unknown, modelID, time.Now().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("upsert usage total: %w", err)
	}
	return nil
}

func upsertUsageStage(tx *sql.Tx, stage, modelID string, usage *domain.Usage) error {
	cost, unknown := usageCostValue(modelID, usage)
	_, err := tx.Exec(`
		INSERT INTO usage_stage_totals (
			stage, runs, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, last_updated_at
		) VALUES (?, 1, ?, ?, ?, 0, 0, ?, ?, 0, 0, ?, ?)
		ON CONFLICT(stage) DO UPDATE SET
			runs = usage_stage_totals.runs + 1,
			prompt_tokens = usage_stage_totals.prompt_tokens + excluded.prompt_tokens,
			completion_tokens = usage_stage_totals.completion_tokens + excluded.completion_tokens,
			total_tokens = usage_stage_totals.total_tokens + excluded.total_tokens,
			failures = usage_stage_totals.failures + excluded.failures,
			retries = usage_stage_totals.retries + excluded.retries,
			cost_usd = usage_stage_totals.cost_usd + excluded.cost_usd,
			unknown_cost_runs = usage_stage_totals.unknown_cost_runs + excluded.unknown_cost_runs,
			latency_ms = usage_stage_totals.latency_ms + excluded.latency_ms,
			max_latency_ms = CASE WHEN excluded.max_latency_ms > usage_stage_totals.max_latency_ms THEN excluded.max_latency_ms ELSE usage_stage_totals.max_latency_ms END,
			last_model = excluded.last_model,
			last_updated_at = excluded.last_updated_at
	`, stage, usage.PromptTokens.Value(), usage.CompletionTokens.Value(), usage.TotalTokenCount(), cost, unknown, modelID, time.Now().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("upsert usage stage: %w", err)
	}
	return nil
}

func upsertUsagePath(tx *sql.Tx, pathKey, modelID string, usage *domain.Usage) error {
	cost, unknown := usageCostValue(modelID, usage)
	_, err := tx.Exec(`
		INSERT INTO usage_path_totals (
			path_key, runs, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, last_updated_at
		) VALUES (?, 1, ?, ?, ?, 0, 0, ?, ?, 0, 0, ?, ?)
		ON CONFLICT(path_key) DO UPDATE SET
			runs = usage_path_totals.runs + 1,
			prompt_tokens = usage_path_totals.prompt_tokens + excluded.prompt_tokens,
			completion_tokens = usage_path_totals.completion_tokens + excluded.completion_tokens,
			total_tokens = usage_path_totals.total_tokens + excluded.total_tokens,
			failures = usage_path_totals.failures + excluded.failures,
			retries = usage_path_totals.retries + excluded.retries,
			cost_usd = usage_path_totals.cost_usd + excluded.cost_usd,
			unknown_cost_runs = usage_path_totals.unknown_cost_runs + excluded.unknown_cost_runs,
			latency_ms = usage_path_totals.latency_ms + excluded.latency_ms,
			max_latency_ms = CASE WHEN excluded.max_latency_ms > usage_path_totals.max_latency_ms THEN excluded.max_latency_ms ELSE usage_path_totals.max_latency_ms END,
			last_model = excluded.last_model,
			last_updated_at = excluded.last_updated_at
	`, pathKey, usage.PromptTokens.Value(), usage.CompletionTokens.Value(), usage.TotalTokenCount(), cost, unknown, modelID, time.Now().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("upsert usage path: %w", err)
	}
	return nil
}

func readLegacyUsageReport(db *sql.DB) (SpendReport, error) {
	report := SpendReport{ByStage: map[string]SpendTotals{}, ByPath: map[string]SpendTotals{}, ByComponent: map[string]SpendTotals{}, ByLogic: map[string]SpendTotals{}, ByReason: map[string]SpendTotals{}}
	row := db.QueryRow(`
		SELECT runs, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, last_updated_at
		FROM usage_totals WHERE scope = 'all'
	`)
	var updated string
	err := row.Scan(
		&report.Total.Runs,
		&report.Total.PromptTokens,
		&report.Total.CompletionTokens,
		&report.Total.TotalTokens,
		&report.Total.Failures,
		&report.Total.Retries,
		&report.Total.CostUSD,
		&report.Total.UnknownCostRuns,
		&report.Total.LatencyMS,
		&report.Total.MaxLatencyMS,
		&report.Total.LastModel,
		&updated,
	)
	if err != nil && err != sql.ErrNoRows {
		return SpendReport{}, fmt.Errorf("read usage totals: %w", err)
	}
	report.Total.Requests = report.Total.Runs
	if updated != "" {
		report.Total.LastUpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	}
	rows, err := db.Query(`
		SELECT stage, runs, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, last_updated_at
		FROM usage_stage_totals
		ORDER BY stage ASC
	`)
	if err != nil {
		return SpendReport{}, fmt.Errorf("read usage stage totals: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var stage, stageUpdated string
		var totals SpendTotals
		if err := rows.Scan(
			&stage,
			&totals.Runs,
			&totals.PromptTokens,
			&totals.CompletionTokens,
			&totals.TotalTokens,
			&totals.Failures,
			&totals.Retries,
			&totals.CostUSD,
			&totals.UnknownCostRuns,
			&totals.LatencyMS,
			&totals.MaxLatencyMS,
			&totals.LastModel,
			&stageUpdated,
		); err != nil {
			return SpendReport{}, fmt.Errorf("scan usage stage totals: %w", err)
		}
		totals.Requests = totals.Runs
		if stageUpdated != "" {
			totals.LastUpdatedAt, _ = time.Parse(time.RFC3339Nano, stageUpdated)
		}
		report.ByStage[stage] = totals
	}
	if err := rows.Err(); err != nil {
		return SpendReport{}, fmt.Errorf("iterate usage stage totals: %w", err)
	}
	pathRows, err := db.Query(`
		SELECT path_key, runs, prompt_tokens, completion_tokens, total_tokens, failures, retries, cost_usd, unknown_cost_runs, latency_ms, max_latency_ms, last_model, last_updated_at
		FROM usage_path_totals
		ORDER BY total_tokens DESC, path_key ASC
	`)
	if err != nil {
		return SpendReport{}, fmt.Errorf("read usage path totals: %w", err)
	}
	defer pathRows.Close()
	for pathRows.Next() {
		var key, pathUpdated string
		var totals SpendTotals
		if err := pathRows.Scan(
			&key,
			&totals.Runs,
			&totals.PromptTokens,
			&totals.CompletionTokens,
			&totals.TotalTokens,
			&totals.Failures,
			&totals.Retries,
			&totals.CostUSD,
			&totals.UnknownCostRuns,
			&totals.LatencyMS,
			&totals.MaxLatencyMS,
			&totals.LastModel,
			&pathUpdated,
		); err != nil {
			return SpendReport{}, fmt.Errorf("scan usage path totals: %w", err)
		}
		totals.Requests = totals.Runs
		if pathUpdated != "" {
			totals.LastUpdatedAt, _ = time.Parse(time.RFC3339Nano, pathUpdated)
		}
		report.ByPath[key] = totals
	}
	if err := pathRows.Err(); err != nil {
		return SpendReport{}, fmt.Errorf("iterate usage path totals: %w", err)
	}
	return report, nil
}

func accumulateSpend(dst *SpendTotals, usage *domain.Usage, modelID string) {
	accumulateSpendEvent(dst, usage, modelID, time.Duration(0), false, 0)
}

func accumulateSpendEvent(dst *SpendTotals, usage *domain.Usage, modelID string, latency time.Duration, failed bool, retries int) {
	if dst == nil || usage == nil {
		return
	}
	dst.Requests++
	dst.Runs++
	if failed {
		dst.Failures++
	}
	dst.Retries += retries
	dst.PromptTokens += usage.PromptTokens.Value()
	dst.CompletionTokens += usage.CompletionTokens.Value()
	dst.TotalTokens += usage.TotalTokenCount()
	cost, unknown := usageCostValue(modelID, usage)
	dst.CostUSD += cost
	dst.UnknownCostRuns += unknown
	dst.LatencyMS += latency.Milliseconds()
	if latency.Milliseconds() > dst.MaxLatencyMS {
		dst.MaxLatencyMS = latency.Milliseconds()
	}
	dst.LastModel = modelID
	dst.LastUpdatedAt = time.Now()
}

func usageCostValue(modelID string, usage *domain.Usage) (float64, int) {
	if cost := usageCost(modelID, usage); cost != nil {
		return *cost, 0
	}
	return 0, 1
}

func usageCost(modelID string, usage *domain.Usage) *float64 {
	if usage == nil {
		return nil
	}
	if usage.Cost != nil {
		v := *usage.Cost
		return &v
	}
	price, ok := lookupModelPrice(modelID)
	if !ok {
		return nil
	}
	cost := (float64(usage.PromptTokens.Value())/1_000_000.0)*price.PromptPer1M +
		(float64(usage.CompletionTokens.Value())/1_000_000.0)*price.CompletionPer1M
	return &cost
}

type modelPrice struct {
	PromptPer1M     float64
	CompletionPer1M float64
}

func lookupModelPrice(modelID string) (modelPrice, bool) {
	prices := []struct {
		prefix string
		price  modelPrice
	}{
		{"gpt-5.4", modelPrice{PromptPer1M: 5.0, CompletionPer1M: 40.0}},
		{"gpt-5.4-mini", modelPrice{PromptPer1M: 0.8, CompletionPer1M: 3.2}},
		{"gpt-5.3-codex", modelPrice{PromptPer1M: 1.5, CompletionPer1M: 6.0}},
		{"gpt-5", modelPrice{PromptPer1M: 1.25, CompletionPer1M: 10.0}},
		{"gpt-5-mini", modelPrice{PromptPer1M: 0.25, CompletionPer1M: 2.0}},
		{"gpt-4.1", modelPrice{PromptPer1M: 2.0, CompletionPer1M: 8.0}},
		{"gpt-4.1-mini", modelPrice{PromptPer1M: 0.4, CompletionPer1M: 1.6}},
		{"gpt-4o", modelPrice{PromptPer1M: 2.5, CompletionPer1M: 10.0}},
		{"gpt-4o-mini", modelPrice{PromptPer1M: 0.15, CompletionPer1M: 0.6}},
		{"o4-mini", modelPrice{PromptPer1M: 1.1, CompletionPer1M: 4.4}},
		{"o3", modelPrice{PromptPer1M: 2.0, CompletionPer1M: 8.0}},
	}
	for _, entry := range prices {
		if strings.HasPrefix(modelID, entry.prefix) {
			return entry.price, true
		}
	}
	return modelPrice{}, false
}

func cloneSpendMap(in map[string]SpendTotals) map[string]SpendTotals {
	if len(in) == 0 {
		return map[string]SpendTotals{}
	}
	out := make(map[string]SpendTotals, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func mergeSpendMapKeys(maps ...map[string]SpendTotals) []string {
	seen := map[string]struct{}{}
	for _, m := range maps {
		for k := range m {
			seen[k] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
