package review

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
)

type SQLDialect string

const (
	SQLDialectUnknown    SQLDialect = "unknown"
	SQLDialectCQL        SQLDialect = "cql"
	SQLDialectPostgreSQL SQLDialect = "postgresql"
	SQLDialectMySQL      SQLDialect = "mysql"
	SQLDialectTiDB       SQLDialect = "tidb"
	SQLDialectPLSQL      SQLDialect = "plsql"
	SQLDialectSnowflake  SQLDialect = "snowflake"
	SQLDialectTrino      SQLDialect = "trino"
	SQLDialectTSQL       SQLDialect = "tsql"
	SQLDialectGoogleSQL  SQLDialect = "googlesql"
	SQLDialectRedshift   SQLDialect = "redshift"
	SQLDialectMariaDB    SQLDialect = "mariadb"
)

var supportedSQLDialects = []SQLDialect{
	SQLDialectCQL,
	SQLDialectPostgreSQL,
	SQLDialectMySQL,
	SQLDialectTiDB,
	SQLDialectPLSQL,
	SQLDialectSnowflake,
	SQLDialectTrino,
	SQLDialectTSQL,
	SQLDialectGoogleSQL,
	SQLDialectRedshift,
	SQLDialectMariaDB,
}

type RepoDialectHints struct {
	References map[string][]string `json:"references,omitempty"`
	HintsHash  string              `json:"hints_hash"`
}

func (r *Runtime) repoDialectHints(state *runState, snapshot *WorkspaceSnapshot) (RepoDialectHints, error) {
	repoHash := ""
	if snapshot != nil {
		repoHash = snapshot.RepoHash
	}
	if repoHash == "" {
		snap, err := r.CaptureSnapshot()
		if err != nil {
			return RepoDialectHints{}, err
		}
		repoHash = snap.RepoHash
		snapshot = snap
	}
	key := hashStrings("repo-dialect-hints", repoHash)
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "repo", "dialect_hints", key+".json"))
	var cached RepoDialectHints
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, nil
	}

	refs := r.scanRepoForDialectReferences(snapshot)

	hints := RepoDialectHints{References: refs}
	var hashParts []string
	dialects := make([]string, 0, len(refs))
	for dialect := range refs {
		dialects = append(dialects, dialect)
	}
	sort.Strings(dialects)
	for _, dialect := range dialects {
		hashParts = append(hashParts, dialect+"="+strings.Join(refs[dialect], "|"))
	}
	hints.HintsHash = hashStrings(hashParts...)
	if err := r.saveJSON(state, cachePath, &hints); err != nil {
		return RepoDialectHints{}, err
	}
	return hints, nil
}

var sqlDialectLibraryPatterns = map[string][]string{
	string(SQLDialectCQL): {
		"github.com/gocql/gocql",
		"github.com/scylladb/gocqlx",
		"github.com/scylladb/gocqlx/v2",
		"github.com/apache/cassandra-gocql-driver",
		"cassandra",
		"scylla",
		"cqlsh",
	},
	string(SQLDialectPostgreSQL): {
		"github.com/lib/pq",
		"github.com/jackc/pgx",
		"github.com/jackc/pgx/v5",
		`"pg"`,
		"org.postgresql:postgresql",
		"postgresql://",
		"jdbc:postgresql:",
	},
	string(SQLDialectMySQL): {
		"github.com/go-sql-driver/mysql",
		"mysql2",
		"mysql://",
		"jdbc:mysql:",
	},
	string(SQLDialectTiDB): {
		"github.com/go-sql-driver/mysql",
		"github.com/pingcap/tidb",
		"tidb",
	},
	string(SQLDialectPLSQL): {
		"github.com/godror/godror",
		"oracle",
		"jdbc:oracle:",
	},
	string(SQLDialectSnowflake): {
		"github.com/snowflakedb/gosnowflake",
		"snowflake-connector",
		"snowflake://",
	},
	string(SQLDialectTrino): {
		"github.com/trinodb/trino-go-client",
		"trino://",
		"prestodb",
	},
	string(SQLDialectTSQL): {
		"github.com/microsoft/go-mssqldb",
		"mssql",
		"sqlserver",
		"jdbc:sqlserver:",
	},
	string(SQLDialectGoogleSQL): {
		"cloud.google.com/go/bigquery",
		"bigquery",
	},
	string(SQLDialectRedshift): {
		"github.com/aws/amazon-redshift-driver-go",
		"redshift",
		"jdbc:redshift:",
	},
	string(SQLDialectMariaDB): {
		"org.mariadb.jdbc:mariadb-java-client",
		"mariadb-java-client",
		"mariadb",
	},
}

func (r *Runtime) scanRepoForDialectReferences(snapshot *WorkspaceSnapshot) map[string][]string {
	refs := map[string][]string{}
	if snapshot == nil {
		return refs
	}
	for _, rel := range sortedFilePaths(snapshot) {
		if !isDialectHintFile(rel) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.cwd, filepath.FromSlash(rel)))
		if err != nil || !isTextFile(data) {
			continue
		}
		content := string(data)
		for dialect, patterns := range sqlDialectLibraryPatterns {
			for _, pattern := range patterns {
				if repoPatternMatch(content, pattern) {
					refs[dialect] = append(refs[dialect], fmt.Sprintf("%s references %s", rel, pattern))
				}
			}
		}
	}
	for dialect, items := range refs {
		refs[dialect] = uniqueStrings(items)
	}
	return refs
}

func repoPatternMatch(content, pattern string) bool {
	lowerContent := strings.ToLower(content)
	lowerPattern := strings.ToLower(pattern)
	if strings.ContainsAny(lowerPattern, `/.:\"`) {
		return strings.Contains(lowerContent, lowerPattern)
	}
	re := regexpMustCompile(`(?i)(^|[^a-z0-9_])` + regexp.QuoteMeta(pattern) + `([^a-z0-9_]|$)`)
	return re.MatchString(content)
}

func isDialectHintFile(rel string) bool {
	lower := strings.ToLower(filepath.ToSlash(rel))
	base := filepath.Base(lower)
	switch base {
	case "go.mod", "go.sum", "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "requirements.txt", "pyproject.toml", "poetry.lock", "pipfile", "pipfile.lock", "pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts", "docker-compose.yml", "docker-compose.yaml", ".env", "application.yml", "application.yaml", "application.properties":
		return true
	}
	if strings.HasPrefix(base, "docker-compose.") || strings.HasPrefix(base, "values.") {
		return true
	}
	switch filepath.Ext(lower) {
	case ".go", ".py", ".js", ".ts", ".tsx", ".java", ".kt", ".yaml", ".yml", ".toml", ".json", ".properties", ".env":
		return true
	default:
		return false
	}
}

func (r *Runtime) resolveSQLDialect(ctx context.Context, state *runState, snapshot *WorkspaceSnapshot, relPath, content, sourceHash string, allowAI bool) (*SQLDialectResult, error) {
	ext := strings.ToLower(filepath.Ext(relPath))
	if ext == ".cql" {
		return &SQLDialectResult{Dialect: string(SQLDialectCQL), Confidence: "high", Reason: "file extension is .cql"}, nil
	}
	if ext != ".sql" {
		return &SQLDialectResult{Dialect: string(SQLDialectUnknown), Confidence: "high", Reason: "file is not SQL-like"}, nil
	}

	repoHints, err := r.repoDialectHints(state, snapshot)
	if err != nil {
		return nil, err
	}
	key := hashStrings("sql-dialect", relPath, sourceHash, repoHints.HintsHash, r.modelID, fmt.Sprintf("allow_ai=%t", allowAI))
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "files", "dialect", key+".json"))
	var cached SQLDialectResult
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return &cached, nil
	}

	if result := resolveSQLDialectDeterministically(relPath, content, repoHints); result != nil {
		verified, err := verifyResolvedDialect(result, content)
		if err != nil {
			return nil, err
		}
		if err := r.saveJSON(state, cachePath, verified); err != nil {
			return nil, err
		}
		return verified, nil
	}

	result := &SQLDialectResult{Dialect: string(SQLDialectUnknown), Confidence: "low", Reason: "no deterministic dialect signal"}
	if allowAI && r.reviewer != nil {
		startedAt := time.Now()
		aiResult, retries, reason, err := reviewCallWithRetry(ctx, func(ctx context.Context) (*SQLDialectResult, error) {
			return r.reviewer.ResolveSQLDialect(ctx, SQLDialectRequest{
				RelativePath:   relPath,
				Content:        content,
				Candidates:     supportedSQLDialectNames(),
				RepoHints:      flattenRepoHints(repoHints),
				MaxPromptChars: r.settings.MaxDialectPromptChars,
				ModelID:        r.modelID,
			})
		})
		if err != nil {
			usage := &domain.Usage{}
			recordStageSpendEvent(state, "dialect_ai", usage, r.modelID, time.Since(startedAt), true, retries)
			recordPathSpendEvent(state, "dialect_ai", []string{relPath}, usage, r.modelID, time.Since(startedAt), true, retries)
			recordComponentSpendEvent(state, "review.sql_dialect.resolveSQLDialect", usage, r.modelID, time.Since(startedAt), true, retries)
			recordLogicSpendEvent(state, "sql_dialect", usage, r.modelID, time.Since(startedAt), true, retries)
			recordReasonSpendEvent(state, reason, usage, r.modelID, time.Since(startedAt), true, retries)
			if r.usage != nil {
				_ = r.usage.RecordEvent(SpendEvent{
					Stage:     "dialect_ai",
					Component: "review.sql_dialect.resolveSQLDialect",
					Logic:     "sql_dialect",
					ModelID:   r.modelID,
					Usage:     usage,
					Paths:     usageSharesByPath([]string{relPath}, usage),
					RepoKey:   r.cwd,
					Branch:    r.branchName,
					Session:   r.sessionKey,
					Latency:   time.Since(startedAt),
					Failed:    true,
					Retries:   retries,
					Reason:    reason,
				})
			}
			return nil, err
		}
		if aiResult != nil {
			aiResult.Retries = retries
			result = aiResult
			recordStageSpendEvent(state, "dialect_ai", aiResult.Usage, r.modelID, time.Since(startedAt), false, retries)
			recordPathSpendEvent(state, "dialect_ai", []string{relPath}, aiResult.Usage, r.modelID, time.Since(startedAt), false, retries)
			recordComponentSpendEvent(state, "review.sql_dialect.resolveSQLDialect", aiResult.Usage, r.modelID, time.Since(startedAt), false, retries)
			recordLogicSpendEvent(state, "sql_dialect", aiResult.Usage, r.modelID, time.Since(startedAt), false, retries)
			recordReasonSpendEvent(state, reason, aiResult.Usage, r.modelID, time.Since(startedAt), false, retries)
			if r.usage != nil {
				if err := r.usage.RecordEvent(SpendEvent{
					Stage:     "dialect_ai",
					Component: "review.sql_dialect.resolveSQLDialect",
					Logic:     "sql_dialect",
					ModelID:   r.modelID,
					Usage:     aiResult.Usage,
					Paths:     usageSharesByPath([]string{relPath}, aiResult.Usage),
					RepoKey:   r.cwd,
					Branch:    r.branchName,
					Session:   r.sessionKey,
					Latency:   time.Since(startedAt),
					Retries:   retries,
					Reason:    reason,
				}); err != nil {
					return nil, err
				}
			}
		}
	}
	verified, err := verifyResolvedDialect(result, content)
	if err != nil {
		return nil, err
	}
	if err := r.saveJSON(state, cachePath, verified); err != nil {
		return nil, err
	}
	return verified, nil
}

func supportedSQLDialectNames() []string {
	out := make([]string, 0, len(supportedSQLDialects)+1)
	for _, dialect := range supportedSQLDialects {
		out = append(out, string(dialect))
	}
	out = append(out, string(SQLDialectUnknown))
	return out
}

func flattenRepoHints(hints RepoDialectHints) []string {
	var out []string
	dialects := make([]string, 0, len(hints.References))
	for dialect := range hints.References {
		dialects = append(dialects, dialect)
	}
	sort.Strings(dialects)
	for _, dialect := range dialects {
		for _, hint := range hints.References[dialect] {
			out = append(out, dialect+": "+hint)
		}
	}
	return out
}

func resolveSQLDialectDeterministically(relPath, content string, hints RepoDialectHints) *SQLDialectResult {
	scores := map[SQLDialect]int{}
	reasons := map[SQLDialect][]string{}
	add := func(d SQLDialect, score int, reason string) {
		scores[d] += score
		reasons[d] = append(reasons[d], reason)
	}

	upper := strings.ToUpper(content)
	lowerPath := strings.ToLower(filepath.ToSlash(relPath))
	if dialect := directPathDialectHint(lowerPath); dialect != SQLDialectUnknown {
		return &SQLDialectResult{
			Dialect:    string(dialect),
			Confidence: "medium",
			Reason:     "dialect-specific path hint",
			Source:     "deterministic",
		}
	}

	pathMarkers := map[SQLDialect][]string{
		SQLDialectCQL:        {"cassandra", "scylla", "keyspace", "cql"},
		SQLDialectPostgreSQL: {"postgres", "postgresql", "pg"},
		SQLDialectMySQL:      {"mysql"},
		SQLDialectTiDB:       {"tidb"},
		SQLDialectPLSQL:      {"oracle", "plsql"},
		SQLDialectSnowflake:  {"snowflake"},
		SQLDialectTrino:      {"trino", "presto"},
		SQLDialectTSQL:       {"mssql", "sqlserver", "tsql"},
		SQLDialectGoogleSQL:  {"bigquery", "google"},
		SQLDialectRedshift:   {"redshift"},
		SQLDialectMariaDB:    {"mariadb"},
	}

	for dialect, refs := range hints.References {
		if len(refs) == 0 {
			continue
		}
		for _, marker := range pathMarkers[SQLDialect(dialect)] {
			if strings.Contains(lowerPath, marker) {
				return &SQLDialectResult{
					Dialect:    dialect,
					Confidence: "high",
					Reason:     "repo references and path both indicate " + dialect,
					Source:     "deterministic",
				}
			}
		}
	}

	tokenMatches := exactPathDialectMatches(lowerPath, pathMarkers)
	if len(tokenMatches) == 1 {
		return &SQLDialectResult{
			Dialect:    string(tokenMatches[0]),
			Confidence: "medium",
			Reason:     "path tokens indicate " + string(tokenMatches[0]),
			Source:     "deterministic",
		}
	}

	if strings.Contains(upper, "ALLOW FILTERING") ||
		strings.Contains(upper, "BEGIN BATCH") ||
		strings.Contains(upper, "APPLY BATCH") ||
		strings.Contains(upper, "CREATE KEYSPACE") ||
		strings.Contains(upper, "CLUSTERING ORDER BY") ||
		strings.Contains(upper, "PRIMARY KEY ((") ||
		strings.Contains(upper, "USING TTL") ||
		strings.Contains(upper, "USING TIMESTAMP") {
		add(SQLDialectCQL, 12, "contains CQL-specific syntax")
	}
	if strings.Contains(upper, "ON CONFLICT") || strings.Contains(content, "::") || strings.Contains(upper, "ILIKE ") || strings.Contains(upper, "RETURNING ") {
		add(SQLDialectPostgreSQL, 8, "contains PostgreSQL syntax")
	}
	if strings.Contains(upper, "DISTKEY") || strings.Contains(upper, "SORTKEY") || strings.Contains(upper, "IDENTITY(") {
		add(SQLDialectRedshift, 10, "contains Redshift-specific syntax")
	}
	if strings.Contains(upper, "QUALIFY ") || strings.Contains(upper, "VARIANT") || strings.Contains(upper, "IFF(") {
		add(SQLDialectSnowflake, 9, "contains Snowflake-specific syntax")
	}
	if strings.Contains(upper, "UNNEST(") || strings.Contains(upper, "ARRAY[") || strings.Contains(upper, "MAP(") {
		add(SQLDialectTrino, 7, "contains Trino/Presto-style syntax")
	}
	if strings.Contains(upper, "TOP ") || strings.Contains(content, "[") || strings.Contains(upper, "NVARCHAR") || strings.Contains(upper, "IDENTITY ") {
		add(SQLDialectTSQL, 7, "contains T-SQL syntax")
	}
	if strings.Contains(upper, "AUTO_INCREMENT") || strings.Contains(content, "`") || strings.Contains(upper, "ENGINE=") || strings.Contains(upper, "ON DUPLICATE KEY") {
		add(SQLDialectMySQL, 7, "contains MySQL syntax")
		add(SQLDialectMariaDB, 5, "contains MySQL-family syntax")
		add(SQLDialectTiDB, 5, "contains MySQL-family syntax")
	}
	if strings.Contains(upper, "AUTO_RANDOM") || strings.Contains(upper, "SHARD_ROW_ID_BITS") || strings.Contains(upper, "PRE_SPLIT_REGIONS") || strings.Contains(upper, "NONCLUSTERED") || strings.Contains(upper, "CLUSTERED") {
		add(SQLDialectTiDB, 9, "contains TiDB-specific syntax")
	}
	if regexpMustCompile(`(?is)\bVARCHAR2\b`).MatchString(content) ||
		regexpMustCompile(`(?is)\bNUMBER\s*\(`).MatchString(content) ||
		regexpMustCompile(`(?is)\bDECLARE\b`).MatchString(content) ||
		regexpMustCompile(`(?is)\bBEGIN\b`).MatchString(content) ||
		strings.Contains(upper, "DBMS_") {
		add(SQLDialectPLSQL, 8, "contains PL/SQL syntax")
	}
	if strings.Contains(upper, "STRUCT<") || strings.Contains(upper, "UNNEST(") || strings.Contains(upper, "QUALIFY") {
		add(SQLDialectGoogleSQL, 5, "contains GoogleSQL-like syntax")
	}

	for dialect, markers := range pathMarkers {
		for _, marker := range markers {
			if strings.Contains(lowerPath, marker) {
				add(dialect, 2, "path suggests "+string(dialect))
				break
			}
		}
	}

	for dialectStr, refs := range hints.References {
		if len(refs) == 0 {
			continue
		}
		dialect := SQLDialect(dialectStr)
		add(dialect, 4, "repo references "+string(dialect)+" libraries")
	}

	type candidate struct {
		dialect SQLDialect
		score   int
	}
	var ranked []candidate
	for dialect, score := range scores {
		if score > 0 {
			ranked = append(ranked, candidate{dialect: dialect, score: score})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score == ranked[j].score {
			return ranked[i].dialect < ranked[j].dialect
		}
		return ranked[i].score > ranked[j].score
	})
	if len(ranked) == 0 {
		return nil
	}
	top := ranked[0]
	confidence := "medium"
	if top.score >= 10 {
		confidence = "high"
	} else if len(ranked) > 1 && top.score-ranked[1].score < 2 {
		return nil
	}
	return &SQLDialectResult{
		Dialect:    string(top.dialect),
		Confidence: confidence,
		Reason:     firstNonEmpty(strings.Join(reasons[top.dialect], "; "), "deterministic dialect resolution"),
		Source:     "deterministic",
	}
}

func directPathDialectHint(lowerPath string) SQLDialect {
	switch {
	case strings.Contains(lowerPath, "/tidb/"):
		return SQLDialectTiDB
	case strings.Contains(lowerPath, "/mysql/"):
		return SQLDialectMySQL
	case strings.Contains(lowerPath, "/mariadb/"):
		return SQLDialectMariaDB
	case strings.Contains(lowerPath, "/postgres/") || strings.Contains(lowerPath, "/postgresql/"):
		return SQLDialectPostgreSQL
	case strings.Contains(lowerPath, "/redshift/"):
		return SQLDialectRedshift
	case strings.Contains(lowerPath, "/snowflake/"):
		return SQLDialectSnowflake
	case strings.Contains(lowerPath, "/trino/") || strings.Contains(lowerPath, "/presto/"):
		return SQLDialectTrino
	case strings.Contains(lowerPath, "/bigquery/") || strings.Contains(lowerPath, "/googlesql/"):
		return SQLDialectGoogleSQL
	case strings.Contains(lowerPath, "/tsql/") || strings.Contains(lowerPath, "/sqlserver/") || strings.Contains(lowerPath, "/mssql/"):
		return SQLDialectTSQL
	case strings.Contains(lowerPath, "/oracle/") || strings.Contains(lowerPath, "/plsql/"):
		return SQLDialectPLSQL
	case strings.Contains(lowerPath, "/cassandra/") || strings.Contains(lowerPath, "/scylla/") || strings.Contains(lowerPath, "/keyspace/") || strings.HasSuffix(lowerPath, ".cql"):
		return SQLDialectCQL
	default:
		return SQLDialectUnknown
	}
}

func exactPathDialectMatches(lowerPath string, markers map[SQLDialect][]string) []SQLDialect {
	parts := strings.FieldsFunc(lowerPath, func(r rune) bool {
		switch r {
		case '/', '\\', '.', '-', '_':
			return true
		default:
			return false
		}
	})
	seen := map[SQLDialect]struct{}{}
	for _, part := range parts {
		for dialect, dialectMarkers := range markers {
			for _, marker := range dialectMarkers {
				if part == marker {
					seen[dialect] = struct{}{}
					break
				}
			}
		}
	}
	var out []SQLDialect
	for dialect := range seen {
		out = append(out, dialect)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func verifyResolvedDialect(result *SQLDialectResult, content string) (*SQLDialectResult, error) {
	if result == nil {
		return &SQLDialectResult{Dialect: string(SQLDialectUnknown), Confidence: "low", Reason: "no dialect result", Source: "none"}, nil
	}
	if result.Dialect == "" || result.Dialect == string(SQLDialectUnknown) {
		result.Dialect = string(SQLDialectUnknown)
		if result.Source == "" {
			result.Source = "none"
		}
		return result, nil
	}
	if err := parseSQLDialect(SQLDialect(result.Dialect), content); err == nil {
		if result.Source == "" {
			result.Source = "verified"
		} else {
			result.Source = result.Source + "_verified"
		}
		return result, nil
	}

	candidates := parserCandidatesForContent(content)
	var matched []SQLDialect
	for _, dialect := range candidates {
		if dialect == SQLDialect(result.Dialect) {
			continue
		}
		if err := parseSQLDialect(dialect, content); err == nil {
			matched = append(matched, dialect)
		}
	}
	switch len(matched) {
	case 1:
		return &SQLDialectResult{
			Dialect:          string(matched[0]),
			Confidence:       "medium",
			Reason:           fmt.Sprintf("parser fallback accepted %s after %s did not parse", matched[0], result.Dialect),
			Source:           "parser_fallback",
			AttemptedDialect: result.Dialect,
		}, nil
	default:
		return &SQLDialectResult{
			Dialect:          string(SQLDialectUnknown),
			Confidence:       "low",
			Reason:           fmt.Sprintf("resolved dialect %s did not parse and parser fallback was ambiguous", result.Dialect),
			Source:           "parser_rejected",
			AttemptedDialect: result.Dialect,
		}, nil
	}
}

func parserCandidatesForContent(content string) []SQLDialect {
	upper := strings.ToUpper(content)
	if strings.Contains(upper, "ALLOW FILTERING") || strings.Contains(upper, "CREATE KEYSPACE") || strings.Contains(upper, "CLUSTERING ORDER BY") || strings.Contains(upper, "PRIMARY KEY ((") {
		return []SQLDialect{SQLDialectCQL}
	}
	var candidates []SQLDialect
	for _, dialect := range supportedSQLDialects {
		if dialect == SQLDialectCQL {
			continue
		}
		candidates = append(candidates, dialect)
	}
	return candidates
}

func (r *Runtime) sqlDialectEvidenceArtifact(state *runState, relPath, sourceHash, folderHash string, result *SQLDialectResult) (EvidenceArtifact, bool, error) {
	if result == nil || result.Dialect == "" || result.Dialect == string(SQLDialectUnknown) {
		return EvidenceArtifact{}, false, nil
	}
	key := hashStrings("sql-dialect-evidence", relPath, sourceHash, folderHash, result.Dialect)
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "files", "dialect_evidence", key+".json"))
	var cached EvidenceArtifact
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, true, nil
	}
	artifact := EvidenceArtifact{
		Key:             key,
		Kind:            "sql_dialect_resolution",
		Scope:           ScopeFile,
		Subject:         relPath,
		SourceHash:      sourceHash,
		Summary:         fmt.Sprintf("Resolved SQL dialect as %s.", result.Dialect),
		Payload:         marshalSQLDialectPayload(result),
		Metadata:        map[string]string{"dialect": result.Dialect, "confidence": result.Confidence, "source": result.Source, "attempted_dialect": result.AttemptedDialect, "folder_hash": folderHash},
		AnalyzerVersion: "sql-dialect:v2",
		CreatedAt:       time.Now(),
	}
	if err := r.saveJSON(state, cachePath, &artifact); err != nil {
		return EvidenceArtifact{}, false, err
	}
	return artifact, true, nil
}
