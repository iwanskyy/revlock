package agents

import (
	"encoding/json"
	"errors"
	"strings"
)

// Settings files are written by people and hold comments, so they are edited as text instead of being rewritten.

// plain blanks out comments and trailing commas, keeping every offset where it was.
func plain(b []byte) []byte {
	out := append([]byte{}, b...)
	if len(out) >= 3 && out[0] == 0xEF && out[1] == 0xBB && out[2] == 0xBF {
		out[0], out[1], out[2] = ' ', ' ', ' '
	}
	comma := -1
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '"':
			for i++; i < len(out) && out[i] != '"'; i++ {
				if out[i] == '\\' {
					i++
				}
			}
			comma = -1
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			for ; i < len(out); i++ {
				end := out[i] == '*' && i+1 < len(out) && b[i+1] == '/' && i > 1 && out[i-1] == ' '
				if out[i] != '\n' {
					out[i] = ' '
				}
				if end {
					i++
					out[i] = ' '
					break
				}
			}
		case c == ',':
			comma = i
		case c == '}' || c == ']':
			if comma >= 0 {
				out[comma] = ' '
			}
			comma = -1
		case c != ' ' && c != '\t' && c != '\n' && c != '\r':
			comma = -1
		}
	}
	return out
}

type pair struct{ key, val, end int } // offsets of a key, its value and the byte after it

var errShape = errors.New("the settings file has an unusual layout, so it was left alone")

// object lists the pairs of the object that starts at p.
func object(s []byte, p int) (map[string]pair, int, error) {
	m := map[string]pair{}
	sp := func() {
		for p < len(s) && strings.IndexByte(" \t\r\n,:", s[p]) >= 0 {
			p++
		}
	}
	if p >= len(s) || s[p] != '{' {
		return nil, 0, errShape
	}
	p++
	for {
		sp()
		if p >= len(s) {
			return nil, 0, errShape
		}
		if s[p] == '}' {
			return m, p, nil
		}
		k, e := p, skip(s, p)
		var name string
		if json.Unmarshal(s[k:e], &name) != nil {
			return nil, 0, errShape
		}
		p = e
		sp()
		v := p
		if p = skip(s, p); p <= v {
			return nil, 0, errShape
		}
		m[name] = pair{k, v, p}
	}
}

// skip returns the offset after the value at p.
func skip(s []byte, p int) int {
	depth := 0
	for ; p < len(s); p++ {
		switch s[p] {
		case '"':
			for p++; p < len(s) && s[p] != '"'; p++ {
				if s[p] == '\\' {
					p++
				}
			}
			if depth == 0 {
				return min(p+1, len(s))
			}
		case '{', '[':
			depth++
		case '}', ']':
			if depth--; depth == 0 {
				return p + 1
			}
			if depth < 0 {
				return p
			}
		case ',', ' ', '\t', '\r', '\n':
			if depth == 0 {
				return p
			}
		}
	}
	return p
}

func start(s []byte) int {
	for i, c := range s {
		if strings.IndexByte(" \t\r\n", c) < 0 {
			return i
		}
	}
	return len(s)
}

func addKey(src string, at []string, key, val string) (string, error) {
	if strings.TrimSpace(src) == "" {
		src = "{}\n"
	}
	s := plain([]byte(src))
	p := start(s)
	m, _, err := object(s, p)
	if err != nil {
		return "", err
	}
	pad := "  "
	for i, k := range at {
		x, ok := m[k]
		if !ok {
			// The section is missing: write the rest of the path in one go.
			for j := len(at) - 1; j > i; j-- {
				val, key = "{ "+quote(key)+": "+val+" }", at[j]
			}
			val, key = "{\n"+pad+"  "+quote(key)+": "+val+"\n"+pad+"}", k
			break
		}
		p = x.val
		if m, _, err = object(s, p); err != nil {
			return "", err
		}
		pad += "  "
	}
	tail := ","
	if len(m) == 0 {
		tail = ""
	}
	rest := src[p+1:]
	if len(m) == 0 && strings.HasPrefix(strings.TrimLeft(rest, " \t"), "}") {
		rest = "\n" + pad[2:] + strings.TrimLeft(rest, " \t")
	}
	return src[:p+1] + "\n" + pad + quote(key) + ": " + val + tail + rest, nil
}

func dropKey(src string, at []string, key string) (string, error) {
	s := plain([]byte(src))
	p := start(s)
	for _, k := range at {
		m, _, err := object(s, p)
		if err != nil {
			return "", err
		}
		x, ok := m[k]
		if !ok {
			return src, nil
		}
		p = x.val
	}
	m, _, err := object(s, p)
	if err != nil {
		return "", err
	}
	x, ok := m[key]
	if !ok {
		return src, nil
	}
	a, b := x.key, x.end
	for b < len(s) && (s[b] == ' ' || s[b] == '\t') {
		b++
	}
	if b < len(s) && src[b] == ',' {
		b++
	} else { // the last pair: take the comma before it instead
		for i := a - 1; i > p; i-- {
			if s[i] == ',' {
				src = src[:i] + " " + src[i+1:]
				break
			}
			if strings.IndexByte(" \t\r\n", s[i]) < 0 {
				break
			}
		}
	}
	// Take the whole line when nothing else is on it.
	i := a
	for i > 0 && (src[i-1] == ' ' || src[i-1] == '\t') {
		i--
	}
	if i > 0 && src[i-1] == '\n' && b < len(src) && (src[b] == '\n' || src[b] == '\r') {
		a = i - 1
	}
	return src[:a] + src[b:], nil
}
