package review

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	bytebasecql "github.com/bytebase/parser/cql"
)

var cqlPatternRuleSpecs = map[string]patternRuleSpec{
	"quality_cql_parseable": {
		RuleID:      "quality_cql_parseable",
		ReviewType:  "code_quality",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "CQL parse failure",
		PassSummary: "CQL parsed successfully.",
		Analyzer:    "cql-parse:v1",
		Confidence:  "high",
	},
	"performance_cql_allow_filtering": {
		RuleID:      "performance_cql_allow_filtering",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "CQL ALLOW FILTERING",
		PassSummary: "No ALLOW FILTERING clauses detected.",
		Analyzer:    "cql-allow-filtering:v1",
		Confidence:  "high",
	},
	"performance_cql_select_star": {
		RuleID:      "performance_cql_select_star",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "CQL SELECT *",
		PassSummary: "No SELECT * projections detected.",
		Analyzer:    "cql-select-star:v1",
		Confidence:  "medium",
	},
}

func (r *Runtime) cqlFileArtifacts(ctx context.Context, state *runState, snapshot *WorkspaceSnapshot, relPath, content, sourceHash, folderHash string, allowDialectAI bool) ([]EvidenceArtifact, error) {
	ext := strings.ToLower(filepath.Ext(relPath))
	if ext != ".cql" && ext != ".sql" {
		return nil, nil
	}

	var out []EvidenceArtifact
	dialect, err := r.resolveSQLDialect(ctx, state, snapshot, relPath, content, sourceHash, allowDialectAI)
	if err != nil {
		return nil, err
	}
	if artifact, ok, err := r.sqlDialectEvidenceArtifact(state, relPath, sourceHash, folderHash, dialect); err != nil {
		return nil, err
	} else if ok {
		out = append(out, artifact)
	}

	if dialect != nil && dialect.Source == "parser_rejected" && dialect.AttemptedDialect != "" {
		if artifact, ok, err := r.patternArtifact(state, sqlPatternRuleSpecs["quality_sql_parseable"], relPath, sourceHash, folderHash, []string{dialect.Reason}); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}
		return out, nil
	}

	var summary SQLSummary
	if dialect != nil && dialect.Dialect != "" && dialect.Dialect != string(SQLDialectUnknown) {
		summary = extractSQLSummary(SQLDialect(dialect.Dialect), content)
		if artifact, ok, err := r.sqlSemanticsArtifact(state, relPath, sourceHash, folderHash, summary); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}
	}

	if dialect != nil && dialect.Dialect != "" && dialect.Dialect != string(SQLDialectUnknown) && dialect.Dialect != string(SQLDialectCQL) {
		parseMatches := []string(nil)
		if err := parseSQLDialect(SQLDialect(dialect.Dialect), content); err != nil {
			parseMatches = []string{truncate(fmt.Sprintf("%v", err), 240)}
		}
		if artifact, ok, err := r.patternArtifact(state, sqlPatternRuleSpecs["quality_sql_parseable"], relPath, sourceHash, folderHash, parseMatches); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}
		if artifact, ok, err := r.patternArtifact(state, sqlPatternRuleSpecs["performance_sql_select_star"], relPath, sourceHash, folderHash, sqlSelectStarMatches(content)); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}
		if artifact, ok, err := r.patternArtifact(state, sqlPatternRuleSpecs["reliability_sql_mutation_without_where"], relPath, sourceHash, folderHash, sqlMutationWithoutWhereMatches(content)); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}
		if artifact, ok, err := r.patternArtifact(state, sqlPatternRuleSpecs["reliability_sql_ddl_without_guards"], relPath, sourceHash, folderHash, sqlDDLWithoutGuardsMatches(content)); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}
		if artifact, ok, err := r.patternArtifact(state, sqlPatternRuleSpecs["qa_sql_change_testing"], relPath, sourceHash, folderHash, sqlChangeTestingMatches(summary)); err != nil {
			return nil, err
		} else if ok {
			out = append(out, artifact)
		}
	}
	if dialect == nil || dialect.Dialect != string(SQLDialectCQL) {
		return out, nil
	}

	parseMatches := []string(nil)
	if _, err := bytebasecql.ParseCQL(content); err != nil {
		parseMatches = []string{truncate(fmt.Sprintf("%v", err), 240)}
	}
	if artifact, ok, err := r.patternArtifact(state, cqlPatternRuleSpecs["quality_cql_parseable"], relPath, sourceHash, folderHash, parseMatches); err != nil {
		return nil, err
	} else if ok {
		out = append(out, artifact)
	}

	if len(parseMatches) > 0 {
		return out, nil
	}

	if artifact, ok, err := r.patternArtifact(state, cqlPatternRuleSpecs["performance_cql_allow_filtering"], relPath, sourceHash, folderHash, cqlAllowFilteringMatches(content)); err != nil {
		return nil, err
	} else if ok {
		out = append(out, artifact)
	}
	if artifact, ok, err := r.patternArtifact(state, cqlPatternRuleSpecs["performance_cql_select_star"], relPath, sourceHash, folderHash, cqlSelectStarMatches(content)); err != nil {
		return nil, err
	} else if ok {
		out = append(out, artifact)
	}
	if artifact, ok, err := r.patternArtifact(state, sqlPatternRuleSpecs["qa_sql_change_testing"], relPath, sourceHash, folderHash, sqlChangeTestingMatches(summary)); err != nil {
		return nil, err
	} else if ok {
		out = append(out, artifact)
	}
	return out, nil
}

func cqlAllowFilteringMatches(content string) []string {
	re := regexpMustCompile(`(?i)\bALLOW\s+FILTERING\b`)
	var matches []string
	for _, idx := range re.FindAllStringIndex(content, -1) {
		matches = append(matches, snippetAt(content, idx[0], idx[1], 80))
	}
	return uniqueStrings(matches)
}

func cqlSelectStarMatches(content string) []string {
	re := regexpMustCompile(`(?is)\bSELECT\s+\*\s+FROM\b`)
	var matches []string
	for _, idx := range re.FindAllStringIndex(content, -1) {
		matches = append(matches, snippetAt(content, idx[0], idx[1], 100))
	}
	return uniqueStrings(matches)
}

func snippetAt(content string, start, end, limit int) string {
	if start < 0 {
		start = 0
	}
	if end > len(content) {
		end = len(content)
	}
	left := start - limit/2
	if left < 0 {
		left = 0
	}
	right := left + limit
	if right > len(content) {
		right = len(content)
	}
	return truncate(strings.TrimSpace(content[left:right]), limit)
}
