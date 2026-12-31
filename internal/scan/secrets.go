// Package scan looks for what must not be in a commit: passwords and keys, and packages that are known to be malicious.
package scan

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
	"unsafe"
)

// Version of the rules. Files that were clean are looked at again when it changes.
var Version = func() string {
	s := sha256.Sum256(append([]byte(rulesJSON), judgeBin...))
	return "2-" + hex.EncodeToString(s[:4])
}()

type Finding struct {
	Rule  string `json:"rule"`
	About string `json:"about"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Shown string `json:"shown"`           // the first characters, never the whole value
	ID    string `json:"id"`              // stands for this value in this file
	Sure  bool   `json:"sure"`            // certain enough to stop work for it
	Maybe bool   `json:"maybe,omitempty"` // so unlikely that it is only shown to somebody who wants to see everything
	Score int    `json:"score,omitempty"` // of 100, from the judge
	Lines []int  `json:"lines,omitempty"` // every place in this file, when there are several
	Until int    `json:"until,omitempty"` // the last line of a value that spans several

	known bool // the key of a known service, told by its form
	odds  float32
	near  []uint16
}

const MaxFile = 32 << 20

// Skip says whether a path never holds the project's own secrets, such as pictures and installed packages.
func Skip(p string) bool { return holds(load().skip, env{Attributes: map[string]string{"path": p}}) }

func ID(path, secret string) string {
	s := sha256.Sum256([]byte(path + "\x00" + secret))
	return hex.EncodeToString(s[:5])
}

// lower changes only plain letters, so that every byte stays where it is.
func lower(s string) string {
	if s == "" {
		return s
	}
	b := make([]byte, len(s))
	for i := range len(s) {
		b[i] = small[s[i]]
	}
	return unsafe.String(unsafe.SliceData(b), len(b)) // nobody else holds b
}

var lows = sync.Pool{New: func() any { return new([]byte) }}

var small = func() (t [256]byte) {
	for i := range t {
		if t[i] = byte(i); i >= 'A' && i <= 'Z' {
			t[i] += 32
		}
	}
	return
}()

// Tests and guides are full of passwords that open nothing. They are worth a look, but they do not stop work.
var harmless = regexp.MustCompile(`(?i)(?:^|/)(?:__tests__|tests?|testdata|specs?|fixtures?|mocks?|examples?|samples?|demos?|docs?|e2e)/|(?:_test|\.test|\.spec|_spec)\.\w+$|(?:^|/)(?:readme|changelog)[^/]*$|\.(?:md|mdx|rst|adoc|asciidoc|example|sample|template)$`)

// Secrets lists passwords and keys in one file, each value once.
func Secrets(p string, b []byte) []Finding {
	if len(b) > MaxFile || bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 || Skip(p) {
		return nil
	}
	text := unsafe.String(unsafe.SliceData(b), len(b)) // only read, and what is kept of it is copied
	if text == "" {
		return nil
	}
	ls := linesOf(text)
	hits, j := places(p, text, ls), theJudge()
	var out []Finding
	at := map[string]int{}
	for _, h := range hits {
		known := h.rule != nil && h.rule.Confidence == "high"
		if !known && !h.deep && h.score < j.maybe {
			continue
		}
		f := Finding{Rule: "password", About: "Looks like a password or key", Path: p, Line: h.line + 1, Score: int(h.score * 100)}
		if h.last > h.line {
			f.Until = h.last + 1
		}
		if h.rule != nil {
			f.Rule, f.About = h.rule.ID, keyOf(h.rule.ID)
		} else if h.guess != nil {
			f.About = called(h.guess)
		}
		if h.deep {
			f.About += " Hidden in base64."
		}
		f.Sure = h.deep || known && h.score >= j.maybe || h.score >= j.sure && !harmless.MatchString(p)
		f.Maybe = !f.Sure && !known && h.score < j.note
		f.known, f.odds, f.near = known || h.deep, odds(min(max(h.score, 1e-6), 1-1e-6)), h.near
		secret := text[h.from:h.to]
		f.ID = ID(p, secret)
		if i, ok := at[f.ID]; ok {
			g := &out[i]
			if len(g.Lines) == 0 {
				g.Lines = []int{g.Line}
			}
			if !slices.Contains(g.Lines, f.Line) && len(g.Lines) < 200 {
				g.Lines = append(g.Lines, f.Line)
			}
			if f.odds > g.odds {
				g.odds, g.near = f.odds, f.near
			}
			g.Sure, g.Maybe, g.known, g.Score = g.Sure || f.Sure, g.Maybe && f.Maybe && !f.Sure, g.known || f.known, max(g.Score, f.Score)
			continue
		}
		f.Shown = shown(text[h.from:h.to])
		at[f.ID] = len(out)
		out = append(out, f)
	}
	slices.SortStableFunc(out, func(a, b Finding) int { return cmp.Compare(a.Line, b.Line) })
	return out
}

func shown(s string) string {
	r := []rune(strings.TrimSpace(s))
	switch {
	case len(r) > 24:
		return string(r[:4]) + "…"
	case len(r) > 12:
		return string(r[:2]) + "…"
	}
	return "…"
}

// keyOf turns the name of a rule into words: github-pat, slack-bot-token.1.
func keyOf(id string) string {
	id, _, _ = strings.Cut(id, ".")
	if id == "private-key" {
		return "A private key"
	}
	return "Key: " + strings.ReplaceAll(id, "-", " ")
}

func called(g *guess) string {
	switch g.kind {
	case kindURL:
		return "A password inside an address"
	case kindScheme:
		return "A sign-in header with its key"
	case kindBytes:
		return "A key written as numbers"
	case kindAlone:
		return "Looks like a key"
	}
	n := g.name
	if len(n) > 40 {
		n = n[:40]
	}
	n = strings.ToValidUTF8(n, "")
	return "Value of “" + n + "”"
}

// places finds everything in a file that may be a secret and scores it.
func places(p, text string, ls lineIndex) []hit {
	c := load()
	buf := lows.Get().(*[]byte)
	defer lows.Put(buf)
	if cap(*buf) < len(text) {
		*buf = make([]byte, len(text)+len(text)/4)
	}
	to := (*buf)[:len(text)]
	for i := range to {
		to[i] = small[text[i]]
	}
	low := unsafe.String(unsafe.SliceData(to), len(to)) // gone after this call
	sp := spotLists.Get().(*spots)
	defer spotLists.Put(sp)
	c.spots(low, sp)
	hits := append(c.known(p, text, low, ls, sp.key), c.packed(p, text, ls)...)
	n := len(hits)
	hits = append(hits, guesses(text, low, ls, sp)...)
	for i := n; i < len(hits); i++ {
		hits[i].line = ls.at(hits[i].from)
		hits[i].last = ls.at(max(hits[i].from, hits[i].to-1))
	}
	// One place, one hit: a rule names the service, a guess knows what the value is called.
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(b.to, a.to)) })
	out := hits[:0]
	for _, h := range hits {
		if len(out) > 0 {
			l := &out[len(out)-1]
			if l.rule == nil && h.rule == nil && l.guess.kind != kindAlone && h.guess.kind != kindAlone && h.from > l.from && h.to <= l.to && l.to-l.from > h.to-h.from+8 {
				out = append(out, h) // settings inside a text, each with a name of its own
				continue
			}
			if h.from < l.to || h.from == l.from {
				if l.rule == nil && h.rule != nil {
					g := cmp.Or(l.guess, h.guess)
					*l = h
					l.guess = g
				} else if l.guess == nil {
					l.guess = h.guess
				} else if h.guess != nil && l.rule == nil && l.guess.kind == kindAlone && h.guess.kind != kindAlone {
					*l = h // it does have a name
				} else if l.rule != nil && h.rule != nil && rank(h.rule) > rank(l.rule) {
					l.rule = h.rule
				} else if l.rule == nil && h.guess != nil && h.guess.kind != kindNamed && l.guess.kind == kindNamed {
					*l = h
				}
				continue
			}
		}
		out = append(out, h)
	}
	hits = out
	a, j := describe(p, text, ls, hits), theJudge()
	for i := range hits {
		if h := &hits[i]; !plain(text, h) {
			f := a.features(text, ls, h)
			z := j.quick(f)
			if z >= j.pass {
				h.near = once(words(text, p, ls, h))
				z = (z + j.read(f, h.near)) / 2
			}
			h.score = chance(z)
		}
	}
	for i := 1; i < len(hits); i++ { // of a text and what stands in it, only the likelier one counts
		if o, h := &hits[i-1], &hits[i]; h.from < o.to && o.rule == nil && h.rule == nil {
			if h.score >= o.score {
				o.score = 0
			} else {
				h.score = 0
			}
		}
	}
	return hits
}

// packed looks inside base64, where settings of Kubernetes and sign-in headers hide keys from a plain search.
func (c *book) packed(p, text string, ls lineIndex) (out []hit) {
	const least = 24
	for i, deep, single := 0, 0, 0; i+least <= len(text) && deep < 200; i++ {
		// A letter that does not belong rules out everything up to it, so most text is stepped over.
		e := i + least - 1
		for e >= i && b64[text[e]] {
			e--
		}
		if e >= i {
			i = e
			continue
		}
		e = i + least
		for e < len(text) && b64[text[e]] {
			e++
		}
		if single < maxAlone {
			if h, ok := alone(text, i, e); ok {
				h.line, h.last = ls.at(h.from), ls.at(h.to-1)
				out = append(out, h)
				single++
			}
		}
		if e-i <= 200000 {
			if d := decoded(text[i:e]); d != "" {
				var in spots
				l := lower(d)
				c.spots(l, &in)
				for _, h := range c.known(p, d, l, linesOf(d), in.key) {
					if h.rule.Confidence == "high" {
						out = append(out, hit{rule: h.rule, from: i, to: e, line: ls.at(i), last: ls.at(e - 1), deep: true})
						deep++
						break
					}
				}
			}
		}
		i = e
	}
	return
}

var b64 = func() (t [256]bool) {
	for _, c := range "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/_-=" {
		t[c] = true
	}
	return
}()

// Hide takes passwords and keys out of a text before somebody else reads it, such as an AI in the cloud. name is the file
// the text comes from, or "" when it comes from several.
func Hide(name, text string) (string, int) {
	s, l := Hidden(name, text)
	return s, len(l)
}

// Hidden does the same and says for each value what it is called (ID) and what kind it is (Rule), never the value.
func Hidden(name, text string) (string, []Finding) {
	if len(text) > MaxFile || text == "" || !utf8.ValidString(text) {
		return text, nil
	}
	ls := linesOf(text)
	hits, j, at := places(name, text, ls), theJudge(), 0
	var l []Finding
	var b strings.Builder
	for _, h := range hits {
		if h.from < at || !(h.rule != nil && h.rule.Confidence == "high" && h.score >= j.maybe || h.score >= j.sure) {
			continue
		}
		b.WriteString(text[at:h.from])
		b.WriteString("[hidden by Revlock]")
		at = h.to
		f := Finding{ID: ID("", text[h.from:h.to]), Rule: "password"}
		if h.rule != nil {
			f.Rule = h.rule.ID
		}
		l = append(l, f)
	}
	if l == nil {
		return text, nil
	}
	b.WriteString(text[at:])
	return b.String(), l
}

func rank(r *rule) int { return map[string]int{"low": 1, "medium": 2, "high": 3}[r.Confidence] }

var nothing = regexp.MustCompile(`^(?i:true|false|null|none|nil|undefined|string|\*+|x+|\.+|-+|_+|\$\{[^}]*\}|\{\{[^}]*\}\}|\$[A-Za-z_]\w*|%\w+%|<[^>]*>|sha(?:1|256|384|512)-[A-Za-z0-9+/]{20,}={0,2})$`) // the last are checksums of packages, which are public

// plain says whether a value is certainly no secret, so that the judge is not even asked.
func plain(text string, h *hit) bool {
	v := text[h.from:h.to]
	return h.rule == nil && (len(v) < 3 || nothing.MatchString(v) || h.guess != nil && notKey.MatchString(h.guess.name)) || !utf8.ValidString(v)
}

var notKey = regexp.MustCompile(`(?i)^[\w.-]*key(?:board|press|down|up|stroke|frame)s?$`)
