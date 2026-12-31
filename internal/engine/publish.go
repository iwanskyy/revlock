package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"revlock/internal/gitx"
)

// pagesBranch is where GitHub and others take a website from.
const pagesBranch = "gh-pages"

// Publish makes the website from the documents and sends it to the gh-pages branch of the project's own server. It
// touches no branch and no file of the person's work. A gh-pages branch that Revlock did not make is left alone.
func (e *Engine) Publish(ctx context.Context, r *Repo, ids []string) (pages int, address string, err error) {
	remote, err := r.G.Out(ctx, "config", "--get", "remote.origin.url")
	if err != nil || remote == "" {
		return 0, "", errors.New("this project has no server to publish to. Add one with: git remote add origin ADDRESS")
	}
	tmp, err := os.MkdirTemp("", "revlock-publish-")
	if err != nil {
		return 0, "", err
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, "site")
	if pages, err = e.Site(ctx, r, dir, ids); err != nil {
		return 0, "", err
	}
	// Without this GitHub runs the files through a tool of its own first.
	if err = os.WriteFile(filepath.Join(dir, ".nojekyll"), nil, 0o644); err != nil {
		return 0, "", err
	}
	there, err := r.G.Out(ctx, "ls-remote", "origin", "refs/heads/"+pagesBranch)
	if err != nil {
		return 0, "", err
	}
	parent, _, _ := strings.Cut(there, "\t")
	if parent != "" {
		if _, err = r.G.Run(ctx, nil, nil, "fetch", "--quiet", "--no-tags", "origin", "refs/heads/"+pagesBranch); err != nil {
			return 0, "", err
		}
		if _, err = r.G.Run(ctx, nil, nil, "cat-file", "-e", parent+":.revlock-site"); err != nil {
			return 0, "", errors.New("there is a gh-pages branch on the server that Revlock did not make. It is left alone")
		}
	}
	gitDir, err := r.G.Out(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return 0, "", err
	}
	env := []string{"GIT_DIR=" + gitDir, "GIT_WORK_TREE=" + dir, "GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}
	g := gitx.Git{Dir: dir}
	if _, err = g.Run(ctx, nil, env, "add", "--all", "--force"); err != nil {
		return 0, "", err
	}
	tree, err := g.Run(ctx, nil, env, "write-tree")
	if err != nil {
		return 0, "", err
	}
	args := []string{"commit-tree", strings.TrimSpace(string(tree)), "-m", "The website, written by Revlock"}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	sha, err := r.G.Run(ctx, nil, r.G.Identity(ctx), args...)
	if err != nil {
		return 0, "", err
	}
	// No force: what somebody else sent in the meantime stays.
	if _, err = r.G.Run(ctx, nil, nil, "-c", "core.hooksPath="+os.DevNull, "push", "--quiet", "origin", strings.TrimSpace(string(sha))+":refs/heads/"+pagesBranch); err != nil {
		return 0, "", err
	}
	if m := ghURL.FindStringSubmatch(remote); m != nil {
		owner, name, _ := strings.Cut(m[1]+"/"+m[2], "/")
		address = "https://" + strings.ToLower(owner) + ".github.io/" + name + "/"
		if strings.EqualFold(name, owner+".github.io") {
			address = "https://" + strings.ToLower(name) + "/"
		}
	}
	return pages, address, nil
}
