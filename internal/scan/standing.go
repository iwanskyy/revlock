package scan

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

// Standing says how well a package is looked after. The facts come from deps.dev, a free public service, which learns the
// name and the version and nothing else.
type Standing struct {
	Score  int     `json:"score"` // 0 to 100, over the facts that are known
	Known  int     `json:"known"` // how much of the picture is known, 0 to 100
	Points []Mark  `json:"points"`
	Repo   string  `json:"repo,omitempty"`
	Stars  int     `json:"stars,omitempty"`
	Card   float64 `json:"card,omitempty"` // the OpenSSF Scorecard of the source, 0 to 10
}

// Mark is one fact and what it is worth.
type Mark struct {
	Text string `json:"text"`
	Got  int    `json:"got"`
	Of   int    `json:"of"`
}

const depsDev = "https://api.deps.dev/v3/"

type depVersion struct {
	PublishedAt     time.Time
	IsDeprecated    bool
	Licenses        []string
	AdvisoryKeys    []struct{ ID string }
	SlsaProvenances []struct{ Verified bool }
	Attestations    []struct{ Verified bool }
	RelatedProjects []struct {
		ProjectKey   struct{ ID string }
		RelationType string
	}
}

type depPackage struct {
	Versions []struct{ PublishedAt time.Time }
}

type depProject struct {
	StarsCount int
	Scorecard  *struct {
		OverallScore float64
		Checks       []struct {
			Name  string
			Score int
		}
	}
}

func Judge(ctx context.Context, p Package) (*Standing, error) {
	return judgeAt(ctx, depsDev, p, time.Now())
}

func judgeAt(ctx context.Context, at string, p Package, now time.Time) (*Standing, error) {
	sys := map[string]string{"npm": "npm", "PyPI": "pypi", "crates.io": "cargo", "Go": "go", "Maven": "maven", "RubyGems": "rubygems", "NuGet": "nuget"}[p.Eco]
	if sys == "" {
		return nil, fmt.Errorf("nobody keeps numbers about packages from %s", p.Eco)
	}
	base := at + "systems/" + sys + "/packages/" + url.PathEscape(p.Name)
	var v depVersion
	if err := fetch(ctx, base+"/versions/"+url.PathEscape(p.Version), 4<<20, &v); err != nil {
		return nil, err
	}
	var all depPackage
	var pr *depProject
	s := &Standing{Points: []Mark{}}
	for _, r := range v.RelatedProjects {
		if r.RelationType == "SOURCE_REPO" {
			s.Repo = r.ProjectKey.ID
		}
	}
	both(func() { fetch(ctx, base, 32<<20, &all) }, func() {
		if s.Repo != "" {
			var x depProject
			if fetch(ctx, at+"projects/"+url.PathEscape(s.Repo), 4<<20, &x) == nil {
				pr = &x
			}
		}
	})
	s.settle(v, all, pr, now)
	return s, nil
}

func (s *Standing) settle(v depVersion, all depPackage, pr *depProject, now time.Time) {
	got, of := 0, 0
	add := func(text string, g, o int) {
		s.Points = append(s.Points, Mark{text, g, o})
		got += g
		of += o
	}
	if v.IsDeprecated {
		add("Its makers say that nobody should use it any more.", 0, 40)
	}
	var last, first time.Time
	for _, x := range all.Versions {
		if x.PublishedAt.After(last) {
			last = x.PublishedAt
		}
		if first.IsZero() || !x.PublishedAt.IsZero() && x.PublishedAt.Before(first) {
			first = x.PublishedAt
		}
	}
	if !last.IsZero() {
		m := int(now.Sub(last).Hours() / 24 / 30)
		g := 25
		switch {
		case m > 48:
			g = 3
		case m > 24:
			g = 10
		case m > 12:
			g = 18
		}
		if m < 1 {
			add("There was a new version within the last month.", g, 25)
		} else {
			add(fmt.Sprintf("The last version came %d months ago.", m), g, 25)
		}
		y := int(now.Sub(first).Hours() / 24 / 365)
		if y < 1 {
			add("It has existed for less than a year.", 3, 10)
		} else {
			add(fmt.Sprintf("It has existed for %d years.", y), 10, 10)
		}
	}
	if n := len(v.AdvisoryKeys); n > 0 {
		add(fmt.Sprintf("Known holes in this version: %d.", n), max(0, 8-4*n), 25)
	} else {
		add("No known hole in this version.", 25, 25)
	}
	if l := strings.Join(v.Licenses, ", "); l != "" && l != "non-standard" {
		add("Licence: "+cut(l, 60)+".", 5, 5)
	} else {
		add("It is not clear under which licence it is.", 0, 5)
	}
	if pr != nil {
		s.Stars = pr.StarsCount
		add(fmt.Sprintf("Stars on its page: %d.", s.Stars), min(15, int(4*math.Log10(float64(s.Stars+1)))), 15)
		if c := pr.Scorecard; c != nil && c.OverallScore > 0 {
			s.Card = c.OverallScore
			add(fmt.Sprintf("How carefully its makers work, by OpenSSF: %.1f of 10.", s.Card), int(2*s.Card+.5), 20)
		}
	}
	proven := false
	for _, x := range v.SlsaProvenances {
		proven = proven || x.Verified
	}
	for _, x := range v.Attestations {
		proven = proven || x.Verified
	}
	if proven {
		add("Signed proof that it was built from its source.", 5, 5)
	}
	if of > 0 {
		s.Score = 100 * got / of
	}
	if v.IsDeprecated {
		s.Score = min(s.Score, 20)
	}
	s.Known = min(100, of)
}
