package db

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"

	"github.com/jackc/pgx/v5/pgtype"
)

// WriteCSV writes rows (displayed values, in result column order) as CSV
// with a header line. NULL is written as an empty field.
func (r *Result) WriteCSV(w io.Writer, rows [][]string) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(r.Columns); err != nil {
		return err
	}
	rec := make([]string, len(r.Columns))
	for _, row := range rows {
		for i := range rec {
			rec[i] = ""
			if i < len(row) && row[i] != NullLiteral {
				rec[i] = row[i]
			}
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteJSON writes rows as a JSON array of objects keyed by column name, in
// column order. Numbers, booleans and json / jsonb values are written bare,
// NULL as null, everything else as a string.
func (r *Result) WriteJSON(w io.Writer, rows [][]string) error {
	var buf bytes.Buffer
	buf.WriteString("[")
	for n, row := range rows {
		if n > 0 {
			buf.WriteString(",")
		}
		buf.WriteString("\n  {")
		for i, col := range r.Columns {
			if i > 0 {
				buf.WriteString(", ")
			}
			key, _ := json.Marshal(col)
			buf.Write(key)
			buf.WriteString(": ")
			v := NullLiteral
			if i < len(row) {
				v = row[i]
			}
			var oid uint32
			if i < len(r.Types) {
				oid = r.Types[i]
			}
			buf.Write(jsonValue(v, oid))
		}
		buf.WriteString("}")
	}
	if len(rows) > 0 {
		buf.WriteString("\n")
	}
	buf.WriteString("]\n")
	_, err := w.Write(buf.Bytes())
	return err
}

// jsonValue renders a displayed value as a JSON value.
func jsonValue(v string, oid uint32) []byte {
	if v == NullLiteral {
		return []byte("null")
	}
	switch oid {
	case pgtype.BoolOID:
		if v == "true" || v == "false" {
			return []byte(v)
		}
	case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.Float4OID, pgtype.Float8OID, pgtype.NumericOID:
		// NaN / Infinity are not JSON numbers: they stay strings
		var n json.Number
		if json.Unmarshal([]byte(v), &n) == nil {
			return []byte(v)
		}
	case pgtype.JSONOID, pgtype.JSONBOID:
		if json.Valid([]byte(v)) {
			return bytes.TrimSpace([]byte(v))
		}
	}
	out, _ := json.Marshal(v)
	return out
}
