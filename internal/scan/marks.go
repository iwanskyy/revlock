package scan

import "strings"

// marks looks for many words in one pass. Each group of words is one bit of the answer.
type marks struct {
	at     [1 << 16][]mark
	any    [1 << 16]bool
	groups int
}

type mark struct {
	word string
	bit  uint64
}

func markWords(groups ...string) *marks {
	m := &marks{groups: len(groups)}
	for i, g := range groups {
		for _, w := range strings.Split(g, "|") {
			k := int(w[0])<<8 | int(w[1])
			m.at[k] = append(m.at[k], mark{w, 1 << i})
			m.any[k] = true
		}
	}
	return m
}

// find expects lower case.
func (m *marks) find(low string) (f uint64) {
	for i := 0; i+1 < len(low); i++ {
		k := uint16(low[i])<<8 | uint16(low[i+1])
		if !m.any[k] {
			continue
		}
		for _, x := range m.at[k] {
			if f&x.bit == 0 && strings.HasPrefix(low[i:], x.word) {
				f |= x.bit
			}
		}
	}
	return
}

func (m *marks) put(f []float32, b uint64) []float32 {
	for i := range m.groups {
		f = append(f, float32(b>>i&1))
	}
	return f
}

var lineMarks = markWords(
	"assert|expect|should|.tobe|.toequal|require.|t.error|t.fatal|t.run|test", "getenv|environ|process.env|env[|system.get|config.|viper|flag.|os.", "example|sample|e.g.|for instance|dummy", "await|new |function|async|=>|return",
	"curl|wget|http|header", "import|require(|include|package|using|from", "func|def |class |public|private|static|const|final|var |let ", "insert into|select |values|identified by|create user|alter",
	"user|login|email|account", "host|port|server|database|url|endpoint", "encrypt|decrypt|hmac|sha|cipher|sign", "regex|pattern|match", "echo|print|log|console|puts|fmt.", "error|invalid|missing|required|fail", "sha1|sha2|sha5|md5|checksum|integrity|digest",
	"${|$(|{{", `\"`, "</|/>", "commit|revision|version", "uuid|guid|_id|id:")

var valueMarks = markWords(
	"example|sample|test|dummy|fake|mock|demo", "changeme|change_me|change-me|your|replace|insert|placeholder|todo|fixme|here|redacted|removed|hidden|masked|none|null|undefined|empty", "pass|secret|token|pwd", "key|auth|cred",
	"foo|bar|baz|qux|abc|xyz|asdf|qwerty|hello|admin|root|user", "xxxx|***|...|____|-----", "1234|4321|0123|abcd|deadbeef|cafebabe|000000|ffffff|1111", "${|{{|$(|#{|%{|<%", "%s|%d|%v|%q|%x|{}|{0}", "://|www.", "()|](|')|\")", "->|::|=>",
	" the | is | to | of |and |for |must|please|enter|invalid| not | with |in the")
