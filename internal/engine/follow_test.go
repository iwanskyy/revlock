package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"revlock/internal/scan"
)

func lay(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for n, s := range files {
		p := filepath.Join(root, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A hole two packages deep: the project names "web", web brings in "Parser" (imported under another name than it is published).
func TestFollowPython(t *testing.T) {
	root := t.TempDir()
	site := ".venv/lib/python3.12/site-packages/"
	lay(t, root, map[string]string{
		site + "webfw/__init__.py":           "from yaml import safe\n",
		site + "webfw-1.0.dist-info/RECORD":  "webfw/__init__.py,sha,1\n",
		site + "yaml/__init__.py":            "def load(x):\n    pass\n",
		site + "PyYAML-5.1.dist-info/RECORD": "yaml/__init__.py,sha,1\n",
		site + "lonely/__init__.py":          "x = 1\n",
		site + "lonely-1.0.dist-info/RECORD": "lonely/__init__.py,sha,1\n",
		site + "webfw/use.py":                "import yaml\nyaml.load(data)\n",
	})
	w := newWeb(root)
	pk := []scan.Package{{Eco: "PyPI", Name: "webfw", Version: "1.0"}, {Eco: "PyPI", Name: "PyYAML", Version: "5.1"}, {Eco: "PyPI", Name: "lonely", Version: "1.0"}}
	uses := map[string][]int{"PyPI webfw": {0}}
	through, read, called, none := w.walk(pyShelf(root), pk[1], uses, []string{"load"})
	if !slices.Equal(through, []string{"webfw"}) || !read || called == "" || none {
		t.Fatal(through, read, called, none)
	}
	through, _, _, none = w.walk(pyShelf(root), pk[2], uses, nil)
	if through != nil || !none {
		t.Fatal("nothing brings in lonely", through, none)
	}
	// Somebody who decides at run time what to bring in leaves the question open.
	lay(t, root, map[string]string{site + "webfw/dyn.py": "import importlib\nimportlib.import_module(name)\n"})
	if _, _, _, none = newWeb(root).walk(pyShelf(root), pk[2], uses, nil); none {
		t.Fatal("cannot be ruled out")
	}
}

func TestFollowGo(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	t.Setenv("GOMODCACHE", cache)
	lay(t, cache, map[string]string{
		"github.com/a/!web@v1.0.0/server.go":      "package web\n\nimport (\n\t\"fmt\"\n\t\"github.com/b/deep/parse\"\n)\n\nfunc Go() { parse.Unmarshal(nil) }\n",
		"github.com/b/deep@v0.1.0/parse/parse.go": "package parse\n\nfunc Unmarshal(b []byte) {}\n",
		"github.com/c/idle@v1.0.0/idle.go":        "package idle\n",
	})
	pk := []scan.Package{{Eco: "Go", Name: "github.com/a/Web", Version: "1.0.0"}, {Eco: "Go", Name: "github.com/b/deep", Version: "0.1.0"}, {Eco: "Go", Name: "github.com/c/idle", Version: "v1.0.0"}}
	uses := map[string][]int{"Go github.com/a/Web": {0}}
	w := newWeb(root)
	through, read, called, none := w.walk(goShelf(root, pk), pk[1], uses, []string{"Unmarshal"})
	if !slices.Equal(through, []string{"github.com/a/Web"}) || !read || called == "" || none {
		t.Fatal(through, read, called, none)
	}
	if filepath.IsAbs(called) {
		t.Fatal("a path of this computer:", called)
	}
	through, _, _, none = w.walk(goShelf(root, pk), pk[2], uses, nil)
	if through != nil || !none {
		t.Fatal(through, none)
	}
}
