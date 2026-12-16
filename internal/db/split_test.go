package db

import (
	"reflect"
	"testing"
)

func TestSplitStatements(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"single", "select 1", []string{"select 1"}},
		{"single trailing semicolon", "select 1;", []string{"select 1"}},
		{"two", "select 1; select 2", []string{"select 1", "select 2"}},
		{"multiline", "select 1;\n\nselect 2;\n", []string{"select 1", "select 2"}},
		{"empty chunks", ";;select 1;;", []string{"select 1"}},
		{"semicolon in string", "select 'a;b'; select 2", []string{"select 'a;b'", "select 2"}},
		{"escaped quote", "select 'it''s;'; select 2", []string{"select 'it''s;'", "select 2"}},
		{"semicolon in identifier", `select "a;b" from t; select 2`, []string{`select "a;b" from t`, "select 2"}},
		{"line comment", "select 1; -- c; d\nselect 2", []string{"select 1", "-- c; d\nselect 2"}},
		{"block comment", "select 1 /* a; b */; select 2", []string{"select 1 /* a; b */", "select 2"}},
		{"nested block comment", "select /* a /* b; */ c; */ 1; select 2", []string{"select /* a /* b; */ c; */ 1", "select 2"}},
		{"dollar quote", "create function f() returns int as $$ select 1; $$ language sql; select 2",
			[]string{"create function f() returns int as $$ select 1; $$ language sql", "select 2"}},
		{"tagged dollar quote", "do $x$ begin perform 1; end $x$; select 2",
			[]string{"do $x$ begin perform 1; end $x$", "select 2"}},
		{"positional param is not a tag", "select $1; select 2", []string{"select $1", "select 2"}},
		{"comment-only chunk dropped", "select 1;\n-- done", []string{"select 1"}},
		{"only comments", "-- nothing\n/* here */", nil},
		{"blank", "  \n ", nil},
		{"unterminated string", "select 'abc; def", []string{"select 'abc; def"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SplitStatements(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("SplitStatements(%q)\n got: %q\nwant: %q", c.in, got, c.want)
			}
		})
	}
}

func TestStatementAt(t *testing.T) {
	sql := "select 1;\n\nselect 2 ; -- end\nselect ';' as x"
	cases := []struct {
		off  int
		want string
	}{
		{0, "select 1"},
		{8, "select 1"}, // on the semicolon
		{9, "select 2"}, // blank between statements: the next one
		{12, "select 2"},
		{20, "select 2"}, // on its semicolon
		{30, "-- end\nselect ';' as x"},
		{999, "-- end\nselect ';' as x"},
	}
	for _, c := range cases {
		if got := StatementAt(sql, c.off); got != c.want {
			t.Errorf("StatementAt(%d) = %q, want %q", c.off, got, c.want)
		}
	}
	if got := StatementAt("select 1;\n-- done", 12); got != "select 1" {
		t.Errorf("trailing comment: %q", got)
	}
	if got := StatementAt("  ", 0); got != "" {
		t.Errorf("blank: %q", got)
	}
}

func TestDanger(t *testing.T) {
	dangerous := []string{
		"drop table users",
		"  -- cleanup\nTRUNCATE users",
		"delete from users",
		"update users set name = 'where'",
		`update users set "where" = 1`,
		"alter table users drop column name",
		"with gone as (delete from users returning *) select * from gone",
		"delete from users -- where id = 1",
	}
	for _, s := range dangerous {
		if Danger(s) == "" {
			t.Errorf("Danger(%q) = \"\", want a reason", s)
		}
	}
	safe := []string{
		"select * from users",
		"delete from users where id = 1",
		"update users set name = 'x' WHERE id = 1",
		"alter table users add column age int",
		"select * from users for update",
		"insert into t values (1) on conflict (id) do update set v = 1",
		"with x as (select 1) select * from x for update",
		"select 'drop table users'",
		"",
	}
	for _, s := range safe {
		if r := Danger(s); r != "" {
			t.Errorf("Danger(%q) = %q, want \"\"", s, r)
		}
	}
}

func TestReadsOnly(t *testing.T) {
	for _, s := range []string{
		"select * from users",
		"with x as (select 1) select * from x",
		"values (1), (2)",
		"select * from t for update",
	} {
		if !ReadsOnly(s) {
			t.Errorf("ReadsOnly(%q) = false", s)
		}
	}
	for _, s := range []string{
		"delete from users where id = 1",
		"with gone as (delete from users returning *) select * from gone",
		"with x as (update t set a = 1 returning *) select * from x",
		"select * into copy from users",
		"insert into t values (1)",
		"",
	} {
		if ReadsOnly(s) {
			t.Errorf("ReadsOnly(%q) = true", s)
		}
	}
}
