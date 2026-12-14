package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Weldd2/pgak/internal/config"
)

// Live test against a local postgres. Run with: PGAK_LIVE=1 go test ./internal/db
func TestLive(t *testing.T) {
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	ctx := context.Background()
	c := config.Connection{
		Name: "local",
		Host: "localhost",
		Port: 5432,
		User: os.Getenv("USER"),
	}
	client, err := Connect(ctx, c, "postgres")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close(ctx)

	dbs, err := client.ListDatabases(ctx)
	if err != nil {
		t.Fatalf("databases: %v", err)
	}
	t.Logf("databases: %v", dbs)

	schemas, err := client.ListSchemas(ctx)
	if err != nil {
		t.Fatalf("schemas: %v", err)
	}
	t.Logf("schemas: %v", schemas)

	tables, err := client.ListTables(ctx, "public")
	if err != nil {
		t.Fatalf("tables: %v", err)
	}
	t.Logf("tables public: %v", tables)

	res, err := client.Query(ctx, "SELECT 1 AS one, 'hello' AS greet, NULL AS nothing, now() AS ts")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(res.Columns) != 4 || len(res.Rows) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Rows[0][0] != "1" || res.Rows[0][1] != "hello" || res.Rows[0][2] != "NULL" {
		t.Fatalf("unexpected row: %v", res.Rows[0])
	}
	t.Logf("row: %v (%s)", res.Rows[0], res.Duration)
}

// Cell editing round trip on a temporary table. PGAK_LIVE=1 go test ./internal/db -run TestLiveUpdateCell
func TestLiveUpdateCell(t *testing.T) {
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	ctx := context.Background()
	c := config.Connection{Name: "local", Host: "localhost", Port: 5432, User: os.Getenv("USER")}
	client, err := Connect(ctx, c, "postgres")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close(ctx)

	_, err = client.Query(ctx, `CREATE TEMP TABLE pgak_edit (id int PRIMARY KEY, name text, price numeric(8,2), n int,
		tags int[], meta jsonb, ok bool, raw bytea, ts timestamptz)`)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err = client.Query(ctx, `INSERT INTO pgak_edit VALUES
		(1, 'a', 1.50, NULL, '{1,2}', '{"k": [1, "x"]}', true, '\x01ff', '2024-01-02 03:04:05+00'),
		(2, 'b', NULL, 2, NULL, NULL, false, NULL, NULL)`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// server text format: arrays, json, bool, bytea, timestamps
	typed, err := client.Query(ctx, `SELECT tags, meta, ok, raw, ts AT TIME ZONE 'UTC' FROM pgak_edit ORDER BY id`)
	if err != nil {
		t.Fatalf("typed: %v", err)
	}
	want := []string{"{1,2}", `{"k": [1, "x"]}`, "true", `\x01ff`, "2024-01-02 03:04:05"}
	for i, w := range want {
		if typed.Rows[0][i] != w {
			t.Fatalf("col %d: got %q want %q", i, typed.Rows[0][i], w)
		}
	}
	if typed.Rows[1][2] != "false" || typed.Rows[1][0] != "NULL" {
		t.Fatalf("row 2: %v", typed.Rows[1])
	}

	res, err := client.Query(ctx, `SELECT id, name AS n, price, n AS cnt, upper(name) AS up FROM pgak_edit ORDER BY id`)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if res.Rows[0][2] != "1.50" {
		t.Fatalf("numeric rendering: %q", res.Rows[0][2])
	}
	if res.Tables == nil {
		t.Fatal("tables not loaded")
	}
	target, err := res.EditTarget(1)
	if err != nil {
		t.Fatalf("edit target: %v", err)
	}
	if target.Table != "pgak_edit" || target.Column != "name" || len(target.Key) != 1 || target.Key[0].Col != 0 {
		t.Fatalf("target: %+v", target)
	}
	if _, err := res.EditTarget(4); !errors.Is(err, ErrNotEditable) {
		t.Fatalf("upper(name): %v", err)
	}

	// text
	stored, err := client.UpdateCell(ctx, target, []string{"1"}, "zz")
	if err != nil || stored != "zz" {
		t.Fatalf("update text: %q %v", stored, err)
	}
	// numeric: the server normalises the value
	pt, _ := res.EditTarget(2)
	if stored, err = client.UpdateCell(ctx, pt, []string{"2"}, "3"); err != nil || stored != "3.00" {
		t.Fatalf("update numeric: %q %v", stored, err)
	}
	// NULL
	it, _ := res.EditTarget(3)
	if stored, err = client.UpdateCell(ctx, it, []string{"2"}, NullLiteral); err != nil || stored != "NULL" {
		t.Fatalf("update null: %q %v", stored, err)
	}
	// array round trip: the displayed text is a valid input
	typed, _ = client.Query(ctx, `SELECT id, tags FROM pgak_edit ORDER BY id`)
	at, err := typed.EditTarget(1)
	if err != nil {
		t.Fatalf("array target: %v", err)
	}
	if stored, err = client.UpdateCell(ctx, at, []string{"2"}, typed.Rows[0][1]); err != nil || stored != "{1,2}" {
		t.Fatalf("update array: %q %v", stored, err)
	}
	if stored, err = client.UpdateCell(ctx, at, []string{"2"}, "{3}"); err != nil || stored != "{3}" {
		t.Fatalf("update array 2: %q %v", stored, err)
	}
	// invalid value: proper server error, nothing changed
	if _, err = client.UpdateCell(ctx, it, []string{"1"}, "abc"); err == nil {
		t.Fatal("expected a cast error")
	}
	// unknown key: no row
	if _, err = client.UpdateCell(ctx, target, []string{"99"}, "x"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unknown key: %v", err)
	}
	// the connection is still usable after the failed statement
	res, err = client.Query(ctx, `SELECT name, price, n FROM pgak_edit ORDER BY id`)
	if err != nil {
		t.Fatalf("reselect: %v", err)
	}
	if res.Rows[0][0] != "zz" || res.Rows[1][1] != "3.00" || res.Rows[1][2] != "NULL" {
		t.Fatalf("rows: %v", res.Rows)
	}
	// without the pk in the result the cells are not editable
	if _, err := res.EditTarget(0); !errors.Is(err, ErrKeyNotInRows) {
		t.Fatalf("no pk in result: %v", err)
	}
}

// Test opens then closes a connection with an explicit password; a wrong
// port must come back as an error.
func TestLiveConnectionTest(t *testing.T) {
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	c := config.Connection{Name: "probe", Host: "localhost", Port: 5432, User: os.Getenv("USER"), Database: "postgres"}
	if err := Test(context.Background(), c, ""); err != nil {
		t.Fatalf("a working connection should pass the test: %v", err)
	}
	c.Port = 1 // nothing listens there
	if err := Test(context.Background(), c, ""); err == nil {
		t.Fatal("an unreachable server should fail the test")
	}
}

func liveClient(t *testing.T) *Client {
	t.Helper()
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	c := config.Connection{Name: "local", Host: "localhost", Port: 5432, User: os.Getenv("USER")}
	client, err := Connect(context.Background(), c, "postgres")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { client.Close(context.Background()) })
	return client
}

// A canceled statement fails fast and leaves the session usable.
func TestLiveCancel(t *testing.T) {
	client := liveClient(t)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := client.Query(ctx, "SELECT pg_sleep(30)")
	if !IsCanceled(err) {
		t.Fatalf("expected a canceled statement, got %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("cancel took %s", d)
	}
	res, err := client.Query(context.Background(), "SELECT 1")
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("session unusable after cancel: %v", err)
	}
}

// MaxRows keeps the first rows only and the session stays usable, in and out
// of a transaction (where the statement must not be canceled).
func TestLiveMaxRows(t *testing.T) {
	client := liveClient(t)
	client.MaxRows = 10
	ctx := context.Background()
	res, err := client.Query(ctx, "SELECT g FROM generate_series(1, 5000000) g")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(res.Rows) != 10 || !res.Truncated || !res.IsSelect {
		t.Fatalf("rows=%d truncated=%v select=%v", len(res.Rows), res.Truncated, res.IsSelect)
	}
	res, err = client.Query(ctx, "SELECT g FROM generate_series(1, 10) g")
	if err != nil || len(res.Rows) != 10 || res.Truncated {
		t.Fatalf("exact fit: %v %+v", err, res)
	}
	if _, err := client.Query(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	if client.TxStatus() != TxActive {
		t.Fatalf("tx status %c", client.TxStatus())
	}
	if res, err = client.Query(ctx, "SELECT g FROM generate_series(1, 1000) g"); err != nil || !res.Truncated {
		t.Fatalf("in tx: %v", err)
	}
	if client.TxStatus() != TxActive {
		t.Fatalf("truncation aborted the transaction: %c", client.TxStatus())
	}
	// a failed transaction still accepts ROLLBACK through SetSearchPath + Query
	if _, err := client.Query(ctx, "SELECT 1/0"); err == nil {
		t.Fatal("expected an error")
	}
	if client.TxStatus() != TxFailed {
		t.Fatalf("tx status %c", client.TxStatus())
	}
	if err := client.SetSearchPath(ctx, "public"); err != nil {
		t.Fatalf("search_path in failed tx: %v", err)
	}
	if _, err := client.Query(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if client.TxStatus() != TxIdle {
		t.Fatalf("tx status %c", client.TxStatus())
	}
}

// A lost connection is reported as such and reopened by the next call.
func TestLiveReconnect(t *testing.T) {
	client := liveClient(t)
	ctx := context.Background()
	_ = client.conn.Close(ctx) // simulate a dropped connection
	res, err := client.Query(ctx, "SELECT 1")
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("no reconnection: %v", err)
	}
	// killed by the server while idle: the statement fails, the next one works
	killer := liveClient(t)
	pid, err := client.Query(ctx, "SELECT pg_backend_pid()")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := killer.Query(ctx, "SELECT pg_terminate_backend("+pid.Rows[0][0]+")"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := client.Query(ctx, "SELECT 1"); !errors.Is(err, ErrConnLost) {
		t.Fatalf("expected ErrConnLost, got %v", err)
	}
	if _, err := client.Query(ctx, "SELECT 1"); err != nil {
		t.Fatalf("no reconnection after a kill: %v", err)
	}
}

// read_only connections refuse writes.
func TestLiveReadOnly(t *testing.T) {
	if os.Getenv("PGAK_LIVE") != "1" {
		t.Skip("PGAK_LIVE != 1")
	}
	c := config.Connection{Name: "ro", Host: "localhost", Port: 5432, User: os.Getenv("USER"), ReadOnly: true}
	client, err := Connect(context.Background(), c, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close(context.Background())
	if _, err := client.Query(context.Background(), "CREATE TABLE pgak_ro_probe (id int)"); err == nil {
		t.Fatal("write accepted on a read-only connection")
	}
}

// LoadSchema on a throwaway schema: tables and views, columns with type,
// NOT NULL and primary key, and foreign keys in constraint order (a
// composite one included), seen from both sides.
func TestLiveLoadSchema(t *testing.T) {
	client := liveClient(t)
	ctx := context.Background()
	schema := fmt.Sprintf("pgak_schema_test_%d", os.Getpid())
	other := schema + "_b" // references the test schema from outside
	q, qo := QuoteIdent(schema), QuoteIdent(other)
	t.Cleanup(func() {
		_, _ = client.Query(context.Background(), "DROP SCHEMA IF EXISTS "+qo+", "+q+" CASCADE")
	})
	for _, s := range []string{q, qo} {
		if _, err := client.Query(ctx, "CREATE SCHEMA "+s); err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	for _, stmt := range []string{
		`CREATE TABLE ` + q + `.users (id int PRIMARY KEY, name varchar(20) NOT NULL, note text)`,
		`CREATE TABLE ` + q + `.shops (org int, code text, PRIMARY KEY (org, code))`,
		`CREATE TABLE ` + q + `.orders (id serial PRIMARY KEY, user_id int REFERENCES ` + q + `.users (id),
			shop_code text, shop_org int, FOREIGN KEY (shop_org, shop_code) REFERENCES ` + q + `.shops (org, code))`,
		`CREATE VIEW ` + q + `.big_orders AS SELECT id FROM ` + q + `.orders`,
		`CREATE TABLE ` + qo + `.fk_out (uid int REFERENCES ` + q + `.users (id))`,
	} {
		if _, err := client.Query(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	info, err := client.LoadSchema(ctx, schema)
	if err != nil {
		t.Fatalf("LoadSchema: %v", err)
	}
	tables, err := client.ListTables(ctx, schema)
	if err != nil {
		t.Fatalf("ListTables: %v", err)
	}
	if !reflect.DeepEqual(info.Tables, tables) || !reflect.DeepEqual(tables, []string{"big_orders", "orders", "shops", "users"}) {
		t.Fatalf("tables: %v, ListTables: %v", info.Tables, tables)
	}
	wantUsers := []Column{
		{Name: "id", Type: "integer", NotNull: true, PK: true},
		{Name: "name", Type: "character varying(20)", NotNull: true},
		{Name: "note", Type: "text"},
	}
	if !reflect.DeepEqual(info.Cols["users"], wantUsers) {
		t.Errorf("users columns: %+v", info.Cols["users"])
	}
	if cols := info.Cols["big_orders"]; len(cols) != 1 || cols[0].Name != "id" || cols[0].PK {
		t.Errorf("view columns: %+v", cols)
	}
	want := []ForeignKey{
		{Schema: schema, Table: "orders", Columns: []string{"shop_org", "shop_code"},
			RefSchema: schema, RefTable: "shops", RefColumns: []string{"org", "code"}},
		{Schema: schema, Table: "orders", Columns: []string{"user_id"},
			RefSchema: schema, RefTable: "users", RefColumns: []string{"id"}},
		{Schema: other, Table: "fk_out", Columns: []string{"uid"},
			RefSchema: schema, RefTable: "users", RefColumns: []string{"id"}},
	}
	got := append([]ForeignKey(nil), info.FKs...)
	sort.Slice(got, func(i, j int) bool {
		if got[i].Schema != got[j].Schema {
			return got[i].Schema == schema // the test schema first
		}
		return got[i].RefTable < got[j].RefTable
	})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FKs:\n got: %+v\nwant: %+v", got, want)
	}
}
