package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"revlock/internal/config"
)

// CycleWeeks says how long a stretch of planned work is in this project.
func (r *Repo) CycleWeeks() int {
	if r.Cfg == nil {
		return 1
	}
	return max(1, min(4, r.Cfg.Project.CycleWeeks))
}

var cycleLine = regexp.MustCompile(`(?m)^cycle_weeks[ \t]*=.*$`)

// SetCycle writes the length into revlock.toml, so the whole team plans in the same steps.
func (e *Engine) SetCycle(r *Repo, weeks int) error {
	if weeks < 1 || weeks > 4 {
		return errors.New("a cycle takes one to four weeks")
	}
	if err := r.NeedCfg(); err != nil {
		return err
	}
	p := filepath.Join(r.Path, config.FileName)
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	l, s := fmt.Sprintf("cycle_weeks = %d", weeks), string(b)
	if cycleLine.MatchString(s) {
		s = cycleLine.ReplaceAllLiteralString(s, l)
	} else {
		s = projectHdr.ReplaceAllLiteralString(s, "[project]\n"+l)
	}
	if c, err := config.Parse([]byte(s)); err != nil {
		return err
	} else if c.Project.CycleWeeks != weeks {
		return errors.New("revlock.toml has no [project] part that could be changed")
	}
	return os.WriteFile(p, []byte(s), 0o644)
}
