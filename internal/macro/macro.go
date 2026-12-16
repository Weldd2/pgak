// Package macro implements the "@name(args)" invocations of the query
// editor: a macro is a named SQL template with parameters, and a call is
// replaced by its body before the script is sent to the server.
//
// The package knows nothing about where macros come from: callers give a
// Resolver. The saved queries of the config file are one source; built-in
// macros or any other family can be added behind the same Resolver without
// touching the parsing or the expansion.
//
// Everything is textual, on purpose: an argument is a piece of SQL (a
// literal, an expression, a list) written in place of ":param" in the body
// (strings and dollar-quoted bodies included, comments excepted),
// so a call can stand wherever its body can — alone, or inside a larger
// statement, e.g. SELECT count(*) FROM (@active-users(42)) u.
package macro

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/Weldd2/pgak/internal/db"
)

// Sigil starts an invocation.
const Sigil = '@'

// maxDepth bounds nested expansions (a macro calling another one).
const maxDepth = 32

// Param is a parameter of a macro. A parameter with a default may be left
// out of a call.
type Param struct {
	Name       string
	Default    string
	HasDefault bool
}

// String is the declaration of the parameter: "name" or "name=default".
func (p Param) String() string {
	if p.HasDefault {
		return p.Name + "=" + p.Default
	}
	return p.Name
}

// ParseParam reads a declaration: "name" or "name=default".
func ParseParam(s string) (Param, error) {
	name, def, has := strings.Cut(s, "=")
	p := Param{Name: strings.TrimSpace(name), Default: strings.TrimSpace(def), HasDefault: has}
	if !validParam(p.Name) {
		return p, &Error{Kind: ErrBadParam, Param: strings.TrimSpace(s)}
	}
	return p, nil
}

// ParseParams reads a list of declarations; names must be unique.
func ParseParams(decls []string) ([]Param, error) {
	out := make([]Param, 0, len(decls))
	seen := map[string]bool{}
	for _, d := range decls {
		if strings.TrimSpace(d) == "" {
			continue
		}
		p, err := ParseParam(d)
		if err != nil {
			return nil, err
		}
		if seen[p.Name] {
			return nil, &Error{Kind: ErrDupParam, Param: p.Name}
		}
		seen[p.Name] = true
		out = append(out, p)
	}
	return out, nil
}

func validParam(s string) bool {
	for i, r := range s {
		if !(r == '_' || unicode.IsLetter(r) || (i > 0 && unicode.IsDigit(r))) {
			return false
		}
	}
	return s != ""
}

// Macro is a named SQL template. Body refers to its parameters as ":name".
type Macro struct {
	Name   string
	Doc    string
	Params []Param
	Body   string
}

// Signature is how the macro is called: "@name(a, b=1)", "@name" without
// parameters.
func (m Macro) Signature() string {
	s, _, _ := m.SignatureSpan(-1)
	return s
}

// SignatureSpan is Signature, with the rune range [from, to) of the i-th
// parameter in it (0, 0 when there is none).
func (m Macro) SignatureSpan(i int) (sig string, from, to int) {
	var sb strings.Builder
	sb.WriteRune(Sigil)
	sb.WriteString(m.Name)
	if len(m.Params) == 0 {
		return sb.String(), 0, 0
	}
	n := len([]rune(sb.String())) + 1
	sb.WriteByte('(')
	for j, p := range m.Params {
		if j > 0 {
			sb.WriteString(", ")
			n += 2
		}
		d := p.String()
		if j == i {
			from, to = n, n+len([]rune(d))
		}
		sb.WriteString(d)
		n += len([]rune(d))
	}
	sb.WriteByte(')')
	return sb.String(), from, to
}

// ParamIndex returns the position of a parameter, -1 when unknown.
func (m Macro) ParamIndex(name string) int {
	for i, p := range m.Params {
		if p.Name == name {
			return i
		}
	}
	return -1
}

// Resolver finds a macro by name. ok false: the name is not a macro, and
// the text is left as it is (@ is also a PostgreSQL operator).
type Resolver func(name string) (Macro, bool)

// ValidName reports whether s can name a macro: letters, digits, "_" and
// "-", starting with a letter or "_" and not ending with "-".
func ValidName(s string) bool {
	rs := []rune(s)
	if len(rs) == 0 || !isNameStart(rs[0]) || rs[len(rs)-1] == '-' {
		return false
	}
	for _, r := range rs {
		if !isNameRune(r) {
			return false
		}
	}
	return true
}

func isNameStart(r rune) bool { return r == '_' || unicode.IsLetter(r) }

func isNameRune(r rune) bool { return r == '-' || isWord(r) }

// IsNameRune reports whether r can be part of a macro name.
func IsNameRune(r rune) bool { return isNameRune(r) }

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// ---------------------------------------------------------------- errors

// ErrKind tells what is wrong with a call, so that the caller can word the
// message in its own language.
type ErrKind int

const (
	ErrTooManyArgs ErrKind = iota // Want, Got
	ErrMissingArg                 // Param
	ErrUnknownArg                 // Param
	ErrDupArg                     // Param
	ErrEmptyArg                   // Got: position (1-based)
	ErrPositional                 // a positional argument after a named one
	ErrUnclosed                   // missing closing parenthesis
	ErrCycle                      // the macro calls itself
	ErrBadParam                   // Param: invalid declaration
	ErrDupParam                   // Param: declared twice
)

// Error is a failed call or declaration.
type Error struct {
	Kind      ErrKind
	Macro     string // name of the macro, "" for a declaration
	Param     string
	Want, Got int
}

func (e *Error) Error() string {
	at := ""
	if e.Macro != "" {
		at = string(Sigil) + e.Macro + ": "
	}
	switch e.Kind {
	case ErrTooManyArgs:
		return fmt.Sprintf("%stoo many arguments (%d, at most %d)", at, e.Got, e.Want)
	case ErrMissingArg:
		return fmt.Sprintf("%smissing argument %q", at, e.Param)
	case ErrUnknownArg:
		return fmt.Sprintf("%sunknown parameter %q", at, e.Param)
	case ErrDupArg:
		return fmt.Sprintf("%sparameter %q given twice", at, e.Param)
	case ErrEmptyArg:
		return fmt.Sprintf("%sargument %d is empty", at, e.Got)
	case ErrPositional:
		return at + "positional argument after a named one"
	case ErrUnclosed:
		return at + "missing closing parenthesis"
	case ErrCycle:
		return at + "calls itself"
	case ErrDupParam:
		return fmt.Sprintf("parameter %q declared twice", e.Param)
	}
	return fmt.Sprintf("invalid parameter %q", e.Param)
}

// ------------------------------------------------------------------ calls

// Arg is an argument of a call: Value is its SQL text, trimmed; Name is set
// for a named argument (name => value). [Start, End) is the rune range of
// the whole argument, spaces included.
type Arg struct {
	Name       string
	Value      string
	Start, End int
}

// Call is an invocation found in a script. [Start, End) is its rune range,
// from the sigil to the closing parenthesis (or to the end of the name
// without parentheses, or to the end of the script when not closed).
type Call struct {
	Name       string
	Start, End int
	Args       []Arg
	Parens     bool // written with an argument list
	Closed     bool // the argument list has its closing parenthesis
	open       int  // offset of the opening parenthesis
}

// opRunes are the characters PostgreSQL operators are made of: a sigil
// right after one of them belongs to an operator (<@, @@, …).
const opRunes = "+-*/<>=~!@#%^&|`?"

// Calls returns the invocations of a script found outside quoted text and
// comments, outermost only (a call inside the arguments of another one is
// part of that argument), in order.
//
// known, when not nil, tells which names are macros: other names are not
// calls, and a name is cut before a "-" when only its start is known
// ("@n-1" is the macro n, minus one).
func Calls(sql string, known func(name string) bool) []Call {
	rs := []rune(sql)
	return calls(rs, db.CodeMask(rs), 0, len(rs), known)
}

func calls(rs []rune, code []bool, from, to int, known func(string) bool) []Call {
	var out []Call
	for i := from; i < to; i++ {
		if rs[i] != Sigil || !code[i] {
			continue
		}
		c, ok := callAt(rs, code, i, to, known)
		if !ok {
			continue
		}
		out = append(out, c)
		i = c.End - 1
	}
	return out
}

// callAt reads the call whose sigil is at i.
func callAt(rs []rune, code []bool, i, to int, known func(string) bool) (Call, bool) {
	if i > 0 && code[i-1] && (isWord(rs[i-1]) || strings.ContainsRune(opRunes, rs[i-1])) {
		return Call{}, false
	}
	j := i + 1
	if j >= to || !code[j] || !isNameStart(rs[j]) {
		return Call{}, false
	}
	for j < to && code[j] && isNameRune(rs[j]) {
		j++
	}
	for j > i+1 && rs[j-1] == '-' { // a name does not end with "-"
		j--
	}
	if known != nil {
		for !known(string(rs[i+1 : j])) {
			k := j - 1
			for k > i+1 && rs[k] != '-' {
				k--
			}
			if k <= i+1 {
				return Call{}, false
			}
			j = k
		}
	}
	c := Call{Name: string(rs[i+1 : j]), Start: i, End: j}
	if j >= to || rs[j] != '(' || !code[j] {
		return c, true
	}
	c.Parens, c.open = true, j
	depth, start := 0, j+1
	flush := func(end int) {
		c.Args = append(c.Args, newArg(rs, start, end))
		start = end + 1
	}
	for k := j; k < to; k++ {
		if !code[k] {
			continue
		}
		switch rs[k] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
			if depth == 0 {
				flush(k)
				c.End, c.Closed = k+1, true
				if len(c.Args) == 1 && c.Args[0].Value == "" {
					c.Args = nil // "()"
				}
				return c, true
			}
		case ',':
			if depth == 1 {
				flush(k)
			}
		}
	}
	flush(to)
	c.End = to
	return c, true
}

// newArg reads the argument written in rs[start:end]: "value" or
// "name => value".
func newArg(rs []rune, start, end int) Arg {
	a := Arg{Start: start, End: end, Value: strings.TrimSpace(string(rs[start:end]))}
	vs := []rune(a.Value)
	n := 0
	for n < len(vs) && isWord(vs[n]) {
		n++
	}
	if n == 0 || unicode.IsDigit(vs[0]) {
		return a
	}
	rest := strings.TrimLeft(string(vs[n:]), " \t\n")
	if strings.HasPrefix(rest, "=>") {
		a.Name, a.Value = string(vs[:n]), strings.TrimSpace(rest[2:])
	}
	return a
}

// ArgIndex returns the position of the argument holding the rune offset
// off, -1 when off is not inside the argument list.
func (c Call) ArgIndex(off int) int {
	if !c.Parens || off <= c.open || (c.Closed && off >= c.End) {
		return -1
	}
	for i, a := range c.Args {
		if off <= a.End {
			return i
		}
	}
	return maxInt(0, len(c.Args)-1)
}

// CallAt returns the innermost call whose argument list holds the rune
// offset off, and the position of the argument under it: what a signature
// hint needs while the arguments are being typed.
func CallAt(sql string, off int, known func(name string) bool) (c Call, arg int, ok bool) {
	rs := []rune(sql)
	code := db.CodeMask(rs)
	from, to := 0, len(rs)
	for {
		found := false
		for _, cand := range calls(rs, code, from, to, known) {
			if i := cand.ArgIndex(off); i >= 0 {
				c, arg, ok, found = cand, i, true, true
				from, to = cand.open+1, cand.End
				if cand.Closed {
					to--
				}
				break
			}
		}
		if !found {
			return c, arg, ok
		}
	}
}

// ---------------------------------------------------------------- binding

// Bind matches the arguments of a call with the parameters of a macro:
// positional arguments first, then named ones; defaults fill what is left.
func Bind(m Macro, c Call) (map[string]string, error) {
	fail := func(e Error) (map[string]string, error) {
		e.Macro = m.Name
		return nil, &e
	}
	if c.Parens && !c.Closed {
		return fail(Error{Kind: ErrUnclosed})
	}
	vals := map[string]string{}
	named := false
	for i, a := range c.Args {
		if a.Value == "" {
			return fail(Error{Kind: ErrEmptyArg, Got: i + 1})
		}
		name := a.Name
		switch {
		case name != "":
			named = true
			if m.ParamIndex(name) < 0 {
				return fail(Error{Kind: ErrUnknownArg, Param: name})
			}
		case named:
			return fail(Error{Kind: ErrPositional})
		case i >= len(m.Params):
			return fail(Error{Kind: ErrTooManyArgs, Want: len(m.Params), Got: len(c.Args)})
		default:
			name = m.Params[i].Name
		}
		if _, dup := vals[name]; dup {
			return fail(Error{Kind: ErrDupArg, Param: name})
		}
		vals[name] = a.Value
	}
	for _, p := range m.Params {
		if _, ok := vals[p.Name]; ok {
			continue
		}
		if !p.HasDefault {
			return fail(Error{Kind: ErrMissingArg, Param: p.Name})
		}
		vals[p.Name] = p.Default
	}
	return vals, nil
}

// ------------------------------------------------------------ placeholders

// placeholder is a ":name" of a body: [start, end) covers the colon too.
type placeholder struct {
	name       string
	start, end int
}

// placeholders finds the ":name" of a body, comments excepted. Quoted text
// is searched too: the body of a DO block is one dollar-quoted string, and
// ':name' is how a value is passed as a string. A colon after another colon
// is a cast (x::int) and one after a word or a digit an array slice
// (a[1:n]) or a time ('12:30', 'HH24:MI'): neither is a placeholder.
func placeholders(rs []rune) []placeholder {
	comment := db.CommentMask(rs)
	var out []placeholder
	for i := 0; i < len(rs)-1; i++ {
		if rs[i] != ':' || comment[i] || !isNameStart(rs[i+1]) {
			continue
		}
		if i > 0 && (rs[i-1] == ':' || isWord(rs[i-1])) {
			continue
		}
		j := i + 1
		for j < len(rs) && isWord(rs[j]) {
			j++
		}
		out = append(out, placeholder{name: string(rs[i+1 : j]), start: i, end: j})
		i = j - 1
	}
	return out
}

// InferParams lists the ":name" placeholders of a body, in order of first
// appearance: the parameters of a macro that does not declare any.
func InferParams(body string) []Param {
	var out []Param
	seen := map[string]bool{}
	for _, p := range placeholders([]rune(body)) {
		if !seen[p.name] {
			seen[p.name] = true
			out = append(out, Param{Name: p.name})
		}
	}
	return out
}

// Render writes the body of a macro with its ":name" placeholders replaced
// by the given values. Placeholders that are not parameters are left alone.
// The body is trimmed and loses its trailing semicolon, so that the result
// can be embedded in a statement.
func Render(m Macro, vals map[string]string) string {
	rs := []rune(strings.TrimSpace(m.Body))
	code := db.CodeMask(rs)
	for len(rs) > 0 && rs[len(rs)-1] == ';' && code[len(rs)-1] {
		rs = []rune(strings.TrimRightFunc(string(rs[:len(rs)-1]), unicode.IsSpace))
	}
	var sb strings.Builder
	last := 0
	for _, p := range placeholders(rs) {
		v, ok := vals[p.name]
		if !ok || m.ParamIndex(p.name) < 0 {
			continue
		}
		sb.WriteString(string(rs[last:p.start]))
		sb.WriteString(v)
		last = p.end
	}
	sb.WriteString(string(rs[last:]))
	return sb.String()
}

// -------------------------------------------------------------- expansion

// Expand replaces every call of a script by the rendered body of its
// macro, recursively: arguments and bodies may hold calls themselves. Names
// the resolver does not know are left untouched.
func Expand(sql string, resolve Resolver) (string, error) {
	return expand(sql, resolve, nil)
}

func expand(sql string, resolve Resolver, stack []string) (string, error) {
	if resolve == nil || !strings.ContainsRune(sql, Sigil) {
		return sql, nil
	}
	known := func(name string) bool { _, ok := resolve(name); return ok }
	found := Calls(sql, known)
	if len(found) == 0 {
		return sql, nil
	}
	rs := []rune(sql)
	var sb strings.Builder
	last := 0
	for _, c := range found {
		m, _ := resolve(c.Name)
		for _, s := range stack {
			if s == c.Name {
				return "", &Error{Kind: ErrCycle, Macro: c.Name}
			}
		}
		if len(stack) >= maxDepth {
			return "", &Error{Kind: ErrCycle, Macro: c.Name}
		}
		for i := range c.Args { // calls written in the arguments
			v, err := expand(c.Args[i].Value, resolve, stack)
			if err != nil {
				return "", err
			}
			c.Args[i].Value = v
		}
		vals, err := Bind(m, c)
		if err != nil {
			return "", err
		}
		body, err := expand(Render(m, vals), resolve, append(stack[:len(stack):len(stack)], c.Name))
		if err != nil {
			return "", err
		}
		sb.WriteString(string(rs[last:c.Start]))
		sb.WriteString(body)
		last = c.End
	}
	sb.WriteString(string(rs[last:]))
	return sb.String(), nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// StartsCall reports whether the sigil at the rune offset off of a script
// may start a call: it is plain code, and neither glued to a word nor part
// of an operator.
func StartsCall(sql string, off int) bool {
	rs := []rune(sql)
	if off < 0 || off >= len(rs) || rs[off] != Sigil {
		return false
	}
	code := db.CodeMask(rs)
	if !code[off] {
		return false
	}
	return off == 0 || !code[off-1] || !(isWord(rs[off-1]) || strings.ContainsRune(opRunes, rs[off-1]))
}
