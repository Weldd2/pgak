package ui

import (
	"sort"
	"strings"
	"unicode"

	"github.com/Weldd2/pgak/internal/db"
)

// sqlKeywords are the static candidates offered by the editor completion,
// in addition to the table and column names of the current schema.
// Uppercase entries are lowercased on insert when the typed prefix is
// lowercase.
var sqlKeywords = []string{
	"SELECT", "FROM", "WHERE", "GROUP BY", "ORDER BY", "HAVING",
	"LIMIT", "OFFSET", "DISTINCT", "AS",
	"JOIN", "LEFT JOIN", "RIGHT JOIN", "INNER JOIN", "FULL JOIN",
	"CROSS JOIN", "LATERAL", "ON", "USING",
	"AND", "OR", "NOT", "IN", "IS NULL", "IS NOT NULL", "LIKE", "ILIKE",
	"BETWEEN", "EXISTS", "ANY", "CASE", "WHEN", "THEN", "ELSE", "END",
	"UNION", "UNION ALL", "INTERSECT", "EXCEPT", "WITH", "RECURSIVE",
	"INSERT INTO", "VALUES", "UPDATE", "SET", "DELETE FROM", "RETURNING",
	"ON CONFLICT", "DO NOTHING", "DO UPDATE",
	"CREATE TABLE", "CREATE INDEX", "ALTER TABLE", "DROP TABLE",
	"TRUNCATE", "PRIMARY KEY", "FOREIGN KEY", "REFERENCES", "DEFAULT",
	"UNIQUE", "CONSTRAINT",
	"ASC", "DESC", "NULLS FIRST", "NULLS LAST",
	"COUNT", "SUM", "AVG", "MIN", "MAX", "COALESCE", "NULLIF", "CAST",
	"GREATEST", "LEAST", "LENGTH", "LOWER", "UPPER", "TRIM", "SUBSTRING",
	"CONCAT", "ROUND", "ABS", "RANDOM", "GENERATE_SERIES",
	"NOW", "CURRENT_DATE", "CURRENT_TIMESTAMP", "INTERVAL", "DATE_TRUNC",
	"EXTRACT", "TO_CHAR", "TO_DATE", "TO_TIMESTAMP", "AGE",
	"ROW_NUMBER", "RANK", "DENSE_RANK", "OVER", "PARTITION BY",
	"STRING_AGG", "ARRAY_AGG", "JSONB_AGG", "JSON_AGG",
	"JSONB_BUILD_OBJECT", "JSONB_PRETTY",
	"TRUE", "FALSE", "NULL",
	"EXPLAIN", "ANALYZE", "VERBOSE",
	"BEGIN", "COMMIT", "ROLLBACK",
	"INTEGER", "BIGINT", "SMALLINT", "NUMERIC", "REAL", "DOUBLE PRECISION",
	"TEXT", "VARCHAR", "BOOLEAN", "TIMESTAMP", "TIMESTAMPTZ", "DATE",
	"TIME", "UUID", "JSONB", "JSON", "SERIAL", "BIGSERIAL",
}

// buildCompletions assembles the completion candidates: tables and columns
// of the current schema first, SQL keywords last. Names that are not plain
// lower-case identifiers are quoted ("Orders").
func buildCompletions(tables []string, tableCols map[string][]string) []string {
	seen := map[string]bool{}
	var columns []string
	for _, cols := range tableCols {
		for _, c := range cols {
			if !seen[c] {
				seen[c] = true
				columns = append(columns, c)
			}
		}
	}
	sort.Strings(columns)
	out := make([]string, 0, len(tables)+len(columns)+len(sqlKeywords))
	for _, t := range tables {
		out = append(out, sqlIdent(t))
	}
	for _, c := range columns {
		out = append(out, sqlIdent(c))
	}
	out = append(out, sqlKeywords...)
	return out
}

// completionSource is the editor's contextual completion source
// (editor.CompletionSource). It reads the current schema cache and usage
// store on each call, so it is installed once. The statement holding the
// cursor decides, through db.ClauseAt:
//
//   - a table name (after FROM, JOIN, UPDATE, INTO, …): the tables of the
//     schema only, pinned first, then the most used, then alphabetically;
//     the popup may open before anything is typed;
//   - a column: the columns of the tables named by the statement (in
//     statement order), then their aliases (or names, when not aliased),
//     then the flat list (other columns, tables, keywords);
//   - the first operand of JOIN … ON: the join conditions derived from the
//     foreign keys between the joined table and the tables before it
//     (o.user_id = u.id), then the same candidates as for a column; the
//     popup may open before anything is typed when there is a condition.
//
// Anything else, a cursor in a string or a comment, a name qualified with
// another schema, or no schema cache: ok false (flat list).
func (a *App) completionSource(buf string, off int) (cands []string, allowEmpty bool, ok bool) {
	info := a.schemaInfo
	if info == nil || info.Schema != a.schema {
		return nil, false, false
	}
	rs := []rune(buf)
	var stmt []rune
	pos := 0
	for _, sp := range db.StatementSpans(buf) {
		if sp.Start <= off && off <= sp.End && sp.End <= len(rs) {
			stmt, pos = rs[sp.Start:sp.End], off-sp.Start
			break
		}
	}
	if stmt == nil {
		return nil, false, false
	}
	text := string(stmt)
	if q := qualifierAt(stmt, pos); q != "" && !strings.EqualFold(q, a.schema) {
		return nil, false, false // other.| or alias.| unknown to the editor
	}
	switch db.ClauseAt(text, pos) {
	case db.ClauseTable:
		ranked := a.usage.Rank(a.usageKey(), info.Tables)
		for i, t := range ranked {
			ranked[i] = sqlIdent(t)
		}
		return ranked, true, true
	case db.ClauseColumn:
		return a.columnCandidates(nil, db.TablesIn(text)), false, true
	case db.ClauseJoinOn:
		conds := a.joinConditions(db.TablesIn(string(stmt[:pos])))
		return a.columnCandidates(conds, db.TablesIn(text)), len(conds) > 0, true
	}
	return nil, false, false
}

// qualifierAt returns the (lower-cased) identifier before the dot that
// precedes the word ending at pos: "public" for "public.us|", "" without
// qualifier.
func qualifierAt(rs []rune, pos int) string {
	i := pos
	for i > 0 && isIdentRune(rs[i-1]) {
		i--
	}
	if i == 0 || rs[i-1] != '.' {
		return ""
	}
	end := i - 1
	j := end
	for j > 0 && isIdentRune(rs[j-1]) {
		j--
	}
	return strings.ToLower(string(rs[j:end]))
}

func isIdentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$'
}

// resolveRef returns the schema cache spelling of a table named by the
// statement: names qualified with another schema are unknown.
func (a *App) resolveRef(ref db.TableRef) (string, bool) {
	if ref.Schema != "" && ref.Schema != a.schemaInfo.Schema {
		return "", false
	}
	return a.schemaInfo.Table(ref.Name)
}

// columnCandidates returns first, then the columns of the statement tables,
// then their aliases or names, then the flat list (which may repeat names:
// the editor drops the duplicates).
func (a *App) columnCandidates(first []string, refs []db.TableRef) []string {
	out := make([]string, 0, len(first)+len(a.compFlat)+16)
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range first {
		add(s)
	}
	resolved := map[string]bool{}
	for _, ref := range refs {
		t, ok := a.resolveRef(ref)
		if !ok || resolved[t] {
			continue
		}
		resolved[t] = true
		for _, c := range a.schemaInfo.Cols[t] {
			add(sqlIdent(c.Name))
		}
	}
	for _, ref := range refs {
		add(refQualifier(ref))
	}
	return append(out, a.compFlat...)
}

// refQualifier is what qualifies the columns of a table reference: its
// alias, else its name.
func refQualifier(ref db.TableRef) string {
	if ref.Alias != "" {
		return sqlIdent(ref.Alias)
	}
	return sqlIdent(ref.Name)
}

// joinConditions derives the conditions joining the last table of refs (the
// one just joined) to each table before it, from the foreign keys of the
// schema, in both directions: "o.user_id = u.id" (the joined table
// references the earlier one) or "u.id = o.user_id" (it is referenced by
// it). The joined table always comes first; multi-column keys are joined
// with AND. A table present twice gives one condition per alias.
func (a *App) joinConditions(refs []db.TableRef) []string {
	if len(refs) < 2 {
		return nil
	}
	joined := refs[len(refs)-1]
	jt, ok := a.resolveRef(joined)
	if !ok {
		return nil
	}
	schema := a.schemaInfo.Schema
	jq := refQualifier(joined)
	var out []string
	seen := map[string]bool{}
	add := func(c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	for _, ref := range refs[:len(refs)-1] {
		et, ok := a.resolveRef(ref)
		if !ok {
			continue
		}
		eq := refQualifier(ref)
		for _, fk := range a.schemaInfo.FKs {
			if fk.Schema != schema || fk.RefSchema != schema {
				continue
			}
			if fk.Table == jt && fk.RefTable == et {
				add(joinCondition(jq, fk.Columns, eq, fk.RefColumns))
			}
			if fk.Table == et && fk.RefTable == jt {
				add(joinCondition(jq, fk.RefColumns, eq, fk.Columns))
			}
		}
	}
	return out
}

// joinCondition writes lq.lcols[i] = rq.rcols[i] for each column pair,
// joined with AND ("" when the lists do not match).
func joinCondition(lq string, lcols []string, rq string, rcols []string) string {
	if len(lcols) == 0 || len(lcols) != len(rcols) {
		return ""
	}
	parts := make([]string, len(lcols))
	for i := range lcols {
		parts[i] = lq + "." + sqlIdent(lcols[i]) + " = " + rq + "." + sqlIdent(rcols[i])
	}
	return strings.Join(parts, " AND ")
}

// sqlIdent returns a name as it must be written in SQL: as is when it is a
// plain lower-case identifier, quoted otherwise (upper case, spaces,
// reserved word, …).
func sqlIdent(name string) string {
	if plainIdent(name) {
		return name
	}
	return db.QuoteIdent(name)
}

func plainIdent(s string) bool {
	if s == "" || reservedWords[s] {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r == '_':
		case i > 0 && (r >= '0' && r <= '9' || r == '$'):
		default:
			return false
		}
	}
	return true
}

// reservedWords are the PostgreSQL reserved key words, which cannot name a
// table or a column unquoted.
var reservedWords = map[string]bool{
	"all": true, "analyse": true, "analyze": true, "and": true, "any": true,
	"array": true, "as": true, "asc": true, "asymmetric": true, "both": true,
	"case": true, "cast": true, "check": true, "collate": true, "column": true,
	"constraint": true, "create": true, "current_catalog": true,
	"current_date": true, "current_role": true, "current_time": true,
	"current_timestamp": true, "current_user": true, "default": true,
	"deferrable": true, "desc": true, "distinct": true, "do": true,
	"else": true, "end": true, "except": true, "false": true, "fetch": true,
	"for": true, "foreign": true, "from": true, "grant": true, "group": true,
	"having": true, "in": true, "initially": true, "intersect": true,
	"into": true, "lateral": true, "leading": true, "limit": true,
	"localtime": true, "localtimestamp": true, "not": true, "null": true,
	"offset": true, "on": true, "only": true, "or": true, "order": true,
	"placing": true, "primary": true, "references": true, "returning": true,
	"select": true, "session_user": true, "some": true, "symmetric": true,
	"system_user": true, "table": true, "then": true, "to": true,
	"trailing": true, "true": true, "union": true, "unique": true,
	"user": true, "using": true, "variadic": true, "when": true,
	"where": true, "window": true, "with": true,
}
