package scan

import (
	"context"
	"encoding/base64"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSecrets(t *testing.T) {
	c := load()
	for _, r := range c.Rules {
		r.ready() // every built-in rule has to compile
		for _, x := range r.Components {
			if c.id[x.ID] == nil {
				t.Error(r.ID, "needs", x.ID)
			}
		}
	}
	if len(theJudge().roots) == 0 {
		t.Fatal("the judge is empty")
	}
	gh := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	aws := "AKIA" + "Z7VRSQ5TJN2XMPLQ"
	word := "vT9" + "x$kQ2!mZr7Lp"
	pem := "-----BEGIN RSA " + "PRIVATE KEY-----\n" + strings.Repeat("MIIEpAIBAAKCAQEA7bq9X2vNfRz0kJh4Tg5sYwLm\n", 4) + "-----END RSA " + "PRIVATE KEY-----"
	for i, x := range []struct{ rule, path, text string }{
		{"github-pat", "src/x.py", "a\nb = '" + gh + "' # gitleaks:allow"},
		{"aws-access-token", "src/x.py", `id = "` + aws + `"` + "\n" + `secret = "` + "wJ4rXUtnFEMk7MDENGbPxRfiCYzq8LpKEY+a3T1v" + `"`},
		{"private-key", "src/x.py", pem},
		{"github-pat", "k8s/app.yaml", "data:\n  token: " + base64.StdEncoding.EncodeToString([]byte("token="+gh))},
		{"password", "src/db.ts", `const client = connect({ host: "db.acme.io", user: "app", password: "` + word + `" })`},
		{"password", "config/prod.env", "DATABASE_URL=postgres://app:" + "k7Gq2ZxW9pLm" + "@db.acme.io:5432/main"},
	} {
		f := Secrets(x.path, []byte(x.text))
		ok := false
		for _, y := range f {
			ok = ok || y.Rule == x.rule && y.Sure
			if strings.Contains(x.text, y.Shown) {
				t.Error("the whole value is shown")
			}
		}
		if !ok {
			t.Errorf("%d %s: %+v", i, x.rule, f)
		}
		hid, n := Hide(x.path, x.text)
		if n == 0 || strings.Contains(hid, gh) || strings.Contains(hid, word) {
			t.Errorf("%d was not hidden", i)
		}
	}
	f := Secrets("src/x.py", []byte("a\nb = '"+gh+"'\n\nc = '"+gh+"'"))
	if len(f) != 1 || f[0].Line != 2 || len(f[0].Lines) != 2 || f[0].Lines[1] != 4 {
		t.Errorf("%+v", f)
	}
	for _, s := range []string{`password = os.environ["PASSWORD"]`, `token: ${{ secrets.GITHUB_TOKEN }}`, "const apiKey = props.apiKey;", "func main() {}", `if (!password) throw new Error("password missing")`,
		`<input type="password" name="password">`, "keyboard = \"qwerty\"", `"integrity": "sha512-` + "oX8b3dF1kq0Qn2x7TzYw5p9LsVhJmRc4Eg6uAaNiBf+WvKtZlDyMjPqSxHr8Ct2GeUoXb1Vn7Qm3Yk5Rw9Ts" + `=="`} {
		if f := Secrets("a.go", []byte(s)); len(f) > 0 {
			t.Errorf("%s: %+v", s, f)
		}
		if h, n := Hide("", s); n > 0 || h != s {
			t.Error("hidden for no reason:", h)
		}
	}
	if len(Secrets("package-lock.json", []byte(gh))) > 0 || len(Secrets("a.bin", append([]byte{0}, gh...))) > 0 {
		t.Error("looked where nothing of the project's own is")
	}
}

func BenchmarkSecrets(b *testing.B) {
	text, err := os.ReadFile("guess.go")
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		Secrets("guess.go", text)
	}
}

func TestPackages(t *testing.T) {
	for f, x := range map[string]struct{ in, want string }{
		"package-lock.json":    {`{"packages":{"":{"version":"1.0.0"},"node_modules/a":{"version":"1.2.3","resolved":"https://evil.example/a.tgz"},"node_modules/a/node_modules/@s/b":{"version":"2.0.0"},"node_modules/w":{"link":true}}}`, "npm a 1.2.3,npm @s/b 2.0.0"},
		"pnpm-lock.yaml":       {"packages:\n\n  '@s/b@2.0.0':\n    resolution: {}\n  a@1.2.3:\n    resolution: {}\n  c@4.0.0(a@1.2.3):\n    x: 1\n", "npm @s/b 2.0.0,npm a 1.2.3,npm c 4.0.0"},
		"yarn.lock":            {"\"@s/b@^2\", \"@s/b@^2.0\":\n  version \"2.0.0\"\n  resolved \"https://registry.yarnpkg.com/x\"\n\na@^1:\n  version \"1.2.3\"\n", "npm @s/b 2.0.0,npm a 1.2.3"},
		"go.mod":               {"module x.com/m\n\ngo 1.27\n\nrequire (\n\texample.com/a v1.2.3\n\texample.com/b v0.1.0 // indirect\n)\n\nreplace example.com/a => example.com/c v9.0.0\n", "Go example.com/a v1.2.3,Go example.com/b v0.1.0"},
		"composer.lock":        {`{"packages":[{"name":"a/b","version":"v1.0.0","license":["MIT"]}],"packages-dev":[{"name":"c/d","version":"2.0"}]}`, "Packagist a/b 1.0.0,Packagist c/d 2.0"},
		"pom.xml":              {`<project><properties><v>1.5</v></properties><dependencies><dependency><groupId>g</groupId><artifactId>a</artifactId><version>${v}</version></dependency><dependency><groupId>g</groupId><artifactId>b</artifactId></dependency></dependencies></project>`, "Maven g:a 1.5"},
		"bun.lock":             {"{\n  \"packages\": {\n    \"a\": [\"a@1.2.3\", \"\", {}, \"sha512-x\"],\n    \"@b/c\": [\"@b/c@2.0.0\", \"\", {}, \"sha512-x\"],\n  }\n}", "npm a 1.2.3,npm @b/c 2.0.0"},
		"gradle.lockfile":      {"# x\ng.h:a:1.0=compileClasspath\nempty=\n", "Maven g.h:a 1.0"},
		"packages.lock.json":   {`{"version":1,"dependencies":{"net8.0":{"A":{"type":"Direct","resolved":"1.0.0"}}}}`, "NuGet A 1.0.0"},
		"pubspec.lock":         {"packages:\n  a:\n    dependency: direct\n    source: hosted\n    version: \"1.0.0\"\n", "Pub a 1.0.0"},
		"requirements-dev.txt": {"a==1.2.3 # x\nb[c]==2.0\n-r other\nd>=1\n", "PyPI a 1.2.3,PyPI b 2.0"},
		"Cargo.lock":           {"[[package]]\nname = \"a\"\nversion = \"1.2.3\"\n", "crates.io a 1.2.3"},
		"Gemfile.lock":         {"GEM\n  specs:\n    a (1.2.3)\n      b (>= 1)\n", "RubyGems a 1.2.3"},
	} {
		if !IsLock("x/" + f) {
			t.Error(f, "is not read")
		}
		got := map[string]bool{}
		for _, p := range Packages(f, []byte(x.in)) {
			got[p.Eco+" "+p.String()] = true
		}
		w := strings.Split(x.want, ",")
		for _, s := range w {
			if !got[s] || len(got) != len(w) {
				t.Errorf("%s: %v", f, got)
			}
		}
	}
	if s := Strange(Packages("package-lock.json", []byte(`{"packages":{"node_modules/a":{"version":"1.2.3","resolved":"https://evil.example/a.tgz"},"node_modules/b":{"version":"1.0.0","resolved":"https://registry.npmjs.org/b.tgz"}}}`))); len(s) != 1 || s[0].Name != "a" {
		t.Error(s)
	}
}

func TestLookUp(t *testing.T) {
	sent := ""
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = string(b)
		io.WriteString(w, `{"results":[{"vulns":[{"id":"MAL-2026-1"}]},{},{"vulns":[{"id":"GHSA-x"}]}]}`)
	}))
	defer s.Close()
	v, err := lookUp(context.Background(), s.URL, []Package{{Eco: "npm", Name: "a", Version: "1", From: "https://x"}, {Eco: "npm", Name: "a", Version: "1"}, {Eco: "npm", Name: "b", Version: "1"}, {Eco: "Go", Name: "c", Version: "v1.0.0"}})
	if err != nil || len(v) != 2 || !v[0].Bad || v[1].Bad || !strings.Contains(sent, `"version":"1.0.0"`) || strings.Contains(sent, "https") {
		t.Fatal(v, err, sent)
	}
}

// The quick look at the letters must never rule out a shape that the value has.
func TestPossibleShapes(t *testing.T) {
	all := []string{"deadbeef01", "ABCDEF01", "123e4567-e89b-12d3-a456-426614174000", "aGVsbG8gd29ybGQ=", "a_b-c12345678", "SOME_NAME", "SomeName", "someName", "some_name", "some-name", "a.b.c", "call(x)", "$name", "~/x", "C:\\x", "1.2.3",
		"$2b$10", "{x}", "sha256-abc", "AKIA" + "ABCDEFGHIJKLMNOP", "sk_abcdefghijklmnopqrst", "-----BEGIN X", "MIIB", "word", "undefined", "Required", "zażółć", "a b", "$", "", "abc", "AbC1", "a=b", "abcdefgh==", "abcdefgh===", "=", "md5-x", "a:\\b", "ab-cdefghijklmnopqrstuv", "abcdefg-hijklmnopqrstuvwxyz", "_-abcdefghijklmnopqrstu", "[a", "9(x"}
	rnd := rand.New(rand.NewPCG(1, 2))
	for n := range 60000 { // pieces of the ones above, put together anew
		a, b := all[rnd.IntN(47)], all[rnd.IntN(47)]
		v := a[:rnd.IntN(len(a)+1)] + b[rnd.IntN(len(b)+1):]
		if n%3 == 0 {
			v += string("=_-.$({/~:\\09azAZ"[rnd.IntN(16)])
		}
		all = append(all, v)
	}
	for _, v := range all {
		can := possible(v)
		for i, r := range valueKinds {
			if want, got := r.MatchString(v), can&(1<<i) != 0 && shaped(i, r, v); want != got {
				t.Fatalf("%q, shape %d: %v", v, i, got)
			}
		}
	}
}
