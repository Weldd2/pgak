package db

import (
	"reflect"
	"strings"
	"testing"
)

func TestTablesIn(t *testing.T) {
	type R = TableRef
	cases := []struct {
		name string
		in   string
		want []TableRef
	}{
		{"simple", "select * from users", []R{{Name: "users"}}},
		{"folded", "SELECT * FROM Users", []R{{Name: "users"}}},
		{"qualified", "select * from public.users", []R{{Schema: "public", Name: "users"}}},
		{"db qualified", "select * from app.public.users", []R{{Schema: "public", Name: "users"}}},
		{"quoted", `select * from "My Schema"."Odd""Name" o`, []R{{Schema: "My Schema", Name: `Odd"Name`, Alias: "o"}}},
		{"alias", "select * from users u where u.id = 1", []R{{Name: "users", Alias: "u"}}},
		{"alias as", "select * from users AS u", []R{{Name: "users", Alias: "u"}}},
		{"comma list", "select * from a x, b AS y, c where 1=1",
			[]R{{Name: "a", Alias: "x"}, {Name: "b", Alias: "y"}, {Name: "c"}}},
		{"only", "select * from only parent p", []R{{Name: "parent", Alias: "p"}}},
		{"joins", "select * from orders o left join users u on u.id = o.user_id join items using (id)",
			[]R{{Name: "orders", Alias: "o"}, {Name: "users", Alias: "u"}, {Name: "items"}}},
		{"keyword is not an alias", "select * from users where x inner join", []R{{Name: "users"}}},
		{"join keyword not alias", "select * from a left join b on true", []R{{Name: "a"}, {Name: "b"}}},
		{"update", "update users set name = 'x' where id = 1", []R{{Name: "users"}}},
		{"update alias", "update users u set name = 'x'", []R{{Name: "users", Alias: "u"}}},
		{"update from", "update a set x = b.x from b where a.id = b.id", []R{{Name: "a"}, {Name: "b"}}},
		{"insert", "insert into logs (msg) values ('from x')", []R{{Name: "logs"}}},
		{"insert select", "insert into logs select * from events", []R{{Name: "logs"}, {Name: "events"}}},
		{"delete", "delete from users where id = 1", []R{{Name: "users"}}},
		{"delete using", "delete from a using b where a.id = b.id", []R{{Name: "a"}}},
		{"subquery", "select * from (select * from inner_t) s, outer_t",
			[]R{{Name: "inner_t"}, {Name: "outer_t"}}},
		{"in subquery", "select * from a where id in (select a_id from b)", []R{{Name: "a"}, {Name: "b"}}},
		{"function", "select * from generate_series(1, 3) g, users", []R{{Name: "users"}}},
		{"extract is not a from", "select extract(year from ts) from events", []R{{Name: "events"}}},
		{"substring", "select substring(s from 2) from t", []R{{Name: "t"}}},
		{"distinct from", "select * from a where x is distinct from y", []R{{Name: "a"}}},
		{"for update", "select * from a for update", []R{{Name: "a"}}},
		{"for no key update", "select * from a for no key update", []R{{Name: "a"}}},
		{"on conflict do update", "insert into a values (1) on conflict (id) do update set x = 1", []R{{Name: "a"}}},
		{"string and comment", "select 'from x' -- from y\n from /* from z */ t", []R{{Name: "t"}}},
		{"cte", "with x as (select * from a) select * from x", []R{{Name: "a"}, {Name: "x"}}},
		{"alias columns", "select * from a as t(c1, c2), b", []R{{Name: "a", Alias: "t"}, {Name: "b"}}},
		{"none", "select 1", nil},
		{"unterminated", "select * from ", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := TablesIn(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("TablesIn(%q)\n got: %+v\nwant: %+v", c.in, got, c.want)
			}
		})
	}
}

func TestClauseAt(t *testing.T) {
	names := map[Clause]string{ClauseOther: "other", ClauseTable: "table", ClauseJoinOn: "join-on", ClauseColumn: "column"}
	// | marks the cursor
	cases := []struct {
		in   string
		want Clause
	}{
		// tables
		{"select * from |", ClauseTable},
		{"select * from us|", ClauseTable},
		{"select * from public.us|", ClauseTable},
		{"select * from public.|", ClauseTable},
		{`select * from "Us|`, ClauseTable},
		{"select * from a x, |", ClauseTable},
		{"select * from a x, b|", ClauseTable},
		{"select * from a join |", ClauseTable},
		{"select * from a left join b|", ClauseTable},
		{"update |", ClauseTable},
		{"insert into |", ClauseTable},
		{"delete from |", ClauseTable},
		{"table |", ClauseTable},
		{"select * from only |", ClauseTable},
		{"truncate |", ClauseTable},
		{"select * from (select * from |", ClauseTable},
		// join on
		{"select * from a join b on |", ClauseJoinOn},
		{"select * from a join b x on |", ClauseJoinOn},
		{"select * from a join b as x on x.|", ClauseJoinOn},
		{"select * from a join public.b on b|", ClauseJoinOn},
		{"select * from a join (select 1) s on |", ClauseJoinOn},
		{"select * from a join b on (|", ClauseJoinOn},
		{"select * from a join b on b.a_id = |", ClauseColumn},
		{"select * from a join b on b.a_id = a.id and |", ClauseColumn},
		{"create index i on |", ClauseOther},
		// columns
		{"select |", ClauseColumn},
		{"select na|", ClauseColumn},
		{"select a, |", ClauseColumn},
		{"select a as x, |", ClauseColumn},
		{"select count(|", ClauseColumn},
		{"select * from t where |", ClauseColumn},
		{"select * from t where a = 1 and |", ClauseColumn},
		{"select * from t where id in (select id from u) or |", ClauseColumn},
		{"select * from t order by |", ClauseColumn},
		{"select * from t order by a desc, |", ClauseColumn},
		{"select * from t group by a having |", ClauseColumn},
		{"update t set |", ClauseColumn},
		{"update t set a = 1, |", ClauseColumn},
		{"insert into t (|", ClauseColumn},
		{"insert into public.t (a, |", ClauseColumn},
		{"delete from t returning |", ClauseColumn},
		{"select * from a join b using (|", ClauseColumn},
		// other
		{"|", ClauseOther},
		{"select * from users |", ClauseOther},
		{"select * from users u|", ClauseOther}, // an alias is being typed
		{"select a as |", ClauseOther},
		{"select * from t limit |", ClauseOther},
		{"insert into t values (|", ClauseOther},
		{"select * from generate_series(1, |", ClauseOther},
		{"select 1; |", ClauseOther},
		{"select * from t where a = 'x|", ClauseOther},
		{"select * from t where a = 'it''s |' and", ClauseOther},
		{"select * from |-- c", ClauseTable},
		{"select * from -- c|", ClauseOther},
		{"select * from /* c| */", ClauseOther},
		{"select * from /* c */|", ClauseTable},
		{"select $$ from |$$", ClauseOther},
		{"with x as (|", ClauseOther},
	}
	for _, c := range cases {
		off := strings.Index(c.in, "|")
		stmt := c.in[:off] + c.in[off+1:]
		off = len([]rune(c.in[:off]))
		if got := ClauseAt(stmt, off); got != c.want {
			t.Errorf("ClauseAt(%q) = %s, want %s", c.in, names[got], names[c.want])
		}
	}
	// rune offsets, not bytes
	if got := ClauseAt("select 'é' from |", len([]rune("select 'é' from "))); got != ClauseTable {
		t.Errorf("rune offset: %s", names[got])
	}
	// out of range offsets are clamped
	if got := ClauseAt("select * from ", 99); got != ClauseTable {
		t.Errorf("clamped: %s", names[got])
	}
}

func TestIsDDL(t *testing.T) {
	cases := map[string]bool{
		"create table t (id int)":              true,
		"  -- c\nALTER TABLE t ADD c int":      true,
		"drop index i":                         true,
		"select * from t":                      false,
		"insert into t values ('create')":      false,
		"/* drop */ update t set a = 1":        false,
		"":                                     false,
		`select "create" from t`:               false,
		"create or replace view v as select 1": true,
	}
	for in, want := range cases {
		if got := IsDDL(in); got != want {
			t.Errorf("IsDDL(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSchemaInfoLookup(t *testing.T) {
	s := &SchemaInfo{
		Tables: []string{"Users", "orders", "users"},
		Cols: map[string][]Column{
			"orders": {{Name: "id", PK: true}, {Name: "user_id"}},
			"Users":  {{Name: "ID"}},
			"users":  {{Name: "id"}},
		},
	}
	if got, ok := s.Table("users"); !ok || got != "users" {
		t.Errorf("exact match first: %q %v", got, ok)
	}
	if got, ok := s.Table("ORDERS"); !ok || got != "orders" {
		t.Errorf("case-insensitive: %q %v", got, ok)
	}
	if _, ok := s.Table("nope"); ok {
		t.Error("unknown table found")
	}
	if cols := s.Columns("Orders"); len(cols) != 2 || !cols[0].PK {
		t.Errorf("Columns: %+v", cols)
	}
	names := s.ColumnNames()
	if !reflect.DeepEqual(names["orders"], []string{"id", "user_id"}) {
		t.Errorf("ColumnNames: %v", names)
	}
	var nilInfo *SchemaInfo
	if _, ok := nilInfo.Table("x"); ok || nilInfo.Columns("x") != nil || nilInfo.ColumnNames() != nil {
		t.Error("nil SchemaInfo must be empty")
	}
}
