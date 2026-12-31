// Package box runs an AI agent so that it can change one folder, read little else, and reach only the hosts it needs.
package box

import (
	"os"
	"path/filepath"
)

type Options struct {
	Dir    string   // the folder it works in, and may change
	Write  []string // other folders and files it may change
	Read   []string // what else it may read in the home folder
	Deny   []string // never, whatever the lists above say
	Keep   []string // may be read but not changed
	Home   string
	Proxy  int    // the only port it may connect to
	Socket string // Revlock's socket for agents
	Common string // the repository's own folder, .git
	Branch string // the one branch in it that may move
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(r, filepath.Base(p))
	}
	return p
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }
