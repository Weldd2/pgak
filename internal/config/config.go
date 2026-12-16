package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Connection describes a saved postgres connection.
// The password is never stored in the config file: it lives in the OS
// keychain (see secret.go). PasswordEnv is the legacy alternative: the name of
// an environment variable containing the password, used when the keychain has
// no entry (handy for CI / headless machines).
type Connection struct {
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	PasswordEnv string `json:"password_env,omitempty"`
	Database    string `json:"database,omitempty"`
	SSLMode     string `json:"sslmode,omitempty"`

	// Color tints the header when the connection is open, to tell
	// environments apart at a glance: red, orange, yellow, green, blue or
	// purple.
	Color string `json:"color,omitempty"`
	// ReadOnly opens every transaction read-only: writes are refused by the
	// server.
	ReadOnly bool `json:"read_only,omitempty"`
	// Confirm asks before running a destructive statement (DROP, TRUNCATE,
	// UPDATE / DELETE without WHERE…).
	Confirm bool `json:"confirm,omitempty"`
}

// Password resolves the password: keychain first, then PasswordEnv.
func (c Connection) Password() string {
	if pw := StoredPassword(c.Name); pw != "" {
		return pw
	}
	if c.PasswordEnv == "" {
		return ""
	}
	return os.Getenv(c.PasswordEnv)
}

// DSN builds a connection string for the given database (falls back to the
// connection's default database, then to "postgres"). Values are quoted so
// spaces and special characters are safe.
func (c Connection) DSN(database string) string {
	return c.DSNWith(database, c.Password())
}

// DSNWith is DSN with an explicit password instead of the stored one: used
// to test a connection being edited, before anything is saved.
func (c Connection) DSNWith(database, password string) string {
	db := database
	if db == "" {
		db = c.Database
	}
	if db == "" {
		db = "postgres"
	}
	port := c.Port
	if port == 0 {
		port = 5432
	}
	ssl := c.SSLMode
	if ssl == "" {
		ssl = "prefer"
	}
	parts := []string{
		kv("host", c.Host),
		kv("port", fmt.Sprintf("%d", port)),
		kv("user", c.User),
		kv("dbname", db),
		kv("sslmode", ssl),
	}
	if password != "" {
		parts = append(parts, kv("password", password))
	}
	return strings.Join(parts, " ")
}

// kv renders a key=value DSN pair, quoting the value when needed.
func kv(k, v string) string {
	if v == "" || strings.ContainsAny(v, " '\\") {
		v = "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
	}
	return k + "=" + v
}

type Config struct {
	Connections []Connection `json:"connections"`
	Language    string       `json:"language,omitempty"` // "en" or "fr", defaults to "en"
	// MaxRows caps the rows loaded per statement (0 = DefaultMaxRows,
	// negative = no limit).
	MaxRows int `json:"max_rows,omitempty"`
	// ExportDir is where result exports are written (default: the working
	// directory). A leading ~/ is the home directory.
	ExportDir string `json:"export_dir,omitempty"`
	// Queries are the saved (favorite) queries, called as @name(args) from
	// the editor (see queries.go).
	Queries []SavedQuery `json:"queries,omitempty"`
}

// DefaultMaxRows is the row cap applied when max_rows is not set.
const DefaultMaxRows = 10000

// RowLimit resolves MaxRows: 0 means no limit.
func (cfg *Config) RowLimit() int {
	switch {
	case cfg.MaxRows == 0:
		return DefaultMaxRows
	case cfg.MaxRows < 0:
		return 0
	}
	return cfg.MaxRows
}

func dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "pgak"), nil
}

// Path returns the config file path (~/.config/pgak/config.json on linux,
// ~/Library/Application Support/pgak/config.json on macOS unless XDG set).
func Path() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.json"), nil
}

// HistoryPath returns the query history file path.
func HistoryPath() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "history.json"), nil
}

// UsagePath returns the table usage file path (favorite tables).
func UsagePath() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "usage.json"), nil
}

// LogPath returns the log file path.
func LogPath() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "pgak.log"), nil
}

// Load reads the config file. A missing file yields an empty config.
func Load() (*Config, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return &Config{}, nil
		}
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("invalid config (%s): %w", p, err)
	}
	return &cfg, nil
}

// Save writes the config file, creating the directory if needed.
func (cfg *Config) Save() error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(data, '\n'), 0o600)
}

// Upsert inserts or replaces a connection by name (oldName = previous name,
// empty for a new connection).
func (cfg *Config) Upsert(oldName string, c Connection) {
	if oldName != "" {
		for i := range cfg.Connections {
			if cfg.Connections[i].Name == oldName {
				cfg.Connections[i] = c
				return
			}
		}
	}
	cfg.Connections = append(cfg.Connections, c)
}

// Delete removes a connection by name.
func (cfg *Config) Delete(name string) {
	out := cfg.Connections[:0]
	for _, c := range cfg.Connections {
		if c.Name != name {
			out = append(out, c)
		}
	}
	cfg.Connections = out
}

// Get returns a connection by name.
func (cfg *Config) Get(name string) (Connection, bool) {
	for _, c := range cfg.Connections {
		if c.Name == name {
			return c, true
		}
	}
	return Connection{}, false
}
