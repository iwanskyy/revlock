package scan

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func pack(files ...string) []byte {
	var b bytes.Buffer
	t := tar.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		t.WriteHeader(&tar.Header{Name: files[i], Mode: 0o644, Size: int64(len(files[i+1])), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR})
		io.WriteString(t, files[i+1])
	}
	t.Close()
	return b.Bytes()
}

func TestReadImage(t *testing.T) {
	key := "AKIA" + "Z7QK4XW2NP5RT6VJ"
	var z bytes.Buffer
	g := gzip.NewWriter(&z)
	g.Write(pack("etc/os-release", "ID=alpine\nVERSION_ID=3.18.2\n", "lib/apk/db/installed", "P:libssl3\nV:3.1.0-r0\no:openssl\nL:Apache-2.0\n\nP:musl\nV:1.2.4-r0\no:musl\n",
		"app/node_modules/left/package.json", `{"name":"left","version":"1.0.0"}`, "app/node_modules/@a/b/package.json", `{"name":"@a/b","version":"2.0.0"}`, "app/node_modules/left/lib/package.json", `{"name":"no","version":"1.0.0"}`,
		"app/lib/flask-1.0.dist-info/METADATA", "Metadata-Version: 2.1\nName: Flask\nVersion: 1.0\n\nName: other\n", "app/.git/HEAD", "ref: refs/heads/main\n", "app/config.js", "const id = '"+key+"'\n"))
	g.Close()
	top := pack("app/.wh.config.js", "", "app/node_modules/.wh.left", "")
	im, err := ReadImage(bytes.NewReader(pack("blobs/sha256/2", string(top), "blobs/sha256/1", z.String(), "blobs/sha256/c", `{"config":{"Env":["PATH=/bin","AWS_ACCESS_KEY_ID=`+key+`"]},"history":[]}`,
		"manifest.json", `[{"Config":"blobs/sha256/c","Layers":["blobs/sha256/1","blobs/sha256/2"]}]`)))
	if err != nil {
		t.Fatal(err)
	}
	var l []string
	for _, p := range im.Packages {
		l = append(l, p.Eco+" "+p.String())
	}
	slices.Sort(l)
	if got := strings.Join(l, ", "); got != "Alpine:v3.18 musl 1.2.4-r0, Alpine:v3.18 openssl 3.1.0-r0, PyPI Flask 1.0, npm @a/b 2.0.0" {
		t.Error(got)
	}
	if im.OS != "alpine" || im.Release != "3.18" || !im.Root || len(im.History) != 1 || im.History[0] != "app/.git" {
		t.Errorf("%+v", im)
	}
	if len(im.Secrets) != 2 || !im.Secrets[0].Gone || im.Secrets[1].Gone || strings.Contains(im.Secrets[0].Shown, key) {
		t.Errorf("%+v", im.Secrets)
	}
	if _, err := ReadImage(bytes.NewReader(pack("a", "b"))); err == nil {
		t.Error("anything passes as an image")
	}
}

func TestBefore(t *testing.T) {
	for _, c := range [][2]string{{"3.0.9-1", "3.0.11-1~deb12u2"}, {"3.0.11-1~deb12u2", "3.0.11-1"}, {"1.1.1s-r0", "1.1.1t-r1"}, {"2.36-9+deb12u1", "2.36-9+deb12u3"}, {"9.9", "1:1.0"}, {"1.2.4-r0", "1.2.4-r1"}, {"3.0.2-0ubuntu1.1", "3.0.2-0ubuntu1.10"}} {
		if !before(c[0], c[1]) || before(c[1], c[0]) || before(c[0], c[0]) {
			t.Error(c)
		}
	}
	a := Advice{Ranges: []Range{{"openssl", "0", "3.0.12-1", "Debian:13"}, {"openssl", "0", "3.0.11-1~deb12u2", "Debian:12"}}}
	if f := a.Fix(Package{Eco: "Debian:12", Name: "openssl", Version: "3.0.9-1"}); f != "3.0.11-1~deb12u2" {
		t.Error(f)
	}
}

// TestImageLive reads a real image. It runs only when IMAGE names one that is on this computer.
func TestImageLive(t *testing.T) {
	n := os.Getenv("IMAGE")
	if n == "" {
		t.Skip("IMAGE is not set")
	}
	at := time.Now()
	c := exec.Command("docker", "image", "save", n)
	r, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	im, err := ReadImage(r)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	own := map[string]int{}
	for _, p := range im.Packages {
		own[p.Eco]++
		if !p.Base {
			own["own "+p.Eco]++
		}
	}
	t.Log(time.Since(at), im.OS, im.Release, im.Files, "files", own, "root", im.Root, "git", im.History, "unread", im.Unread)
	for _, s := range im.Secrets {
		t.Log(s.Path, s.Line, s.About, s.Sure, s.Maybe, s.Gone)
	}
}
