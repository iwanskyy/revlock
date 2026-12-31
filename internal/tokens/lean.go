package tokens

import (
	"fmt"
	"regexp"
	"strings"
)

// Lean makes the output of a program short without losing what matters: colours and progress bars go, lines that only
// repeat are counted instead of shown, and when it is still too long, the beginning, the end and everything around an
// error stay. The number of lines left out is always said.

var (
	colour  = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[()][A-Z0-9]|[\x00-\x08\x0b\x0c\x0e-\x1a\x1c-\x1f\x7f]")
	stamp   = regexp.MustCompile(`^\[?\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?\]?\s*`)
	number  = regexp.MustCompile(`0x[0-9a-fA-F]+|[0-9a-f]{8,}|\d+(?:[.,:]\d+)*`)
	trouble = regexp.MustCompile(`(?i)\b(?:error|fail(?:ed|ure|ing)?|panic|fatal|exception|traceback|undefined|cannot|could not|not found|denied|refused|unexpected|expected|received|assert\w*|timed? ?out|segfault|killed|✗|✖|×|FAIL)\b|^\s*(?:E  |not ok|---? FAIL|>>>|at .+:\d+)|^\S+:\d+(?::\d+)?:|[✗✖●]`)
	good    = regexp.MustCompile(`(?i)\b0 (?:errors?|fail\w*)\b|\bno errors?\b`)
)

func Lean(s string, most int) string {
	if most <= 0 {
		most = 2000
	}
	s = colour.ReplaceAllString(strings.ReplaceAll(s, "\r\n", "\n"), "")
	var l []string
	for _, x := range strings.Split(s, "\n") {
		if i := strings.LastIndexByte(strings.TrimRight(x, "\r"), '\r'); i >= 0 { // a progress bar draws over itself
			x = x[i+1:]
		}
		x = strings.TrimRight(stamp.ReplaceAllString(x, ""), " \t\r")
		if len(x) > 600 {
			x = strings.ToValidUTF8(x[:400], "") + fmt.Sprintf(" … %d characters left out … ", len(x)-500) + strings.ToValidUTF8(x[len(x)-100:], "")
		}
		if x == "" && (len(l) == 0 || l[len(l)-1] == "") {
			continue
		}
		l = append(l, x)
	}
	// Lines that say the same but for their numbers: the first two stay, the others are counted.
	seen, skipped := map[string]int{}, map[string]int{}
	var keep []string
	last := ""
	flush := func() {
		if n := skipped[last]; n > 0 {
			keep = append(keep, fmt.Sprintf("… %d more like this", n))
			skipped[last] = 0
		}
	}
	for _, x := range l {
		k := number.ReplaceAllString(strings.TrimSpace(x), "#")
		if k == "" || len(k) < 4 {
			keep = append(keep, x)
			continue
		}
		seen[k]++
		if seen[k] > 2 && (k == last || seen[k] > 6) && !(trouble.MatchString(x) && seen[k] < 10) {
			skipped[k]++
			if k != last {
				flush()
				last = k
			}
			continue
		}
		if k != last {
			flush()
			last = k
		}
		keep = append(keep, x)
	}
	flush()
	rest := 0
	for _, n := range skipped {
		rest += n
	}
	if rest > 0 {
		keep = append(keep, fmt.Sprintf("… %d lines above were only repeats", rest))
	}
	out := strings.Trim(strings.Join(keep, "\n"), "\n")
	if About(out) <= most {
		return out
	}
	// Still long. Errors and what stands around them come first, then the end, then the beginning.
	mark := make([]int, len(keep))
	for i, x := range keep {
		if trouble.MatchString(x) && !good.MatchString(x) {
			for k := max(0, i-2); k < min(len(keep), i+7); k++ {
				mark[k] = max(mark[k], 3-min(2, abs(k-i)/3))
			}
		}
	}
	take := make([]bool, len(keep))
	room := most
	add := func(i int) bool {
		if take[i] {
			return true
		}
		c := About(keep[i]) + 1
		if c > room {
			return false
		}
		room -= c
		take[i] = true
		return true
	}
	for i := len(keep) - 1; i >= max(0, len(keep)-12); i-- {
		add(i)
	}
	for i := 0; i < min(4, len(keep)); i++ {
		add(i)
	}
	for level := 3; level > 0; level-- {
		for i := range keep {
			if mark[i] == level && !add(i) {
				break
			}
		}
	}
	for i := len(keep) - 1; i >= 0 && room > most/4; i-- {
		add(i)
	}
	var b strings.Builder
	gap := 0
	for i, x := range keep {
		if !take[i] {
			gap++
			continue
		}
		if gap > 0 {
			fmt.Fprintf(&b, "… %d lines left out\n", gap)
			gap = 0
		}
		b.WriteString(x + "\n")
	}
	if gap > 0 {
		fmt.Fprintf(&b, "… %d lines left out\n", gap)
	}
	return strings.TrimRight(b.String(), "\n")
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Change says what is different between two texts, line by line, or "" when that would not be shorter than the new one.
func Change(old, now string) string {
	a, b := strings.Split(old, "\n"), strings.Split(now, "\n")
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	top := 0
	for top < len(a) && top < len(b) && a[top] == b[top] {
		top++
	}
	a, b = a[top:], b[top:]
	if len(a)*len(b) > 4e6 {
		return ""
	}
	// The longest run of common lines, found from the end.
	t := make([]int32, (len(a)+1)*(len(b)+1))
	w := len(b) + 1
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[i*w+j] = t[(i+1)*w+j+1] + 1
			} else {
				t[i*w+j] = max(t[(i+1)*w+j], t[i*w+j+1])
			}
		}
	}
	var s strings.Builder
	at := -1
	line := func(sign string, x string, n int) {
		if n != at {
			fmt.Fprintf(&s, "@ line %d\n", n+top+1)
		}
		at = n
		s.WriteString(sign + x + "\n")
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
			at = -1
		case i < len(a) && (j == len(b) || t[(i+1)*w+j] >= t[i*w+j+1]):
			line("-", a[i], j)
			i++
		default:
			line("+", b[j], j)
			at++
			j++
		}
	}
	if s.Len()*5 > len(now)*2 {
		return ""
	}
	return s.String()
}
