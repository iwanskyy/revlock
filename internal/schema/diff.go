package schema

import (
	"fmt"
	"slices"
	"strings"
)

// Change is one difference between two states of a database, in plain words.
type Change struct {
	Kind  string `json:"kind"`
	Table string `json:"table"`
	Text  string `json:"text"`
	Loses bool   `json:"loses,omitempty"` // something that is stored now is gone afterwards
	Care  string `json:"care,omitempty"`  // what can go wrong with rows that exist already
	col   string
	was   string
}

type renames struct {
	tables map[string]string // new name -> old one
	cols   map[string]string // table.new -> old one
}

// said reads from the statements what the structure alone does not show: names that changed and rows that are touched.
func said(a *Schema, files []File) (r renames, out []Change) {
	r = renames{map[string]string{}, map[string]string{}}
	made, seen := map[string]bool{}, map[string]bool{}
	// Keep the identity of tables that held data before these files, even when
	// they are renamed or replaced by a new table of exactly the same shape.
	original := map[string]string{}
	for _, t := range a.Tables {
		original[strings.ToLower(t.Name)] = t.Name
	}
	add := func(c Change) {
		if !made[strings.ToLower(c.Table)] && !seen[c.Kind+c.Table] {
			seen[c.Kind+c.Table] = true
			out = append(out, c)
		}
	}
	for _, f := range files {
		for _, st := range Split(f.SQL) {
			c := &cursor{l: st.tok}
			switch {
			case c.take("CREATE", "TABLE"):
				c.take("IF", "NOT", "EXISTS")
				t := strings.ToLower(c.name())
				made[t] = true
				if _, exists := original[t]; !exists {
					original[t] = ""
				}
			case c.take("DROP", "TABLE"):
				c.take("IF", "EXISTS")
				t := strings.ToLower(c.name())
				if n := original[t]; n != "" && !seen["drop"+n] {
					seen["drop"+n] = true
					out = append(out, Change{Kind: "drop", Table: n, Loses: true,
						Text: fmt.Sprintf("Table “%s” is dropped with everything in it", n)})
				}
				delete(original, t)
				delete(made, t)
			case c.take("ALTER", "TABLE"):
				c.take("IF", "EXISTS")
				c.take("ONLY")
				t := c.name()
				if c.take("RENAME", "TO") {
					n := c.name()
					if !made[strings.ToLower(t)] {
						r.tables[strings.ToLower(n)] = t
					}
					original[strings.ToLower(n)] = original[strings.ToLower(t)]
					delete(original, strings.ToLower(t))
				} else if c.take("RENAME") && !c.peek().is("CONSTRAINT") {
					c.take("COLUMN")
					old := c.next().text
					if c.take("TO") {
						r.cols[strings.ToLower(t+"."+c.next().text)] = old
					}
				}
			case c.take("DELETE", "FROM"):
				t := c.name()
				add(Change{Kind: "delete", Table: t, Loses: true, Text: fmt.Sprintf("Rows in “%s” are deleted", t)})
			case c.take("TRUNCATE"):
				c.take("TABLE")
				t := c.name()
				add(Change{Kind: "delete", Table: t, Loses: true, Text: fmt.Sprintf("Everything in “%s” is deleted", t)})
			case c.take("UPDATE"):
				if c.take("OR") {
					c.next()
				}
				t := c.name()
				add(Change{Kind: "update", Table: t, Text: fmt.Sprintf("Rows in “%s” get other values", t), Care: "What was there before is overwritten."})
			}
		}
	}
	return
}

func fields(n int) string {
	if n == 1 {
		return "1 field"
	}
	return fmt.Sprintf("%d fields", n)
}

// Diff says what turns one state into the other. The new files tell about names and rows.
func Diff(a, b *Schema, files []File) []Change {
	r, touched := said(a, files)
	out := []Change{}
	add := func(kind, table, col, text string, more ...func(*Change)) {
		c := Change{Kind: kind, Table: table, Text: text, col: col}
		for _, f := range more {
			f(&c)
		}
		out = append(out, c)
	}
	loses := func(c *Change) { c.Loses = true }
	care := func(s string) func(*Change) { return func(c *Change) { c.Care = s } }
	was := func(s string) func(*Change) { return func(c *Change) { c.was = s } }
	taken := map[string]bool{}
	for _, t := range b.Tables {
		o := a.Table(t.Name)
		if o == nil {
			if n := r.tables[strings.ToLower(t.Name)]; n != "" && a.Table(n) != nil && b.Table(n) == nil {
				o = a.Table(n)
				add("rename", t.Name, "", fmt.Sprintf("Table “%s” is called “%s” from now on", n, t.Name), was(n), care("Code that still uses the old name breaks."))
			}
		}
		if o == nil {
			var to []string
			for _, c := range t.Columns {
				if c.To != nil && !slices.Contains(to, c.To.Table) {
					to = append(to, c.To.Table)
				}
			}
			s := fmt.Sprintf("New table “%s” with %s", t.Name, fields(len(t.Columns)))
			if len(to) > 0 {
				s += ", tied to " + strings.Join(to, ", ")
			}
			add("table+", t.Name, "", s)
			continue
		}
		taken[strings.ToLower(o.Name)] = true
		gone := map[string]bool{}
		for _, c := range t.Columns {
			x := o.Column(c.Name)
			if x == nil {
				if n := r.cols[strings.ToLower(t.Name+"."+c.Name)]; n != "" && o.Column(n) != nil && t.Column(n) == nil {
					x = o.Column(n)
					add("rename", t.Name, c.Name, fmt.Sprintf("In “%s” the field “%s” is called “%s” from now on", t.Name, n, c.Name), was(n), care("Code that still uses the old name breaks."))
				}
			}
			if x == nil {
				l := []func(*Change){}
				if c.Need && c.Default == "" && !c.Key {
					l = append(l, care("It must be filled in and has no usual value, so it fails when there are rows already."))
				}
				add("col+", t.Name, c.Name, fmt.Sprintf("“%s” gets a new field “%s”: %s", t.Name, c.Name, c.Kind), l...)
				continue
			}
			gone[strings.ToLower(x.Name)] = true
			if !strings.EqualFold(x.Type, c.Type) {
				add("type", t.Name, c.Name, fmt.Sprintf("In “%s” the field “%s” turns from %s into %s", t.Name, c.Name, x.Type, c.Type), care("Values that do not fit the new form are cut or refused."))
			}
			switch {
			case c.Need && !x.Need:
				add("need", t.Name, c.Name, fmt.Sprintf("In “%s” the field “%s” must be filled in from now on", t.Name, c.Name), care("It fails when there are rows where it is empty."))
			case !c.Need && x.Need:
				add("need", t.Name, c.Name, fmt.Sprintf("In “%s” the field “%s” may be empty from now on", t.Name, c.Name))
			}
			if c.Unique && !x.Unique {
				add("unique", t.Name, c.Name, fmt.Sprintf("In “%s” no two rows may have the same “%s” from now on", t.Name, c.Name), care("It fails when two rows have the same already."))
			} else if !c.Unique && x.Unique {
				add("unique", t.Name, c.Name, fmt.Sprintf("In “%s” several rows may have the same “%s” from now on", t.Name, c.Name))
			}
			ref := func(c *Column) string {
				if c.To == nil || c.To.Guess {
					return ""
				}
				return c.To.Table
			}
			if p, q := ref(x), ref(c); !strings.EqualFold(p, q) && !strings.EqualFold(r.tables[strings.ToLower(q)], p) {
				if q != "" {
					add("tie", t.Name, c.Name, fmt.Sprintf("“%s” is tied to “%s” through “%s”", t.Name, q, c.Name), care("It fails when a row points to something that is not there."))
				} else {
					add("tie", t.Name, c.Name, fmt.Sprintf("“%s” is no longer tied to “%s”", t.Name, p))
				}
			}
		}
		for _, x := range o.Columns {
			if !gone[strings.ToLower(x.Name)] {
				add("col-", t.Name, x.Name, fmt.Sprintf("“%s” loses the field “%s” and what is in it", t.Name, x.Name), loses)
			}
		}
		if o.Guarded != t.Guarded {
			add("guard", t.Name, "", map[bool]string{true: fmt.Sprintf("“%s” is closed: only who a rule names may read it", t.Name), false: fmt.Sprintf("“%s” is open: rules about who may read it no longer count", t.Name)}[t.Guarded])
		}
	}
	for _, o := range a.Tables {
		if !taken[strings.ToLower(o.Name)] {
			add("table-", o.Name, "", fmt.Sprintf("Table “%s” is removed with everything in it", o.Name), loses)
		}
	}
	for _, c := range touched {
		// A table that stays gone already has a structural table- change.
		removed := c.Kind == "drop" && slices.ContainsFunc(out, func(x Change) bool {
			return x.Kind == "table-" && strings.EqualFold(x.Table, c.Table)
		})
		if a.Table(c.Table) != nil && !removed {
			out = append(out, c)
		}
	}
	return out
}

func quote(n string) string { return `"` + strings.ReplaceAll(n, `"`, `""`) + `"` }

// Back writes the statements that take a change back. Whatever cannot be taken back by statements makes ok false: then
// only a copy from before helps.
func Back(a, b *Schema, l []Change) (sql []string, ok bool) {
	ok = true
	var first, last []string
	for i := len(l) - 1; i >= 0; i-- {
		c := l[i]
		switch {
		case c.Kind == "table+":
			last = append(last, "DROP TABLE "+quote(c.Table))
		case c.Kind == "col+":
			last = append(last, "ALTER TABLE "+quote(c.Table)+" DROP COLUMN "+quote(c.col))
		case c.Kind == "rename" && c.col == "":
			last = append(last, "ALTER TABLE "+quote(c.Table)+" RENAME TO "+quote(c.was))
		case c.Kind == "rename":
			last = append(last, "ALTER TABLE "+quote(c.Table)+" RENAME COLUMN "+quote(c.col)+" TO "+quote(c.was))
		default:
			ok = false
		}
	}
	// Indexes that came along go first, because a column that one of them uses cannot be removed.
	for _, t := range b.Tables {
		var o *Table
		for _, x := range a.Tables {
			if strings.EqualFold(x.Name, t.Name) {
				o = x
			}
		}
		if o == nil {
			continue
		}
		for n := range t.indexes {
			if _, had := o.indexes[n]; !had {
				first = append(first, "DROP INDEX "+quote(n))
			}
		}
	}
	slices.Sort(first)
	return append(first, last...), ok
}
