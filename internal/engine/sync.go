package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"revlock/internal/attest"
	"revlock/internal/gitx"
	"revlock/internal/remote"
	"revlock/internal/store"
)

const (
	compactAfter     = 50
	keepAttestations = 500
	keepArtifacts    = 10
	manifestPath     = "manifest"
)

type Manifest struct {
	SchemaVersion int                    `json:"schema_version"`
	Project       string                 `json:"project"`
	Seq           int64                  `json:"seq"`
	UpdatedAt     string                 `json:"updated_at"`
	UpdatedBy     string                 `json:"updated_by"`
	TrustedKeys   map[string]TrustedKey  `json:"trusted_keys"`
	Refs          map[string]string      `json:"refs"`
	Bundles       []Bundle               `json:"bundles"`
	Attestations  []AttRef               `json:"attestations"`
	Environments  map[string]Environment `json:"environments"`
	Releases      map[string]Version     `json:"releases"`
}

type TrustedKey struct {
	Owner     string `json:"owner"`
	PubKey    string `json:"pubkey_b64"`
	Role      string `json:"role"`
	AddedAt   string `json:"added_at"`
	RevokedAt string `json:"revoked_at,omitempty"`
}

type Bundle struct {
	SHA256    string `json:"sha256"`
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Size      int    `json:"size_bytes"`
	CreatedAt string `json:"created_at"`
	CreatedBy string `json:"created_by"`
}

type AttRef struct {
	Commit string `json:"commit"`
	Signer string `json:"signer"`
	Path   string `json:"path"`
}

type Environment struct {
	Active     string `json:"active_version"`
	Previous   string `json:"previous_version"`
	Commit     string `json:"commit_sha"`
	DeployedAt string `json:"deployed_at"`
	DeployedBy string `json:"deployed_by"`
}

type Version struct {
	Commit    string            `json:"commit_sha"`
	Notes     string            `json:"notes"`
	Artifacts []attest.Artifact `json:"artifacts"`
	CreatedAt string            `json:"created_at"`
	CreatedBy string            `json:"created_by"`
	Pruned    bool              `json:"pruned,omitempty"`
}

type SyncOpts struct {
	Push   bool
	Branch string // "" = current branch
	All    bool   // every local branch
	Live   bool   // only who does what: issues, changes, lanes and notes. No branch moves in either direction
}

type SyncResult struct {
	Seq         int64    `json:"seq"`
	Pulled      []string `json:"pulled"`
	Pushed      []string `json:"pushed"`
	Diverged    []string `json:"diverged"`
	Bytes       int      `json:"bytes_uploaded"`
	Attempts    int      `json:"attempts"`
	Mirror      string   `json:"mirror,omitempty"`
	MirrorError string   `json:"mirror_error,omitempty"`
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

type link struct {
	st remote.Store
	c  remote.Creds
	p  string // project name, bound into every ciphertext
}

// firstKey makes the team key for a bucket the user brought themselves. An existing project is never
// given a second key: that needs an invite.
func (e *Engine) firstKey(ctx context.Context, r *Repo) error {
	if r.Cfg == nil || r.Cfg.Project.Remote == "" || strings.HasPrefix(r.Cfg.Project.Remote, "revlock://") {
		return nil
	}
	rem := r.Cfg.Project.Remote
	c := e.Creds(rem)
	if c.TeamKey != "" {
		return nil
	}
	st, err := remote.Open(rem, c)
	if err != nil {
		return err
	}
	if _, _, err := st.Get(ctx, "manifest"); !errors.Is(err, remote.ErrNotFound) {
		return err // nil means the project exists, and link explains how to join it
	}
	c.TeamKey, c.KeyID = remote.NewTeamKey()
	return e.SaveCreds(rem, c)
}

func (e *Engine) link(r *Repo) (*link, error) {
	if err := r.NeedCfg(); err != nil {
		return nil, err
	}
	rem := r.Cfg.Project.Remote
	if rem == "" {
		return nil, errors.New("this repository has no remote yet: set [project] remote to a bucket, or run `revlock cloud` with a server of your own")
	}
	c := e.Creds(rem)
	if c.TeamKey == "" {
		return nil, errors.New("no team key for this remote on this machine: ask a teammate for `revlock invite` and run `revlock join`")
	}
	st, err := remote.Open(rem, c)
	return &link{st, c, r.Cfg.Project.Name}, err
}

func (l *link) get(ctx context.Context, path, kind string) ([]byte, string, error) {
	b, tag, err := l.st.Get(ctx, path)
	if err != nil {
		return nil, "", err
	}
	p, err := remote.Unseal(l.c, l.p, kind, b)
	return p, tag, err
}

func (l *link) manifest(ctx context.Context) (*Manifest, string, error) {
	b, tag, err := l.get(ctx, manifestPath, "manifest")
	if errors.Is(err, remote.ErrNotFound) {
		return &Manifest{SchemaVersion: 1, Project: l.p, TrustedKeys: map[string]TrustedKey{}, Refs: map[string]string{}, Environments: map[string]Environment{}, Releases: map[string]Version{}}, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, "", err
	}
	if m.SchemaVersion != 1 {
		return nil, "", errors.New("this project was synced by a newer Revlock, please update")
	}
	if m.TrustedKeys == nil {
		m.TrustedKeys = map[string]TrustedKey{}
	}
	if m.Refs == nil {
		m.Refs = map[string]string{}
	}
	if m.Environments == nil {
		m.Environments = map[string]Environment{}
	}
	if m.Releases == nil {
		m.Releases = map[string]Version{}
	}
	return &m, tag, nil
}

// Sync pulls, then optionally pushes. Immutable objects go first; the manifest pointer moves last
// and only if nobody else moved it, so an interrupted upload can never damage the project.
func (e *Engine) Sync(ctx context.Context, r *Repo, o SyncOpts) (*SyncResult, error) {
	if err := e.firstKey(ctx, r); err != nil {
		return nil, err
	}
	l, err := e.link(r)
	if err != nil {
		return nil, err
	}
	if viewer(l.c) {
		o.Push = false
	}
	unlock, err := e.lock(ctx, r, "sync")
	if err != nil {
		return nil, err
	}
	defer unlock()
	res := &SyncResult{Pulled: []string{}, Pushed: []string{}, Diverged: []string{}}
	for try := 1; try <= 8; try++ {
		res.Attempts = try
		m, tag, err := l.manifest(ctx)
		if err != nil {
			return nil, err
		}
		var last int64
		e.DB.QueryRowContext(ctx, `SELECT last_seq FROM repos WHERE id=?`, r.ID).Scan(&last)
		if m.Seq < last {
			return nil, fmt.Errorf("the remote is older than what this machine already saw (seq %d < %d); refusing to go backwards", m.Seq, last)
		}
		if err := e.pull(ctx, r, l, m, o.Live, res); err != nil {
			return nil, err
		}
		if !o.Push {
			res.Seq = m.Seq
			break
		}
		old := append([]Bundle{}, m.Bundles...)
		changed, drop, err := e.stage(ctx, r, l, m, o, res)
		if err != nil {
			return nil, err
		}
		if !changed {
			res.Seq = m.Seq
			break
		}
		m.Seq++
		m.UpdatedAt, m.UpdatedBy = nowISO(), e.KeyID
		b, _ := json.Marshal(m)
		enc, err := remote.Seal(l.c, l.p, "manifest", b)
		if err != nil {
			return nil, err
		}
		err = l.st.PutCAS(ctx, manifestPath, enc, tag)
		if errors.Is(err, remote.ErrConflict) {
			time.Sleep(time.Duration(50+rand.IntN(200*try)) * time.Millisecond)
			res.Pushed = []string{}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("update manifest: %w", err)
		}
		e.afterPush(ctx, r, m)
		live := map[string]bool{}
		for _, b := range m.Bundles {
			live[b.Path] = true
		}
		for _, b := range old {
			if !live[b.Path] {
				drop = append(drop, b.Path)
			}
		}
		for _, p := range drop {
			l.st.Delete(ctx, p) // best effort: an orphan only costs space
		}
		res.Seq = m.Seq
		break
	}
	if res.Seq == 0 && o.Push {
		return nil, remote.ErrConflict
	}
	e.DB.Exec(`UPDATE repos SET last_seq=?, last_synced_at=? WHERE id=?`, res.Seq, time.Now().Unix(), r.ID)
	if o.Push && !o.Live {
		if mc, ok := r.Cfg.Mirror["github"]; ok && mc.Enabled && mc.PushOnSync {
			if s, err := e.MirrorPush(ctx, r, o.Branch); err != nil {
				res.MirrorError = err.Error()
			} else {
				res.Mirror = s
			}
		}
	}
	e.publish("repo.synced", map[string]any{"repo_id": r.ID, "seq": res.Seq})
	return res, nil
}

func validRef(n string) bool {
	return (strings.HasPrefix(n, "refs/heads/") || strings.HasPrefix(n, "refs/tags/") || strings.HasPrefix(n, "refs/revlock/")) &&
		!strings.ContainsAny(n, " \n\x00~^:?*[\\") && !strings.Contains(n, "..")
}

func (e *Engine) pull(ctx context.Context, r *Repo, l *link, m *Manifest, live bool, res *SyncResult) error {
	for id, k := range m.TrustedKeys {
		if b, err := base64.StdEncoding.DecodeString(k.PubKey); err != nil || len(b) != ed25519.PublicKeySize || attest.KeyID(b) != id {
			continue
		}
		if _, err := e.DB.Exec(`INSERT INTO trusted_keys(repo_id,key_id,owner,pubkey,role,added_at,revoked_at) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(repo_id,key_id) DO UPDATE SET owner=excluded.owner, role=excluded.role, revoked_at=excluded.revoked_at`, r.ID, id, k.Owner, k.PubKey, k.Role, k.AddedAt, k.RevokedAt); err != nil {
			return err
		}
	}
	for n, s := range m.Refs {
		if !validRef(n) || !shaRe.MatchString(s) {
			return fmt.Errorf("the manifest contains an invalid ref %q", n)
		}
	}
	missing := func() bool {
		for _, s := range m.Refs {
			if !r.G.Has(ctx, s) {
				return true
			}
		}
		return false
	}
	need := missing()
	for pass := 0; pass < 2 && need; pass++ {
		for _, b := range m.Bundles {
			var n int
			e.DB.QueryRow(`SELECT count(*) FROM sync_bundles WHERE repo_id=? AND sha256=?`, r.ID, b.SHA256).Scan(&n)
			if n > 0 && pass == 0 {
				continue
			}
			if err := e.applyBundle(ctx, r, l, b); err != nil {
				return err
			}
		}
		need = missing()
	}
	if need {
		return errors.New("the remote is incomplete: some commits are missing from its bundles")
	}
	for _, b := range m.Bundles {
		e.DB.Exec(`INSERT OR IGNORE INTO sync_bundles(repo_id,sha256,applied_at) VALUES(?,?,?)`, r.ID, b.SHA256, time.Now().Unix())
	}
	local, err := r.G.Refs(ctx)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(m.Refs))
	for n := range m.Refs {
		names = append(names, n)
	}
	sort.Strings(names)
	res.Diverged = []string{}
	for _, n := range names {
		s := m.Refs[n]
		switch {
		case strings.HasPrefix(n, "refs/heads/"):
			b := strings.TrimPrefix(n, "refs/heads/")
			tr := "refs/remotes/revlock/" + b
			if local[tr] != s {
				old := local[tr]
				if old == "" {
					old = gitx.Zero
				}
				if err := r.G.UpdateRef(ctx, tr, s, old); err != nil {
					return err
				}
			}
			ls, ok := local[n]
			if live || !ok || ls == s || r.G.IsAncestor(ctx, s, ls) {
				continue
			}
			if !r.G.IsAncestor(ctx, ls, s) {
				res.Diverged = append(res.Diverged, b)
				continue
			}
			at, err := r.G.Worktrees(ctx)
			if err != nil {
				return err
			}
			// Sync leaves unsaved work alone, even when it does not overlap the incoming files.
			if p := at[b]; p != "" {
				changes, err := (gitx.Git{Dir: p}).Status(ctx)
				if err != nil {
					return fmt.Errorf("cannot inspect %s in %s: %w", b, p, err)
				}
				if len(changes) > 0 {
					return fmt.Errorf("%s has uncommitted changes in %s: commit or stash them first", b, p)
				}
			}
			if err := r.moveBranch(ctx, b, s, ls); err != nil {
				return err
			}
			res.Pulled = append(res.Pulled, b)
		case strings.HasPrefix(n, "refs/tags/"):
			if _, ok := local[n]; !ok {
				if err := r.G.UpdateRef(ctx, n, s, gitx.Zero); err != nil {
					return err
				}
			}
		default:
			p := strings.SplitN(strings.TrimPrefix(n, "refs/revlock/"), "/", 2)
			if len(p) == 2 && kinds[p[0]] && idRe.MatchString(p[1]) && local[n] != s {
				if err := e.mergeObject(ctx, r, p[0], p[1], s); err != nil {
					return err
				}
			}
		}
	}
	keys, err := e.Trusted(ctx, r)
	if err != nil {
		return err
	}
	for _, a := range m.Attestations {
		var n int
		e.DB.QueryRow(`SELECT count(*) FROM attestations WHERE repo_id=? AND commit_sha=? AND signer=?`, r.ID, a.Commit, a.Signer).Scan(&n)
		if n > 0 {
			continue
		}
		raw, _, err := l.get(ctx, a.Path, "attestation")
		if errors.Is(err, remote.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		var env attest.Envelope
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		if p, err := attest.Verify(&env, keys); err != nil || p.CommitSHA != a.Commit {
			continue
		}
		if _, err := e.saveAttestation(ctx, r, a.Commit, &env); err != nil {
			return err
		}
	}
	for v, x := range m.Releases {
		art, _ := json.Marshal(x.Artifacts)
		if _, err := e.DB.Exec(`INSERT OR IGNORE INTO versions(repo_id,version,commit_sha,notes,artifacts,created_at,created_by) VALUES(?,?,?,?,?,?,?)`, r.ID, v, x.Commit, x.Notes, string(art), x.CreatedAt, x.CreatedBy); err != nil {
			return err
		}
	}
	for n, x := range m.Environments {
		// dirty = deployed from here but not pushed yet; the newer deploy wins either way.
		if _, err := e.DB.Exec(`INSERT INTO environments(repo_id,name,active,previous,commit_sha,deployed_at,deployed_by) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(repo_id,name) DO UPDATE SET active=excluded.active, previous=excluded.previous, commit_sha=excluded.commit_sha, deployed_at=excluded.deployed_at, deployed_by=excluded.deployed_by, dirty=0
			WHERE environments.dirty=0 OR excluded.deployed_at > environments.deployed_at`, r.ID, n, x.Active, x.Previous, x.Commit, x.DeployedAt, x.DeployedBy); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) applyBundle(ctx context.Context, r *Repo, l *link, b Bundle) error {
	raw, _, err := l.st.Get(ctx, b.Path)
	if err != nil {
		return fmt.Errorf("download bundle: %w", err)
	}
	if h := sha256.Sum256(raw); hex.EncodeToString(h[:]) != b.SHA256 {
		return errors.New("bundle checksum mismatch")
	}
	p, err := remote.Unseal(l.c, l.p, "bundle", raw)
	if err != nil {
		return err
	}
	f := filepath.Join(e.Home, "work", store.NewID()+".bundle")
	defer os.Remove(f)
	if err := os.WriteFile(f, p, 0o600); err != nil {
		return err
	}
	_, err = r.G.Out(ctx, "bundle", "unbundle", f)
	return err
}

// bundle packs everything reachable from want but not from have. It returns nil when there is nothing new.
func (e *Engine) bundle(ctx context.Context, r *Repo, want, have []string) ([]byte, error) {
	if len(want) == 0 {
		return nil, nil
	}
	ns := "refs/revlock-tmp/" + store.NewID() + "/"
	var mk, rm, in strings.Builder
	for i, s := range want {
		fmt.Fprintf(&mk, "create %s%d %s\n", ns, i, s)
		fmt.Fprintf(&rm, "delete %s%d\n", ns, i)
		fmt.Fprintf(&in, "%s%d\n", ns, i)
	}
	for _, s := range have {
		fmt.Fprintf(&in, "^%s\n", s)
	}
	if _, err := r.G.Run(ctx, strings.NewReader(mk.String()), nil, "update-ref", "--stdin"); err != nil {
		return nil, err
	}
	defer r.G.Run(context.WithoutCancel(ctx), strings.NewReader(rm.String()), nil, "update-ref", "--stdin")
	n, err := r.G.Run(ctx, strings.NewReader(in.String()), nil, "rev-list", "--count", "--stdin")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(n)) == "0" {
		return nil, nil
	}
	f := filepath.Join(e.Home, "work", store.NewID()+".bundle")
	defer os.Remove(f)
	if _, err := r.G.Run(ctx, strings.NewReader(in.String()), nil, "bundle", "create", "--quiet", f, "--stdin"); err != nil {
		return nil, err
	}
	return os.ReadFile(f)
}

func (e *Engine) stage(ctx context.Context, r *Repo, l *link, m *Manifest, o SyncOpts, res *SyncResult) (changed bool, drop []string, err error) {
	if k, ok := m.TrustedKeys[e.KeyID]; ok && k.RevokedAt != "" {
		return false, nil, errors.New("this machine's key was revoked for this project")
	} else if !ok {
		role := "member"
		if len(m.TrustedKeys) == 0 {
			role = "admin"
		}
		m.TrustedKeys[e.KeyID] = TrustedKey{Owner: owner(), PubKey: base64.StdEncoding.EncodeToString(e.Key.Public().(ed25519.PublicKey)), Role: role, AddedAt: nowISO()}
		changed = true
	}
	local, err := r.G.Refs(ctx)
	if err != nil {
		return false, nil, err
	}
	branches := []string{}
	switch {
	case o.Live:
	case o.All:
		for n := range local {
			if strings.HasPrefix(n, "refs/heads/") {
				branches = append(branches, n)
			}
		}
		sort.Strings(branches)
	default:
		b := o.Branch
		if b == "" {
			b = r.G.Branch(ctx)
		}
		if b != "" {
			if _, ok := local["refs/heads/"+b]; !ok {
				return false, nil, fmt.Errorf("branch %q does not exist", b)
			}
			branches = append(branches, "refs/heads/"+b)
		}
	}
	have := map[string]bool{}
	for _, s := range m.Refs {
		have[s] = true
	}
	want := []string{}
	set := func(n, s string) {
		if m.Refs[n] != s {
			m.Refs[n] = s
			want = append(want, s)
			changed = true
		}
	}
	div := map[string]bool{}
	for _, d := range res.Diverged {
		div[d] = true
	}
	for _, n := range branches {
		s, rs := local[n], m.Refs[n]
		b := strings.TrimPrefix(n, "refs/heads/")
		if div[b] || (rs != "" && r.G.IsAncestor(ctx, s, rs)) {
			continue
		}
		set(n, s)
		res.Pushed = append(res.Pushed, b)
	}
	if len(want) > 0 {
		revs := append(slices.Clone(want), "--not")
		for _, x := range m.Refs {
			if !slices.Contains(want, x) && r.G.Has(ctx, x) {
				revs = append(revs, x)
			}
		}
		for x := range have {
			if r.G.Has(ctx, x) {
				revs = append(revs, x)
			}
		}
		if err := e.scanPush(ctx, r, revs...); err != nil {
			return false, nil, err
		}
	}
	vers, err := e.versions(ctx, r)
	if err != nil {
		return false, nil, err
	}
	for n, s := range local {
		if p := strings.Split(n, "/"); strings.HasPrefix(n, "refs/revlock/") {
			if len(p) == 4 && kinds[p[2]] {
				set(n, s)
			}
		} else if o.Live {
			continue
		} else if v, ok := strings.CutPrefix(n, "refs/tags/"); ok && vers[v].Commit != "" {
			if c, err := r.G.Commit(ctx, n); err == nil {
				set(n, c)
			}
		}
	}
	haveL := make([]string, 0, len(have))
	for s := range have {
		haveL = append(haveL, s)
	}
	kind := "delta"
	if len(m.Bundles) == 0 {
		kind = "snapshot"
	}
	if len(m.Bundles) >= compactAfter {
		kind, want, haveL = "snapshot", want[:0], nil
		for _, s := range m.Refs {
			want = append(want, s)
		}
		m.Bundles = nil
	}
	raw, err := e.bundle(ctx, r, want, haveL)
	if err != nil {
		return false, nil, err
	}
	if raw != nil {
		enc, err := remote.Seal(l.c, l.p, "bundle", raw)
		if err != nil {
			return false, nil, err
		}
		h := sha256.Sum256(enc)
		sum := hex.EncodeToString(h[:])
		p := "bundles/" + sum
		if err := l.st.PutNew(ctx, p, enc); err != nil {
			return false, nil, fmt.Errorf("upload bundle: %w", err)
		}
		res.Bytes += len(enc)
		m.Bundles = append(m.Bundles, Bundle{sum, p, kind, len(enc), nowISO(), e.KeyID})
	}
	if o.Live {
		return changed, append(drop, prune(m)...), nil
	}
	if c, err := e.stageAttestations(ctx, r, l, m, res); err != nil {
		return false, nil, err
	} else if c {
		changed = true
	}
	for v, x := range vers {
		if _, ok := m.Releases[v]; ok {
			continue
		}
		for _, a := range x.Artifacts {
			if err := e.uploadArtifact(ctx, l, a, res); err != nil {
				return false, nil, err
			}
		}
		m.Releases[v] = x
		changed = true
	}
	rows, err := e.DB.Query(`SELECT name,active,previous,commit_sha,deployed_at,deployed_by FROM environments WHERE repo_id=? AND dirty=1`, r.ID)
	if err != nil {
		return false, nil, err
	}
	for rows.Next() {
		var n string
		var x Environment
		rows.Scan(&n, &x.Active, &x.Previous, &x.Commit, &x.DeployedAt, &x.DeployedBy)
		m.Environments[n] = x
		changed = true
	}
	rows.Close()
	return changed, append(drop, prune(m)...), nil
}

func (e *Engine) stageAttestations(ctx context.Context, r *Repo, l *link, m *Manifest, res *SyncResult) (bool, error) {
	have := map[string]bool{}
	for _, a := range m.Attestations {
		have[a.Commit+a.Signer] = true
	}
	rows, err := e.DB.QueryContext(ctx, `SELECT commit_sha,signer,envelope FROM (SELECT * FROM attestations WHERE repo_id=? ORDER BY created_at DESC LIMIT ?) ORDER BY created_at`, r.ID, keepAttestations)
	if err != nil {
		return false, err
	}
	type item struct{ c, s, env string }
	var todo []item
	for rows.Next() {
		var i item
		rows.Scan(&i.c, &i.s, &i.env)
		if !have[i.c+i.s] {
			todo = append(todo, i)
		}
	}
	rows.Close()
	// Attestations dropped from a full list must not be uploaded again on every push.
	if room := keepAttestations - len(m.Attestations); room <= 0 && len(todo) > 1 {
		todo = todo[len(todo)-1:]
	}
	for _, i := range todo {
		enc, err := remote.Seal(l.c, l.p, "attestation", []byte(i.env))
		if err != nil {
			return false, err
		}
		h := sha256.Sum256(enc)
		p := "attestations/" + hex.EncodeToString(h[:])
		if err := l.st.PutNew(ctx, p, enc); err != nil {
			return false, fmt.Errorf("upload attestation: %w", err)
		}
		res.Bytes += len(enc)
		m.Attestations = append(m.Attestations, AttRef{i.c, i.s, p})
	}
	return len(todo) > 0, nil
}

func artifactPath(sha string) string { return "artifacts/" + sha }

func (e *Engine) uploadArtifact(ctx context.Context, l *link, a attest.Artifact, res *SyncResult) error {
	b, err := os.ReadFile(e.blob(a.SHA256))
	if err != nil {
		return fmt.Errorf("artifact %s is missing locally: %w", a.Name, err)
	}
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(b)
	w.Close()
	enc, err := remote.Seal(l.c, l.p, "artifact:"+a.SHA256, z.Bytes())
	if err != nil {
		return err
	}
	if err := l.st.PutNew(ctx, artifactPath(a.SHA256), enc); err != nil {
		return fmt.Errorf("upload artifact %s: %w", a.Name, err)
	}
	res.Bytes += len(enc)
	return nil
}

// fetchArtifact makes sure the blob is present locally and matches its hash.
func (e *Engine) fetchArtifact(ctx context.Context, r *Repo, a attest.Artifact) error {
	if h, err := hashFile(e.blob(a.SHA256)); err == nil && h == a.SHA256 {
		return nil
	}
	l, err := e.link(r)
	if err != nil {
		return fmt.Errorf("artifact %s is not on this machine: %w", a.Name, err)
	}
	z, _, err := l.get(ctx, artifactPath(a.SHA256), "artifact:"+a.SHA256)
	if err != nil {
		return fmt.Errorf("download artifact %s: %w", a.Name, err)
	}
	g, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		return err
	}
	b, err := io.ReadAll(g)
	if err != nil {
		return err
	}
	if h := sha256.Sum256(b); hex.EncodeToString(h[:]) != a.SHA256 {
		return fmt.Errorf("artifact %s does not match its hash", a.Name)
	}
	tmp := e.blob(a.SHA256) + "." + store.NewID()
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, e.blob(a.SHA256))
}

// prune trims old attestations and the artifacts of releases nobody can roll back to in one click.
func prune(m *Manifest) (drop []string) {
	if n := len(m.Attestations) - keepAttestations; n > 0 {
		for _, a := range m.Attestations[:n] {
			drop = append(drop, a.Path)
		}
		m.Attestations = append([]AttRef{}, m.Attestations[n:]...)
	}
	keep := map[string]bool{}
	for _, x := range m.Environments {
		keep[x.Active], keep[x.Previous] = true, true
	}
	var vs []string
	for v := range m.Releases {
		vs = append(vs, v)
	}
	sort.Slice(vs, func(i, j int) bool { return m.Releases[vs[i]].CreatedAt > m.Releases[vs[j]].CreatedAt })
	used, cand := map[string]bool{}, map[string]bool{}
	for i, v := range vs {
		x := m.Releases[v]
		if x.Pruned {
			continue
		}
		if i < keepArtifacts || keep[v] {
			for _, a := range x.Artifacts {
				used[a.SHA256] = true
			}
			continue
		}
		for _, a := range x.Artifacts {
			cand[a.SHA256] = true
		}
		x.Pruned = true
		m.Releases[v] = x
	}
	for s := range cand {
		if !used[s] {
			drop = append(drop, artifactPath(s))
		}
	}
	return drop
}

func (e *Engine) afterPush(ctx context.Context, r *Repo, m *Manifest) {
	for _, b := range m.Bundles {
		e.DB.Exec(`INSERT OR IGNORE INTO sync_bundles(repo_id,sha256,applied_at) VALUES(?,?,?)`, r.ID, b.SHA256, time.Now().Unix())
	}
	for n, s := range m.Refs {
		if b, ok := strings.CutPrefix(n, "refs/heads/"); ok {
			r.G.Out(ctx, "update-ref", "refs/remotes/revlock/"+b, s)
		}
	}
	for n, x := range m.Environments {
		e.DB.Exec(`UPDATE environments SET dirty=0 WHERE repo_id=? AND name=? AND deployed_at=?`, r.ID, n, x.DeployedAt)
	}
	for id, k := range m.TrustedKeys {
		e.DB.Exec(`INSERT INTO trusted_keys(repo_id,key_id,owner,pubkey,role,added_at,revoked_at) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(repo_id,key_id) DO UPDATE SET role=excluded.role, revoked_at=excluded.revoked_at`, r.ID, id, k.Owner, k.PubKey, k.Role, k.AddedAt, k.RevokedAt)
	}
}

// RevokeKey marks a machine's key as untrusted for the whole team.
func (e *Engine) RevokeKey(ctx context.Context, r *Repo, keyID string) error {
	return e.changeKey(ctx, r, keyID, func(m *Manifest, k *TrustedKey) error { k.RevokedAt = nowISO(); return nil })
}

// SetRole makes a computer an admin or a member. An admin may change roles and end access. One admin always stays.
func (e *Engine) SetRole(ctx context.Context, r *Repo, keyID, role string) error {
	if role != "admin" && role != "member" {
		return errors.New("the role must be admin or member")
	}
	return e.changeKey(ctx, r, keyID, func(m *Manifest, k *TrustedKey) error {
		if k.RevokedAt != "" {
			return errors.New("this computer has no access any more")
		}
		if keyID == e.KeyID && role != "admin" {
			n := 0
			for _, x := range m.TrustedKeys {
				if x.Role == "admin" && x.RevokedAt == "" {
					n++
				}
			}
			if n < 2 {
				return errors.New("somebody has to stay the admin. Make another computer an admin first")
			}
		}
		k.Role = role
		return nil
	})
}

func (e *Engine) changeKey(ctx context.Context, r *Repo, keyID string, f func(*Manifest, *TrustedKey) error) error {
	l, err := e.link(r)
	if err != nil {
		return err
	}
	unlock, err := e.lock(ctx, r, "sync")
	if err != nil {
		return err
	}
	defer unlock()
	for try := 0; try < 8; try++ {
		m, tag, err := l.manifest(ctx)
		if err != nil {
			return err
		}
		if m.TrustedKeys[e.KeyID].Role != "admin" || m.TrustedKeys[e.KeyID].RevokedAt != "" {
			return errors.New("only an admin can do this")
		}
		k, ok := m.TrustedKeys[keyID]
		if !ok {
			return errors.New("no such key")
		}
		if err := f(m, &k); err != nil {
			return err
		}
		m.TrustedKeys[keyID] = k
		m.Seq++
		m.UpdatedAt, m.UpdatedBy = nowISO(), e.KeyID
		b, _ := json.Marshal(m)
		enc, err := remote.Seal(l.c, l.p, "manifest", b)
		if err != nil {
			return err
		}
		if err = l.st.PutCAS(ctx, manifestPath, enc, tag); errors.Is(err, remote.ErrConflict) {
			continue
		} else if err != nil {
			return err
		}
		_, err = e.DB.Exec(`UPDATE trusted_keys SET role=?,revoked_at=? WHERE repo_id=? AND key_id=?`, k.Role, k.RevokedAt, r.ID, keyID)
		return err
	}
	return remote.ErrConflict
}

type KeyView struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	Role  string `json:"role"`
	Added string `json:"added_at"`
	Ended bool   `json:"ended"`
	You   bool   `json:"you"`
}

// Keys lists the computers that may change the project, for a person to look at.
func (e *Engine) Keys(ctx context.Context, r *Repo) ([]KeyView, error) {
	rows, err := e.DB.Rows(ctx, `SELECT key_id,owner,role,added_at,revoked_at FROM trusted_keys WHERE repo_id=? ORDER BY added_at`, r.ID)
	l := []KeyView{}
	for _, x := range rows {
		s := func(k string) string { v, _ := x[k].(string); return v }
		l = append(l, KeyView{s("key_id"), s("owner"), s("role"), s("added_at"), s("revoked_at") != "", s("key_id") == e.KeyID})
	}
	return l, err
}

// --- invites ---

type Invite struct {
	V      int          `json:"v"`
	Name   string       `json:"name"`
	Remote string       `json:"remote"`
	Creds  remote.Creds `json:"creds"`
}

const invitePrefix = "rlk1_"

// ReadOnly says that this computer may look at the project of rem but not change it.
func (e *Engine) ReadOnly(rem string) bool { return viewer(e.Creds(rem)) }

func viewer(c remote.Creds) bool { return strings.HasPrefix(c.Token, "rlv_") }

// Invite makes the secret for a teammate. With look it lets them read, and the hosted service refuses their changes.
func (e *Engine) Invite(ctx context.Context, r *Repo, look bool) (string, error) {
	if _, err := e.link(r); err != nil {
		return "", err
	}
	rem := r.Cfg.Project.Remote
	c := e.Creds(rem)
	if look && !viewer(c) {
		base, err := remote.Base(rem)
		if err != nil || c.Token == "" {
			return "", errors.New("an invite that can only look needs the hosted copy. In your own bucket, make a read-only access key there")
		}
		var v struct{ Token string }
		if err := apiCall(ctx, "POST", base+"/viewer", c.Token, nil, &v); err != nil {
			return "", err
		}
		c = remote.Creds{Token: v.Token, TeamKey: c.TeamKey, KeyID: c.KeyID}
	}
	b, _ := json.Marshal(Invite{1, r.Cfg.Project.Name, rem, c})
	return invitePrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// CutOff gives the project a new access key. Everybody else is out until they get a new invite.
func (e *Engine) CutOff(ctx context.Context, r *Repo) error {
	if _, err := e.link(r); err != nil {
		return err
	}
	rem := r.Cfg.Project.Remote
	c := e.Creds(rem)
	base, err := remote.Base(rem)
	if err != nil || c.Token == "" || viewer(c) {
		return errors.New("this needs full access to the hosted copy. For your own bucket, replace the access key there")
	}
	var b [32]byte
	crand.Read(b[:])
	old, fresh := c, "rlt_"+hex.EncodeToString(b[:])
	h := sha256.Sum256([]byte(fresh))
	c.Token = fresh
	// Saved first: if the answer is lost on the way, one of the two still works.
	if err := e.SaveCreds(rem, c); err != nil {
		return err
	}
	if err := apiCall(ctx, "POST", base+"/token", old.Token, map[string]string{"hash": hex.EncodeToString(h[:])}, nil); err != nil {
		if apiCall(ctx, "GET", base, fresh, nil, nil) == nil {
			return nil
		}
		return errors.Join(err, e.SaveCreds(rem, old))
	}
	return nil
}

func ParseInvite(s string) (*Invite, error) {
	s, ok := strings.CutPrefix(strings.TrimSpace(s), invitePrefix)
	b, err := base64.RawURLEncoding.DecodeString(s)
	var i Invite
	if !ok || err != nil || json.Unmarshal(b, &i) != nil || i.V != 1 || i.Remote == "" || i.Creds.TeamKey == "" {
		return nil, errors.New("this is not a valid Revlock invite")
	}
	return &i, nil
}

// Clone fills an empty directory from the remote.
func (e *Engine) Clone(ctx context.Context, inv *Invite, dir string) error {
	if ents, err := os.ReadDir(dir); err == nil && len(ents) > 0 {
		return fmt.Errorf("%s is not empty", dir)
	}
	st, err := remote.Open(inv.Remote, inv.Creds)
	if err != nil {
		return err
	}
	l := &link{st, inv.Creds, inv.Name}
	m, _, err := l.manifest(ctx)
	if err != nil {
		return err
	}
	if len(m.Refs) == 0 {
		return errors.New("nothing has been pushed to this project yet")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if _, err := (gitx.Git{Dir: dir}).Out(ctx, "init", "--quiet", "--initial-branch=revlock-clone"); err != nil {
		return err
	}
	if err := e.welcome(ctx, dir); err != nil {
		return err
	}
	r, err := e.Open(ctx, dir)
	if err != nil {
		return err
	}
	if err := e.SaveCreds(inv.Remote, inv.Creds); err != nil {
		return err
	}
	if err := e.pull(ctx, r, l, m, false, &SyncResult{}); err != nil {
		return err
	}
	b := ""
	for _, c := range []string{"main", "master"} {
		if m.Refs["refs/heads/"+c] != "" {
			b = c
			break
		}
	}
	if b == "" {
		var bs []string
		for n := range m.Refs {
			if x, ok := strings.CutPrefix(n, "refs/heads/"); ok {
				bs = append(bs, x)
			}
		}
		if len(bs) == 0 {
			return errors.New("the project has no branches yet")
		}
		sort.Strings(bs)
		b = bs[0]
	}
	if _, err := r.G.Out(ctx, "checkout", "--quiet", "--no-track", "-b", b, "refs/remotes/revlock/"+b); err != nil {
		return err
	}
	if r, err = e.Open(ctx, dir); err != nil {
		return err
	}
	e.DB.Exec(`UPDATE repos SET last_seq=?, last_synced_at=? WHERE id=?`, m.Seq, time.Now().Unix(), r.ID)
	return nil
}
