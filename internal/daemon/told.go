package daemon

import (
	"sync"

	"revlock/internal/tokens"
)

// told remembers what each conversation was told, so that the same long text is not paid for twice.
type told struct {
	mu    sync.Mutex
	last  map[string]heard
	order []string
	size  int
}

type heard struct {
	text  string
	short bool // the last answer was only a pointer to an earlier one
}

const toldRoom = 24 << 20

// short gives back a line, or only what changed, instead of a long text the conversation already has. It may have lost it
// since, when it was shortened, so asking once more brings the whole text.
func (t *told) short(who, what, text string) string {
	if len(text) < 1200 || len(text) > 1<<20 {
		return text
	}
	k := who + "\x00" + what
	t.mu.Lock()
	defer t.mu.Unlock()
	old, ok := t.last[k]
	keep := func(short bool) {
		if t.last == nil {
			t.last = map[string]heard{}
		}
		if !ok {
			t.order = append(t.order, k)
		}
		t.size += len(text) - len(old.text)
		t.last[k] = heard{text, short}
		for t.size > toldRoom && len(t.order) > 1 {
			t.size -= len(t.last[t.order[0]].text)
			delete(t.last, t.order[0])
			t.order = t.order[1:]
		}
	}
	switch {
	case !ok || old.short && old.text == text:
		keep(false)
		return text
	case old.text == text:
		keep(true)
		return "Nothing changed since you asked this before: the answer above still holds. If you no longer have it, ask again and you get all of it."
	}
	if d := tokens.Change(old.text, text); d != "" {
		keep(true)
		return "Since you asked this before, only this changed (- gone, + new). If you no longer have the rest, ask again and you get all of it.\n" + d
	}
	keep(false)
	return text
}
