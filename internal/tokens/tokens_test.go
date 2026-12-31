package tokens

import (
	"encoding/binary"
	"hash/fnv"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestCount(t *testing.T) {
	in := []string{"", "MIGRATE_HELM_2TO3", "linkedinX9qB2mK7pR4zT8", "this-is-a-long-readable-placeholder-value",
		"ghp_" + "aB3dE5fG7hI9jK1mN3pQ5rS7tU9vW1xY3zA5", "line one\r\nline two\n\nline three", "<|endoftext|>", "こんにちは世界", "🔐 secrets café", strings.Repeat("a", 1000)}
	for i, want := range []int{0, 9, 15, 7, 38, 8, 7, 4, 5, 125} {
		if n := Count(in[i]); n != want {
			t.Errorf("%.40q: %d, not %d", in[i], n, want)
		}
	}
	// The same two thousand random texts, and the same sum over all counts, as in the tests of Betterleaks, which took the
	// sum from tiktoken itself.
	r := rand.New(rand.NewPCG(0x5eed, 0xc0ffee))
	abc := []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./:+ =\r\n世界🔐é")
	for range 2000 {
		v := make([]rune, r.IntN(128))
		for i := range v {
			v[i] = abc[r.IntN(len(abc))]
		}
		in = append(in, string(v))
	}
	h := fnv.New64a()
	var b [8]byte
	for _, s := range in {
		binary.LittleEndian.PutUint64(b[:], uint64(Count(s)))
		h.Write(b[:])
	}
	if h.Sum64() != 0x5183dc9c07b70cf4 {
		t.Errorf("%x", h.Sum64())
	}
	s := strings.Repeat("func (e *Engine) Recall(ctx context.Context) string {\n", 3000)
	if a, c := About(s), Count(s); a < c*97/100 || a > c*103/100 {
		t.Error(a, c)
	}
}
