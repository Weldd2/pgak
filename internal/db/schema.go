package db

import (
	"context"
	"strings"
	"time"
)

// SchemaInfo describes the tables of a schema: names, columns and the
// foreign keys touching it. It is loaded once per connection / schema
// change and cached by the UI (completion, table browser, FK navigation).
type SchemaInfo struct {
	Schema string              // schema it was loaded for
	Tables []string            // tables and views, same set and order as ListTables
	Cols   map[string][]Column // columns of each table, keyed by table name as returned by the server
	FKs    []ForeignKey        // foreign keys whose referencing or referenced table is in the schema
}

// Column is a column of a table or view, in table order.
type Column struct {
	Name    string
	Type    string // format_type: "integer", "character varying(20)", …
	NotNull bool
	PK      bool // part of the primary key
}

// ForeignKey is a foreign key constraint. Columns and RefColumns are in
// constraint order: Columns[i] references RefColumns[i].
type ForeignKey struct {
	Schema     string
	Table      string
	Columns    []string
	RefSchema  string
	RefTable   string
	RefColumns []string
}

// Table returns the server spelling of a table of the schema: an exact
// match first, else a case-insensitive one (an unquoted identifier typed in
// any case names the lower-case table).
func (s *SchemaInfo) Table(name string) (string, bool) {
	if s == nil {
		return "", false
	}
	for _, t := range s.Tables {
		if t == name {
			return t, true
		}
	}
	for _, t := range s.Tables {
		if strings.EqualFold(t, name) {
			return t, true
		}
	}
	return "", false
}

// Columns returns the columns of a table, looked up like Table.
func (s *SchemaInfo) Columns(table string) []Column {
	if t, ok := s.Table(table); ok {
		return s.Cols[t]
	}
	return nil
}

// ColumnNames returns the column names of every table, in table order (the
// shape the editor completion takes).
func (s *SchemaInfo) ColumnNames() map[string][]string {
	if s == nil {
		return nil
	}
	out := make(map[string][]string, len(s.Cols))
	for t, cols := range s.Cols {
		names := make([]string, len(cols))
		for i, c := range cols {
			names[i] = c.Name
		}
		out[t] = names
	}
	return out
}

const schemaTablesSQL = `SELECT table_name FROM information_schema.tables
 WHERE table_schema = $1 ORDER BY table_name`

// pg_attribute rather than information_schema.columns: it gives the
// formatted type, NOT NULL and primary key membership in one pass.
const schemaColumnsSQL = `SELECT c.relname, a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull,
  EXISTS (SELECT 1 FROM pg_index i
          WHERE i.indrelid = c.oid AND i.indisprimary AND a.attnum = ANY (i.indkey))
FROM pg_attribute a
JOIN pg_class c ON c.oid = a.attrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND a.attnum > 0 AND NOT a.attisdropped
  AND c.relkind IN ('r', 'v', 'm', 'f', 'p')
ORDER BY c.relname, a.attnum`

// Foreign keys with either side in the schema. Column lists follow
// conkey / confkey order; constraints cloned on partitions
// (conparentid <> 0) are left out, only the declared one is kept.
const schemaFKsSQL = `SELECT n.nspname, c.relname, rn.nspname, rc.relname,
  ARRAY(SELECT a.attname::text FROM unnest(con.conkey) WITH ORDINALITY k(attnum, ord)
        JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum ORDER BY k.ord),
  ARRAY(SELECT a.attname::text FROM unnest(con.confkey) WITH ORDINALITY k(attnum, ord)
        JOIN pg_attribute a ON a.attrelid = con.confrelid AND a.attnum = k.attnum ORDER BY k.ord)
FROM pg_constraint con
JOIN pg_class c ON c.oid = con.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_class rc ON rc.oid = con.confrelid
JOIN pg_namespace rn ON rn.oid = rc.relnamespace
WHERE con.contype = 'f' AND con.conparentid = 0 AND (n.nspname = $1 OR rn.nspname = $1)
ORDER BY n.nspname, c.relname, con.conname`

// LoadSchema reads the tables, columns and foreign keys of a schema.
func (c *Client) LoadSchema(ctx context.Context, schema string) (*SchemaInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.ensure(ctx); err != nil {
		return nil, err
	}
	info := &SchemaInfo{Schema: schema, Cols: map[string][]Column{}}

	rows, err := c.conn.Query(ctx, schemaTablesSQL, schema)
	if err != nil {
		return nil, c.lost(err)
	}
	known := map[string]bool{}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return nil, err
		}
		info.Tables = append(info.Tables, t)
		known[t] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, c.lost(err)
	}

	rows, err = c.conn.Query(ctx, schemaColumnsSQL, schema)
	if err != nil {
		return nil, c.lost(err)
	}
	for rows.Next() {
		var t string
		var col Column
		if err := rows.Scan(&t, &col.Name, &col.Type, &col.NotNull, &col.PK); err != nil {
			rows.Close()
			return nil, err
		}
		if known[t] { // same table set as Tables (no materialized views)
			info.Cols[t] = append(info.Cols[t], col)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, c.lost(err)
	}

	rows, err = c.conn.Query(ctx, schemaFKsSQL, schema)
	if err != nil {
		return nil, c.lost(err)
	}
	defer rows.Close()
	for rows.Next() {
		var fk ForeignKey
		if err := rows.Scan(&fk.Schema, &fk.Table, &fk.RefSchema, &fk.RefTable, &fk.Columns, &fk.RefColumns); err != nil {
			return nil, err
		}
		info.FKs = append(info.FKs, fk)
	}
	if err := rows.Err(); err != nil {
		return nil, c.lost(err)
	}
	return info, nil
}
