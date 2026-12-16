package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSavedQueryJSON(t *testing.T) {
	in := `{"connections":[],"queries":[
	  {"name":"one","sql":"select 1"},
	  {"name":"flags","params":["user_id","lim=10"],"connections":["prod"],
	   "sql":["select *","from flags","where user_id = :user_id limit :lim"]}]}`
	var cfg Config
	if err := json.Unmarshal([]byte(in), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Queries[0].SQL != "select 1" || !strings.Contains(string(cfg.Queries[1].SQL), "\nfrom flags\n") {
		t.Fatalf("%+v", cfg.Queries)
	}
	out, err := json.Marshal(cfg.Queries)
	if err != nil {
		t.Fatal(err)
	}
	// a single line stays a string, several lines are written as an array
	if s := string(out); !strings.Contains(s, `"sql":"select 1"`) || !strings.Contains(s, `"sql":["select *","from flags",`) {
		t.Fatalf("%s", s)
	}
}

func TestResolveQuery(t *testing.T) {
	cfg := &Config{Queries: []SavedQuery{
		{Name: "flags", SQL: "global"},
		{Name: "flags", Connections: []string{"prod", "staging"}, SQL: "prod"},
		{Name: "only", Connections: []string{"prod"}, SQL: "x"},
	}}
	if i := cfg.ResolveQuery("flags", "prod"); i != 1 {
		t.Fatalf("prod: %d", i)
	}
	if i := cfg.ResolveQuery("flags", "local"); i != 0 {
		t.Fatalf("local: %d", i)
	}
	if i := cfg.ResolveQuery("only", "local"); i != -1 {
		t.Fatalf("only: %d", i)
	}
	// conflicts: same name and same precedence on a connection
	if i := cfg.QueryConflict(SavedQuery{Name: "flags"}, -1); i != 0 {
		t.Fatalf("global: %d", i)
	}
	if i := cfg.QueryConflict(SavedQuery{Name: "flags", Connections: []string{"staging"}}, -1); i != 1 {
		t.Fatalf("staging: %d", i)
	}
	if i := cfg.QueryConflict(SavedQuery{Name: "flags", Connections: []string{"local"}}, -1); i != -1 {
		t.Fatalf("local override: %d", i)
	}
	if i := cfg.QueryConflict(SavedQuery{Name: "flags"}, 0); i != -1 {
		t.Fatalf("itself: %d", i)
	}
	cfg.RenameConnectionInQueries("prod", "production")
	if cfg.ResolveQuery("only", "production") != 2 {
		t.Fatal("rename not followed")
	}
	cfg.DeleteQuery(0)
	if len(cfg.Queries) != 2 || cfg.PutQuery(-1, SavedQuery{Name: "new"}) != 2 || cfg.PutQuery(0, SavedQuery{Name: "r"}) != 0 {
		t.Fatalf("%+v", cfg.Queries)
	}
}
