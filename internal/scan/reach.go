package scan

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
)

// Which functions of a package have the hole, and whether the project calls them. For Go the public list names them.
// For the others they are read from the description, so there a missing call is a hint and not a proof.

var (
	funcTold = []*regexp.Regexp{
		regexp.MustCompile("`([A-Za-z_$][\\w$.]*)(?:\\([^`]*\\))?`\\s+(?:function|method|helper|filter)s?\\b"),
		regexp.MustCompile("\\b(?:function|method)s?\\s+`([A-Za-z_$][\\w$.]*)(?:\\([^`]*\\))?`"),
		regexp.MustCompile("`([A-Za-z_$][\\w$.]*)\\([^`]*\\)`"),
		regexp.MustCompile(`\b(?:via|in|using|calling|through|to) (?:the )?([A-Za-z_$][\w$.]*)(?:\(\))? (?:function|method)s?\b`),
		regexp.MustCompile(`\b(?:via|in|using|calling|through|to|the) ([A-Za-z_$][\w$.]*)\(\)`),
	}
	notNames = " the this that a an any some all its every each main core same other new following affected vulnerable certain specific multiple internal several public private exported parse parsing hash helper utility constructor prototype callback anonymous native built builtin default underlying "
)

// told finds the names of functions in the description of a hole.
func told(text string) (out []string) {
	for _, r := range funcTold {
		for _, m := range r.FindAllStringSubmatch(text, 40) {
			n := m[1][strings.LastIndexByte(m[1], '.')+1:]
			if len(n) < 3 || strings.Contains(notNames, " "+strings.ToLower(n)+" ") || slices.Contains(out, n) || len(out) > 11 {
				continue
			}
			out = append(out, n)
		}
	}
	return
}

// Call looks for the first use of one of these functions in a source file.
func Call(names []string, b []byte) (name string, line int) {
	at := -1
	for _, n := range names {
		for from := 0; ; {
			i := bytes.Index(b[from:], []byte(n))
			if i < 0 {
				break
			}
			i += from
			from = i + len(n)
			if i > 0 && wordByte(b[i-1]) || from < len(b) && wordByte(b[from]) {
				continue
			}
			if at < 0 || i < at {
				at, name = i, n
			}
			break
		}
	}
	if at < 0 {
		return "", 0
	}
	return name, 1 + bytes.Count(b[:at], []byte{'\n'})
}

func wordByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
