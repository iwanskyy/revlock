package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// Claude Code shortens a long conversation, and what was agreed in it can get lost. It runs a program of the person's
// choice right before and after, so that is where Revlock gives the project's memory back.

// Hooks is what Claude Code has to run, in the form of its settings.
func Hooks(program string) map[string]any {
	one := func(arg string) []any {
		return []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": shellQuote(program) + " recall " + arg, "timeout": 15}}}}
	}
	return map[string]any{"SessionStart": one("--hook"), "PreCompact": one("--before")}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func settingsFile() (string, error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	p := filepath.Join(h, ".claude", "settings.json")
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return p, nil
}

func ours(v any) bool {
	b, _ := json.Marshal(v)
	return strings.Contains(string(b), " recall --hook") || strings.Contains(string(b), " recall --before")
}

// Remembers says whether Claude Code asks Revlock for the project's memory.
func Remembers() bool {
	p, err := settingsFile()
	if err != nil {
		return false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	var m map[string]any
	return json.Unmarshal(plain(b), &m) == nil && ours(dig(m, "hooks", "SessionStart"))
}

// Remember writes the two entries into Claude Code's settings, or takes them out. Everything else stays as it is, down to
// comments and spaces.
func Remember(program string, on bool) error {
	p, err := settingsFile()
	if err != nil {
		return err
	}
	old, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	src := string(old)
	for _, ev := range []string{"SessionStart", "PreCompact"} {
		if src, err = dropOurs(src, ev); err != nil {
			return err
		}
		if on {
			b, _ := json.Marshal(Hooks(program)[ev].([]any)[0])
			if src, err = addTo(src, ev, string(b)); err != nil {
				return err
			}
		}
	}
	if src == string(old) {
		return nil
	}
	var before, after map[string]any
	if len(strings.TrimSpace(string(old))) > 0 && json.Unmarshal(plain(old), &before) != nil || json.Unmarshal(plain([]byte(src)), &after) != nil {
		return errShape
	}
	for _, m := range []map[string]any{before, after} {
		strip(m)
	}
	if len(before) != len(after) || len(before) > 0 && !reflect.DeepEqual(before, after) {
		return errShape
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(p); err == nil {
		mode = st.Mode().Perm()
		if err := os.WriteFile(p+".before-revlock", old, mode); err != nil {
			return err
		}
	}
	if now, _ := os.ReadFile(p); string(now) != string(old) {
		return fmt.Errorf("Claude Code changed its settings at the same moment: try again")
	}
	tmp := p + ".revlock-new"
	if err := os.WriteFile(tmp, []byte(src), mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// strip takes out what is ours, and what is empty without it, to compare the rest.
func strip(m map[string]any) {
	h, ok := m["hooks"].(map[string]any)
	if !ok {
		return
	}
	for _, ev := range []string{"SessionStart", "PreCompact"} {
		l, ok := h[ev].([]any)
		if !ok {
			continue
		}
		rest := []any{}
		for _, x := range l {
			if !ours(x) {
				rest = append(rest, x)
			}
		}
		if h[ev] = rest; len(rest) == 0 {
			delete(h, ev)
		}
	}
	if len(h) == 0 {
		delete(m, "hooks")
	}
}

// at finds the list of one event. ok is false when it is not there.
func eventAt(s []byte, ev string) (x pair, ok bool, err error) {
	m, _, err := object(s, start(s))
	if err != nil {
		return x, false, err
	}
	h, ok := m["hooks"]
	if !ok {
		return x, false, nil
	}
	if m, _, err = object(s, h.val); err != nil {
		return x, false, err
	}
	x, ok = m[ev]
	if ok && s[x.val] != '[' {
		return x, false, errShape
	}
	return x, ok, nil
}

func addTo(src, ev, item string) (string, error) {
	if strings.TrimSpace(src) == "" {
		src = "{}\n"
	}
	s := plain([]byte(src))
	x, ok, err := eventAt(s, ev)
	if err != nil {
		return "", err
	}
	if !ok {
		return addKey(src, []string{"hooks"}, ev, "["+item+"]")
	}
	sep := ", "
	if strings.TrimSpace(string(s[x.val+1:x.end-1])) == "" {
		sep = ""
	}
	return src[:x.val+1] + item + sep + src[x.val+1:], nil
}

func dropOurs(src, ev string) (string, error) {
	for {
		if strings.TrimSpace(src) == "" {
			return src, nil
		}
		s := plain([]byte(src))
		x, ok, err := eventAt(s, ev)
		if err != nil || !ok {
			return src, err
		}
		type item struct{ a, b int }
		var l []item
		for p := x.val + 1; p < x.end-1; {
			if strings.IndexByte(" \t\r\n,", s[p]) >= 0 {
				p++
				continue
			}
			e := skip(s, p)
			if e <= p {
				return "", errShape
			}
			l = append(l, item{p, e})
			p = e
		}
		hit := -1
		for i, it := range l {
			var v any
			if json.Unmarshal(s[it.a:it.b], &v) == nil && ours(v) {
				hit = i
			}
		}
		if hit < 0 {
			return src, nil
		}
		if len(l) == 1 {
			if src, err = dropKey(src, []string{"hooks"}, ev); err != nil {
				return "", err
			}
			s = plain([]byte(src))
			if m, _, err := object(s, start(s)); err == nil {
				if h, ok := m["hooks"]; ok {
					if in, _, err := object(s, h.val); err == nil && len(in) == 0 {
						return dropKey(src, nil, "hooks")
					}
				}
			}
			return src, nil
		}
		a, b := l[hit].a, l[hit].b
		if hit+1 < len(l) {
			b = l[hit+1].a
		} else {
			a = l[hit-1].b
		}
		src = src[:a] + src[b:]
	}
}
