package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"revlock/internal/flaws"
	"revlock/internal/runner"
	"revlock/internal/scan"
)

// ImageSeen is the last look into a finished container image.
type ImageSeen struct {
	Name     string   `json:"name"`
	At       int64    `json:"at"`
	OS       string   `json:"os"`
	Files    int      `json:"files"`
	Packages int      `json:"packages"`
	Online   bool     `json:"online"`
	Problem  string   `json:"problem,omitempty"`
	Raw      []Danger `json:"raw,omitempty"`
}

// LookAtImage reads an image that is on this computer. It is not started, and nothing of it is sent away but the names
// and versions of its packages, when the person agreed to that.
func (e *Engine) LookAtImage(ctx context.Context, r *Repo, name string) error {
	if name == "" {
		e.DB.ExecContext(ctx, `DELETE FROM advice WHERE id=?`, "image "+r.ID)
		return e.EditTrust(func(t *Trust) error { delete(t.Images, r.ID); return nil })
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	have, err := runner.Images(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(have, name) {
		return fmt.Errorf("there is no image called %s on this computer", name)
	}
	in, wait, err := runner.SaveImage(ctx, name)
	if err != nil {
		return err
	}
	im, err := scan.ReadImage(in)
	in.Close()
	if err2 := wait(); err == nil && err2 != nil {
		err = err2
	}
	if err != nil {
		return err
	}
	t, _ := e.Trust()
	s := ImageSeen{Name: name, At: time.Now().Unix(), OS: strings.TrimSpace(im.OS + " " + im.Release), Files: im.Files, Packages: len(im.Packages), Raw: inImage(im)}
	if t.Packages == "online" && len(im.Packages) > 0 {
		s.Online = true
		var pk []scan.Package
		where, base := map[string]string{}, map[string]bool{}
		for _, p := range im.Packages {
			pk = append(pk, p.Package)
			where[p.String()], base[p.String()] = p.Path, p.Base
		}
		l, err := e.known(ctx, pk, where, nil, nil)
		if err != nil {
			s.Problem = err.Error()
		}
		s.Raw = append(s.Raw, sorted(l, base)...)
	}
	if im.Unlisted {
		s.Problem = "The image keeps the list of its system packages in a form that Revlock cannot read yet, so they were not compared."
	}
	if im.Unread > 0 {
		s.Problem = fmt.Sprintf("%d layers of the image are packed in a way that Revlock cannot read yet.", im.Unread)
	}
	if err := e.EditTrust(func(t *Trust) error {
		if t.Images == nil {
			t.Images = map[string]string{}
		}
		t.Images[r.ID] = name
		return nil
	}); err != nil {
		return err
	}
	e.noteAdvice(ctx, "image "+r.ID, s)
	return nil
}

// inImage is what can be said about an image without asking anybody.
func inImage(im *scan.Image) (out []Danger) {
	add := func(kind, level, name, fix, path, text string, cwe int) {
		out = append(out, Danger{ID: dangerID("image", kind, path, text), Group: "image", Level: level, Kind: kind, Name: name, Fix: fix, Path: path, Text: clip(text, 240), CWE: cwe})
	}
	for _, s := range im.Secrets {
		if s.Maybe {
			continue
		}
		level, name := "look", "A password or key lies in the image"
		if s.Sure {
			level = "sure"
		}
		if s.Gone {
			name = "A deleted password or key is still in the image"
		}
		add("imagekey", level, name, "Make a new key first, because everybody who has the image can read this one. Then hand it over when the program starts, or with --mount=type=secret while building.", s.Path, s.About+": "+s.Shown, 312)
	}
	for _, g := range im.History {
		add("imagegit", "look", "The whole history of the project lies in the image", "Write .git into the file .dockerignore and build the image again.", g, "Everything that was ever saved in it can be read there.", 538)
	}
	if since, next := flaws.Ended(im.OS, im.Release); since != "" {
		add("imageold", "look", "The system in the image gets no more repairs", "Build on "+next+".", "etc/os-release", im.OS+" "+im.Release+", ended on "+since, 1104)
	}
	if im.Root {
		add("imageroot", "note", "The program in the image runs with all rights", "Add a line with USER and a name of its own to the Dockerfile.", "Dockerfile", "No USER is set, so it is root.", 250)
	}
	return
}

// sorted turns the packages of an image into things to do. What came with the system is one thing: a newer base.
func sorted(l []Danger, base map[string]bool) (out []Danger) {
	weights := []string{"critical", "high", "medium", "low", ""}
	var fixed, open []Danger
	for _, d := range l {
		d.Group = "image"
		d.ID = dangerID("image", d.ID)
		switch {
		case d.Kind == "bad" || !base[d.Package]:
			out = append(out, d)
		case d.To != "":
			fixed = append(fixed, d)
		default:
			open = append(open, d)
		}
	}
	one := func(l []Danger, id, name, fix string) {
		if len(l) == 0 {
			return
		}
		slices.SortStableFunc(l, func(a, b Danger) int {
			return cmp.Or(cmp.Compare(slices.Index(weights, a.Weight), slices.Index(weights, b.Weight)), cmp.Compare(a.Package, b.Package))
		})
		d := Danger{ID: dangerID("image", id), Group: "image", Kind: id, Name: name, Fix: fix, Path: "Dockerfile", Weight: l[0].Weight, CWE: 1395, Level: "look"}
		if id == "imageopen" || d.Weight == "low" || d.Weight == "" {
			d.Level = "note"
		} else if d.Weight != "medium" {
			d.Level = "sure"
		}
		for _, x := range l {
			s := x.Package
			if x.To != "" {
				s += " → " + x.To
			}
			d.Known = append(d.Known, fmt.Sprintf("%s (%d)", s, len(x.Known)))
		}
		out = append(out, d)
	}
	one(fixed, "imagebase", "The system in the image has known holes that are repaired by now", "Build the image again with docker build --pull --no-cache, or start from a newer base image. That closes most of them at once.")
	one(open, "imageopen", "Known holes in the system that nobody has repaired yet", "Nothing to do now. A smaller base image has fewer of them.")
	return
}
