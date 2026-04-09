package review

import (
	"fmt"
	"strings"

	"github.com/antlr4-go/antlr/v4"
	"github.com/bytebase/parser/googlesql"
	"github.com/bytebase/parser/mariadb"
	"github.com/bytebase/parser/mysql"
	"github.com/bytebase/parser/plsql"
	"github.com/bytebase/parser/postgresql"
	"github.com/bytebase/parser/redshift"
	"github.com/bytebase/parser/snowflake"
	"github.com/bytebase/parser/tidb"
	"github.com/bytebase/parser/trino"
	"github.com/bytebase/parser/tsql"
)

var sqlPatternRuleSpecs = map[string]patternRuleSpec{
	"quality_sql_parseable": {
		RuleID:      "quality_sql_parseable",
		ReviewType:  "code_quality",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "SQL parse failure",
		PassSummary: "SQL parsed successfully.",
		Analyzer:    "sql-parse:v1",
		Confidence:  "high",
	},
	"performance_sql_select_star": {
		RuleID:      "performance_sql_select_star",
		ReviewType:  "performance",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "SQL SELECT *",
		PassSummary: "No SQL SELECT * projections detected.",
		Analyzer:    "sql-select-star:v1",
		Confidence:  "medium",
	},
	"reliability_sql_mutation_without_where": {
		RuleID:      "reliability_sql_mutation_without_where",
		ReviewType:  "reliability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "SQL mutation without WHERE",
		PassSummary: "No obvious destructive SQL mutations without WHERE detected.",
		Analyzer:    "sql-mutation-where:v1",
		Confidence:  "high",
	},
	"reliability_sql_ddl_without_guards": {
		RuleID:      "reliability_sql_ddl_without_guards",
		ReviewType:  "reliability",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "SQL DDL without IF EXISTS guard",
		PassSummary: "No obvious guardless DROP/CREATE DDL patterns detected.",
		Analyzer:    "sql-ddl-guards:v1",
		Confidence:  "medium",
	},
	"qa_sql_change_testing": {
		RuleID:      "qa_sql_change_testing",
		ReviewType:  "qa",
		Scope:       ScopeFile,
		CacheGroup:  "pattern",
		Kind:        "pattern_scan",
		Title:       "SQL/CQL change test obligation",
		PassSummary: "No SQL/CQL change test obligation detected.",
		Analyzer:    "sql-change-testing:v1",
		Confidence:  "medium",
	},
}

type parseErrorListener struct {
	errors []string
}

func (l *parseErrorListener) SyntaxError(recognizer antlr.Recognizer, offendingSymbol interface{}, line, column int, msg string, e antlr.RecognitionException) {
	l.errors = append(l.errors, fmt.Sprintf("line %d:%d %s", line, column, msg))
}
func (l *parseErrorListener) ReportAmbiguity(recognizer antlr.Parser, dfa *antlr.DFA, startIndex, stopIndex int, exact bool, ambigAlts *antlr.BitSet, configs *antlr.ATNConfigSet) {
}
func (l *parseErrorListener) ReportAttemptingFullContext(recognizer antlr.Parser, dfa *antlr.DFA, startIndex, stopIndex int, conflictingAlts *antlr.BitSet, configs *antlr.ATNConfigSet) {
}
func (l *parseErrorListener) ReportContextSensitivity(recognizer antlr.Parser, dfa *antlr.DFA, startIndex, stopIndex, prediction int, configs *antlr.ATNConfigSet) {
}

func parseSQLDialect(dialect SQLDialect, content string) error {
	input := antlr.NewInputStream(content)
	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}

	switch dialect {
	case SQLDialectPostgreSQL:
		lexer := postgresql.NewPostgreSQLLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := postgresql.NewPostgreSQLParser(stream)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Root()
	case SQLDialectMySQL:
		dataString := strings.TrimRight(content, " \t\r\n;") + "\n;"
		input = antlr.NewInputStream(dataString)
		lexer := mysql.NewMySQLLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := mysql.NewMySQLParser(stream)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Script()
	case SQLDialectTiDB:
		for _, stmt := range splitSQLStatements(content) {
			input = antlr.NewInputStream(strings.TrimSpace(stmt))
			lexer := tidb.NewTiDBLexer(input)
			stream := antlr.NewCommonTokenStream(lexer, 0)
			p := tidb.NewTiDBParser(stream)
			lexer.RemoveErrorListeners()
			lexer.AddErrorListener(lexerErrors)
			p.RemoveErrorListeners()
			p.AddErrorListener(parserErrors)
			p.BuildParseTrees = true
			switch detectStatementKind(stmt) {
			case "create_table":
				p.CreateStatement()
			case "update":
				p.UpdateStatement()
			case "select":
				p.SelectStatement()
			default:
				p.Query()
			}
			if len(lexerErrors.errors) > 0 {
				return fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
			}
			if len(parserErrors.errors) > 0 {
				return fmt.Errorf("parser error: %s", parserErrors.errors[0])
			}
		}
		return nil
	case SQLDialectPLSQL:
		lexer := plsql.NewPlSqlLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := plsql.NewPlSqlParser(stream)
		p.SetVersion12(true)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Sql_script()
	case SQLDialectSnowflake:
		lexer := snowflake.NewSnowflakeLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := snowflake.NewSnowflakeParser(stream)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Snowflake_file()
	case SQLDialectTrino:
		lexer := trino.NewTrinoLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := trino.NewTrinoParser(stream)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Parse()
	case SQLDialectTSQL:
		lexer := tsql.NewTSqlLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := tsql.NewTSqlParser(stream)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Tsql_file()
	case SQLDialectGoogleSQL:
		lexer := googlesql.NewGoogleSQLLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := googlesql.NewGoogleSQLParser(stream)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Root()
	case SQLDialectRedshift:
		lexer := redshift.NewRedshiftLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := redshift.NewRedshiftParser(stream)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Root()
	case SQLDialectMariaDB:
		lexer := mariadb.NewMariaDBLexer(input)
		stream := antlr.NewCommonTokenStream(lexer, 0)
		p := mariadb.NewMariaDBParser(stream)
		lexer.RemoveErrorListeners()
		lexer.AddErrorListener(lexerErrors)
		p.RemoveErrorListeners()
		p.AddErrorListener(parserErrors)
		p.BuildParseTrees = true
		p.Root()
	default:
		return nil
	}

	if len(lexerErrors.errors) > 0 {
		return fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}
	return nil
}

func sqlSelectStarMatches(content string) []string {
	var matches []string
	for _, stmt := range splitSQLStatements(content) {
		if detectStatementKind(stmt) != "select" {
			continue
		}
		upper := strings.ToUpper(stmt)
		start := strings.Index(upper, "SELECT ")
		end := strings.Index(upper, " FROM ")
		if start < 0 || end <= start+len("SELECT ") {
			continue
		}
		segment := strings.TrimSpace(stmt[start+len("SELECT ") : end])
		if segment == "*" {
			matches = append(matches, truncate(strings.TrimSpace(stmt), 100))
		}
	}
	return uniqueStrings(matches)
}

func sqlMutationWithoutWhereMatches(content string) []string {
	var matches []string
	for _, stmt := range splitSQLStatements(content) {
		kind := detectStatementKind(stmt)
		if kind != "delete" && kind != "update" {
			continue
		}
		if hasWhereClause(stmt) {
			continue
		}
		matches = append(matches, truncate(strings.TrimSpace(stmt), 140))
	}
	return uniqueStrings(matches)
}

func sqlDDLWithoutGuardsMatches(content string) []string {
	var matches []string
	for _, stmt := range splitSQLStatements(content) {
		upper := strings.ToUpper(strings.TrimSpace(stmt))
		switch {
		case strings.HasPrefix(upper, "DROP TABLE "), strings.HasPrefix(upper, "DROP INDEX "), strings.HasPrefix(upper, "DROP VIEW "):
			if strings.Contains(upper, " IF EXISTS ") {
				continue
			}
			matches = append(matches, truncate(strings.TrimSpace(stmt), 120))
		case strings.HasPrefix(upper, "CREATE TABLE "), strings.HasPrefix(upper, "CREATE VIEW "):
			if strings.Contains(upper, " IF NOT EXISTS ") || strings.Contains(upper, " OR REPLACE ") {
				continue
			}
			matches = append(matches, truncate(strings.TrimSpace(stmt), 120))
		}
	}
	return uniqueStrings(matches)
}

func sqlChangeTestingMatches(summary SQLSummary) []string {
	if !summary.HasDDL && !summary.HasDML {
		return nil
	}
	detail := "SQL/CQL file changes "
	switch {
	case summary.HasDDL && summary.HasDML:
		detail += "schema and data behavior"
	case summary.HasDDL:
		detail += "schema behavior"
	case summary.HasDML:
		detail += "data behavior"
	}
	if len(summary.Objects) > 0 {
		detail += " for " + strings.Join(summary.Objects, ", ")
	}
	detail += "; ensure migration/integration verification accompanies it"
	return []string{detail}
}
