package db

import (
	"strings"
	"unicode"
)

// Light SQL analysis for the editor and the usage statistics: which tables
// a statement reads or writes, and what kind of name the cursor expects.
// Like Danger, it is a keyword heuristic over the scan tokens, not a parser.

// TableRef is a table named by a statement. Unquoted identifiers are folded
// to lower case, quoted ones are kept as written (unquoted).
type TableRef struct {
	Schema string // "" when the name is not qualified
	Name   string
	Alias  string // "" without alias
}

// Clause is the kind of name expected at a position of a statement.
type Clause int

const (
	ClauseOther  Clause = iota // nothing specific (alias, literal, keyword, …)
	ClauseTable                // a table name
	ClauseJoinOn               // the first operand of a JOIN … ON condition
	ClauseColumn               // a column or an expression
)

type ctokKind int

const (
	ctWord   ctokKind = iota // unquoted word: letters, digits, _ and $
	ctQIdent                 // "quoted identifier"
	ctDot
	ctComma
	ctLParen
	ctRParen
	ctSemi
	ctLit   // 'string' or $$ body $$
	ctPunct // any other symbol (operators, *, …)
)

// ctok is a token of the context analysis. text is the folded identifier
// (lower case for words, unquoted for quoted identifiers); up is the upper
// case word, set for ctWord only, to compare with keywords.
type ctok struct {
	kind       ctokKind
	text, up   string
	start, end int // rune offsets
}

func (t ctok) kw(words ...string) bool {
	if t.kind != ctWord {
		return false
	}
	for _, w := range words {
		if t.up == w {
			return true
		}
	}
	return false
}

func (t ctok) ident() bool { return t.kind == ctWord || t.kind == ctQIdent }

// ctokens cuts a statement into context tokens, skipping comments and
// whitespace.
func ctokens(rs []rune) []ctok {
	var out []ctok
	wordStart := -1
	flush := func(end int) {
		if wordStart >= 0 {
			w := string(rs[wordStart:end])
			out = append(out, ctok{kind: ctWord, text: strings.ToLower(w), up: strings.ToUpper(w), start: wordStart, end: end})
			wordStart = -1
		}
	}
	scan(rs, func(kind tokKind, a, b int) {
		if kind == tokCode && isWordRune(rs[a]) {
			if wordStart < 0 {
				wordStart = a
			}
			return
		}
		flush(a)
		switch kind {
		case tokQuoted:
			if rs[a] == '"' {
				out = append(out, ctok{kind: ctQIdent, text: unquoteIdent(rs[a:b]), start: a, end: b})
			} else {
				out = append(out, ctok{kind: ctLit, start: a, end: b})
			}
		case tokSemi:
			out = append(out, ctok{kind: ctSemi, start: a, end: b})
		case tokCode:
			k := ctPunct
			switch rs[a] {
			case '.':
				k = ctDot
			case ',':
				k = ctComma
			case '(':
				k = ctLParen
			case ')':
				k = ctRParen
			}
			if !unicode.IsSpace(rs[a]) {
				out = append(out, ctok{kind: k, text: string(rs[a]), start: a, end: b})
			}
		}
	})
	flush(len(rs))
	return out
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$'
}

// unquoteIdent strips the double quotes of an identifier ("" → "). An
// unterminated identifier keeps everything after its opening quote.
func unquoteIdent(rs []rune) string {
	s := string(rs[1:])
	if strings.HasSuffix(s, `"`) && closedQuote(rs) {
		s = s[:len(s)-1]
	}
	return strings.ReplaceAll(s, `""`, `"`)
}

// closedQuote reports whether a quoted token ('…' or "…") as cut by scan
// has its closing quote: the run of quotes ending it is odd (an even run is
// made of escaped quotes).
func closedQuote(rs []rune) bool {
	q := rs[0]
	run := 0
	for i := len(rs) - 1; i >= 1 && rs[i] == q; i-- {
		run++
	}
	return run%2 == 1
}

// notAlias are the words that end a table reference instead of naming its
// alias.
var notAlias = map[string]bool{
	"WHERE": true, "ON": true, "USING": true, "JOIN": true, "INNER": true,
	"LEFT": true, "RIGHT": true, "FULL": true, "CROSS": true, "NATURAL": true,
	"OUTER": true, "SET": true, "VALUES": true, "SELECT": true, "GROUP": true,
	"ORDER": true, "HAVING": true, "LIMIT": true, "OFFSET": true, "UNION": true,
	"INTERSECT": true, "EXCEPT": true, "RETURNING": true, "WINDOW": true,
	"FOR": true, "DEFAULT": true, "OVERRIDING": true, "AS": true, "FROM": true,
	"INTO": true, "TABLESAMPLE": true, "FETCH": true, "LATERAL": true,
	"WITH": true, "DO": true, "WHEN": true, "QUERY": true, "ONLY": true,
}

// TablesIn returns the tables named by a statement, in order of
// appearance: the (optionally qualified, quoted or not) identifier after
// FROM, JOIN, UPDATE and INTO, with every item of a FROM comma list, an
// optional ONLY before the name and an optional alias (with or without AS)
// after it. Subqueries (FROM ( … )) and function calls
// (FROM generate_series( … )) are skipped. A FROM inside parentheses counts
// only when that level holds a SELECT / DELETE (so EXTRACT(year FROM ts) or
// SUBSTRING(s FROM 2) name no table); UPDATE after FOR / DO / KEY (locking
// clauses, ON CONFLICT DO UPDATE) is ignored, as is IS DISTINCT FROM. CTE
// names are reported like tables.
func TablesIn(stmt string) []TableRef {
	var out []TableRef
	tablesIn(ctokens([]rune(stmt)), true, &out)
	return out
}

// tablesIn appends the tables named by toks to out. top tells whether the
// outermost level is a query (false for the inside of a parenthesized
// group, until a query keyword shows up).
func tablesIn(toks []ctok, top bool, out *[]TableRef) {
	// query[d]: the paren level d holds a query keyword
	query := []bool{top}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.kind {
		case ctLParen:
			query = append(query, false)
			continue
		case ctRParen:
			if len(query) > 1 {
				query = query[:len(query)-1]
			}
			continue
		case ctWord:
		default:
			continue
		}
		var prev ctok
		if i > 0 {
			prev = toks[i-1]
		}
		switch t.up {
		case "SELECT", "DELETE", "INSERT", "WITH", "VALUES", "TABLE":
			query[len(query)-1] = true
		case "FROM":
			if !query[len(query)-1] || prev.kw("DISTINCT") {
				continue
			}
			i = tableList(toks, i+1, true, true, out) - 1
		case "JOIN":
			i = tableList(toks, i+1, false, true, out) - 1
		case "UPDATE":
			if prev.kw("FOR", "DO", "KEY") {
				continue
			}
			query[len(query)-1] = true
			i = tableList(toks, i+1, false, false, out) - 1
		case "INTO":
			i = tableList(toks, i+1, false, false, out) - 1
		}
	}
}

// tableList reads the table reference(s) starting at toks[i] and returns
// the index of the first token it did not consume. list: a comma goes on
// to the next item (FROM). callable: a name followed by '(' is a function
// call, not a table (FROM / JOIN; INTO t ( … ) is a column list).
func tableList(toks []ctok, i int, list, callable bool, out *[]TableRef) int {
	for {
		for i < len(toks) && toks[i].kw("ONLY", "LATERAL") {
			i++
		}
		if i >= len(toks) {
			return i
		}
		var ref TableRef
		named := false
		switch {
		case toks[i].kind == ctLParen: // subquery or parenthesized join
			end := skipGroup(toks, i)
			tablesIn(toks[i+1:groupEnd(toks, end)], false, out)
			i = end
		case toks[i].ident() && !(toks[i].kind == ctWord && notAlias[toks[i].up]):
			var parts []string
			parts, i = nameChain(toks, i)
			if callable && i < len(toks) && toks[i].kind == ctLParen {
				end := skipGroup(toks, i) // function call: its arguments may hold subqueries
				tablesIn(toks[i+1:groupEnd(toks, end)], false, out)
				i = end
			} else {
				named = true
				ref.Name = parts[len(parts)-1]
				if len(parts) > 1 {
					ref.Schema = parts[len(parts)-2]
				}
			}
		default:
			return i
		}
		if i < len(toks) && toks[i].kind == ctPunct && toks[i].text == "*" { // ONLY-less inheritance marker
			i++
		}
		if i < len(toks) && toks[i].kw("AS") {
			i++
		}
		if i < len(toks) && toks[i].ident() && !(toks[i].kind == ctWord && notAlias[toks[i].up]) {
			ref.Alias = toks[i].text
			i++
			if i < len(toks) && toks[i].kind == ctLParen { // alias column list: t AS x(a, b)
				i = skipGroup(toks, i)
			}
		}
		if named {
			*out = append(*out, ref)
		}
		if !list || i >= len(toks) || toks[i].kind != ctComma {
			return i
		}
		i++
	}
}

// groupEnd returns the end of the inside of a group that skipGroup ended at
// end: before its closing parenthesis, if any.
func groupEnd(toks []ctok, end int) int {
	if end > 0 && end <= len(toks) && toks[end-1].kind == ctRParen {
		return end - 1
	}
	return end
}

// nameChain reads ident (. ident)* at toks[i] and returns its parts and the
// index after it.
func nameChain(toks []ctok, i int) ([]string, int) {
	parts := []string{toks[i].text}
	i++
	for i+1 < len(toks) && toks[i].kind == ctDot && toks[i+1].ident() &&
		toks[i].start == toks[i-1].end && toks[i+1].start == toks[i].end {
		parts = append(parts, toks[i+1].text)
		i += 2
	}
	return parts, i
}

// skipGroup returns the index after the parenthesized group opening at
// toks[i] (or len(toks) when it is not closed).
func skipGroup(toks []ctok, i int) int {
	depth := 0
	for ; i < len(toks); i++ {
		switch toks[i].kind {
		case ctLParen:
			depth++
		case ctRParen:
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return i
}

// clauseWords map the keywords ClauseAt stops at to what they expect after
// them (ClauseOther for FROM-like keywords followed by something: the
// cursor is past the table name).
var clauseWords = map[string]Clause{
	"SELECT": ClauseColumn, "WHERE": ClauseColumn, "AND": ClauseColumn,
	"OR": ClauseColumn, "NOT": ClauseColumn, "BY": ClauseColumn,
	"SET": ClauseColumn, "HAVING": ClauseColumn, "RETURNING": ClauseColumn,
	"DISTINCT": ClauseColumn, "CASE": ClauseColumn, "WHEN": ClauseColumn,
	"THEN": ClauseColumn, "ELSE": ClauseColumn, "USING": ClauseColumn, "ON": ClauseColumn,
	"FROM": ClauseOther, "JOIN": ClauseOther, "UPDATE": ClauseOther,
	"INTO": ClauseOther, "TABLE": ClauseOther, "TRUNCATE": ClauseOther,
	"LIMIT": ClauseOther, "OFFSET": ClauseOther, "VALUES": ClauseOther,
	"CONFLICT": ClauseOther, "DO": ClauseOther, "INSERT": ClauseOther,
	"DELETE": ClauseOther, "CREATE": ClauseOther, "ALTER": ClauseOther,
	"DROP": ClauseOther, "WITH": ClauseOther, "UNION": ClauseOther,
	"INTERSECT": ClauseOther, "EXCEPT": ClauseOther, "FETCH": ClauseOther,
	"FOR": ClauseOther, "WINDOW": ClauseOther, "EXPLAIN": ClauseOther,
}

// ClauseAt tells what kind of name is expected at the rune offset off of a
// statement:
//
//   - inside a 'string', a $$ body $$ or a comment: ClauseOther. Inside a
//     "quoted identifier", it is the identifier being typed (see below);
//   - the identifier under or just before the cursor (with its qualifier,
//     as in public.us|) is the one being typed: it is ignored, the clause
//     comes from what precedes it;
//   - right after FROM, JOIN, UPDATE, INTO, TABLE, TRUNCATE (optionally
//     followed by ONLY): ClauseTable;
//   - right after a comma of a FROM list (FROM a x, |): ClauseTable;
//   - after JOIN <table> [[AS] alias] ON, with nothing or only "(" between
//     ON and the cursor: ClauseJoinOn;
//   - right after AS: ClauseOther (an alias is being named);
//   - otherwise the last keyword before the cursor, at the cursor's
//     parenthesis level or an enclosing one (closed groups are skipped),
//     decides: SELECT, WHERE, AND, OR, NOT, BY, SET, HAVING, RETURNING,
//     DISTINCT, CASE, WHEN, THEN, ELSE, USING and the ON of a join (past
//     its first operand) give ClauseColumn, as does the column list of
//     INSERT INTO t ( |; FROM / JOIN / … followed by something (past the
//     table name), LIMIT, VALUES, a non-join ON and the other statement
//     keywords give ClauseOther; no keyword gives ClauseOther.
func ClauseAt(stmt string, off int) Clause {
	rs := []rune(stmt)
	if off < 0 {
		off = 0
	}
	if off > len(rs) {
		off = len(rs)
	}
	inText := false
	scan(rs, func(kind tokKind, a, b int) {
		if inText || off <= a {
			return
		}
		switch kind {
		case tokComment:
			lineComment := rs[a] == '-'
			closed := !lineComment && b-a >= 4 && rs[b-2] == '*' && rs[b-1] == '/'
			if off < b || (off == b && (lineComment || !closed)) {
				inText = true
			}
		case tokQuoted:
			if rs[a] == '"' {
				return
			}
			closed := false
			if rs[a] == '\'' {
				closed = b-a >= 2 && closedQuote(rs[a:b])
			} else if tag, ok := dollarTag(rs, a); ok {
				closed = b-a >= 2*len(tag) && indexRunes(rs, b-len(tag), tag) == b-len(tag)
			}
			if off < b || (off == b && !closed) {
				inText = true
			}
		}
	})
	if inText {
		return ClauseOther
	}

	var toks []ctok
	for _, t := range ctokens(rs) {
		if t.start >= off {
			break
		}
		toks = append(toks, t)
	}
	// drop the identifier being typed, with its qualifier
	if n := len(toks); n > 0 && (toks[n-1].ident() || toks[n-1].kind == ctDot) && toks[n-1].end >= off {
		for len(toks) > 0 {
			last := toks[len(toks)-1]
			toks = toks[:len(toks)-1]
			if len(toks) == 0 {
				break
			}
			prev := toks[len(toks)-1]
			if prev.end != last.start {
				break
			}
			if last.ident() && prev.kind != ctDot {
				break
			}
			if last.kind == ctDot && !prev.ident() {
				break
			}
		}
	}
	return clauseOf(toks)
}

func clauseOf(toks []ctok) Clause {
	n := len(toks)
	if n == 0 {
		return ClauseOther
	}
	last := toks[n-1]
	tableWords := []string{"FROM", "JOIN", "UPDATE", "INTO", "TABLE", "TRUNCATE"}
	if last.kw(tableWords...) {
		return ClauseTable
	}
	if last.kw("ONLY") && n > 1 && toks[n-2].kw(tableWords...) {
		return ClauseTable
	}
	if last.kw("AS") {
		return ClauseOther
	}
	depth := 0
	nested := false // an unclosed "(" lies between the keyword and the cursor
	for i := n - 1; i >= 0; i-- {
		t := toks[i]
		switch t.kind {
		case ctSemi:
			return ClauseOther
		case ctRParen:
			depth++
		case ctLParen:
			if depth > 0 {
				depth--
				continue
			}
			nested = true
			if i >= 2 && toks[i-1].ident() && intoBefore(toks, i-1) {
				return ClauseColumn // INSERT INTO t ( |
			}
		case ctWord:
			if depth > 0 {
				continue
			}
			c, ok := clauseWords[t.up]
			if !ok {
				continue
			}
			switch t.up {
			case "FROM":
				if last.kind == ctComma && !nested {
					return ClauseTable
				}
			case "ON":
				if !joinTargetBefore(toks, i) {
					return ClauseOther
				}
				rest := toks[i+1:]
				if len(rest) == 0 || (len(rest) == 1 && rest[0].kind == ctLParen) {
					return ClauseJoinOn
				}
			}
			return c
		}
	}
	return ClauseOther
}

// intoBefore reports whether the name chain ending at toks[j] follows INTO.
func intoBefore(toks []ctok, j int) bool {
	for j > 1 && toks[j-1].kind == ctDot && toks[j-2].ident() {
		j -= 2
	}
	return j > 0 && toks[j-1].kw("INTO")
}

// joinTargetBefore reports whether the ON at toks[on] closes
// JOIN <table or (subquery)> [[AS] alias].
func joinTargetBefore(toks []ctok, on int) bool {
	j := on - 1
	if j < 0 {
		return false
	}
	// alias
	if toks[j].ident() && j > 0 && !toks[j].kw("JOIN") {
		p := toks[j-1]
		if p.kw("AS") {
			j -= 2
		} else if p.ident() && !p.kw("JOIN", "ONLY", "LATERAL") || p.kind == ctRParen {
			j-- // a name (or group) precedes: this word is the alias
		}
	}
	if j < 0 {
		return false
	}
	switch {
	case toks[j].kind == ctRParen:
		depth := 0
		for ; j >= 0; j-- {
			if toks[j].kind == ctRParen {
				depth++
			} else if toks[j].kind == ctLParen {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		j--
	case toks[j].ident():
		for j > 1 && toks[j-1].kind == ctDot && toks[j-2].ident() {
			j -= 2
		}
		j--
	default:
		return false
	}
	for j >= 0 && toks[j].kw("ONLY", "LATERAL") {
		j--
	}
	return j >= 0 && toks[j].kw("JOIN")
}

// IsDDL reports whether a statement changes the schema: it starts with
// CREATE, ALTER or DROP.
func IsDDL(stmt string) bool {
	words := keywords(stmt)
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case "CREATE", "ALTER", "DROP":
		return true
	}
	return false
}
