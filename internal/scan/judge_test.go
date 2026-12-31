package scan

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// The program must count exactly what was measured while the judge was taught (scripts/judge.py).
func TestJudgeCountsTheSame(t *testing.T) {
	b, err := os.ReadFile("testdata/judge.json")
	if err != nil {
		t.Fatal(err)
	}
	var l []struct {
		F []float32
		W []uint16
		Z float32
	}
	if err := json.Unmarshal(b, &l); err != nil {
		t.Fatal(err)
	}
	j, read := theJudge(), 0
	for i, x := range l {
		z := j.quick(x.F)
		if z >= j.pass {
			z, read = (z+j.read(x.F, x.W))/2, read+1
		} else if x.Z < j.pass-1 {
			continue // the trees stop early when it is this clear
		}
		if math.Abs(float64(z-x.Z)) > 0.06 { // the words are kept in one byte each
			t.Errorf("place %d: %.3f, taught %.3f", i, z, x.Z)
		}
	}
	if read < 8 {
		t.Errorf("the net was asked only %d times", read)
	}
}

func lessonAt(near ...uint16) Finding {
	return Finding{Path: "a.go", ID: "x", odds: odds(theJudge().maybe) + 1, near: near}
}

// A person's decision moves what is like it, leaves alone what is not, and never touches the key of a known service.
func TestTeach(t *testing.T) {
	one := lessonAt(10, 20, 30, 40, 50)
	k := Teach([]Lesson{one.Lesson(false)})
	like, other, known := lessonAt(10, 20, 30, 40, 51), lessonAt(900, 901, 902), lessonAt(10, 20, 30, 40, 50)
	known.known = true
	k.Weigh(&like)
	k.Weigh(&other)
	k.Weigh(&known)
	before := int(chance(like.odds) * 100)
	if like.Score >= before || other.Score != before || known.Score != 0 {
		t.Errorf("before %d, alike %d, different %d, known %d", before, like.Score, other.Score, known.Score)
	}
	real := lessonAt(10, 20, 30, 40, 51)
	Teach([]Lesson{one.Lesson(true)}).Weigh(&real)
	if real.Score <= before {
		t.Errorf("a real one did not raise its like: %d, before %d", real.Score, before)
	}
	sure := lessonAt(10, 20, 30, 40, 50)
	sure.Sure = true
	k.Weigh(&sure)
	if sure.Maybe {
		t.Error("what was certain is hidden after one decision")
	}
	if Teach(nil) != nil || Teach([]Lesson{{Near: "%%"}}) != nil {
		t.Error("nothing was taught and something was learned")
	}
}
