package db

import (
	"strings"
	"unicode"
)

type tokKind int

const (
	tokCode    tokKind = iota // anything else (one rune at a time)
	tokQuoted                 // 'literal', "identifier" or $tag$ body $tag$
	tokComment                // -- line or /* block */ comment
	tokSemi                   // top-level semicolon
)

// scan cuts a SQL script into runs [start, end) of rs: quoted text (single /
// double quotes with doubled-quote escapes, dollar-quoted strings), line
// comments, (nested) block comments, top-level semicolons and plain code.
// Unterminated quotes and comments swallow the rest of the script.
func scan(rs []rune, emit func(kind tokKind, start, end int)) {
	n := len(rs)
	for i := 0; i < n; i++ {
		c := rs[i]
		switch {
		case c == '\'' || c == '"':
			j := i + 1
			for j < n {
				if rs[j] == c {
					if j+1 < n && rs[j+1] == c { // doubled quote: escaped
						j += 2
						continue
					}
					break
				}
				j++
			}
			if j >= n {
				j = n - 1
			}
			emit(tokQuoted, i, j+1)
			i = j

		case c == '-' && i+1 < n && rs[i+1] == '-':
			j := i
			for j < n && rs[j] != '\n' {
				j++
			}
			emit(tokComment, i, j)
			i = j - 1

		case c == '/' && i+1 < n && rs[i+1] == '*':
			depth := 0
			j := i
			for j < n {
				if rs[j] == '/' && j+1 < n && rs[j+1] == '*' {
					depth++
					j += 2
					continue
				}
				if rs[j] == '*' && j+1 < n && rs[j+1] == '/' {
					depth--
					j += 2
					if depth == 0 {
						break
					}
					continue
				}
				j++
			}
			if j > n {
				j = n
			}
			emit(tokComment, i, j)
			i = j - 1

		case c == '$':
			tag, ok := dollarTag(rs, i)
			if !ok {
				emit(tokCode, i, i+1)
				continue
			}
			end := indexRunes(rs, i+len(tag), tag)
			if end < 0 {
				emit(tokQuoted, i, n)
				i = n
				continue
			}
			emit(tokQuoted, i, end+len(tag))
			i = end + len(tag) - 1

		case c == ';':
			emit(tokSemi, i, i+1)

		default:
			emit(tokCode, i, i+1)
		}
	}
}

// Span is a statement of a script: Text is trimmed, without its trailing
// semicolon; [Start, End) are the rune offsets of the chunk it was cut from
// (End is the offset of its semicolon, or the end of the script).
type Span struct {
	Start, End int
	Text       string
}

// StatementSpans splits a SQL script into individual statements on
// top-level semicolons. Semicolons inside single/double quotes,
// dollar-quoted strings ($$ … $$, $tag$ … $tag$), line comments (--) and
// (nested) block comments (/* … */) are ignored. Chunks made only of
// whitespace and comments are dropped.
func StatementSpans(sql string) []Span {
	rs := []rune(sql)
	var out []Span
	start, hasCode := 0, false
	flush := func(end int) {
		if hasCode {
			if s := strings.TrimSpace(string(rs[start:end])); s != "" {
				out = append(out, Span{Start: start, End: end, Text: s})
			}
		}
		start, hasCode = end+1, false
	}
	scan(rs, func(kind tokKind, a, b int) {
		switch kind {
		case tokSemi:
			flush(a)
		case tokQuoted:
			hasCode = true
		case tokCode:
			if !unicode.IsSpace(rs[a]) {
				hasCode = true
			}
		}
	})
	if start <= len(rs) {
		flush(len(rs))
	}
	return out
}

// SplitStatements returns the statements of a script (see StatementSpans).
func SplitStatements(sql string) []string {
	var out []string
	for _, sp := range StatementSpans(sql) {
		out = append(out, sp.Text)
	}
	return out
}

// StatementAt returns the statement under the rune offset off: the one whose
// chunk (semicolon included) holds it, else the next one, else the last one.
// It returns "" when the script has no statement.
func StatementAt(sql string, off int) string {
	spans := StatementSpans(sql)
	for _, sp := range spans {
		if off <= sp.End {
			return sp.Text
		}
	}
	if len(spans) > 0 {
		return spans[len(spans)-1].Text
	}
	return ""
}

// keywords returns the upper-cased words of a statement found outside
// quotes and comments.
func keywords(sql string) []string {
	rs := []rune(sql)
	var sb strings.Builder
	scan(rs, func(kind tokKind, a, b int) {
		if kind == tokCode && (unicode.IsLetter(rs[a]) || unicode.IsDigit(rs[a]) || rs[a] == '_') {
			sb.WriteRune(unicode.ToUpper(rs[a]))
		} else {
			sb.WriteByte(' ')
		}
	})
	return strings.Fields(sb.String())
}

// Danger tells why a statement is destructive ("" when it is not): DROP,
// TRUNCATE, ALTER … DROP, or a DELETE / UPDATE without a WHERE clause. It is
// a keyword heuristic meant to catch slips, not a SQL parser.
func Danger(stmt string) string {
	words := keywords(stmt)
	if len(words) == 0 {
		return ""
	}
	has := func(w string) bool {
		for _, x := range words {
			if x == w {
				return true
			}
		}
		return false
	}
	first := words[0]
	switch first {
	case "DROP", "TRUNCATE":
		return first
	case "ALTER":
		if has("DROP") {
			return "ALTER … DROP"
		}
		return ""
	case "DELETE", "UPDATE":
		if !has("WHERE") {
			return first + " … (no WHERE)"
		}
		return ""
	case "WITH": // data-modifying CTE or main statement
		for i, w := range words {
			if w != "DELETE" && w != "UPDATE" {
				continue
			}
			// SELECT … FOR UPDATE, ON CONFLICT DO UPDATE are not bulk writes
			if w == "UPDATE" && i > 0 && (words[i-1] == "FOR" || words[i-1] == "DO" || words[i-1] == "KEY") {
				continue
			}
			if !has("WHERE") {
				return w + " … (no WHERE)"
			}
		}
	}
	return ""
}

// dollarTag returns the dollar-quote tag ($$ or $tag$) starting at rs[i].
func dollarTag(rs []rune, i int) ([]rune, bool) {
	j := i + 1
	for j < len(rs) && rs[j] != '$' {
		r := rs[j]
		if j == i+1 {
			if !(unicode.IsLetter(r) || r == '_') {
				return nil, false
			}
		} else if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
			return nil, false
		}
		j++
	}
	if j >= len(rs) {
		return nil, false
	}
	return rs[i : j+1], true
}

// indexRunes returns the index of the first occurrence of sub in rs at or
// after from, or -1.
func indexRunes(rs []rune, from int, sub []rune) int {
	for i := from; i+len(sub) <= len(rs); i++ {
		match := true
		for k := range sub {
			if rs[i+k] != sub[k] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// ReadsOnly reports whether a statement only reads: SELECT, VALUES, TABLE,
// or a WITH query without a data-modifying part. Same keyword heuristic as
// Danger (a function called by a SELECT can still write).
func ReadsOnly(stmt string) bool {
	words := keywords(stmt)
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case "SELECT", "VALUES", "TABLE":
		for _, w := range words {
			if w == "INTO" { // SELECT … INTO creates a table
				return false
			}
		}
		return true
	case "WITH":
		for _, w := range words {
			switch w {
			case "INSERT", "DELETE", "MERGE", "INTO":
				return false
			}
		}
		for i, w := range words {
			if w == "UPDATE" && (i == 0 || words[i-1] != "FOR") {
				return false
			}
		}
		return true
	}
	return false
}

// CommentMask reports, for each rune of a script, whether it is inside a
// comment. A comment written inside a dollar-quoted body is part of that
// quoted text, not a comment of the script.
func CommentMask(rs []rune) []bool {
	mask := make([]bool, len(rs))
	scan(rs, func(kind tokKind, a, b int) {
		if kind == tokComment {
			for i := a; i < b && i < len(mask); i++ {
				mask[i] = true
			}
		}
	})
	return mask
}

// CodeMask reports, for each rune of a script, whether it is plain code:
// outside quoted text (strings, quoted identifiers, dollar-quoted bodies)
// and comments. Semicolons are code.
func CodeMask(rs []rune) []bool {
	mask := make([]bool, len(rs))
	scan(rs, func(kind tokKind, a, b int) {
		if kind == tokCode || kind == tokSemi {
			for i := a; i < b && i < len(mask); i++ {
				mask[i] = true
			}
		}
	})
	return mask
}
