// Package tokens counts how many tokens a text costs an AI. The table is cl100k_base, published by OpenAI under the MIT
// license. Every model cuts text a little differently, so for other models the number is an estimate, and a close one.
package tokens

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

//go:embed ranks.gz
var packed []byte

var table = sync.OnceValue(func() map[string]int32 {
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		panic(err) // built in, and covered by a test
	}
	m := make(map[string]int32, 100_256)
	for s := bufio.NewScanner(z); s.Scan(); {
		word, n, _ := strings.Cut(s.Text(), " ")
		b, _ := base64.StdEncoding.DecodeString(word)
		r, _ := strconv.Atoi(n)
		m[string(b)] = int32(r)
	}
	return m
})

// Count says how many tokens s is.
func Count(s string) int {
	t, n := table(), 0
	Pieces(s, func(p string) {
		if _, ok := t[p]; ok {
			n++
		} else if len(p) > 4000 { // one endless word, such as packed data
			n += pairs(p[:4000], t) * len(p) / 4000
		} else {
			n += pairs(p, t)
		}
	})
	return n
}

// About is a quick estimate for long texts, where counting would take longer than it is worth.
func About(s string) int {
	const part = 6000
	if len(s) <= 3*part {
		return Count(s)
	}
	mid := (len(s) - part) / 2
	n := Count(s[:part]) + Count(s[mid:mid+part]) + Count(s[len(s)-part:])
	return int(int64(n) * int64(len(s)) / (3 * part))
}

// Pieces cuts text into words, numbers and signs the way the table expects.
func Pieces(s string, f func(string)) {
	at := func(i int) (rune, int) {
		if i >= len(s) {
			return -1, 0
		}
		if s[i] < utf8.RuneSelf {
			return rune(s[i]), 1
		}
		return utf8.DecodeRuneInString(s[i:])
	}
	letters := func(i int) int {
		for {
			r, n := at(i)
			if n == 0 || !unicode.IsLetter(r) {
				return i
			}
			i += n
		}
	}
	for i := 0; i < len(s); {
		r, n := at(i)
		if r == '\'' {
			end := 0
			for _, x := range []string{"s", "t", "re", "ve", "m", "ll", "d"} {
				if i+1+len(x) <= len(s) && strings.EqualFold(s[i+1:i+1+len(x)], x) {
					end = i + 1 + len(x)
					break
				}
			}
			if end > 0 {
				f(s[i:end])
				i = end
				continue
			}
		}
		if unicode.IsLetter(r) {
			e := letters(i)
			f(s[i:e])
			i = e
			continue
		}
		if unicode.IsNumber(r) {
			e := i
			for range 3 {
				if r, n := at(e); n > 0 && unicode.IsNumber(r) {
					e += n
				} else {
					break
				}
			}
			f(s[i:e])
			i = e
			continue
		}
		if r != '\r' && r != '\n' { // one sign or space may lead a word
			if e := letters(i + n); e > i+n {
				f(s[i:e])
				i = e
				continue
			}
		}
		e := i
		if r == ' ' {
			e++
		}
		sign := e
		for {
			r, n := at(e)
			if n == 0 || unicode.IsSpace(r) || unicode.IsLetter(r) || unicode.IsNumber(r) {
				break
			}
			e += n
		}
		if e > sign {
			for e < len(s) && (s[e] == '\r' || s[e] == '\n') {
				e++
			}
			f(s[i:e])
			i = e
			continue
		}
		// Only white space is left: up to its last line break, or all but the one that leads what follows.
		e, br, last := i, 0, i
		for {
			r, n := at(e)
			if n == 0 || !unicode.IsSpace(r) {
				break
			}
			last = e
			e += n
			if r == '\r' || r == '\n' {
				br = e
			}
		}
		if br > 0 {
			e = br
		} else if e < len(s) && last > i {
			e = last
		}
		f(s[i:e])
		i = e
	}
}

// pairs joins the pair with the lowest rank until none is left.
func pairs(p string, t map[string]int32) int {
	if len(p) < 2 {
		return len(p)
	}
	cut := make([]int, len(p)+1)
	for i := range cut {
		cut[i] = i
	}
	rank := func(i int) int32 {
		if i+2 < len(cut) {
			if r, ok := t[p[cut[i]:cut[i+2]]]; ok {
				return r
			}
		}
		return 1 << 30
	}
	rs := make([]int32, len(cut))
	for i := range rs {
		rs[i] = rank(i)
	}
	for len(cut) > 2 {
		best := 0
		for i := range rs[:len(cut)-2] {
			if rs[i] < rs[best] {
				best = i
			}
		}
		if rs[best] == 1<<30 {
			break
		}
		cut, rs = append(cut[:best+1], cut[best+2:]...), append(rs[:best+1], rs[best+2:]...)
		rs[best] = rank(best)
		if best > 0 {
			rs[best-1] = rank(best - 1)
		}
	}
	return len(cut) - 1
}
