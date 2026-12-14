package db

import (
	"strconv"
	"strings"
)

// NavSQL builds the SELECT that follows a foreign key (go to definition /
// go to references): every row of schema.table whose columns cols equal
// vals (cols[i] = vals[i]), with LIMIT limit when limit > 0.
//
// The values are inlined as quoted literals, not typed: the server casts an
// untyped literal to the type of the column it is compared to, so '42'
// matches an integer column and the text of any other type as rendered in
// the grid. Client.Query takes no parameters, hence the inlining.
func NavSQL(schema, table string, cols, vals []string, limit int) string {
	var sb strings.Builder
	sb.WriteString("SELECT * FROM " + QuoteIdent(schema) + "." + QuoteIdent(table))
	for i, c := range cols {
		if i == 0 {
			sb.WriteString(" WHERE ")
		} else {
			sb.WriteString(" AND ")
		}
		sb.WriteString(QuoteIdent(c) + " = '" + strings.ReplaceAll(vals[i], "'", "''") + "'")
	}
	if limit > 0 {
		sb.WriteString(" LIMIT " + strconv.Itoa(limit))
	}
	return sb.String()
}
