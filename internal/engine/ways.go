package engine

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// WayStep is one thing that is open on the way in. ID names the danger that closes the step when it is fixed.
type WayStep struct {
	ID   string `json:"id"`
	What string `json:"what"`
	At   string `json:"at"`
}

// WayIn joins dangers that are small alone and big together, from the outside to what is worth protecting.
// It is worked out from what was found and not tried out, so it says what is possible and not what has happened.
type WayIn struct {
	Goal  string    `json:"goal"`
	Level string    `json:"level"`
	Steps []WayStep `json:"steps"`
}

// WaysIn is the map, and the few repairs that close the most of it.
type WaysIn struct {
	Ways  []WayIn  `json:"ways"`
	First []Closes `json:"first"`
	Stops []string `json:"stops"` // what nobody looked at, so that a short list is not taken for safety
}

type Closes struct {
	WayStep
	Fix  string `json:"fix"`
	Ways int    `json:"ways"`
}

const (
	goalData     = "Read or change the data of all users"
	goalKeys     = "Get passwords and keys of the project"
	goalComputer = "Take over the computer the container runs on"
	goalServer   = "Run own programs on the server"
	goalCloud    = "Take over the cloud account"
	goalVisitor  = "Act in the name of a visitor"
	goalPart     = "Use a known hole in a package"
)

// opens says what somebody can do who uses a hole in the code.
var opens = map[string]string{"sql": "data", "nosql": "data", "cmd": "run", "code": "run", "ssti": "run", "object": "run", "upload": "run", "path": "files", "xxe": "files", "ssrf": "inside", "xss": "visitor", "csrf": "visitor", "jwt": "data"}

var worth = map[string]int{goalCloud: 0, goalComputer: 1, goalData: 2, goalKeys: 3, goalServer: 4, goalVisitor: 5, goalPart: 6}

func waysIn(l []Danger, keys []Leak) *WaysIn {
	at := func(d Danger) string {
		if d.Package != "" {
			return d.Package
		}
		if d.Line > 0 {
			return fmt.Sprintf("%s:%d", d.Path, d.Line)
		}
		return d.Path
	}
	step := func(d Danger) WayStep { return WayStep{d.ID, d.Name, at(d)} }
	by := map[string][]Danger{}
	var doors []Danger
	for _, d := range l {
		if d.Level == "note" && d.Group != "setting" {
			continue
		}
		by[d.Kind] = append(by[d.Kind], d)
		if d.Group == "code" && opens[d.Kind] != "" {
			doors = append(doors, d)
		}
	}
	res := &WaysIn{Ways: []WayIn{}, First: []Closes{}, Stops: []string{}}
	seen := map[string]bool{}
	add := func(goal string, l ...WayStep) {
		k := goal
		for _, s := range l {
			k += " " + s.ID
		}
		if !seen[k] {
			seen[k] = true
			res.Ways = append(res.Ways, WayIn{Goal: goal, Steps: l})
		}
	}
	some := func(kinds ...string) (out []Danger) {
		for _, k := range kinds {
			out = append(out, by[k]...)
		}
		return
	}
	for _, d := range doors {
		s := step(d)
		switch can := opens[d.Kind]; can {
		case "data":
			add(goalData, s)
		case "visitor":
			add(goalVisitor, s)
		case "run":
			add(goalServer, s)
			for _, x := range some("privileged", "escape") {
				add(goalComputer, s, step(x))
			}
			for _, x := range some("baked") {
				add(goalKeys, s, step(x))
			}
		case "files":
			for _, x := range some("baked") {
				add(goalKeys, s, step(x))
			}
			for _, k := range keys {
				if !k.Old {
					add(goalKeys, s, WayStep{k.ID, k.About, fmt.Sprintf("%s:%d", k.Path, k.Line)})
				}
			}
		}
		if can := opens[d.Kind]; can == "inside" || can == "run" {
			for _, m := range by["metadata"] {
				if all := by["anyright"]; len(all) > 0 {
					add(goalCloud, s, step(m), step(all[0]))
				} else {
					add(goalKeys, s, step(m))
				}
			}
		}
	}
	for _, d := range some("exposed", "publicdb", "opendata", "serverport", "norls", "openpolicy", "anyuser", "publicstore") {
		if d.Level != "note" {
			add(goalData, step(d))
		}
	}
	for _, d := range some("openall", "sshroot") {
		add(goalServer, step(d))
	}
	for _, d := range some("rootmfa", "rootkey") {
		add(goalCloud, step(d))
	}
	for _, k := range keys {
		add(goalKeys, WayStep{k.ID, k.About, fmt.Sprintf("%s:%d", k.Path, k.Line)})
	}
	for _, d := range l {
		if d.Group == "package" && d.Kind == "bad" {
			add(goalServer, step(d))
		} else if d.Group == "package" && d.Kind == "known" && d.Level == "sure" {
			add(goalPart, step(d))
		}
	}
	level := map[string]string{}
	for _, d := range l {
		level[d.ID] = d.Level
	}
	for i := range res.Ways {
		w := &res.Ways[i]
		w.Level = "sure"
		for _, s := range w.Steps {
			if level[s.ID] == "look" || level[s.ID] == "note" {
				w.Level = "look"
			}
		}
	}
	sort.SliceStable(res.Ways, func(i, j int) bool {
		a, b := res.Ways[i], res.Ways[j]
		if a.Level != b.Level {
			return a.Level == "sure"
		}
		return worth[a.Goal] < worth[b.Goal]
	})
	// The repair that closes the most ways comes first, then the one that closes the most of the rest.
	fix, left := map[string]string{}, slices.Clone(res.Ways)
	for _, d := range l {
		fix[d.ID] = d.Fix
	}
	for len(left) > 0 && len(res.First) < 5 {
		n, one, order := map[string]int{}, map[string]WayStep{}, []string{}
		for _, w := range left {
			for _, s := range w.Steps {
				if n[s.ID]++; n[s.ID] == 1 {
					one[s.ID], order = s, append(order, s.ID)
				}
			}
		}
		best := order[0]
		for _, id := range order {
			if n[id] > n[best] {
				best = id
			}
		}
		f := fix[best]
		if f == "" {
			f = "Make a new key at the service it belongs to, and take the old one out of the file."
		}
		res.First = append(res.First, Closes{one[best], f, n[best]})
		left = slices.DeleteFunc(left, func(w WayIn) bool {
			return slices.ContainsFunc(w.Steps, func(s WayStep) bool { return s.ID == best })
		})
	}
	return res
}

// WaysIn looks at the project and draws the map.
func (e *Engine) WaysIn(ctx context.Context, r *Repo) (*WaysIn, error) {
	x, err := e.Dangers(ctx, r)
	if err != nil {
		return nil, err
	}
	l, err := e.Leaks(ctx, r)
	if err != nil {
		return nil, err
	}
	w := waysIn(x.List, l.Sure)
	w.Stops = notSeen(x)
	return w, nil
}

func notSeen(x *Dangers) []string {
	out := []string{}
	if !x.Online {
		out = append(out, "The packages were not compared with the public list of holes.")
	} else if x.Problem != "" {
		out = append(out, "The public list of holes could not be read in full.")
	}
	if x.Site == nil {
		out = append(out, "No live page was looked at.")
	}
	if x.Image == nil {
		out = append(out, "No container image was looked at.")
	}
	if x.Cloud == nil {
		out = append(out, "No cloud account was looked at.")
	}
	return out
}

func (w *WaysIn) Text() string {
	var b strings.Builder
	if len(w.Ways) == 0 {
		b.WriteString("No way in found.\n")
	}
	for _, x := range w.Ways {
		fmt.Fprintf(&b, "%s%s\n", x.Goal, map[string]string{"look": " (perhaps)"}[x.Level])
		for i, s := range x.Steps {
			fmt.Fprintf(&b, "  %d. %s  %s\n", i+1, s.What, s.At)
		}
	}
	if len(w.First) > 0 {
		b.WriteString("\nClose these first:\n")
		for _, c := range w.First {
			fmt.Fprintf(&b, "- %s  %s: closes %d. %s\n", c.What, c.At, c.Ways, c.Fix)
		}
	}
	for _, s := range w.Stops {
		fmt.Fprintf(&b, "Not looked at: %s\n", s)
	}
	return b.String()
}
