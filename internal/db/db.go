package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Weldd2/pgak/internal/config"
)

// Result holds the outcome of a query.
type Result struct {
	Columns  []string
	Rows     [][]string
	Affected int64
	Duration time.Duration
	IsSelect bool
	// Truncated is set when the statement returned more than Client.MaxRows
	// rows: only the first MaxRows are kept.
	Truncated bool

	// Origin of each column and the referenced tables, for cell editing
	// (see EditTarget). Tables is nil when the lookup failed.
	Sources []ColumnSource
	Tables  map[uint32]Table
	Types   []uint32 // data type OID of each column
}

// Client wraps a single pgx connection to one database. Its methods are
// serialized: a pgx connection cannot run two statements at once.
type Client struct {
	mu       sync.Mutex
	conn     *pgx.Conn
	dsn      string
	Conn     config.Connection
	Database string

	// MaxRows caps the rows kept by Query (0 = no limit).
	MaxRows int
}

// ErrConnLost wraps the error of a statement that failed because the
// connection died. The next call reconnects.
var ErrConnLost = errors.New("connection lost")

// Transaction states reported by TxStatus (same bytes as the protocol).
const (
	TxIdle   byte = 'I'
	TxActive byte = 'T'
	TxFailed byte = 'E'
)

// Connect opens a connection to the given database of a saved connection.
func Connect(ctx context.Context, c config.Connection, database string) (*Client, error) {
	return connect(ctx, c, database, c.DSN(database))
}

// Test checks that a connection being edited actually opens, with the given
// password (the one typed in the form, not saved yet).
func Test(ctx context.Context, c config.Connection, password string) error {
	client, err := connect(ctx, c, "", c.DSNWith("", password))
	if err != nil {
		return err
	}
	client.Close(ctx)
	return nil
}

func connect(ctx context.Context, c config.Connection, database, dsn string) (*Client, error) {
	conn, db, err := open(ctx, c, dsn)
	if err != nil {
		return nil, err
	}
	if database != "" {
		db = database
	}
	return &Client{conn: conn, dsn: dsn, Conn: c, Database: db}, nil
}

// open dials the server. A canceled context sends a cancel request to the
// server instead of closing the connection (pgx's default), so that a
// canceled statement leaves the session usable.
func open(ctx context.Context, c config.Connection, dsn string) (*pgx.Conn, string, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, "", err
	}
	cfg.BuildContextWatcherHandler = func(pc *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{
			Conn:               pc,
			CancelRequestDelay: 0,
			DeadlineDelay:      5 * time.Second, // fallback: the server does not answer
		}
	}
	if c.ReadOnly {
		// a guard against accidents, not a security boundary: every
		// transaction of the session starts read-only
		cfg.RuntimeParams["default_transaction_read_only"] = "on"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, "", err
	}
	return conn, cfg.Database, nil
}

func (c *Client) Close(ctx context.Context) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		_ = c.conn.Close(ctx)
	}
}

// ensure reopens the connection when it was lost. Callers hold c.mu.
func (c *Client) ensure(ctx context.Context) error {
	if c.conn != nil && !c.conn.IsClosed() {
		return nil
	}
	conn, _, err := open(ctx, c.Conn, c.dsn)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConnLost, err)
	}
	c.conn = conn
	return nil
}

// lost marks err as a lost connection when the statement killed it.
func (c *Client) lost(err error) error {
	if err != nil && c.conn.IsClosed() && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %v", ErrConnLost, err)
	}
	return err
}

// TxStatus reports the transaction state of the session (TxIdle, TxActive
// or TxFailed).
func (c *Client) TxStatus() byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.txStatus()
}

func (c *Client) txStatus() byte {
	if c.conn == nil || c.conn.IsClosed() {
		return TxIdle
	}
	return c.conn.PgConn().TxStatus()
}

// SetSearchPath sets the session search_path to the given schema.
func (c *Client) SetSearchPath(ctx context.Context, schema string) error {
	if schema == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensure(ctx); err != nil {
		return err
	}
	// a failed transaction refuses everything but ROLLBACK: leave it alone so
	// that the user's ROLLBACK can go through
	if c.txStatus() == TxFailed {
		return nil
	}
	_, err := c.conn.Exec(ctx, "SET search_path TO "+QuoteIdent(schema))
	return c.lost(err)
}

// textFormat asks the server for the text representation of every column:
// values are displayed exactly as psql does (arrays as {1,2}, json, numeric,
// timestamps…) and can be sent back as-is when a cell is edited.
var textFormat = pgx.QueryResultFormats{pgx.TextFormatCode}

// Query runs an arbitrary SQL statement and renders every value as a string.
// At most MaxRows rows are kept (Result.Truncated tells when some were left).
// Canceling ctx cancels the statement on the server; the session stays usable.
func (c *Client) Query(ctx context.Context, sql string) (*Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensure(ctx); err != nil {
		return nil, err
	}
	start := time.Now()
	inTx := c.txStatus() != TxIdle
	rows, err := c.conn.Query(ctx, sql, textFormat)
	if err != nil {
		return nil, c.lost(err)
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	cols := make([]string, len(fields))
	sources := make([]ColumnSource, len(fields))
	types := make([]uint32, len(fields))
	for i, f := range fields {
		types[i] = f.DataTypeOID
		cols[i] = f.Name
		sources[i] = ColumnSource{TableOID: f.TableOID, AttNum: f.TableAttributeNumber}
	}

	var out [][]string
	truncated := false
	for rows.Next() {
		if c.MaxRows > 0 && len(out) >= c.MaxRows {
			truncated = true
			break
		}
		raw := rows.RawValues()
		row := make([]string, len(raw))
		for i, v := range raw {
			row[i] = renderText(v, fields[i].DataTypeOID)
		}
		out = append(out, row)
	}
	if truncated {
		// Stop the server from sending the rest. Not inside a transaction: a
		// canceled statement would abort it, so the rows are drained instead.
		if !inTx {
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = c.conn.PgConn().CancelRequest(cctx)
			cancel()
		}
		rows.Close()
		if err := rows.Err(); err != nil && !isCanceled(err) {
			return nil, c.lost(err)
		}
	} else if err := rows.Err(); err != nil {
		return nil, c.lost(err)
	}
	tag := rows.CommandTag()
	rows.Close() // the connection must be free before the catalog lookups
	res := &Result{
		Columns:   cols,
		Rows:      out,
		Affected:  tag.RowsAffected(),
		Duration:  time.Since(start),
		IsSelect:  tag.Select() || truncated,
		Truncated: truncated,
		Sources:   sources,
		Types:     types,
	}
	// best effort: without table info the cells are simply not editable
	if tables, err := c.loadTables(ctx, sources); err == nil {
		res.Tables = tables
	}
	return res, nil
}

// isCanceled reports whether err is the server refusing a statement because
// it was canceled (SQLSTATE 57014).
func isCanceled(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "57014"
}

// IsCanceled reports whether err comes from a canceled statement: either the
// context was canceled or the server acknowledged the cancel request.
func IsCanceled(err error) bool {
	return errors.Is(err, context.Canceled) || isCanceled(err)
}

// renderText turns the server text representation of a value into the
// displayed string. NULL is shown as NULL, booleans as true/false.
func renderText(raw []byte, oid uint32) string {
	if raw == nil {
		return NullLiteral
	}
	if oid == pgtype.BoolOID {
		switch string(raw) {
		case "t":
			return "true"
		case "f":
			return "false"
		}
	}
	return string(raw)
}

// ListDatabases returns non-template databases.
func (c *Client) ListDatabases(ctx context.Context) ([]string, error) {
	return c.listStrings(ctx,
		`SELECT datname FROM pg_database WHERE NOT datistemplate ORDER BY datname`)
}

// ListSchemas returns user-visible schemas.
func (c *Client) ListSchemas(ctx context.Context) ([]string, error) {
	return c.listStrings(ctx,
		`SELECT nspname FROM pg_namespace
		 WHERE nspname NOT LIKE 'pg\_%' AND nspname <> 'information_schema'
		 ORDER BY nspname`)
}

// ListTables returns tables and views of a schema.
func (c *Client) ListTables(ctx context.Context, schema string) ([]string, error) {
	return c.listStrings(ctx,
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = $1 ORDER BY table_name`, schema)
}

// ListColumns returns the distinct column names of all tables of a schema
// (used for query autocompletion).
func (c *Client) ListColumns(ctx context.Context, schema string) ([]string, error) {
	return c.listStrings(ctx,
		`SELECT DISTINCT column_name FROM information_schema.columns
		 WHERE table_schema = $1 ORDER BY column_name`, schema)
}

// ListTableColumns returns the columns of every table and view of a schema,
// in table order (used for query autocompletion).
func (c *Client) ListTableColumns(ctx context.Context, schema string) (map[string][]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := c.conn.Query(ctx,
		`SELECT table_name, column_name FROM information_schema.columns
		 WHERE table_schema = $1 ORDER BY table_name, ordinal_position`, schema)
	if err != nil {
		return nil, c.lost(err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var t, col string
		if err := rows.Scan(&t, &col); err != nil {
			return nil, err
		}
		out[t] = append(out[t], col)
	}
	return out, rows.Err()
}

func (c *Client) listStrings(ctx context.Context, sql string, args ...any) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := c.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, c.lost(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ColumnsQuery returns the SQL used to describe a table's columns.
func ColumnsQuery(schema, table string) string {
	return fmt.Sprintf(`SELECT column_name, data_type, is_nullable, column_default
FROM information_schema.columns
WHERE table_schema = '%s' AND table_name = '%s'
ORDER BY ordinal_position`, escapeLiteral(schema), escapeLiteral(table))
}

// IndexesQuery returns the SQL used to list a table's indexes.
func IndexesQuery(schema, table string) string {
	return fmt.Sprintf(`SELECT indexname, indexdef
FROM pg_indexes
WHERE schemaname = '%s' AND tablename = '%s'
ORDER BY indexname`, escapeLiteral(schema), escapeLiteral(table))
}

// QuoteIdent quotes an identifier for safe interpolation in generated SQL.
func QuoteIdent(s string) string {
	out := `"`
	for _, r := range s {
		if r == '"' {
			out += `""`
		} else {
			out += string(r)
		}
	}
	return out + `"`
}

func escapeLiteral(s string) string {
	out := ""
	for _, r := range s {
		if r == '\'' {
			out += "''"
		} else {
			out += string(r)
		}
	}
	return out
}
