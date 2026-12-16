package db

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func exportResult() (*Result, [][]string) {
	r := &Result{
		Columns: []string{"id", "name", "ok", "meta", "score"},
		Types:   []uint32{pgtype.Int4OID, pgtype.TextOID, pgtype.BoolOID, pgtype.JSONBOID, pgtype.NumericOID},
	}
	rows := [][]string{
		{"1", `a "quoted", name`, "true", `{"k": [1, 2]}`, "1.50"},
		{"2", NullLiteral, "false", NullLiteral, "NaN"},
	}
	return r, rows
}

func TestWriteCSV(t *testing.T) {
	r, rows := exportResult()
	var buf bytes.Buffer
	if err := r.WriteCSV(&buf, rows); err != nil {
		t.Fatal(err)
	}
	want := "id,name,ok,meta,score\n" +
		`1,"a ""quoted"", name",true,"{""k"": [1, 2]}",1.50` + "\n" +
		"2,,false,,NaN\n"
	if buf.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestWriteJSON(t *testing.T) {
	r, rows := exportResult()
	var buf bytes.Buffer
	if err := r.WriteJSON(&buf, rows); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, buf.String())
	}
	if len(got) != 2 {
		t.Fatalf("rows=%d", len(got))
	}
	if got[0]["id"] != float64(1) || got[0]["ok"] != true || got[0]["score"] != 1.5 {
		t.Fatalf("typed values: %v", got[0])
	}
	if _, ok := got[0]["meta"].(map[string]any); !ok {
		t.Fatalf("jsonb not embedded: %v", got[0]["meta"])
	}
	if got[1]["name"] != nil || got[1]["meta"] != nil || got[1]["score"] != "NaN" {
		t.Fatalf("nulls / NaN: %v", got[1])
	}
	buf.Reset()
	if err := r.WriteJSON(&buf, nil); err != nil || buf.String() != "[]\n" {
		t.Fatalf("empty: %q %v", buf.String(), err)
	}
}
