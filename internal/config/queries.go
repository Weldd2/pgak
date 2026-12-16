package config

import (
	"encoding/json"
	"strings"
)

// SavedQuery is a favorite query, called from the editor as @name(args).
// Its SQL refers to its parameters as :name.
type SavedQuery struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Params declares the parameters, in call order: "user_id", or
	// "limit=100" for a parameter with a default. Left out, they are the
	// :name placeholders of the SQL, in order of first appearance.
	Params []string `json:"params,omitempty"`
	// Connections restricts the query to these saved connections (empty:
	// available on every connection).
	Connections []string `json:"connections,omitempty"`
	SQL         SQLText  `json:"sql"`
}

// SQLText is a SQL text of the config file. A multi-line text is written as
// an array of lines, easier to read and edit by hand than a string full of
// \n; both forms are read.
type SQLText string

func (s SQLText) MarshalJSON() ([]byte, error) {
	if !strings.Contains(string(s), "\n") {
		return json.Marshal(string(s))
	}
	return json.Marshal(strings.Split(string(s), "\n"))
}

func (s *SQLText) UnmarshalJSON(data []byte) error {
	var lines []string
	if err := json.Unmarshal(data, &lines); err == nil {
		*s = SQLText(strings.Join(lines, "\n"))
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	*s = SQLText(text)
	return nil
}

// Global reports whether the query is available on every connection.
func (q SavedQuery) Global() bool { return len(q.Connections) == 0 }

// AppliesTo reports whether the query is available on a connection.
func (q SavedQuery) AppliesTo(conn string) bool {
	if q.Global() {
		return true
	}
	for _, c := range q.Connections {
		if c == conn {
			return true
		}
	}
	return false
}

// overlaps reports whether two queries are available on a same connection
// with the same precedence: both global, or both bound to a same
// connection. A query bound to a connection may share its name with a
// global one, which it overrides there.
func (q SavedQuery) overlaps(o SavedQuery) bool {
	if q.Global() || o.Global() {
		return q.Global() && o.Global()
	}
	for _, c := range q.Connections {
		if o.AppliesTo(c) {
			return true
		}
	}
	return false
}

// ResolveQuery finds the query called name on a connection: one bound to
// that connection first, else a global one. It returns its index in
// Queries, -1 when there is none.
func (cfg *Config) ResolveQuery(name, conn string) int {
	global := -1
	for i, q := range cfg.Queries {
		if q.Name != name {
			continue
		}
		switch {
		case q.Global():
			if global < 0 {
				global = i
			}
		case q.AppliesTo(conn):
			return i
		}
	}
	return global
}

// QueryConflict returns the index of a query other than the one at index
// skip (-1: none) that would be shadowed by q or shadow it: same name, on a
// same connection. -1 when there is none.
func (cfg *Config) QueryConflict(q SavedQuery, skip int) int {
	for i, o := range cfg.Queries {
		if i != skip && o.Name == q.Name && q.overlaps(o) {
			return i
		}
	}
	return -1
}

// PutQuery replaces the query at index i, or appends q when i is out of
// range (a new query). It returns the index of q.
func (cfg *Config) PutQuery(i int, q SavedQuery) int {
	if i >= 0 && i < len(cfg.Queries) {
		cfg.Queries[i] = q
		return i
	}
	cfg.Queries = append(cfg.Queries, q)
	return len(cfg.Queries) - 1
}

// DeleteQuery removes the query at index i.
func (cfg *Config) DeleteQuery(i int) {
	if i >= 0 && i < len(cfg.Queries) {
		cfg.Queries = append(cfg.Queries[:i], cfg.Queries[i+1:]...)
	}
}

// RenameConnectionInQueries follows a renamed connection in the queries
// bound to it.
func (cfg *Config) RenameConnectionInQueries(oldName, newName string) {
	for _, q := range cfg.Queries {
		for i, c := range q.Connections {
			if c == oldName {
				q.Connections[i] = newName
			}
		}
	}
}
