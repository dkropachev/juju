package review

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/antlr4-go/antlr/v4"
	bytebasecql "github.com/bytebase/parser/cql"
	bytebasegooglesql "github.com/bytebase/parser/googlesql"
	bytebasemariadb "github.com/bytebase/parser/mariadb"
	bytebasemysql "github.com/bytebase/parser/mysql"
	bytebasepg "github.com/bytebase/parser/postgresql"
	bytebaseredshift "github.com/bytebase/parser/redshift"
	bytebasesnowflake "github.com/bytebase/parser/snowflake"
	bytebasetidb "github.com/bytebase/parser/tidb"
	bytebasetrino "github.com/bytebase/parser/trino"
	bytebasetsql "github.com/bytebase/parser/tsql"
)

func extractSQLSummary(dialect SQLDialect, content string) SQLSummary {
	if dialect == SQLDialectCQL {
		if summary, err := parseCQLSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectPostgreSQL {
		if summary, err := parsePostgreSQLSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectMySQL {
		if summary, err := parseMySQLSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectTiDB {
		if summary, err := parseTiDBSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectMariaDB {
		if summary, err := parseMariaDBSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectSnowflake {
		if summary, err := parseSnowflakeSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectTrino {
		if summary, err := parseTrinoSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectTSQL {
		if summary, err := parseTSQLSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectGoogleSQL {
		if summary, err := parseGoogleSQLSummary(content); err == nil {
			return summary
		}
	}
	if dialect == SQLDialectRedshift {
		if summary, err := parseRedshiftSummary(content); err == nil {
			return summary
		}
	}
	return extractStructuredSQLSummary(dialect, content)
}

func extractStructuredSQLSummary(dialect SQLDialect, content string) SQLSummary {
	summary := SQLSummary{Dialect: string(dialect)}
	statements := splitSQLStatements(content)
	for _, stmt := range statements {
		kind := detectStatementKind(stmt)
		if kind == "" {
			continue
		}
		summary.StatementKinds = append(summary.StatementKinds, kind)
		if isDDLKind(kind) {
			summary.HasDDL = true
		}
		if isDMLKind(kind) {
			summary.HasDML = true
		}
		if !isReadOnlyKind(kind) {
			summary.ReadOnly = false
		}
		if obj := detectTargetObject(stmt, kind); obj != "" {
			summary.Objects = append(summary.Objects, obj)
		}
		summary.SelectedColumns = append(summary.SelectedColumns, extractSelectedColumns(stmt, kind)...)
		summary.MutatedColumns = append(summary.MutatedColumns, extractMutatedColumns(stmt, kind)...)
		summary.PredicateColumns = append(summary.PredicateColumns, extractPredicateColumns(stmt)...)
		if hasWhereClause(stmt) {
			summary.HasWhere = true
		}
	}
	summary.SelectedColumns = uniqueStrings(summary.SelectedColumns)
	summary.MutatedColumns = uniqueStrings(summary.MutatedColumns)
	summary.PredicateColumns = uniqueStrings(summary.PredicateColumns)
	summary.StatementKinds = uniqueStrings(summary.StatementKinds)
	summary.Objects = uniqueStrings(summary.Objects)
	summary.UsesCTE = detectCTEUsage(content)
	summary.UsesWindowFunctions = detectWindowUsage(content)
	summary.JoinCount = countJoinUsage(content)
	summary.HasAllowFiltering = strings.Contains(strings.ToUpper(content), "ALLOW FILTERING")
	if dialect == SQLDialectCQL {
		summary.CQLPartitionKeys, summary.CQLClusteringKeys = extractCQLKeys(content)
	}
	if len(summary.StatementKinds) > 0 {
		readOnly := true
		for _, kind := range summary.StatementKinds {
			if !isReadOnlyKind(kind) {
				readOnly = false
				break
			}
		}
		summary.ReadOnly = readOnly
	}
	return summary
}

type cqlSummaryListener struct {
	bytebasecql.BaseCqlParserListener
	summary SQLSummary
}

func parseCQLSummary(content string) (SQLSummary, error) {
	input := antlr.NewInputStream(content)
	lexer := bytebasecql.NewCqlLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasecql.NewCqlParser(stream)

	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true

	tree := p.Root()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}

	listener := &cqlSummaryListener{summary: SQLSummary{Dialect: string(SQLDialectCQL)}}
	antlr.ParseTreeWalkerDefault.Walk(listener, tree)
	listener.summary.StatementKinds = uniqueStrings(listener.summary.StatementKinds)
	listener.summary.Objects = uniqueStrings(listener.summary.Objects)
	listener.summary.SelectedColumns = uniqueStrings(listener.summary.SelectedColumns)
	listener.summary.MutatedColumns = uniqueStrings(listener.summary.MutatedColumns)
	listener.summary.PredicateColumns = uniqueStrings(listener.summary.PredicateColumns)
	listener.summary.CQLPartitionKeys = uniqueStrings(listener.summary.CQLPartitionKeys)
	listener.summary.CQLClusteringKeys = uniqueStrings(listener.summary.CQLClusteringKeys)
	if len(listener.summary.StatementKinds) > 0 {
		readOnly := true
		for _, kind := range listener.summary.StatementKinds {
			if !isReadOnlyKind(kind) {
				readOnly = false
				break
			}
		}
		listener.summary.ReadOnly = readOnly
	}
	return listener.summary, nil
}

func (l *cqlSummaryListener) ExitSelect_(ctx *bytebasecql.Select_Context) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "select")
	l.summary.HasDML = true
	if from := ctx.FromSpec(); from != nil && from.FromSpecElement() != nil {
		l.summary.Objects = append(l.summary.Objects, cleanCQLName(from.FromSpecElement().GetText()))
	}
	if elems := ctx.SelectElements(); elems != nil {
		if elems.STAR() != nil {
			l.summary.SelectedColumns = append(l.summary.SelectedColumns, "*")
		}
		for _, el := range elems.AllSelectElement() {
			if el.STAR() != nil {
				l.summary.SelectedColumns = append(l.summary.SelectedColumns, "*")
				continue
			}
			if fn := el.FunctionCall(); fn != nil {
				l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanCQLName(fn.GetText()))
				continue
			}
			names := el.AllOBJECT_NAME()
			if len(names) > 0 {
				l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanCQLName(names[len(names)-1].GetText()))
			}
		}
	}
	if ctx.AllowFilteringSpec() != nil {
		l.summary.HasAllowFiltering = true
	}
	if where := ctx.WhereSpec(); where != nil {
		l.summary.HasWhere = true
		l.summary.PredicateColumns = append(l.summary.PredicateColumns, cqlPredicateColumns(where.RelationElements())...)
	}
}

func (l *cqlSummaryListener) ExitInsert(ctx *bytebasecql.InsertContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "insert")
	l.summary.HasDML = true
	l.summary.Objects = append(l.summary.Objects, cqlQualifiedName(ctx.Keyspace(), ctx.Table()))
	if spec := ctx.InsertColumnSpec(); spec != nil && spec.ColumnList() != nil {
		for _, col := range spec.ColumnList().AllColumn() {
			l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanCQLName(col.GetText()))
		}
	}
}

func (l *cqlSummaryListener) ExitUpdate(ctx *bytebasecql.UpdateContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "update")
	l.summary.HasDML = true
	l.summary.Objects = append(l.summary.Objects, cqlQualifiedName(ctx.Keyspace(), ctx.Table()))
	if assignments := ctx.Assignments(); assignments != nil {
		for _, item := range assignments.AllAssignmentElement() {
			names := item.AllOBJECT_NAME()
			if len(names) > 0 {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanCQLName(names[0].GetText()))
			}
		}
	}
	if where := ctx.WhereSpec(); where != nil {
		l.summary.HasWhere = true
		l.summary.PredicateColumns = append(l.summary.PredicateColumns, cqlPredicateColumns(where.RelationElements())...)
	}
}

func (l *cqlSummaryListener) ExitDelete_(ctx *bytebasecql.Delete_Context) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "delete")
	l.summary.HasDML = true
	if from := ctx.FromSpec(); from != nil && from.FromSpecElement() != nil {
		l.summary.Objects = append(l.summary.Objects, cleanCQLName(from.FromSpecElement().GetText()))
	}
	if cols := ctx.DeleteColumnList(); cols != nil {
		for _, item := range cols.AllDeleteColumnItem() {
			l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanCQLName(item.GetText()))
		}
	}
	if where := ctx.WhereSpec(); where != nil {
		l.summary.HasWhere = true
		l.summary.PredicateColumns = append(l.summary.PredicateColumns, cqlPredicateColumns(where.RelationElements())...)
	}
}

func (l *cqlSummaryListener) ExitCreateTable(ctx *bytebasecql.CreateTableContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "create_table")
	l.summary.HasDDL = true
	l.summary.Objects = append(l.summary.Objects, cqlQualifiedName(ctx.Keyspace(), ctx.Table()))
	if defs := ctx.ColumnDefinitionList(); defs != nil {
		for _, def := range defs.AllColumnDefinition() {
			if col := def.Column(); col != nil {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanCQLName(col.GetText()))
			}
		}
		if pk := defs.PrimaryKeyElement(); pk != nil && pk.PrimaryKeyDefinition() != nil {
			if single := pk.PrimaryKeyDefinition().SinglePrimaryKey(); single != nil {
				l.summary.CQLPartitionKeys = append(l.summary.CQLPartitionKeys, cleanCQLName(single.GetText()))
			}
			if compound := pk.PrimaryKeyDefinition().CompoundKey(); compound != nil {
				if partition := compound.PartitionKey(); partition != nil && partition.Column() != nil {
					l.summary.CQLPartitionKeys = append(l.summary.CQLPartitionKeys, cleanCQLName(partition.Column().GetText()))
				}
				if clustering := compound.ClusteringKeyList(); clustering != nil {
					for _, key := range clustering.AllClusteringKey() {
						if col := key.Column(); col != nil {
							l.summary.CQLClusteringKeys = append(l.summary.CQLClusteringKeys, cleanCQLName(col.GetText()))
						}
					}
				}
			}
			if composite := pk.PrimaryKeyDefinition().CompositeKey(); composite != nil {
				if partitions := composite.PartitionKeyList(); partitions != nil {
					for _, key := range partitions.AllPartitionKey() {
						if col := key.Column(); col != nil {
							l.summary.CQLPartitionKeys = append(l.summary.CQLPartitionKeys, cleanCQLName(col.GetText()))
						}
					}
				}
				if clustering := composite.ClusteringKeyList(); clustering != nil {
					for _, key := range clustering.AllClusteringKey() {
						if col := key.Column(); col != nil {
							l.summary.CQLClusteringKeys = append(l.summary.CQLClusteringKeys, cleanCQLName(col.GetText()))
						}
					}
				}
			}
		}
	}
}

func (l *cqlSummaryListener) ExitAlterTable(ctx *bytebasecql.AlterTableContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "alter_table")
	l.summary.HasDDL = true
	l.summary.Objects = append(l.summary.Objects, cqlQualifiedName(ctx.Keyspace(), ctx.Table()))
}

func (l *cqlSummaryListener) ExitDropTable(ctx *bytebasecql.DropTableContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "drop_table")
	l.summary.HasDDL = true
	l.summary.Objects = append(l.summary.Objects, cqlQualifiedName(ctx.Keyspace(), ctx.Table()))
}

func (l *cqlSummaryListener) ExitCreateKeyspace(ctx *bytebasecql.CreateKeyspaceContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "create_keyspace")
	l.summary.HasDDL = true
	if ks := ctx.Keyspace(); ks != nil {
		l.summary.Objects = append(l.summary.Objects, cleanCQLName(ks.GetText()))
	}
}

func (l *cqlSummaryListener) ExitAlterKeyspace(ctx *bytebasecql.AlterKeyspaceContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "alter_keyspace")
	l.summary.HasDDL = true
	if ks := ctx.Keyspace(); ks != nil {
		l.summary.Objects = append(l.summary.Objects, cleanCQLName(ks.GetText()))
	}
}

func (l *cqlSummaryListener) ExitDropKeyspace(ctx *bytebasecql.DropKeyspaceContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "drop_keyspace")
	l.summary.HasDDL = true
	if ks := ctx.Keyspace(); ks != nil {
		l.summary.Objects = append(l.summary.Objects, cleanCQLName(ks.GetText()))
	}
}

func (l *cqlSummaryListener) ExitBeginBatch(ctx *bytebasecql.BeginBatchContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "batch")
	l.summary.HasDML = true
}

func cleanCQLName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Trim(name, "\"`")
	return name
}

func cqlQualifiedName(keyspace bytebasecql.IKeyspaceContext, table bytebasecql.ITableContext) string {
	var parts []string
	if keyspace != nil {
		parts = append(parts, cleanCQLName(keyspace.GetText()))
	}
	if table != nil {
		parts = append(parts, cleanCQLName(table.GetText()))
	}
	return strings.Join(parts, ".")
}

func cqlPredicateColumns(rel bytebasecql.IRelationElementsContext) []string {
	if rel == nil {
		return nil
	}
	var out []string
	for _, elem := range rel.AllRelationElement() {
		names := elem.AllOBJECT_NAME()
		if len(names) == 0 {
			continue
		}
		out = append(out, cleanCQLName(names[0].GetText()))
	}
	return uniqueStrings(out)
}

type postgresSummaryListener struct {
	bytebasepg.BasePostgreSQLParserListener
	summary SQLSummary
}

func parsePostgreSQLSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectPostgreSQL, content)
	base.UsesCTE = false
	base.UsesWindowFunctions = false
	base.JoinCount = 0
	input := antlr.NewInputStream(content)
	lexer := bytebasepg.NewPostgreSQLLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasepg.NewPostgreSQLParser(stream)

	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true

	tree := p.Root()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}

	listener := &postgresSummaryListener{summary: base}
	antlr.ParseTreeWalkerDefault.Walk(listener, tree)
	listener.summary.StatementKinds = uniqueStrings(listener.summary.StatementKinds)
	listener.summary.Objects = uniqueStrings(listener.summary.Objects)
	listener.summary.PredicateColumns = uniqueStrings(listener.summary.PredicateColumns)
	if len(listener.summary.StatementKinds) > 0 {
		readOnly := true
		for _, kind := range listener.summary.StatementKinds {
			if !isReadOnlyKind(kind) {
				readOnly = false
				break
			}
		}
		listener.summary.ReadOnly = readOnly
	}
	return listener.summary, nil
}

func (l *postgresSummaryListener) ExitWith_clause(ctx *bytebasepg.With_clauseContext) {
	l.summary.UsesCTE = true
}

func (l *postgresSummaryListener) ExitOver_clause(ctx *bytebasepg.Over_clauseContext) {
	l.summary.UsesWindowFunctions = true
}

func (l *postgresSummaryListener) ExitJoined_table(ctx *bytebasepg.Joined_tableContext) {
	l.summary.JoinCount++
}

func (l *postgresSummaryListener) ExitRelation_expr(ctx *bytebasepg.Relation_exprContext) {
	if q := ctx.Qualified_name(); q != nil {
		l.summary.Objects = append(l.summary.Objects, cleanPGName(q.GetText()))
	}
}

func (l *postgresSummaryListener) ExitSelectstmt(ctx *bytebasepg.SelectstmtContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "select")
	l.summary.HasDML = true
}

func (l *postgresSummaryListener) ExitTarget_columnref(ctx *bytebasepg.Target_columnrefContext) {
	if ref := ctx.Columnref(); ref != nil {
		l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanPGName(ref.GetText()))
	}
}

func (l *postgresSummaryListener) ExitTarget_star(ctx *bytebasepg.Target_starContext) {
	l.summary.SelectedColumns = append(l.summary.SelectedColumns, "*")
}

func (l *postgresSummaryListener) ExitTarget_label(ctx *bytebasepg.Target_labelContext) {
	if alias := ctx.Target_alias(); alias != nil {
		l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanPGName(alias.GetText()))
		return
	}
	if expr := ctx.A_expr(); expr != nil {
		l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanPGName(expr.GetText()))
	}
}

func (l *postgresSummaryListener) ExitInsertstmt(ctx *bytebasepg.InsertstmtContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "insert")
	l.summary.HasDML = true
	if target := ctx.Insert_target(); target != nil && target.Qualified_name() != nil {
		l.summary.Objects = append(l.summary.Objects, cleanPGName(target.Qualified_name().GetText()))
	}
	if rest := ctx.Insert_rest(); rest != nil {
		if cols := rest.Insert_column_list(); cols != nil {
			for _, item := range cols.AllInsert_column_item() {
				if col := item.Colid(); col != nil {
					l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanPGName(col.GetText()))
				}
			}
		}
	}
	if returning := ctx.Returning_clause(); returning != nil && returning.Target_list() != nil {
		for _, item := range returning.Target_list().AllTarget_el() {
			l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanPGName(item.GetText()))
		}
	}
}

func (l *postgresSummaryListener) ExitUpdatestmt(ctx *bytebasepg.UpdatestmtContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "update")
	l.summary.HasDML = true
	if rel := ctx.Relation_expr_opt_alias(); rel != nil && rel.Relation_expr() != nil {
		l.summary.Objects = append(l.summary.Objects, cleanPGName(rel.Relation_expr().GetText()))
	}
	if clauses := ctx.Set_clause_list(); clauses != nil {
		for _, clause := range clauses.AllSet_clause() {
			if target := clause.Set_target(); target != nil && target.Colid() != nil {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanPGName(target.Colid().GetText()))
			}
		}
	}
	if returning := ctx.Returning_clause(); returning != nil && returning.Target_list() != nil {
		for _, item := range returning.Target_list().AllTarget_el() {
			l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanPGName(item.GetText()))
		}
	}
}

func (l *postgresSummaryListener) ExitDeletestmt(ctx *bytebasepg.DeletestmtContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "delete")
	l.summary.HasDML = true
	if rel := ctx.Relation_expr_opt_alias(); rel != nil && rel.Relation_expr() != nil {
		l.summary.Objects = append(l.summary.Objects, cleanPGName(rel.Relation_expr().GetText()))
	}
	if returning := ctx.Returning_clause(); returning != nil && returning.Target_list() != nil {
		for _, item := range returning.Target_list().AllTarget_el() {
			l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanPGName(item.GetText()))
		}
	}
}

func (l *postgresSummaryListener) ExitWhere_or_current_clause(ctx *bytebasepg.Where_or_current_clauseContext) {
	if ctx.WHERE() != nil && ctx.A_expr() != nil {
		l.summary.HasWhere = true
		l.summary.PredicateColumns = append(l.summary.PredicateColumns, extractPredicateColumns("WHERE "+ctx.A_expr().GetText())...)
	}
}

func (l *postgresSummaryListener) ExitCreatestmt(ctx *bytebasepg.CreatestmtContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "create_table")
	l.summary.HasDDL = true
	if names := ctx.AllQualified_name(); len(names) > 0 {
		l.summary.Objects = append(l.summary.Objects, cleanPGName(names[0].GetText()))
	}
}

func (l *postgresSummaryListener) ExitColumnDef(ctx *bytebasepg.ColumnDefContext) {
	if col := ctx.Colid(); col != nil {
		l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanPGName(col.GetText()))
	}
}

func (l *postgresSummaryListener) ExitAltertablestmt(ctx *bytebasepg.AltertablestmtContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "alter_table")
	l.summary.HasDDL = true
	if rel := ctx.Relation_expr(); rel != nil {
		l.summary.Objects = append(l.summary.Objects, cleanPGName(rel.GetText()))
	}
}

func (l *postgresSummaryListener) ExitDropstmt(ctx *bytebasepg.DropstmtContext) {
	l.summary.HasDDL = true
	kind := "drop_object"
	if typ := ctx.Object_type_any_name(); typ != nil {
		text := strings.ToUpper(typ.GetText())
		switch {
		case strings.Contains(text, "TABLE"):
			kind = "drop_table"
		case strings.Contains(text, "VIEW"):
			kind = "drop_view"
		case strings.Contains(text, "INDEX"):
			kind = "drop_index"
		}
	}
	l.summary.StatementKinds = append(l.summary.StatementKinds, kind)
	if list := ctx.Any_name_list(); list != nil {
		for _, name := range list.AllAny_name() {
			l.summary.Objects = append(l.summary.Objects, cleanPGName(name.GetText()))
		}
	}
}

func cleanPGName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Trim(name, "\"`")
	if idx := strings.IndexAny(name, " (,"); idx >= 0 {
		name = name[:idx]
	}
	return name
}

type mysqlSummaryListener struct {
	bytebasemysql.BaseMySQLParserListener
	summary    SQLSummary
	whereDepth int
}

func parseMySQLSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectMySQL, content)
	base.SelectedColumns = nil
	base.MutatedColumns = nil
	base.PredicateColumns = nil
	base.HasWhere = false

	dataString := strings.TrimRight(content, " \t\r\n;") + "\n;"
	input := antlr.NewInputStream(dataString)
	lexer := bytebasemysql.NewMySQLLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasemysql.NewMySQLParser(stream)

	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true

	tree := p.Script()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}

	listener := &mysqlSummaryListener{summary: base}
	antlr.ParseTreeWalkerDefault.Walk(listener, tree)
	listener.summary.StatementKinds = uniqueStrings(listener.summary.StatementKinds)
	listener.summary.Objects = uniqueStrings(listener.summary.Objects)
	listener.summary.SelectedColumns = uniqueStrings(listener.summary.SelectedColumns)
	listener.summary.MutatedColumns = uniqueStrings(listener.summary.MutatedColumns)
	listener.summary.PredicateColumns = uniqueStrings(listener.summary.PredicateColumns)
	if len(listener.summary.StatementKinds) > 0 {
		readOnly := true
		for _, kind := range listener.summary.StatementKinds {
			if !isReadOnlyKind(kind) {
				readOnly = false
				break
			}
		}
		listener.summary.ReadOnly = readOnly
	}
	return listener.summary, nil
}

func (l *mysqlSummaryListener) ExitCreateTable(ctx *bytebasemysql.CreateTableContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "create_table")
	l.summary.HasDDL = true
	if name := ctx.TableName(); name != nil {
		l.summary.Objects = append(l.summary.Objects, cleanMySQLName(name.GetText()))
	}
	if elements := ctx.TableElementList(); elements != nil {
		for _, el := range elements.AllTableElement() {
			if def := el.ColumnDefinition(); def != nil && def.ColumnName() != nil {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanMySQLName(def.ColumnName().GetText()))
			}
		}
	}
}

func (l *mysqlSummaryListener) ExitColumnDefinition(ctx *bytebasemysql.ColumnDefinitionContext) {
	if col := ctx.ColumnName(); col != nil {
		l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanMySQLName(col.GetText()))
	}
}

func (l *mysqlSummaryListener) ExitInsertStatement(ctx *bytebasemysql.InsertStatementContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "insert")
	l.summary.HasDML = true
	if table := ctx.TableRef(); table != nil {
		l.summary.Objects = append(l.summary.Objects, cleanMySQLName(table.GetText()))
	}
	if ctor := ctx.InsertFromConstructor(); ctor != nil {
		if fields := ctor.Fields(); fields != nil {
			for _, field := range fields.AllInsertIdentifier() {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanMySQLName(field.GetText()))
			}
		}
	}
	if updates := ctx.UpdateList(); updates != nil {
		for _, elem := range updates.AllUpdateElement() {
			if col := elem.ColumnRef(); col != nil {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanMySQLName(col.GetText()))
			}
		}
	}
}

func (l *mysqlSummaryListener) ExitDeleteStatement(ctx *bytebasemysql.DeleteStatementContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "delete")
	l.summary.HasDML = true
	if table := ctx.TableRef(); table != nil {
		l.summary.Objects = append(l.summary.Objects, cleanMySQLName(table.GetText()))
	}
}

func (l *mysqlSummaryListener) ExitUpdateStatement(ctx *bytebasemysql.UpdateStatementContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "update")
	l.summary.HasDML = true
	if refs := ctx.TableReferenceList(); refs != nil {
		l.summary.Objects = append(l.summary.Objects, cleanMySQLName(refs.GetText()))
	}
	if updates := ctx.UpdateList(); updates != nil {
		for _, elem := range updates.AllUpdateElement() {
			if col := elem.ColumnRef(); col != nil {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanMySQLName(col.GetText()))
			}
		}
	}
}

func (l *mysqlSummaryListener) ExitQuerySpecification(ctx *bytebasemysql.QuerySpecificationContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "select")
	l.summary.HasDML = true
	if items := ctx.SelectItemList(); items != nil {
		for _, item := range items.AllSelectItem() {
			if alias := item.SelectAlias(); alias != nil {
				l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanMySQLName(alias.GetText()))
				continue
			}
			if wild := item.TableWild(); wild != nil {
				l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanMySQLName(wild.GetText()))
				continue
			}
			if expr := item.Expr(); expr != nil {
				l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanMySQLName(expr.GetText()))
			}
		}
	}
}

func (l *mysqlSummaryListener) ExitWhereClause(ctx *bytebasemysql.WhereClauseContext) {
	l.summary.HasWhere = true
	if expr := ctx.Expr(); expr != nil {
		l.summary.PredicateColumns = append(l.summary.PredicateColumns, extractPredicateColumns("WHERE "+expr.GetText())...)
	}
	if l.whereDepth > 0 {
		l.whereDepth--
	}
}

func (l *mysqlSummaryListener) EnterWhereClause(ctx *bytebasemysql.WhereClauseContext) {
	l.whereDepth++
}

func (l *mysqlSummaryListener) ExitColumnRef(ctx *bytebasemysql.ColumnRefContext) {
	if l.whereDepth > 0 {
		l.summary.PredicateColumns = append(l.summary.PredicateColumns, cleanMySQLName(ctx.GetText()))
	}
}

func cleanMySQLName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Trim(name, "`\"")
	if idx := strings.IndexAny(name, " (,"); idx >= 0 {
		name = name[:idx]
	}
	return name
}

type tidbSummaryListener struct {
	bytebasetidb.BaseTiDBParserListener
	summary    SQLSummary
	whereDepth int
}

func parseTiDBSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectTiDB, content)
	base.SelectedColumns = nil
	base.MutatedColumns = nil
	base.PredicateColumns = nil
	base.HasWhere = false

	listener := &tidbSummaryListener{summary: base}
	for _, stmt := range splitSQLStatements(content) {
		tree, err := parseTiDBStatementTree(stmt)
		if err != nil {
			return SQLSummary{}, err
		}
		antlr.ParseTreeWalkerDefault.Walk(listener, tree)
	}
	listener.summary.StatementKinds = uniqueStrings(listener.summary.StatementKinds)
	listener.summary.Objects = uniqueStrings(listener.summary.Objects)
	listener.summary.SelectedColumns = uniqueStrings(listener.summary.SelectedColumns)
	listener.summary.MutatedColumns = uniqueStrings(listener.summary.MutatedColumns)
	listener.summary.PredicateColumns = uniqueStrings(listener.summary.PredicateColumns)
	if len(listener.summary.StatementKinds) > 0 {
		readOnly := true
		for _, kind := range listener.summary.StatementKinds {
			if !isReadOnlyKind(kind) {
				readOnly = false
				break
			}
		}
		listener.summary.ReadOnly = readOnly
	}
	return listener.summary, nil
}

func parseMariaDBSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectMariaDB, content)
	input := antlr.NewInputStream(content)
	lexer := bytebasemariadb.NewMariaDBLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasemariadb.NewMariaDBParser(stream)
	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true
	p.Root()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}
	return base, nil
}

func parseSnowflakeSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectSnowflake, content)
	input := antlr.NewInputStream(content)
	lexer := bytebasesnowflake.NewSnowflakeLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasesnowflake.NewSnowflakeParser(stream)
	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true
	p.Snowflake_file()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}
	return base, nil
}

func parseTrinoSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectTrino, content)
	input := antlr.NewInputStream(content)
	lexer := bytebasetrino.NewTrinoLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasetrino.NewTrinoParser(stream)
	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true
	p.Parse()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}
	return base, nil
}

func parseTSQLSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectTSQL, content)
	input := antlr.NewInputStream(content)
	lexer := bytebasetsql.NewTSqlLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasetsql.NewTSqlParser(stream)
	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true
	p.Tsql_file()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}
	return base, nil
}

func parseGoogleSQLSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectGoogleSQL, content)
	input := antlr.NewInputStream(content)
	lexer := bytebasegooglesql.NewGoogleSQLLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasegooglesql.NewGoogleSQLParser(stream)
	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true
	p.Root()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}
	return base, nil
}

func parseRedshiftSummary(content string) (SQLSummary, error) {
	base := extractStructuredSQLSummary(SQLDialectRedshift, content)
	input := antlr.NewInputStream(content)
	lexer := bytebaseredshift.NewRedshiftLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebaseredshift.NewRedshiftParser(stream)
	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true
	p.Root()
	if len(lexerErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return SQLSummary{}, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}
	return base, nil
}

func parseTiDBStatementTree(statement string) (antlr.Tree, error) {
	input := antlr.NewInputStream(strings.TrimSpace(statement))
	lexer := bytebasetidb.NewTiDBLexer(input)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	p := bytebasetidb.NewTiDBParser(stream)
	lexerErrors := &parseErrorListener{}
	parserErrors := &parseErrorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(lexerErrors)
	p.RemoveErrorListeners()
	p.AddErrorListener(parserErrors)
	p.BuildParseTrees = true

	var tree antlr.Tree
	switch detectStatementKind(statement) {
	case "create_table":
		tree = p.CreateStatement()
	case "update":
		tree = p.UpdateStatement()
	case "select":
		tree = p.SelectStatement()
	default:
		tree = p.Query()
	}
	if len(lexerErrors.errors) > 0 {
		return nil, fmt.Errorf("lexer error: %s", lexerErrors.errors[0])
	}
	if len(parserErrors.errors) > 0 {
		return nil, fmt.Errorf("parser error: %s", parserErrors.errors[0])
	}
	return tree, nil
}

func (l *tidbSummaryListener) ExitCreateTable(ctx *bytebasetidb.CreateTableContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "create_table")
	l.summary.HasDDL = true
	if name := ctx.TableName(); name != nil {
		l.summary.Objects = append(l.summary.Objects, cleanMySQLName(name.GetText()))
	}
	if elements := ctx.TableElementList(); elements != nil {
		for _, el := range elements.AllTableElement() {
			if def := el.ColumnDef(); def != nil && def.ColumnName() != nil {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanMySQLName(def.ColumnName().GetText()))
			}
		}
	}
}

func (l *tidbSummaryListener) ExitSelectStatement(ctx *bytebasetidb.SelectStatementContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "select")
	l.summary.HasDML = true
}

func (l *tidbSummaryListener) ExitQuerySpecification(ctx *bytebasetidb.QuerySpecificationContext) {
	if items := ctx.SelectItemList(); items != nil {
		for _, item := range items.AllSelectItem() {
			l.summary.SelectedColumns = append(l.summary.SelectedColumns, cleanMySQLName(item.GetText()))
		}
	}
	if from := ctx.FromClause(); from != nil && from.TableReferenceList() != nil {
		for _, ref := range from.TableReferenceList().AllTableReference() {
			l.summary.Objects = append(l.summary.Objects, cleanMySQLName(ref.GetText()))
		}
	}
}

func (l *tidbSummaryListener) ExitUpdateStatement(ctx *bytebasetidb.UpdateStatementContext) {
	l.summary.StatementKinds = append(l.summary.StatementKinds, "update")
	l.summary.HasDML = true
	if refs := ctx.TableReferenceList(); refs != nil {
		for _, ref := range refs.AllTableReference() {
			l.summary.Objects = append(l.summary.Objects, cleanMySQLName(ref.GetText()))
		}
	}
	if updates := ctx.UpdateList(); updates != nil {
		for _, elem := range updates.AllUpdateElement() {
			if col := elem.ColumnRef(); col != nil {
				l.summary.MutatedColumns = append(l.summary.MutatedColumns, cleanMySQLName(col.GetText()))
			}
		}
	}
}

func (l *tidbSummaryListener) EnterWhereClause(ctx *bytebasetidb.WhereClauseContext) {
	l.whereDepth++
}

func (l *tidbSummaryListener) ExitWhereClause(ctx *bytebasetidb.WhereClauseContext) {
	l.summary.HasWhere = true
	if l.whereDepth > 0 {
		l.whereDepth--
	}
}

func (l *tidbSummaryListener) ExitColumnRef(ctx *bytebasetidb.ColumnRefContext) {
	if l.whereDepth > 0 {
		l.summary.PredicateColumns = append(l.summary.PredicateColumns, cleanMySQLName(ctx.GetText()))
	}
}

func splitSQLStatements(content string) []string {
	parts := strings.Split(content, ";")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		out = append(out, part)
	}
	return out
}

func detectStatementKind(stmt string) string {
	upper := strings.ToUpper(strings.TrimSpace(stmt))
	if strings.HasPrefix(upper, "WITH ") {
		if idx := strings.Index(upper, " INSERT "); idx >= 0 {
			return "insert"
		}
		if idx := strings.Index(upper, " UPDATE "); idx >= 0 {
			return "update"
		}
		if idx := strings.Index(upper, " DELETE "); idx >= 0 {
			return "delete"
		}
		if idx := strings.Index(upper, " MERGE "); idx >= 0 {
			return "merge"
		}
		if idx := strings.Index(upper, " SELECT "); idx >= 0 {
			return "select"
		}
	}
	switch {
	case strings.HasPrefix(upper, "SELECT "):
		return "select"
	case strings.HasPrefix(upper, "INSERT "):
		return "insert"
	case strings.HasPrefix(upper, "UPDATE "):
		return "update"
	case strings.HasPrefix(upper, "DELETE "):
		return "delete"
	case strings.HasPrefix(upper, "MERGE "):
		return "merge"
	case strings.HasPrefix(upper, "CREATE TABLE"):
		return "create_table"
	case strings.HasPrefix(upper, "CREATE VIEW"):
		return "create_view"
	case strings.HasPrefix(upper, "CREATE INDEX"):
		return "create_index"
	case strings.HasPrefix(upper, "CREATE KEYSPACE"):
		return "create_keyspace"
	case strings.HasPrefix(upper, "ALTER TABLE"):
		return "alter_table"
	case strings.HasPrefix(upper, "ALTER VIEW"):
		return "alter_view"
	case strings.HasPrefix(upper, "ALTER KEYSPACE"):
		return "alter_keyspace"
	case strings.HasPrefix(upper, "DROP TABLE"):
		return "drop_table"
	case strings.HasPrefix(upper, "DROP VIEW"):
		return "drop_view"
	case strings.HasPrefix(upper, "DROP INDEX"):
		return "drop_index"
	case strings.HasPrefix(upper, "DROP KEYSPACE"):
		return "drop_keyspace"
	case strings.HasPrefix(upper, "BEGIN BATCH"):
		return "batch"
	default:
		return ""
	}
}

func detectTargetObject(stmt, kind string) string {
	upper := strings.ToUpper(stmt)
	markers := []string{}
	switch kind {
	case "select":
		markers = []string{" FROM "}
	case "insert", "merge":
		markers = []string{" INTO "}
	case "update":
		markers = []string{"UPDATE "}
	case "delete":
		markers = []string{" FROM "}
	case "create_table", "alter_table", "drop_table":
		markers = []string{" TABLE "}
	case "create_view", "alter_view", "drop_view":
		markers = []string{" VIEW "}
	case "create_index", "drop_index":
		markers = []string{" INDEX "}
	case "create_keyspace", "alter_keyspace", "drop_keyspace":
		markers = []string{" KEYSPACE "}
	}
	for _, marker := range markers {
		idx := strings.Index(upper, marker)
		if idx < 0 {
			continue
		}
		start := idx + len(marker)
		rest := strings.TrimSpace(stmt[start:])
		for _, prefix := range []string{"IF EXISTS ", "IF NOT EXISTS ", "ONLY "} {
			if strings.HasPrefix(strings.ToUpper(rest), prefix) {
				rest = strings.TrimSpace(rest[len(prefix):])
			}
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return ""
		}
		token := fields[0]
		if idx := strings.IndexAny(token, "(,"); idx >= 0 {
			token = token[:idx]
		}
		return strings.Trim(token, "\"`[],()")
	}
	return ""
}

func extractSelectedColumns(stmt, kind string) []string {
	if kind != "select" && kind != "insert" {
		return nil
	}
	upper := strings.ToUpper(stmt)
	start := strings.Index(upper, "SELECT ")
	end := strings.Index(upper, " FROM ")
	if start < 0 || end <= start+len("SELECT ") {
		return nil
	}
	segment := strings.TrimSpace(stmt[start+len("SELECT ") : end])
	if segment == "*" {
		return []string{"*"}
	}
	return splitColumnList(segment)
}

func extractMutatedColumns(stmt, kind string) []string {
	switch kind {
	case "insert":
		upper := strings.ToUpper(stmt)
		intoIdx := strings.Index(upper, " INTO ")
		if intoIdx < 0 {
			return nil
		}
		openIdx := strings.Index(stmt[intoIdx:], "(")
		closeIdx := strings.Index(stmt[intoIdx:], ")")
		if openIdx < 0 || closeIdx <= openIdx {
			return nil
		}
		segment := stmt[intoIdx+openIdx+1 : intoIdx+closeIdx]
		return splitColumnList(segment)
	case "update":
		upper := strings.ToUpper(stmt)
		setIdx := strings.Index(upper, " SET ")
		if setIdx < 0 {
			return nil
		}
		segment := stmt[setIdx+len(" SET "):]
		if whereIdx := strings.Index(strings.ToUpper(segment), " WHERE "); whereIdx >= 0 {
			segment = segment[:whereIdx]
		}
		parts := strings.Split(segment, ",")
		var out []string
		for _, part := range parts {
			if idx := strings.Index(part, "="); idx >= 0 {
				out = append(out, cleanColumnToken(part[:idx]))
			}
		}
		return uniqueStrings(out)
	default:
		return nil
	}
}

func splitColumnList(segment string) []string {
	parts := strings.Split(segment, ",")
	var out []string
	for _, part := range parts {
		col := cleanColumnToken(part)
		if col != "" {
			out = append(out, col)
		}
	}
	return uniqueStrings(out)
}

func cleanColumnToken(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	upper := strings.ToUpper(token)
	if idx := strings.Index(upper, " AS "); idx >= 0 {
		token = token[:idx]
	}
	fields := strings.Fields(token)
	if len(fields) > 0 {
		token = fields[0]
	}
	token = strings.Trim(token, "\"`[](),")
	if token == "" {
		return ""
	}
	return token
}

func hasWhereClause(stmt string) bool {
	return strings.Contains(strings.ToUpper(stmt), " WHERE ")
}

func extractPredicateColumns(stmt string) []string {
	upper := strings.ToUpper(stmt)
	idx := strings.Index(upper, " WHERE ")
	if idx < 0 {
		return nil
	}
	segment := stmt[idx+len(" WHERE "):]
	for _, marker := range []string{" RETURNING ", " ORDER BY ", " LIMIT ", " ALLOW FILTERING ", " GROUP BY "} {
		if end := strings.Index(strings.ToUpper(segment), marker); end >= 0 {
			segment = segment[:end]
		}
	}
	re := regexpMustCompile("(?i)(`[^`]+`|\"[^\"]+\"|\\[[^\\]]+\\]|[A-Za-z_][A-Za-z0-9_.]*)\\s*(=|<|>|<=|>=|IN\\b|LIKE\\b|ILIKE\\b|CONTAINS\\b)")
	var out []string
	for _, match := range re.FindAllStringSubmatch(segment, -1) {
		if len(match) > 1 {
			out = append(out, cleanColumnToken(match[1]))
		}
	}
	return uniqueStrings(out)
}

func detectCTEUsage(content string) bool {
	re := regexpMustCompile(`(?is)^\s*WITH\b`)
	return re.MatchString(content)
}

func detectWindowUsage(content string) bool {
	re := regexpMustCompile(`(?is)\bOVER\s*\(`)
	return re.MatchString(content)
}

func countJoinUsage(content string) int {
	re := regexpMustCompile(`(?is)\bJOIN\b`)
	return len(re.FindAllStringIndex(content, -1))
}

func extractCQLKeys(content string) ([]string, []string) {
	upper := strings.ToUpper(content)
	if !strings.Contains(upper, "PRIMARY KEY") {
		return nil, nil
	}
	re := regexpMustCompile(`(?is)\bPRIMARY\s+KEY\s*\(\(([^)]+)\)\s*(?:,\s*([^)]+))?\)`)
	if match := re.FindStringSubmatch(content); len(match) > 0 {
		pk := splitColumnList(match[1])
		var ck []string
		if len(match) > 2 {
			ck = splitColumnList(match[2])
		}
		return pk, ck
	}
	re = regexpMustCompile(`(?is)\bPRIMARY\s+KEY\s*\(([^)]+)\)`)
	if match := re.FindStringSubmatch(content); len(match) > 1 {
		cols := splitColumnList(match[1])
		if len(cols) > 0 {
			return []string{cols[0]}, cols[1:]
		}
	}
	return nil, nil
}

func isDDLKind(kind string) bool {
	return strings.HasPrefix(kind, "create_") || strings.HasPrefix(kind, "alter_") || strings.HasPrefix(kind, "drop_")
}

func isDMLKind(kind string) bool {
	switch kind {
	case "select", "insert", "update", "delete", "merge", "batch":
		return true
	default:
		return false
	}
}

func isReadOnlyKind(kind string) bool {
	return kind == "select"
}

func (r *Runtime) sqlSemanticsArtifact(state *runState, relPath, sourceHash, folderHash string, summary SQLSummary) (EvidenceArtifact, bool, error) {
	if summary.Dialect == "" || len(summary.StatementKinds) == 0 {
		return EvidenceArtifact{}, false, nil
	}
	key := hashStrings("sql-semantics", relPath, sourceHash, folderHash, summary.Dialect, strings.Join(summary.StatementKinds, ","), strings.Join(summary.Objects, ","))
	cachePath := filepath.ToSlash(filepath.Join("artifacts", "files", "sql_semantics", key+".json"))
	var cached EvidenceArtifact
	if ok, err := r.loadCachedJSON(state, cachePath, &cached); err == nil && ok {
		return cached, true, nil
	}
	payload, _ := json.Marshal(summary)
	artifact := EvidenceArtifact{
		Key:             key,
		Kind:            "sql_semantics",
		Scope:           ScopeFile,
		Subject:         relPath,
		SourceHash:      sourceHash,
		Summary:         summarizeSQLSummary(summary),
		Payload:         payload,
		Metadata:        map[string]string{"dialect": summary.Dialect, "folder_hash": folderHash},
		AnalyzerVersion: "sql-semantics:v1",
		CreatedAt:       time.Now(),
	}
	if err := r.saveJSON(state, cachePath, &artifact); err != nil {
		return EvidenceArtifact{}, false, err
	}
	return artifact, true, nil
}

func summarizeSQLSummary(summary SQLSummary) string {
	var parts []string
	if summary.Dialect != "" {
		parts = append(parts, "dialect="+summary.Dialect)
	}
	if len(summary.StatementKinds) > 0 {
		parts = append(parts, "kinds="+strings.Join(summary.StatementKinds, ","))
	}
	if len(summary.Objects) > 0 {
		parts = append(parts, "objects="+strings.Join(summary.Objects, ","))
	}
	if len(summary.SelectedColumns) > 0 {
		parts = append(parts, "select="+strings.Join(summary.SelectedColumns, ","))
	}
	if len(summary.MutatedColumns) > 0 {
		parts = append(parts, "mutate="+strings.Join(summary.MutatedColumns, ","))
	}
	if len(summary.PredicateColumns) > 0 {
		parts = append(parts, "where_cols="+strings.Join(summary.PredicateColumns, ","))
	}
	if len(summary.CQLPartitionKeys) > 0 {
		parts = append(parts, "cql_pk="+strings.Join(summary.CQLPartitionKeys, ","))
	}
	if len(summary.CQLClusteringKeys) > 0 {
		parts = append(parts, "cql_ck="+strings.Join(summary.CQLClusteringKeys, ","))
	}
	if summary.HasDDL {
		parts = append(parts, "ddl=true")
	}
	if summary.HasDML {
		parts = append(parts, "dml=true")
	}
	if summary.ReadOnly {
		parts = append(parts, "read_only=true")
	}
	if summary.HasWhere {
		parts = append(parts, "where=true")
	}
	if summary.UsesCTE {
		parts = append(parts, "cte=true")
	}
	if summary.UsesWindowFunctions {
		parts = append(parts, "window=true")
	}
	if summary.JoinCount > 0 {
		parts = append(parts, fmt.Sprintf("joins=%d", summary.JoinCount))
	}
	if summary.HasAllowFiltering {
		parts = append(parts, "allow_filtering=true")
	}
	return strings.Join(parts, " ")
}

func sqlSummariesFromFileArtifacts(fileArtifacts map[string][]EvidenceArtifact) map[string]SQLSummary {
	out := make(map[string]SQLSummary)
	for relPath, artifacts := range fileArtifacts {
		for _, artifact := range artifacts {
			if artifact.Kind != "sql_semantics" {
				continue
			}
			var summary SQLSummary
			if len(artifact.Payload) == 0 || json.Unmarshal(artifact.Payload, &summary) != nil || summary.Dialect == "" {
				continue
			}
			out[relPath] = summary
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func summarizeSQLSummaries(values map[string]SQLSummary) string {
	if len(values) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		value := values[key]
		part := fmt.Sprintf("%s=%s", key, value.Dialect)
		if len(value.StatementKinds) > 0 {
			part += ":" + strings.Join(value.StatementKinds, ",")
		}
		if len(value.Objects) > 0 {
			part += "@" + strings.Join(value.Objects, ",")
		}
		if value.JoinCount > 0 {
			part += fmt.Sprintf("#joins=%d", value.JoinCount)
		}
		if value.UsesCTE {
			part += "#cte"
		}
		if value.UsesWindowFunctions {
			part += "#window"
		}
		parts = append(parts, part)
	}
	if len(parts) <= 3 {
		return strings.Join(parts, ", ")
	}
	return fmt.Sprintf("%d files (%s, ...)", len(parts), strings.Join(parts[:3], ", "))
}
