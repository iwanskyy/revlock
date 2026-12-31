package scan

import (
	"strings"
	"sync"
)

// Most letters of a file begin nothing of interest. One table, asked once per letter with that letter and the two after
// it, says where a keyword, a telling name or a sign-in may begin, so the slower looks only happen there.
const (
	spotKey    = 1 << iota // a keyword of a rule
	spotName               // a word such as password
	spotSignIn             // ://, "bearer ", -u
)

type spots struct{ key, name, signIn []int32 }

var spotLists = sync.Pool{New: func() any { return new(spots) }}

func three(a, b, c byte) int { return int(a&31)<<10 | int(b&31)<<5 | int(c&31) }

func (c *book) fillSpots() {
	put := func(w string, bit uint8) {
		if len(w) > 2 {
			c.spot[three(w[0], w[1], w[2])] |= bit
			return
		}
		for x := range 32 {
			c.spot[three(w[0], w[1], byte(x))] |= bit
		}
	}
	for _, l := range c.first {
		for _, k := range l {
			put(k.word, spotKey)
		}
	}
	for i, yes := range anchorAny {
		if !yes {
			continue
		}
		w := string([]byte{byte(i >> 8), byte(i)})
		if len(anchors[i]) == 0 || i>>8 == '"' || strings.IndexByte("kdpq", byte(i>>8)) >= 0 && byte(i) == ':' {
			put(w, spotName)
		}
		for _, a := range anchors[i] {
			put(a.word, spotName)
		}
	}
	put("://", spotSignIn)
	put("-u", spotSignIn)
	put("--u", spotSignIn)
	for s := range schemes { // found one letter early, at the last letter of the word
		put(s[len(s)-1:]+" ", spotSignIn)
	}
}

func (c *book) spots(low string, s *spots) {
	s.key, s.name, s.signIn = s.key[:0], s.name[:0], s.signIn[:0]
	if len(low) < 2 {
		return
	}
	at := three(0, low[0], low[1])
	for i := 0; i+1 < len(low); i++ {
		at = at << 5 & 0x7fff
		if i+2 < len(low) {
			at |= int(low[i+2] & 31)
		}
		b := c.spot[at]
		if b == 0 {
			continue
		}
		if b&spotKey != 0 {
			s.key = append(s.key, int32(i))
		}
		if b&spotName != 0 {
			s.name = append(s.name, int32(i))
		}
		if b&spotSignIn != 0 {
			s.signIn = append(s.signIn, int32(i))
		}
	}
}
