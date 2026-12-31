// Package schema reads what a database is made of, tries changes to it on a copy, and says in plain words what they do.
package schema

import (
	"fmt"
	"slices"
	"strings"
)

type Ref struct {
	Table  string `json:"table"`
	Column string `json:"column,omitempty"`
	Guess  bool   `json:"guess,omitempty"` // nothing enforces it, only the name says so
}

type Column struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Kind    string `json:"kind"` // the type in plain words
	Need    bool   `json:"need"` // cannot be left empty
	Key     bool   `json:"key"`
	Unique  bool   `json:"unique"`
	Default string `json:"default,omitempty"`
	To      *Ref   `json:"to,omitempty"`
}

type Table struct {
	Name    string    `json:"name"`
	Columns []*Column `json:"columns"`
	Rows    int64     `json:"rows"` // -1 when nobody counted
	Guarded bool      `json:"guarded,omitempty"`
	made    string    // the statement that makes it
	indexes map[string]string
}

type Schema struct {
	Tables  []*Table
	Skipped int // statements about tables that could not be read
	enums   map[string][]string
}

func (s *Schema) Table(n string) *Table {
	for _, t := range s.Tables {
		if strings.EqualFold(t.Name, n) {
			return t
		}
	}
	return nil
}

func (t *Table) Column(n string) *Column {
	for _, c := range t.Columns {
		if strings.EqualFold(c.Name, n) {
			return c
		}
	}
	return nil
}

func (s *Schema) sort() {
	slices.SortFunc(s.Tables, func(a, b *Table) int { return strings.Compare(a.Name, b.Name) })
}

// --- words of SQL ---

type token struct {
	text   string
	quoted bool // a name in quotes, so never a keyword
	str    bool
	at     int
}

func (t token) is(w ...string) bool {
	if t.quoted || t.str {
		return false
	}
	for _, x := range w {
		if strings.EqualFold(t.text, x) {
			return true
		}
	}
	return false
}

// Statement is one command, with its text as it was written.
type Statement struct {
	Text string
	tok  []token
}

func letter(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 || c >= '0' && c <= '9' || c == '$'
}

func tokens(s string) (out []token) {
	for i := 0; i < len(s); {
		c, from := s[i], i
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\ufeff'&0xff:
			i++
		case strings.HasPrefix(s[i:], "--"):
			if n := strings.IndexByte(s[i:], '\n'); n < 0 {
				i = len(s)
			} else {
				i += n
			}
		case strings.HasPrefix(s[i:], "/*"):
			if n := strings.Index(s[i+2:], "*/"); n < 0 {
				i = len(s)
			} else {
				i += n + 4
			}
		case c == '\'' || c == '"' || c == '`':
			var b strings.Builder
			for i++; i < len(s); i++ {
				if s[i] == c {
					if i+1 < len(s) && s[i+1] == c {
						i++
					} else {
						break
					}
				}
				b.WriteByte(s[i])
			}
			i++
			out = append(out, token{text: b.String(), quoted: c != '\'', str: c == '\'', at: from})
		case c == '[' && i+1 < len(s) && letter(s[i+1]) && (s[i+1] < '0' || s[i+1] > '9'): // [name], as SQLite and SQL Server allow
			n := strings.IndexByte(s[i:], ']')
			if n < 0 {
				n = len(s) - i - 1
			}
			out = append(out, token{text: s[i+1 : i+n], quoted: true, at: from})
			i += n + 1
		case c == '$':
			// $tag$ … $tag$ holds a whole program in Postgres.
			j := i + 1
			for j < len(s) && letter(s[j]) && s[j] != '$' {
				j++
			}
			if j < len(s) && s[j] == '$' {
				tag := s[i : j+1]
				if n := strings.Index(s[j+1:], tag); n >= 0 {
					out = append(out, token{text: s[j+1 : j+1+n], str: true, at: from})
					i = j + 1 + n + len(tag)
					continue
				}
			}
			out = append(out, token{text: "$", at: from})
			i++
		case letter(c):
			for i < len(s) && letter(s[i]) {
				i++
			}
			out = append(out, token{text: s[from:i], at: from})
		default:
			i++
			out = append(out, token{text: s[from:i], at: from})
		}
	}
	return
}

// Split takes a file apart into its statements. The body of a trigger holds semicolons of its own.
func Split(s string) (out []Statement) {
	l := tokens(s)
	from, depth, body := 0, 0, false
	flush := func(to, end int) {
		if to > from {
			out = append(out, Statement{strings.TrimSpace(s[l[from].at:end]), l[from:to]})
		}
	}
	for i, t := range l {
		if i == from {
			depth, body = 0, false
		}
		if t.is("TRIGGER") && i-from <= 3 && l[from].is("CREATE") {
			body = true
		}
		if body {
			if t.is("BEGIN", "CASE") {
				depth++
			} else if t.is("END") {
				depth--
			}
		}
		if t.text == ";" && !t.quoted && !t.str && depth <= 0 {
			flush(i, t.at)
			from = i + 1
		}
	}
	flush(len(l), len(s))
	return
}

// --- a reader for the statements that build tables ---

type cursor struct {
	l []token
	i int
}

func (c *cursor) done() bool { return c.i >= len(c.l) }
func (c *cursor) peek() token {
	if c.done() {
		return token{}
	}
	return c.l[c.i]
}
func (c *cursor) next() token { t := c.peek(); c.i++; return t }
func (c *cursor) take(w ...string) bool {
	for j, x := range w {
		if c.i+j >= len(c.l) || !c.l[c.i+j].is(x) {
			return false
		}
	}
	c.i += len(w)
	return true
}

// name reads a name, with the part before a dot when it is not the usual one.
func (c *cursor) name() string {
	n := c.next().text
	for !c.done() && c.peek().is(".") {
		c.next()
		if p := c.next().text; strings.EqualFold(n, "public") || strings.EqualFold(n, "main") || strings.EqualFold(n, "dbo") {
			n = p
		} else {
			n += "." + p
		}
	}
	return n
}

// group reads what is between brackets.
func (c *cursor) group() []token {
	if !c.peek().is("(") {
		return nil
	}
	from, depth := c.i+1, 0
	for ; !c.done(); c.i++ {
		if t := c.peek(); t.is("(") {
			depth++
		} else if t.is(")") {
			if depth--; depth == 0 {
				c.i++
				return c.l[from : c.i-1]
			}
		}
	}
	return c.l[min(from, len(c.l)):]
}

func commas(l []token) (out [][]token) {
	depth, from := 0, 0
	for i, t := range l {
		switch {
		case t.is("("):
			depth++
		case t.is(")"):
			depth--
		case t.is(",") && depth == 0:
			out = append(out, l[from:i])
			from = i + 1
		}
	}
	if from < len(l) {
		out = append(out, l[from:])
	}
	return
}

func names(l []token) (out []string) {
	for _, p := range commas(l) {
		if len(p) > 0 {
			out = append(out, p[0].text)
		}
	}
	return
}

var afterType = []string{"NOT", "NULL", "DEFAULT", "PRIMARY", "UNIQUE", "REFERENCES", "CHECK", "GENERATED", "CONSTRAINT", "COLLATE", "AUTO_INCREMENT", "AUTOINCREMENT", "COMMENT", "ON", "KEY", "AS", "STORAGE", "FIRST", "AFTER", "USING"}

func (s *Schema) column(t *Table, l []token) *Column {
	c := &cursor{l: l}
	x := &Column{Name: c.next().text}
	var ty []string
	for !c.done() && !c.peek().is(afterType...) {
		if c.peek().is("(") {
			var in []string
			for _, g := range c.group() {
				in = append(in, g.text)
			}
			if len(ty) > 0 {
				ty[len(ty)-1] += "(" + strings.Join(in, "") + ")"
			}
			continue
		}
		if p := c.next(); p.is("[", "]", ".", ":") && len(ty) > 0 {
			ty[len(ty)-1] += p.text
		} else {
			ty = append(ty, p.text)
		}
	}
	x.Type = strings.ToLower(strings.Join(ty, " "))
	s.rest(t, x, c)
	x.Kind = s.kind(x)
	return x
}

func (s *Schema) rest(t *Table, x *Column, c *cursor) {
	for !c.done() {
		switch {
		case c.take("NOT", "NULL"):
			x.Need = true
		case c.take("PRIMARY", "KEY"):
			x.Key, x.Need = true, true
		case c.take("UNIQUE"):
			x.Unique = true
		case c.take("DEFAULT"):
			if c.peek().is("(") {
				x.Default = text(c.group())
				continue
			}
			v := c.next()
			x.Default = v.text
			if v.str {
				x.Default = "'" + v.text + "'"
			}
			if v.is("-", "+") {
				x.Default += c.next().text
			}
			if c.peek().is("(") {
				x.Default += "(" + text(c.group()) + ")"
			}
		case c.take("REFERENCES"):
			x.To = c.ref()
		case c.peek().is("("):
			c.group()
		default:
			c.next()
		}
	}
	_ = t
}

func text(l []token) string {
	var b []string
	for _, t := range l {
		if t.str {
			b = append(b, "'"+t.text+"'")
		} else {
			b = append(b, t.text)
		}
	}
	return strings.Join(b, " ")
}

func (c *cursor) ref() *Ref {
	r := &Ref{Table: c.name()}
	if g := names(c.group()); len(g) > 0 {
		r.Column = g[0]
	}
	return r
}

var constraint = []string{"CONSTRAINT", "PRIMARY", "UNIQUE", "FOREIGN", "CHECK", "EXCLUDE", "KEY", "INDEX", "LIKE", "FULLTEXT", "SPATIAL"}

var types = []string{"TEXT", "VARCHAR", "CHAR", "INT", "INTEGER", "BIGINT", "SMALLINT", "UUID", "BLOB", "JSON", "JSONB", "BYTEA", "REAL", "NUMERIC", "BOOLEAN", "CITEXT"}

// about says whether a line is a rule and not a field. "key text" is a field, "key (a, b)" is a rule.
func about(p []token) bool {
	return p[0].is(constraint...) && !(p[0].is("KEY", "INDEX", "LIKE") && len(p) > 1 && p[1].is(types...))
}

// rule reads a line about several columns, such as a key.
func (s *Schema) rule(t *Table, l []token) {
	c := &cursor{l: l}
	if c.take("CONSTRAINT") {
		c.next()
	}
	switch {
	case c.take("PRIMARY", "KEY"):
		for _, n := range names(c.group()) {
			if x := t.Column(n); x != nil {
				x.Key, x.Need = true, true
			}
		}
	case c.take("UNIQUE"):
		for !c.done() && !c.peek().is("(") {
			c.next()
		}
		if g := names(c.group()); len(g) == 1 {
			if x := t.Column(g[0]); x != nil {
				x.Unique = true
			}
		}
	case c.take("FOREIGN", "KEY"):
		for !c.done() && !c.peek().is("(") {
			c.next()
		}
		g := names(c.group())
		if c.take("REFERENCES") && len(g) == 1 {
			if x := t.Column(g[0]); x != nil {
				x.To = c.ref()
			}
		}
	}
}

// Read follows statements without running them. It is for databases that Revlock cannot start by itself.
func Read(files []File) *Schema {
	s := &Schema{enums: map[string][]string{}}
	for _, f := range files {
		for _, st := range Split(f.SQL) {
			s.apply(st)
		}
	}
	for _, t := range s.Tables {
		for _, c := range t.Columns {
			c.Kind = s.kind(c)
		}
	}
	s.guess()
	s.sort()
	return s
}

func (s *Schema) apply(st Statement) {
	c := &cursor{l: st.tok}
	switch {
	case c.take("CREATE"):
		c.take("OR", "REPLACE")
		for c.peek().is("GLOBAL", "LOCAL", "TEMP", "TEMPORARY", "UNLOGGED") {
			c.next()
		}
		unique := c.take("UNIQUE")
		switch {
		case c.take("TABLE"):
			c.take("IF", "NOT", "EXISTS")
			t := &Table{Name: c.name(), Rows: -1, made: st.Text, Columns: []*Column{}}
			if s.Table(t.Name) != nil {
				return
			}
			if !c.peek().is("(") { // made from a question to other tables
				s.Skipped++
				return
			}
			parts := commas(c.group())
			for _, p := range parts {
				if len(p) > 0 && !about(p) {
					t.Columns = append(t.Columns, s.column(t, p))
				}
			}
			for _, p := range parts {
				if len(p) > 1 && about(p) {
					s.rule(t, p)
				}
			}
			s.Tables = append(s.Tables, t)
		case c.take("INDEX"):
			c.take("CONCURRENTLY")
			c.take("IF", "NOT", "EXISTS")
			if !c.peek().is("ON") {
				c.name()
			}
			if !c.take("ON") {
				return
			}
			c.take("ONLY")
			t := s.Table(c.name())
			if c.take("USING") {
				c.next()
			}
			g := names(c.group())
			if t != nil && unique && len(g) == 1 && !slices.ContainsFunc(c.l[min(c.i, len(c.l)):], func(t token) bool { return t.is("WHERE") }) {
				if x := t.Column(g[0]); x != nil {
					x.Unique = true
				}
			}
		case c.take("TYPE"):
			n := c.name()
			if c.take("AS", "ENUM") {
				for _, v := range c.group() {
					if v.str {
						s.enums[strings.ToLower(n)] = append(s.enums[strings.ToLower(n)], v.text)
					}
				}
			}
		}
	case c.take("ALTER", "TABLE"):
		c.take("IF", "EXISTS")
		c.take("ONLY")
		t := s.Table(c.name())
		if t == nil {
			s.Skipped++
			return
		}
		for _, p := range commas(c.l[min(c.i, len(c.l)):]) {
			s.alter(t, &cursor{l: p})
		}
	case c.take("DROP", "TABLE"):
		c.take("IF", "EXISTS")
		for {
			n := c.name()
			s.Tables = slices.DeleteFunc(s.Tables, func(t *Table) bool { return strings.EqualFold(t.Name, n) })
			if !c.take(",") {
				return
			}
		}
	}
}

func (s *Schema) alter(t *Table, c *cursor) {
	drop := func(n string) {
		t.Columns = slices.DeleteFunc(t.Columns, func(x *Column) bool { return strings.EqualFold(x.Name, n) })
	}
	switch {
	case c.take("ADD"):
		if !c.done() && about(c.l[c.i:]) {
			s.rule(t, c.l[c.i:])
			return
		}
		c.take("COLUMN")
		c.take("IF", "NOT", "EXISTS")
		if x := s.column(t, c.l[min(c.i, len(c.l)):]); t.Column(x.Name) == nil {
			t.Columns = append(t.Columns, x)
		}
	case c.take("DROP"):
		if c.peek().is("CONSTRAINT", "PRIMARY", "FOREIGN", "INDEX", "KEY", "CHECK") {
			return
		}
		c.take("COLUMN")
		c.take("IF", "EXISTS")
		drop(c.next().text)
	case c.take("RENAME", "TO"):
		n := c.name()
		for _, x := range s.Tables {
			for _, y := range x.Columns {
				if y.To != nil && strings.EqualFold(y.To.Table, t.Name) {
					y.To.Table = n
				}
			}
		}
		t.Name = n
	case c.take("RENAME"):
		if c.peek().is("CONSTRAINT", "INDEX", "KEY") {
			return
		}
		c.take("COLUMN")
		from := c.next().text
		if x := t.Column(from); x != nil && c.take("TO") {
			x.Name = c.next().text
		}
	case c.take("ALTER"):
		c.take("COLUMN")
		x := t.Column(c.next().text)
		if x == nil {
			return
		}
		switch {
		case c.take("SET", "NOT", "NULL"):
			x.Need = true
		case c.take("DROP", "NOT", "NULL"):
			x.Need = false
		case c.take("DROP", "DEFAULT"):
			x.Default = ""
		case c.take("SET", "DEFAULT"):
			x.Default = text(c.l[min(c.i, len(c.l)):])
		case c.take("TYPE"), c.take("SET", "DATA", "TYPE"):
			x.Type = s.column(t, append([]token{{text: x.Name}}, c.l[min(c.i, len(c.l)):]...)).Type
		}
	case c.take("MODIFY"), c.take("CHANGE"):
		was := c.l[c.i-1].is("CHANGE")
		c.take("COLUMN")
		old := c.peek().text
		if was {
			c.next()
		}
		x, n := t.Column(old), s.column(t, c.l[min(c.i, len(c.l)):])
		if x != nil {
			n.Key, n.Unique = n.Key || x.Key, n.Unique || x.Unique
			if n.To == nil {
				n.To = x.To
			}
			*x = *n
		}
	case c.take("ENABLE", "ROW", "LEVEL", "SECURITY"):
		t.Guarded = true
	case c.take("DISABLE", "ROW", "LEVEL", "SECURITY"):
		t.Guarded = false
	}
}

// kind says in plain words what a column holds.
func (s *Schema) kind(c *Column) string {
	t := strings.ToLower(c.Type)
	has := func(l ...string) bool {
		return slices.ContainsFunc(l, func(x string) bool { return strings.Contains(t, x) })
	}
	if v := s.enums[strings.Trim(t, "[]")]; len(v) > 0 {
		return "one of: " + strings.Join(v[:min(len(v), 8)], ", ")
	}
	n := strings.ToLower(c.Name)
	when := strings.HasSuffix(n, "_at") || strings.HasSuffix(c.Name, "At")
	switch {
	case strings.HasSuffix(t, "[]"):
		return "list"
	case has("json"):
		return "structured data"
	case has("bool") || has("tinyint(1)"):
		return "yes or no"
	case has("uuid"):
		return "id"
	case has("timestamp", "datetime"):
		return "date and time"
	case t == "date":
		return "date"
	case strings.HasPrefix(t, "time"):
		return "time"
	case when && has("int", "text", "real"):
		return "date and time"
	case has("int", "serial", "numeric", "decimal", "real", "double", "float", "money", "number"):
		return "number"
	case has("text", "char", "clob", "string"):
		return "text"
	case has("blob", "bytea", "binary"):
		return "file"
	case has("vector"):
		return "numbers for search"
	case t == "":
		return "anything"
	}
	return t
}

// guess finds relations that only the names give away, such as customer_id.
func (s *Schema) guess() {
	for _, t := range s.Tables {
		for _, c := range t.Columns {
			if c.To != nil {
				continue
			}
			n := strings.ToLower(c.Name)
			if !strings.HasSuffix(n, "_id") && !strings.HasSuffix(c.Name, "Id") || len(n) < 4 {
				continue
			}
			n = strings.TrimSuffix(strings.TrimSuffix(n, "id"), "_")
			for _, x := range []string{n, n + "s", n + "es", strings.TrimSuffix(n, "y") + "ies"} {
				if o := s.Table(x); o != nil && (o != t || n != strings.ToLower(t.Name)) {
					c.To = &Ref{Table: o.Name, Guess: true}
					break
				}
			}
		}
	}
}

// Text tells an agent what there is, in few words.
func (s *Schema) Text() string {
	var b strings.Builder
	for _, t := range s.Tables {
		fmt.Fprintf(&b, "%s", t.Name)
		if t.Rows >= 0 {
			fmt.Fprintf(&b, " (%d rows)", t.Rows)
		}
		b.WriteString("\n")
		for _, c := range t.Columns {
			fmt.Fprintf(&b, "  %s %s", c.Name, c.Type)
			if c.Key {
				b.WriteString(" key")
			} else if c.Need {
				b.WriteString(" required")
			}
			if c.Unique {
				b.WriteString(" unique")
			}
			if c.To != nil {
				fmt.Fprintf(&b, " -> %s", c.To.Table)
				if c.To.Guess {
					b.WriteString(" (by its name only)")
				}
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}
