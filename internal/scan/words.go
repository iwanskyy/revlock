package scan

import (
	"path"
	"strings"
)

// words lists what stands around a guess and what the guess looks like, each as a number below wordSlots. The judge has
// a weight for each number, learned from public projects. The value itself is only described by its shape.
const wordSlots = 1 << 15

func words(text, p string, ls lineIndex, h *hit) []uint16 { return wordsInto(nil, text, p, ls, h) }

func wordsInto(out []uint16, text, p string, ls lineIndex, h *hit) []uint16 {
	const seed, prime = uint32(2166136261), uint32(16777619)
	add := func(tag byte, s string) {
		x := (seed ^ uint32(tag)) * prime
		for i := range len(s) {
			x = (x ^ uint32(small[s[i]])) * prime
		}
		x ^= x >> 15
		out = append(out, uint16(x%wordSlots))
	}
	each := func(tag byte, s string, most int) {
		last := ""
		for i := 0; i < len(s) && most > 0; {
			c := s[i]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				i++
				continue
			}
			k := i + 1
			if letter(c | 32) {
				for k < len(s) && letter(s[k]|32) && !(s[k] < 'a' && s[k-1] >= 'a') { // camelCase is two words
					k++
				}
			} else if c >= '0' && c <= '9' {
				for k < len(s) && s[k] >= '0' && s[k] <= '9' {
					k++
				}
			}
			w := s[i:min(k, i+16)]
			if c >= '0' && c <= '9' {
				w = "0"
			}
			add(tag, w)
			if last != "" {
				add(tag+1, last+" "+w)
			}
			last = w
			i = k
			most--
		}
	}
	from, to := ls.start(h.from), ls.end(h.to)
	a, b := max(from, h.from-160), min(to, h.to+100)
	// Nearest first: what stands right before the value says the most.
	before := text[a:h.from]
	if len(before) > 48 {
		each('a', before[len(before)-48:], 24)
		each('c', before[:len(before)-48], 30)
	} else {
		each('a', before, 24)
	}
	each('e', text[h.to:max(h.to, b)], 20)
	if h.line > 0 {
		each('g', cut(ls.line(h.line-1), 120), 20)
	}
	each('i', cut(ls.line(h.last+1), 120), 20)
	if h.guess != nil {
		each('k', h.guess.name, 8)
		add('m', h.guess.name)
		add('n', string(rune('0'+h.guess.kind))+h.guess.sep+string(rune(h.guess.quote)))
	}
	if h.rule != nil {
		add('o', h.rule.ID)
	}
	for _, w := range strings.FieldsFunc(cut(p, 200), func(r rune) bool { return r == '/' }) {
		if len(w) < 24 {
			add('p', w)
		}
	}
	add('q', path.Ext(p))
	// The look of the value: AAaa00 with every row of the same kind cut to at most three signs.
	v := cut(text[h.from:h.to], 64)
	var sh [96]byte
	n := 0
	for i := range len(v) {
		c := v[i]
		switch {
		case c >= 'A' && c <= 'Z':
			c = 'A'
		case c >= 'a' && c <= 'z':
			c = 'b'
		case c >= '0' && c <= '9':
			c = '0'
		}
		if n >= 3 && sh[n-1] == c && sh[n-2] == c && sh[n-3] == c {
			continue
		}
		sh[n] = c
		n++
	}
	look := string(sh[:n])
	add('r', look)
	for i := 0; i+3 <= len(look) && i < 24; i++ {
		add('s', look[i:i+3])
	}
	each('t', cut(v, 40), 6) // readable words in it, such as example or password
	return out
}

func cut(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
