// Package engine implements every Revlock operation; the CLI, the UI and MCP are thin shells over it.
package engine

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"revlock/internal/attest"
	"revlock/internal/config"
	"revlock/internal/gitx"
	"revlock/internal/remote"
	"revlock/internal/store"
	"revlock/internal/sys"
	"revlock/internal/vault"
)

type Publisher interface{ Publish(event string, data any) }

type Engine struct {
	DB    *store.DB
	Home  string
	Key   ed25519.PrivateKey
	KeyID string
	Pub   Publisher
	Vault *vault.Vault
	secMu sync.Mutex
	brain brainCache
	told  sync.Map // warnings that were given already
	seams sync.Map // lane -> what it changes for others
}

type Repo struct {
	ID   string
	Path string // the checkout this command works in
	Main string // the project's own folder; differs from Path inside a lane
	Name string
	G    gitx.Git
	Cfg  *config.Config // nil when revlock.toml is missing
}

func Home() (string, error) {
	h := os.Getenv("REVLOCK_HOME")
	if h == "" {
		u, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		h = filepath.Join(u, ".revlock")
	}
	for _, d := range []string{h, filepath.Join(h, "blobs"), filepath.Join(h, "work"), filepath.Join(h, "locks")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
	}
	return h, nil
}

func New(pub Publisher) (*Engine, error) {
	h, err := Home()
	if err != nil {
		return nil, err
	}
	v, err := vault.Open(h, "identity.key", "secrets.json", "chat.json", trustFile)
	if err != nil {
		return nil, err
	}
	key, err := attest.LoadOrCreateKey(v)
	if err != nil {
		return nil, err
	}
	db, err := store.Open(filepath.Join(h, "state.db"))
	if err != nil {
		return nil, err
	}
	e := &Engine{DB: db, Home: h, Key: key, KeyID: attest.KeyID(key.Public().(ed25519.PublicKey)), Pub: pub, Vault: v}
	e.reapDead()
	e.movePrefs()
	return e, nil
}

// reapDead closes runs and deploys whose process died, so a crash never leaves a stuck lock.
func (e *Engine) reapDead() {
	for _, q := range [][2]string{
		{`SELECT DISTINCT pid FROM ci_runs WHERE status='running'`, `UPDATE ci_runs SET status='canceled', error='process ended', finished_at=? WHERE status='running' AND pid=?`},
		{`SELECT DISTINCT pid FROM releases WHERE status='deploying'`, `UPDATE releases SET status='failed', error='process ended during deploy', finished_at=? WHERE status='deploying' AND pid=?`},
	} {
		rows, err := e.DB.Query(q[0])
		if err != nil {
			continue
		}
		var pids []int
		for rows.Next() {
			var p int
			rows.Scan(&p)
			pids = append(pids, p)
		}
		rows.Close()
		for _, p := range pids {
			if p != os.Getpid() && !sys.Alive(p) {
				e.DB.Exec(q[1], time.Now().Unix(), p)
			}
		}
	}
}

func (e *Engine) publish(ev string, data any) {
	if e.Pub != nil {
		e.Pub.Publish(ev, data)
	}
}

func repoID(main string) string {
	s := sha256.Sum256([]byte(main))
	return hex.EncodeToString(s[:6])
}

// Open registers (or refreshes) the repository that contains dir.
func (e *Engine) Open(ctx context.Context, dir string) (*Repo, error) {
	top, err := gitx.Toplevel(ctx, dir)
	if err != nil {
		return nil, err
	}
	// A linked worktree is the same project: it shares issues, signatures and history with the main folder.
	main := gitx.MainWorktree(ctx, top)
	r := &Repo{ID: repoID(main), Path: top, Main: main, G: gitx.Git{Dir: top}, Name: filepath.Base(main)}
	rem := ""
	if b, err := os.ReadFile(filepath.Join(top, config.FileName)); err == nil {
		if r.Cfg, err = config.Parse(b); err != nil {
			return nil, err
		}
		r.Name, rem = r.Cfg.Project.Name, r.Cfg.Project.Remote
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if r.Linked() {
		var n int
		if e.DB.QueryRowContext(ctx, `SELECT count(*) FROM repos WHERE id=?`, r.ID).Scan(&n); n == 0 {
			if _, err := e.Open(ctx, main); err != nil {
				return nil, err
			}
		}
		return r, nil
	}
	var gone int
	if e.DB.QueryRowContext(ctx, `SELECT count(*) FROM let_go WHERE repo_id=?`, r.ID).Scan(&gone); gone > 0 {
		return nil, ErrLetGo
	}
	_, err = e.DB.ExecContext(ctx, `INSERT INTO repos(id,name,local_path,remote,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,
		last_seq=CASE WHEN remote=excluded.remote THEN last_seq ELSE 0 END, remote=excluded.remote`, r.ID, r.Name, top, rem, time.Now().Unix())
	return r, err
}

func (r *Repo) Linked() bool { return r.Path != r.Main }

func (e *Engine) ByID(ctx context.Context, id string) (*Repo, error) {
	var p string
	if err := e.DB.QueryRowContext(ctx, `SELECT local_path FROM repos WHERE id=?`, id).Scan(&p); err != nil {
		return nil, errors.New("unknown repository")
	}
	return e.Open(ctx, p)
}

func (r *Repo) NeedCfg() error {
	if r.Cfg == nil {
		return config.ErrMissing
	}
	return nil
}

// lock serialises an operation on a repo across processes (CLI, daemon).
func (e *Engine) lock(ctx context.Context, r *Repo, what string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(e.Home, "locks", r.ID+"-"+what), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		if sys.TryLock(f) {
			return func() { f.Close() }, nil
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// --- secrets: ~/.revlock/secrets.json, sealed, keyed by remote address ---

const secretsFile = "secrets.json"

func (e *Engine) Creds(rem string) remote.Creds {
	m := map[string]remote.Creds{}
	if b, err := e.Vault.Read(secretsFile); err == nil {
		json.Unmarshal(b, &m)
	}
	return m[rem]
}

func (e *Engine) SaveCreds(rem string, c remote.Creds) error {
	e.secMu.Lock()
	defer e.secMu.Unlock()
	m := map[string]remote.Creds{}
	b, err := e.Vault.Read(secretsFile)
	if err == nil {
		if err := json.Unmarshal(b, &m); err != nil {
			return fmt.Errorf("%s is damaged: %w", secretsFile, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	m[rem] = c
	b, _ = json.MarshalIndent(m, "", "  ")
	return e.Vault.Write(secretsFile, b)
}

func owner() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	n := "dev"
	if u, err := user.Current(); err == nil {
		n = u.Username
	}
	return n + "@" + h
}

// Trusted returns the keys whose attestations count for this repo.
func (e *Engine) Trusted(ctx context.Context, r *Repo) (map[string]ed25519.PublicKey, error) {
	out := map[string]ed25519.PublicKey{e.KeyID: e.Key.Public().(ed25519.PublicKey)}
	rows, err := e.DB.QueryContext(ctx, `SELECT key_id, pubkey, revoked_at FROM trusted_keys WHERE repo_id=?`, r.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pk, rev string
		if err := rows.Scan(&id, &pk, &rev); err != nil {
			return nil, err
		}
		if rev != "" {
			delete(out, id)
			continue
		}
		if b, err := base64.StdEncoding.DecodeString(pk); err == nil && len(b) == ed25519.PublicKeySize {
			out[id] = b
		}
	}
	return out, rows.Err()
}

func (e *Engine) saveAttestation(ctx context.Context, r *Repo, sha string, env *attest.Envelope) (string, error) {
	raw, _ := json.Marshal(env)
	h := sha256.Sum256(raw)
	id := hex.EncodeToString(h[:])
	_, err := e.DB.ExecContext(ctx, `INSERT INTO attestations(id,repo_id,commit_sha,signer,envelope,created_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(repo_id,commit_sha,signer) DO UPDATE SET id=excluded.id, envelope=excluded.envelope, created_at=excluded.created_at`,
		id, r.ID, sha, env.Signature.KeyID, string(raw), time.Now().Unix())
	return id, err
}

// Attestation returns the newest attestation for commit that verifies against a trusted key.
func (e *Engine) Attestation(ctx context.Context, r *Repo, commit string) (*attest.Payload, *attest.Envelope, error) {
	keys, err := e.Trusted(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	rows, err := e.DB.QueryContext(ctx, `SELECT envelope FROM attestations WHERE repo_id=? AND commit_sha=? ORDER BY created_at DESC`, r.ID, commit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	last := fmt.Errorf("no signed PASS for %s, run `revlock check` first", short(commit))
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, nil, err
		}
		var env attest.Envelope
		if json.Unmarshal([]byte(raw), &env) != nil {
			continue
		}
		p, err := attest.Verify(&env, keys)
		if err != nil {
			last = err
			continue
		}
		if p.CommitSHA != commit || p.Status != "passed" || (r.Cfg != nil && p.Project != r.Cfg.Project.Name) {
			last = errors.New("attestation does not match this commit")
			continue
		}
		return p, &env, nil
	}
	return nil, nil, last
}

func short(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

type Status struct {
	Repo         string          `json:"repo"`
	RepoID       string          `json:"repo_id"`
	Path         string          `json:"path"`
	Branch       string          `json:"branch"`
	Commit       string          `json:"commit"`
	Subject      string          `json:"subject"`
	Dirty        bool            `json:"dirty"`
	Changes      []gitx.Change   `json:"changes"`
	Check        string          `json:"check"` // PASS, FAIL or NONE
	CheckReason  string          `json:"check_reason,omitempty"`
	Ran          *Ran            `json:"ran,omitempty"` // a check of this commit that does not count as its result
	Signer       string          `json:"signer,omitempty"`
	Remote       string          `json:"remote"`
	LastSyncedAt *int64          `json:"last_synced_at"`
	Unpushed     int             `json:"unpushed"`
	Behind       int             `json:"behind"`
	Configured   bool            `json:"configured"`
	Environments []string        `json:"environments"`
	Config       json.RawMessage `json:"-"`
}

func (e *Engine) Status(ctx context.Context, r *Repo) (*Status, error) {
	s := &Status{Repo: r.Name, RepoID: r.ID, Path: r.Path, Branch: r.G.Branch(ctx), Check: "NONE", Configured: r.Cfg != nil, Environments: []string{}}
	ch, err := r.G.Status(ctx)
	if err != nil {
		return nil, err
	}
	s.Changes, s.Dirty = ch, len(ch) > 0
	if c, err := r.G.Commit(ctx, "HEAD"); err == nil {
		s.Commit = c
		s.Subject, _ = r.G.Out(ctx, "log", "-1", "--format=%s", c)
		s.Check = e.checkState(ctx, r, c)
		if _, env, err := e.Attestation(ctx, r, c); err == nil {
			s.Signer = env.Signature.KeyID
		} else {
			s.CheckReason = err.Error()
		}
		if s.Check == "NONE" {
			s.Ran = e.lastRan(ctx, r, c)
		}
		if s.Branch != "" {
			tr := "refs/remotes/revlock/" + s.Branch
			if _, err := r.G.Commit(ctx, tr); err == nil {
				n, _ := r.G.Out(ctx, "rev-list", "--left-right", "--count", tr+"..."+c)
				fmt.Sscanf(n, "%d %d", &s.Behind, &s.Unpushed)
			} else {
				n, _ := r.G.Out(ctx, "rev-list", "--count", c)
				fmt.Sscanf(n, "%d", &s.Unpushed)
			}
		}
	}
	if r.Cfg != nil {
		s.Remote = r.Cfg.Project.Remote
		for n := range r.Cfg.Deploy {
			s.Environments = append(s.Environments, n)
		}
	}
	var at sql.NullInt64
	e.DB.QueryRowContext(ctx, `SELECT last_synced_at FROM repos WHERE id=?`, r.ID).Scan(&at)
	if at.Valid {
		s.LastSyncedAt = &at.Int64
	}
	return s, nil
}

func (e *Engine) checkState(ctx context.Context, r *Repo, commit string) string {
	if _, _, err := e.Attestation(ctx, r, commit); err == nil {
		return "PASS"
	}
	var st string
	e.DB.QueryRowContext(ctx, `SELECT status FROM ci_runs WHERE repo_id=? AND commit_sha=? AND dirty=0 AND status IN ('passed','failed') ORDER BY started_at DESC, id DESC LIMIT 1`, r.ID, commit).Scan(&st)
	if st == "failed" {
		return "FAIL"
	}
	return "NONE"
}

// Ran is a finished check that gives its commit no result: some files were not in the commit, only some steps ran, or it was another commit.
type Ran struct {
	Status string `json:"status"` // passed or failed
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	Dirty  bool   `json:"dirty"`
	Newest bool   `json:"newest"` // it was the commit asked about
}

// lastRan finds the newest finished check of a commit, or of the whole project when commit is empty.
func (e *Engine) lastRan(ctx context.Context, r *Repo, commit string) *Ran {
	var x Ran
	err := e.DB.QueryRowContext(ctx, `SELECT status,branch,commit_sha,dirty FROM ci_runs WHERE repo_id=? AND (?='' OR commit_sha=?) AND status IN ('passed','failed') ORDER BY started_at DESC, id DESC LIMIT 1`, r.ID, commit, commit).Scan(&x.Status, &x.Branch, &x.Commit, &x.Dirty)
	if err != nil {
		return nil
	}
	x.Newest = commit != ""
	return &x
}

type LogEntry struct {
	SHA     string `json:"sha"`
	Author  string `json:"author"`
	Time    int64  `json:"time"`
	Subject string `json:"subject"`
	Refs    string `json:"refs"`
	Check   string `json:"check"`
}

func (e *Engine) Log(ctx context.Context, r *Repo, rev string, limit int, paths []string) ([]LogEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 30
	}
	if rev == "" {
		rev = "HEAD"
	}
	sha, err := r.G.Commit(ctx, rev)
	if err != nil {
		if rev == "HEAD" {
			return []LogEntry{}, nil
		}
		return nil, err
	}
	args := []string{"log", "-n", fmt.Sprint(limit), "--format=%H%x1f%an%x1f%ct%x1f%s%x1f%D", "--decorate-refs=refs/heads", "--decorate-refs=refs/tags", sha, "--"}
	out, err := r.G.Out(ctx, append(args, paths...)...)
	if err != nil {
		return nil, err
	}
	res := []LogEntry{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "\x1f")
		if len(f) != 5 {
			continue
		}
		var t int64
		fmt.Sscan(f[2], &t)
		res = append(res, LogEntry{f[0], f[1], t, f[3], f[4], e.checkState(ctx, r, f[0])})
	}
	return res, nil
}

type DiffOpts struct {
	Base, Target string // both empty = working tree against HEAD
	Paths        []string
	Full         bool // include ignored paths
	MaxBytes     int
	stat         bool // only names and numbers of lines
}

// Changed is one file of a diff, without its lines.
type Changed struct {
	Path string `json:"path"`
	Add  int    `json:"add"`
	Del  int    `json:"del"`
}

// DiffFiles lists every file of a diff, also of one that is too large to show at once.
func (e *Engine) DiffFiles(ctx context.Context, r *Repo, o DiffOpts) ([]Changed, error) {
	o.stat, o.MaxBytes = true, 0
	s, err := e.Diff(ctx, r, o)
	out := []Changed{}
	p := strings.Split(s, "\x00")
	for i := 0; i < len(p); i++ {
		f := strings.SplitN(p[i], "\t", 3)
		if len(f) < 3 {
			continue
		}
		c := Changed{Path: f[2]}
		fmt.Sscan(f[0], &c.Add) // "-" for binary files
		fmt.Sscan(f[1], &c.Del)
		if c.Path == "" && i+2 < len(p) { // moved: the old and the new name follow
			c.Path = p[i+2]
			i += 2
		}
		out = append(out, c)
	}
	return out, err
}

const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

func (e *Engine) Diff(ctx context.Context, r *Repo, o DiffOpts) (string, error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M"}
	if o.stat {
		args = append(args, "--numstat", "-z")
	}
	var env []string
	if o.Base == "" && o.Target == "" {
		// A throwaway index shows untracked files in the diff without touching the real one.
		idx, err := r.G.Out(ctx, "rev-parse", "--path-format=absolute", "--git-path", "index")
		if err != nil {
			return "", err
		}
		tmp, err := os.CreateTemp(filepath.Join(e.Home, "work"), "index-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(tmp.Name())
		tmp.Close()
		if copyIndex(idx, tmp.Name()) != nil { // nothing was ever added here
			os.Remove(tmp.Name())
		}
		env = []string{"GIT_INDEX_FILE=" + tmp.Name()}
		if _, err := r.G.Run(ctx, nil, env, "add", "-N", "--", "."); err != nil {
			return "", err
		}
		if _, err := r.G.Commit(ctx, "HEAD"); err == nil {
			args = append(args, "HEAD")
		} else {
			args = append(args, emptyTree)
		}
	} else {
		if o.Target == "" {
			o.Target = "HEAD"
		}
		t, err := r.G.Commit(ctx, o.Target)
		if err != nil {
			return "", err
		}
		b := ""
		if o.Base == "" { // a single commit
			if b, err = r.G.Commit(ctx, t+"^"); err != nil {
				b = emptyTree
			}
		} else if b, err = r.G.Commit(ctx, o.Base); err != nil {
			return "", err
		}
		args = append(args, b, t)
	}
	args = append(args, "--")
	if len(o.Paths) > 0 {
		args = append(args, o.Paths...)
	} else {
		args = append(args, ".")
	}
	if !o.Full && r.Cfg != nil {
		for _, p := range r.Cfg.IgnorePaths() {
			args = append(args, ":(exclude)"+p)
		}
	}
	b, err := r.G.Run(ctx, nil, env, args...)
	if err != nil {
		return "", err
	}
	if o.MaxBytes > 0 && len(b) > o.MaxBytes {
		return string(b[:o.MaxBytes]) + "\n… diff truncated, narrow it with paths\n", nil
	}
	return string(b), nil
}
