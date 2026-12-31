package scan

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Ref is the name of an image in a registry.
type Ref struct{ Host, Repo, Tag, Digest string }

var (
	refRe    = regexp.MustCompile(`^([a-z0-9][a-z0-9._/-]*(?::\d+/[a-z0-9._/-]+)?)(?::([\w][\w.-]{0,127}))?(?:@(sha256:[0-9a-f]{64}))?$`)
	digestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	bearerRe = regexp.MustCompile(`(\w+)="([^"]*)"`)
)

// ReadRef takes apart what stands behind FROM.
func ReadRef(s string) (r Ref, err error) {
	m := refRe.FindStringSubmatch(s)
	if m == nil {
		return r, fmt.Errorf("%s is not the name of an image in a registry", clean(s))
	}
	r = Ref{"registry-1.docker.io", m[1], m[2], m[3]}
	if top, rest, ok := strings.Cut(m[1], "/"); ok && strings.ContainsAny(top, ".:") {
		r.Host, r.Repo = top, rest
		if top == "docker.io" {
			r.Host = "registry-1.docker.io"
		}
	}
	if r.Host == "registry-1.docker.io" && !strings.Contains(r.Repo, "/") {
		r.Repo = "library/" + r.Repo
	}
	if r.Tag == "" && r.Digest == "" {
		r.Tag = "latest"
	}
	return r, nil
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s[:min(len(s), 120)])
}

type registry struct {
	ref    Ref
	base   string
	client *http.Client
	token  string
}

const manifests = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

func (g *registry) get(ctx context.Context, p string) (*http.Response, error) {
	for try := 0; ; try++ {
		q, err := http.NewRequestWithContext(ctx, "GET", g.base+"/v2/"+g.ref.Repo+p, nil)
		if err != nil {
			return nil, err
		}
		q.Header.Set("Accept", manifests)
		if g.token != "" {
			q.Header.Set("Authorization", "Bearer "+g.token)
		}
		r, err := g.client.Do(q)
		if err != nil {
			return nil, err
		}
		if r.StatusCode == 200 {
			return r, nil
		}
		r.Body.Close()
		if r.StatusCode != 401 || try > 0 {
			return nil, &status{r.StatusCode, g.ref.Host}
		}
		if err := g.sign(ctx, r.Header.Get("WWW-Authenticate")); err != nil {
			return nil, err
		}
	}
}

type status struct {
	code int
	host string
}

func (s *status) Error() string {
	if s.code == 404 || s.code == 401 || s.code == 403 {
		return "there is no such public image at " + s.host
	}
	return fmt.Sprintf("%s answered %d", s.host, s.code)
}

// sign gets the ticket that registries hand to everybody. No account is used.
func (g *registry) sign(ctx context.Context, how string) error {
	m := map[string]string{}
	for _, x := range bearerRe.FindAllStringSubmatch(how, -1) {
		m[x[1]] = x[2]
	}
	u, err := url.Parse(m["realm"])
	if err != nil || u.Host == "" || u.Scheme != "https" && !strings.HasPrefix(g.base, "http://127.0.0.1") {
		return fmt.Errorf("%s wants a sign-in, which only works with Docker", g.ref.Host)
	}
	u.RawQuery = url.Values{"service": {m["service"]}, "scope": {"repository:" + g.ref.Repo + ":pull"}}.Encode()
	q, _ := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	r, err := g.client.Do(q)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	var x struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&x)
	if g.token = x.Token; g.token == "" {
		g.token = x.AccessToken
	}
	if g.token == "" {
		return fmt.Errorf("%s wants a sign-in, which only works with Docker", g.ref.Host)
	}
	return nil
}

// small reads something short and, when its fingerprint is known, compares it.
func (g *registry) small(ctx context.Context, p, digest string) ([]byte, error) {
	r, err := g.get(ctx, p)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if h := sha256.Sum256(b); digest != "" && "sha256:"+hex.EncodeToString(h[:]) != digest {
		return nil, errors.New("the registry sent something else than it announced")
	}
	return b, nil
}

type layerRef struct {
	Digest    string
	Size      int64
	MediaType string `json:"mediaType"`
}

type manifest struct {
	Config    layerRef
	Layers    []layerRef
	Manifests []struct {
		Digest      string
		Platform    struct{ OS, Architecture string }
		Annotations map[string]string
	}
}

// Remote is an image that was read where it lies, without Docker.
type Remote struct {
	*Image
	Digest string // of what the name stands for right now
	Size   int64
	Signed string // a signature lies next to it: cosign, notation, or nothing
	Made   bool   // it says itself what it was built from
	Signer string // who signed it, when that could be checked
	Forged string // why the signature that lies there is worth nothing
}

const mostImage = 900 << 20

// ReadRemote reads a public image out of its registry. Nothing is kept.
func ReadRemote(ctx context.Context, name, arch string) (*Remote, error) {
	ref, err := ReadRef(name)
	if err != nil {
		return nil, err
	}
	return readRemote(ctx, &registry{ref: ref, base: "https://" + ref.Host, client: &http.Client{Timeout: 4 * time.Minute}}, arch)
}

func readRemote(ctx context.Context, g *registry, arch string) (*Remote, error) {
	want := g.ref.Digest
	if want == "" {
		want = g.ref.Tag
	}
	b, err := g.small(ctx, "/manifests/"+want, g.ref.Digest)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(b)
	out := &Remote{Digest: "sha256:" + hex.EncodeToString(h[:])}
	var m manifest
	if json.Unmarshal(b, &m) != nil {
		return nil, errors.New("the registry sent something that is not an image")
	}
	if len(m.Manifests) > 0 {
		pick := ""
		for _, x := range m.Manifests {
			if x.Annotations["vnd.docker.reference.type"] == "attestation-manifest" {
				out.Made = true
			} else if x.Platform.OS == "linux" && (x.Platform.Architecture == arch || pick == "") {
				pick = x.Digest
			}
		}
		if !digestRe.MatchString(pick) {
			return nil, errors.New("there is no Linux image under this name")
		}
		if b, err = g.small(ctx, "/manifests/"+pick, pick); err != nil {
			return nil, err
		}
		m = manifest{}
		if json.Unmarshal(b, &m) != nil {
			return nil, errors.New("the registry sent something that is not an image")
		}
	}
	for _, l := range append(m.Layers, m.Config) {
		if !digestRe.MatchString(l.Digest) || l.Size < 0 {
			return nil, errors.New("the registry sent something that is not an image")
		}
		out.Size += l.Size
	}
	if out.Size > mostImage {
		return nil, fmt.Errorf("the image has %d MB, which is too much to read over the network", out.Size>>20)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var bad error
	sheets, odd, order := map[string]*sheet{}, map[string]bool{}, []string{}
	gate := make(chan struct{}, 4)
	for _, l := range m.Layers {
		order = append(order, l.Digest)
		if strings.Contains(l.MediaType, "zstd") {
			odd[l.Digest] = true
			continue
		}
		wg.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			s, err := g.layer(ctx, l)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && bad == nil {
				bad = err
			}
			sheets[l.Digest] = s
		})
	}
	var conf []byte
	wg.Go(func() {
		var err error
		if conf, err = g.small(ctx, "/blobs/"+m.Config.Digest, m.Config.Digest); err != nil {
			mu.Lock()
			bad = err
			mu.Unlock()
		}
	})
	wg.Go(func() { // a signature of cosign lies under a name made from the fingerprint
		tag := strings.Replace(out.Digest, ":", "-", 1)
		if r, err := g.get(ctx, "/manifests/"+tag+".sig"); err == nil {
			r.Body.Close()
			out.Signed = "cosign"
			if roots, err := sigstoreRoots(sigstorePEM); err == nil {
				if out.Signer, err = g.signer(ctx, out.Digest, roots); err != nil {
					out.Forged = err.Error()
				}
			}
		} else if r, err := g.get(ctx, "/referrers/"+out.Digest); err == nil {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			r.Body.Close()
			if bytes.Contains(b, []byte("sigstore")) || bytes.Contains(b, []byte("cosign")) {
				out.Signed = "cosign"
			} else if bytes.Contains(b, []byte("notary")) {
				out.Signed = "notation"
			}
		}
	})
	wg.Wait()
	if bad != nil {
		return nil, bad
	}
	out.Image = &Image{}
	out.settle(order, sheets, odd)
	out.setup(conf)
	return out, nil
}

func (g *registry) layer(ctx context.Context, l layerRef) (*sheet, error) {
	r, err := g.get(ctx, "/blobs/"+l.Digest)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	h := sha256.New()
	in := io.TeeReader(io.LimitReader(r.Body, l.Size+1), h)
	var s *sheet
	if strings.HasSuffix(l.MediaType, "tar") {
		s, err = readLayer(in)
	} else {
		var z *gzip.Reader
		if z, err = gzip.NewReader(in); err == nil {
			s, err = readLayer(io.LimitReader(z, 6<<30))
		}
	}
	if err != nil {
		return nil, fmt.Errorf("a layer of the image cannot be read: %w", err)
	}
	io.Copy(io.Discard, in)
	if "sha256:"+hex.EncodeToString(h.Sum(nil)) != l.Digest {
		return nil, errors.New("the registry sent something else than it announced")
	}
	return s, nil
}

var (
	langBase = regexp.MustCompile(`^(?:docker\.io/)?(?:library/)?(node|python|golang|ruby|php|eclipse-temurin|openjdk|rust|nginx|debian|ubuntu|alpine)$`)
	numRe    = regexp.MustCompile(`^\d+(?:\.\d+)?`)
)

// Smaller names images that do the same with less in them. static is true when the program needs no system around it.
func Smaller(name string, static bool) (out []string) {
	repo, tag, _ := strings.Cut(strings.Split(name, "@")[0], ":")
	m := langBase.FindStringSubmatch(repo)
	if m == nil {
		return nil
	}
	n := numRe.FindString(tag)
	major, _, _ := strings.Cut(n, ".")
	add := func(s string) {
		if s != name {
			out = append(out, s)
		}
	}
	switch m[1] {
	case "node":
		if major != "" {
			add("node:" + major + "-alpine")
			add("node:" + major + "-slim")
			add("gcr.io/distroless/nodejs" + major + "-debian12")
		}
	case "python":
		if n != "" {
			add("python:" + n + "-slim")
			add("python:" + n + "-alpine")
		}
	case "ruby", "php":
		if n != "" {
			add(m[1] + ":" + n + map[string]string{"ruby": "-slim", "php": "-cli-alpine"}[m[1]])
		}
	case "openjdk", "eclipse-temurin":
		if major != "" {
			add("eclipse-temurin:" + major + "-jre-alpine")
			add("gcr.io/distroless/java" + major + "-debian12")
		}
	case "nginx":
		add("nginx:stable-alpine-slim")
	case "golang", "rust", "debian", "ubuntu", "alpine":
		if static {
			add("gcr.io/distroless/static-debian12")
		} else if m[1] != "alpine" {
			add("debian:stable-slim")
		}
	}
	return
}
