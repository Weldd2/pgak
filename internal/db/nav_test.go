package db

import "testing"

func TestTableColumn(t *testing.T) {
	tb := NewTable("public", "users", []string{"id", "name"}, 1)
	if name, ok := tb.Column(2); !ok || name != "name" {
		t.Fatalf("Column(2) = %q, %v", name, ok)
	}
	if name, ok := tb.Column(3); ok || name != "" {
		t.Fatalf("Column(3) = %q, %v", name, ok)
	}
	if _, ok := (Table{}).Column(1); ok {
		t.Fatal("zero Table has no columns")
	}
}

func TestNavSQL(t *testing.T) {
	for _, tc := range []struct {
		name        string
		schema, tbl string
		cols, vals  []string
		limit       int
		want        string
	}{
		{"single column", "public", "users", []string{"id"}, []string{"42"}, 0,
			`SELECT * FROM "public"."users" WHERE "id" = '42'`},
		{"limit", "public", "orders", []string{"user_id"}, []string{"7"}, 100,
			`SELECT * FROM "public"."orders" WHERE "user_id" = '7' LIMIT 100`},
		{"multi column", "s", "shops", []string{"org", "code"}, []string{"1", "ab"}, 0,
			`SELECT * FROM "s"."shops" WHERE "org" = '1' AND "code" = 'ab'`},
		{"quotes in value", "public", "people", []string{"name"}, []string{`O'Brien`}, 0,
			`SELECT * FROM "public"."people" WHERE "name" = 'O''Brien'`},
		{"backslash and semicolon kept literally", "public", "t", []string{"v"}, []string{`a\'; DROP`}, 0,
			`SELECT * FROM "public"."t" WHERE "v" = 'a\''; DROP'`},
		{"quotes in identifiers", `my"schema`, `Odd Table`, []string{`we"ird`}, []string{"x"}, 0,
			`SELECT * FROM "my""schema"."Odd Table" WHERE "we""ird" = 'x'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := NavSQL(tc.schema, tc.tbl, tc.cols, tc.vals, tc.limit)
			if got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
			// the run splits scripts on top-level semicolons: a value must
			// never cut the statement in two
			if n := len(SplitStatements(got)); n != 1 {
				t.Fatalf("split into %d statements", n)
			}
		})
	}
}
