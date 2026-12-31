package scan

import (
	"encoding/base32"
	"strings"
)

// A key can stand in a file with nothing around it that says so: new Mailgun("key-…"). Then only its look gives it away.
// The judge decides; here the rows of letters that cannot be a key are left out, and there are many of those.

var nkeyRule = &rule{ID: "nats-nkey-seed", Confidence: "high"}

const maxAlone = 400 // in one file

// alone looks at one unbroken row of letters, digits and signs, text[from:to].
func alone(text string, from, to int) (h hit, ok bool) {
	// name=value is one row as well. What follows the last sign in the middle is the value.
	body := strings.TrimRight(text[from:to], "=")
	if i := strings.LastIndexByte(body, '='); i >= 0 {
		from += i + 1
	}
	for from < to && strings.IndexByte("-_=/+", text[from]) >= 0 {
		from++
	}
	v := text[from:to]
	if len(v) < 24 || len(v) > 6000 {
		return
	}
	if from > 0 && strings.IndexByte("/.@#%&\\", text[from-1]) >= 0 || to < len(text) && strings.IndexByte("/.@(", text[to]) >= 0 && !strings.HasPrefix(v, "eyJ") {
		return // a piece of an address, a path or a call
	}
	if nkey(v) {
		return hit{rule: nkeyRule, from: from, to: to}, true
	}
	var up, lo, di, sign, turns int
	prev := 0
	for i := range len(v) {
		k := 0
		switch c := v[i]; {
		case c >= 'A' && c <= 'Z':
			up++
			k = 1
		case c >= 'a' && c <= 'z':
			lo++
			k = 2
		case c >= '0' && c <= '9':
			di++
			k = 3
		default:
			sign++
			k = 4
		}
		if k != prev {
			turns++
		}
		prev = k
	}
	n := len(v)
	switch {
	case di < 2 || di == n || sign*6 > n: // words, numbers, lines of signs
		return
	case lo == 0 && turns*4 < n || lo > 0 && turns*3 < n: // names and words change less often
		return
	case up == 0 && sign == 0 && hexed(v): // a checksum, unless something around it says otherwise
		return
	}
	if e := entropy(v[:min(n, 400)]); e < 3.4 {
		return
	}
	g := guess{"", "", 0, kindAlone}
	if from > 0 && strings.IndexByte("\"'`", text[from-1]) >= 0 {
		g.quote = text[from-1]
	}
	return hit{from: from, to: to, guess: &g}, true
}

func hexed(v string) bool {
	for i := range len(v) {
		if c := v[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// nkey says whether v is the secret half of a key of NATS. It carries a checksum, so there is no doubt.
func nkey(v string) bool {
	if len(v) != 58 || v[0] != 'S' || strings.IndexByte("ACNOUX", v[1]) < 0 {
		return false
	}
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(v)
	if err != nil || len(b) < 4 {
		return false
	}
	crc := uint16(0)
	for _, x := range b[:len(b)-2] {
		crc ^= uint16(x) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return uint16(b[len(b)-2])|uint16(b[len(b)-1])<<8 == crc
}
