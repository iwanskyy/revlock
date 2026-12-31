package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"revlock/internal/tokens"
)

// Code gives an agent just the declarations it names instead of whole files. What does not fit into max tokens is listed.
func (e *Engine) Code(ctx context.Context, r *Repo, names []string, max int) (string, error) {
	if len(names) == 0 {
		return "", errors.New("name at least one function, type or file")
	}
	if max <= 0 {
		max = 4000
	}
	max = min(max, 20000)
	b, err := e.Brain(ctx, r)
	if err != nil {
		return "", err
	}
	var out, left strings.Builder
	whole, used := 0, 0
	seen := map[string]bool{}
	give := func(f *BrainFile, from, to int, src []string) {
		key := fmt.Sprintf("%s:%d", f.Path, from)
		if seen[key] {
			return
		}
		seen[key] = true
		var s strings.Builder
		fmt.Fprintf(&s, "== %s:%d-%d\n", f.Path, from+1, to)
		for i := from; i < to; i++ {
			fmt.Fprintf(&s, "%d\t%s\n", i+1, src[i])
		}
		n := tokens.About(s.String())
		if used+n > max {
			fmt.Fprintf(&left, "%s:%d-%d (about %d tokens)\n", f.Path, from+1, to, n)
			return
		}
		used += n
		out.WriteString(s.String())
	}
	for _, q := range names[:min(len(names), 20)] {
		q = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(q), r.Path+"/"), "./")
		file, name, both := strings.Cut(q, "#")
		if !both {
			file, name = "", q
			if f, err := b.find(q); err == nil && (f.Path == q || strings.HasSuffix(f.Path, "/"+q)) {
				file, name = f.Path, ""
			}
		}
		var in []*BrainFile
		if file != "" {
			f, err := b.find(file)
			if err != nil {
				return "", err
			}
			in = []*BrainFile{f}
		} else {
			for _, f := range b.Files {
				in = append(in, f)
			}
			sort.Slice(in, func(i, j int) bool {
				if in[i].Test != in[j].Test {
					return in[j].Test
				}
				return in[i].Path < in[j].Path
			})
		}
		n := 0
		for _, f := range in {
			var src []string
			read := func() bool {
				if src != nil {
					return true
				}
				t, err := os.ReadFile(filepath.Join(r.Path, filepath.FromSlash(f.Path)))
				if err != nil {
					return false
				}
				src = strings.Split(strings.TrimSuffix(string(t), "\n"), "\n")
				whole += tokens.About(string(t))
				return true
			}
			if name == "" {
				if !read() {
					continue
				}
				n++
				if tokens.About(strings.Join(src, "\n")) <= max/2 {
					give(f, 0, len(src), src)
					continue
				}
				fmt.Fprintf(&out, "== %s, %d lines. Its parts, ask for them as %s#name:\n", f.Path, len(src), f.Path)
				for _, s := range f.Symbols {
					fmt.Fprintf(&out, "%s:%d ", s.Name, s.Line)
				}
				out.WriteString("\n")
				continue
			}
			for i, s := range f.Symbols {
				if s.Name != name && !strings.HasSuffix(s.Name, "."+name) || s.Line < 1 {
					continue
				}
				if n++; n > 4 {
					fmt.Fprintf(&left, "%s:%d\n", f.Path, s.Line)
					continue
				}
				if read() && s.Line <= len(src) {
					from, to := partOf(src, f.Symbols, i)
					give(f, from, to, src)
				}
			}
		}
		if n == 0 {
			fmt.Fprintf(&out, "There is no %q here. Look for it with brain_ask.\n", q)
		}
	}
	if left.Len() > 0 {
		fmt.Fprintf(&out, "Also there, but left out to save room:\n%s", left.String())
	}
	if used > 0 {
		e.Saved(ctx, r, "code", used, whole)
	}
	if whole > used*2 && used > 0 {
		fmt.Fprintf(&out, "(%d tokens instead of %d for the whole files)\n", used, whole)
	}
	return out.String(), nil
}

func indent(s string) int { return len(s) - len(strings.TrimLeft(s, " \t")) }

func isComment(s string) bool {
	s = strings.TrimSpace(s)
	for _, p := range []string{"//", "#", "*", "/*", "@", "--", "'''", `"""`} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// partOf says which lines, from 0, belong to the declaration i: its comment, and everything down to its end.
func partOf(src []string, syms []Symbol, i int) (from, to int) {
	at := syms[i].Line - 1
	from, to = at, len(src)
	in := indent(src[at])
	for _, s := range syms { // the next one that is not inside
		if s.Line-1 > at && s.Line-1 < to && s.Line <= len(src) && indent(src[s.Line-1]) <= in {
			to = s.Line - 1
		}
	}
	for k := at + 1; k < to; k++ { // or the bracket that closes it
		if t := strings.TrimSpace(src[k]); t != "" && indent(src[k]) == in && strings.IndexByte("})]", t[0]) >= 0 && strings.IndexByte(")", t[0]) < 0 && !strings.HasSuffix(t, "{") {
			to = k + 1
			break
		}
	}
	for to > at+1 && (strings.TrimSpace(src[to-1]) == "" || isComment(src[to-1])) {
		to--
	}
	for from > 0 && isComment(src[from-1]) {
		from--
	}
	return
}
