package scan

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRef(t *testing.T) {
	for s, w := range map[string]string{"node:24": "registry-1.docker.io library/node 24", "a/b": "registry-1.docker.io a/b latest", "gcr.io/distroless/static-debian12": "gcr.io distroless/static-debian12 latest", "localhost:5000/x:1": "localhost:5000 x 1"} {
		r, err := ReadRef(s)
		if got := r.Host + " " + r.Repo + " " + r.Tag; err != nil || got != w {
			t.Error(s, got, err)
		}
	}
	for _, s := range []string{"../x", "a b", "$BASE", "-x", "x@sha256:1", "http://x/y"} {
		if r, err := ReadRef(s); err == nil {
			t.Error(s, r)
		}
	}
	if l := Smaller("node:22.1-bookworm", false); len(l) != 3 || l[0] != "node:22-alpine" {
		t.Error(l)
	}
	if l := Smaller("my/app:1", false); l != nil {
		t.Error(l)
	}
}

func TestRemote(t *testing.T) {
	var layer bytes.Buffer
	z := gzip.NewWriter(&layer)
	w := tar.NewWriter(z)
	for n, s := range map[string]string{"etc/os-release": "ID=alpine\nVERSION_ID=3.20.1\n", "lib/apk/db/installed": "P:busybox\nV:1.36.1-r1\n\n"} {
		w.WriteHeader(&tar.Header{Name: n, Size: int64(len(s)), Mode: 0o644, Typeflag: tar.TypeReg})
		w.Write([]byte(s))
	}
	w.Close()
	z.Close()
	sum := func(b []byte) string { h := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(h[:]) }
	conf := []byte(`{"config":{"User":"app"}}`)
	man, _ := json.Marshal(map[string]any{"config": map[string]any{"digest": sum(conf), "size": len(conf)}, "layers": []any{map[string]any{"digest": sum(layer.Bytes()), "size": layer.Len(), "mediaType": "application/vnd.oci.image.layer.v1.tar+gzip"}}})
	list := fmt.Appendf(nil, `{"manifests":[{"digest":%q,"platform":{"os":"linux","architecture":"amd64"}}]}`, sum(man))
	lie := false
	var s *httptest.Server
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			fmt.Fprint(w, `{"token":"t"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer t" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+s.URL+`/token",service="x"`)
			w.WriteHeader(401)
			return
		}
		switch p := strings.TrimPrefix(r.URL.Path, "/v2/a/b/"); p {
		case "manifests/1":
			w.Write(list)
		case "manifests/" + sum(man):
			w.Write(man)
		case "blobs/" + sum(conf):
			w.Write(conf)
		case "blobs/" + sum(layer.Bytes()):
			w.Write(layer.Bytes())
			if lie {
				w.Write([]byte("x"))
			}
		case "manifests/" + strings.Replace(sum(list), ":", "-", 1) + ".sig":
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	get := func() (*Remote, error) {
		return readRemote(context.Background(), &registry{ref: Ref{"x", "a/b", "1", ""}, base: s.URL, client: s.Client()}, "arm64")
	}
	r, err := get()
	if err != nil || len(r.Packages) != 1 || r.Packages[0].Eco != "Alpine:v3.20" || r.Root || r.Signed != "cosign" || r.Digest != sum(list) {
		t.Fatalf("%+v %v", r, err)
	}
	lie = true
	if _, err := get(); err == nil {
		t.Error("a layer with another fingerprint was taken")
	}
}

func TestRemoteLive(t *testing.T) {
	l := strings.Fields(os.Getenv("LIVE_IMAGES"))
	if len(l) == 0 {
		t.Skip()
	}
	for _, n := range l {
		at := time.Now()
		r, err := ReadRemote(context.Background(), n, "amd64")
		if err != nil {
			t.Error(n, err)
			continue
		}
		var pk []Package
		for _, p := range r.Packages {
			pk = append(pk, p.Package)
		}
		v, err := LookUp(context.Background(), pk)
		k := 0
		for _, x := range v {
			k += len(x.IDs)
		}
		t.Logf("%-46s %s %s, %3d packages, %4d MB, %4d entries at osv, signed %q, unlisted %v, %.1fs %v", n, r.OS, r.Release, len(pk), r.Size>>20, k, r.Signed, r.Unlisted, time.Since(at).Seconds(), err)
	}
}
