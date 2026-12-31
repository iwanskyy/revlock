package flaws

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func has(l []Flaw, kind string, line int) bool {
	for _, f := range l {
		if f.Kind == kind && (line == 0 || f.Line == line) {
			return true
		}
	}
	return false
}

func TestSettings(t *testing.T) {
	for _, c := range []struct {
		name, path, text, bad string // bad: kind:line, separated by spaces. Empty means nothing above a note.
	}{
		{"cfn door", "stack.yaml", "AWSTemplateFormatVersion: '2010-09-09'\nResources:\n  G:\n    Type: AWS::EC2::SecurityGroup\n    Properties:\n      SecurityGroupIngress:\n        - IpProtocol: tcp\n          FromPort: 22\n          ToPort: 22\n          CidrIp: 0.0.0.0/0\n      SecurityGroupEgress:\n        - IpProtocol: -1\n          CidrIp: 0.0.0.0/0", "openport:10"},
		{"cfn everything", "stack.yaml", "Resources:\n  G:\n    Type: AWS::EC2::SecurityGroup\n    Properties:\n      SecurityGroupIngress:\n        - IpProtocol: -1\n          CidrIp: 0.0.0.0/0\n      SecurityGroupEgress:\n        - IpProtocol: -1\n          CidrIp: 0.0.0.0/0", "openport:7"},
		{"cfn web", "stack.yaml", "Resources:\n  G:\n    Type: AWS::EC2::SecurityGroup\n    Properties:\n      SecurityGroupIngress:\n        - FromPort: 443\n          ToPort: 443\n          CidrIp: 0.0.0.0/0", ""},
		{"cfn json", "cdk.json", "{\n \"Resources\": {\n  \"B\": {\n   \"Type\": \"AWS::S3::Bucket\",\n   \"Properties\": {\n    \"AccessControl\": \"PublicRead\"\n   }\n  },\n  \"D\": {\n   \"Type\": \"AWS::RDS::DBInstance\",\n   \"Properties\": {\n    \"PubliclyAccessible\": true,\n    \"StorageEncrypted\": false\n   }\n  }\n }\n}", "publicstore:6 publicdb:12 plaindisk:13"},
		{"sam open url", "template.yaml", "Transform: AWS::Serverless-2016-10-31\nResources:\n  F:\n    Type: AWS::Serverless::Function\n    Properties:\n      FunctionUrlConfig:\n        AuthType: NONE\n      Policies:\n        - Statement:\n            - Effect: Allow\n              Action: '*'\n              Resource: '*'", "nologin:7 anyright:11"},
		{"bicep", "main.bicep", "resource s 'Microsoft.Storage/storageAccounts@2023-01-01' = {\n  properties: {\n    allowBlobPublicAccess: true\n    minimumTlsVersion: 'TLS1_0'\n    supportsHttpsTrafficOnly: false\n  }\n}", "publicstore:3 oldtls:4 plainwire:5"},
		{"arm ssh", "azuredeploy.json", "{\n \"$schema\": \"https://schema.management.azure.com/schemas/2019-04-01/deploymentTemplate.json#\",\n \"resources\": [\n  {\n   \"properties\": {\n    \"direction\": \"Inbound\",\n    \"access\": \"Allow\",\n    \"sourceAddressPrefix\": \"*\",\n    \"destinationPortRange\": \"22\"\n   }\n  }\n ]\n}", "openport:8"},
		{"plain json", "data.json", "{\n \"encrypted\": false,\n \"principal\": \"*\"\n}", ""},
		{"root", "Dockerfile", "FROM node:24-slim\nCOPY . .\nCMD [\"node\",\"a.js\"]", "root:1"},
		{"own user", "Dockerfile", "FROM node:24-slim\nCOPY . .\nUSER node\nCMD [\"node\",\"a.js\"]", ""},
		{"back to root", "Dockerfile", "FROM node:24-slim\nUSER node\nUSER root\nCMD a", "root:1"},
		{"user of the last stage counts", "Dockerfile", "FROM golang:1.27 AS b\nRUN go build\nFROM gcr.io/distroless/static:nonroot\nCOPY --from=b /a /a", ""},
		{"baked", "Dockerfile", "FROM alpine:3.22\nENV API_KEY=abc123def456\nUSER a", "baked:2"},
		{"baked from outside", "Dockerfile", "FROM alpine:3.22\nARG API_KEY\nENV API_KEY=$API_KEY\nUSER a", ""},
		{"ended", "Dockerfile", "FROM node:16-alpine\nUSER node", "ended:1"},
		{"ended debian", "Dockerfile", "FROM python:3.13-buster\nUSER a", "ended:1"},
		{"compose", "docker-compose.yml", "services:\n  db:\n    image: postgres:17\n    privileged: true\n    ports:\n      - \"5432:5432\"\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock", "privileged:4 exposed:6 escape:8"},
		{"compose kept inside", "docker-compose.yml", "services:\n  db:\n    image: postgres:17\n    ports:\n      - \"127.0.0.1:5432:5432\"", ""},
		{"kube", "k8s/a.yaml", "apiVersion: v1\nkind: Pod\nspec:\n  hostNetwork: true\n  containers:\n  - securityContext:\n      privileged: true", "escape:4 privileged:7"},
		{"ssh for everybody", "a.tf", "resource \"aws_security_group\" \"a\" {\n  ingress {\n    from_port = 22\n    to_port = 22\n    cidr_blocks = [\"0.0.0.0/0\"]\n  }\n}", "openport:5"},
		{"web for everybody", "a.tf", "resource \"aws_security_group\" \"a\" {\n  ingress {\n    from_port = 443\n    to_port = 443\n    cidr_blocks = [\"0.0.0.0/0\"]\n  }\n  egress {\n    from_port = 0\n    to_port = 0\n    cidr_blocks = [\"0.0.0.0/0\"]\n  }\n}", ""},
		{"bucket", "a.tf", "resource \"aws_s3_bucket_acl\" \"a\" {\n  acl = \"public-read\"\n}", "publicstore:2"},
		{"all rights", "a.tf", "resource \"aws_iam_policy\" \"a\" {\n  policy = jsonencode({\n    Statement = [{\n      Action = \"*\"\n      Resource = \"*\"\n    }]\n  })\n}", "anyright:4"},
		{"supabase", "supabase/migrations/1.sql", "create table public.notes (id int);\ncreate table todo (id int);\nalter table todo enable row level security;\ncreate policy a on todo for all using (true);", "norls:1 openpolicy:4"},
		{"supabase done right", "supabase/migrations/1.sql", "create table notes (id int);\nalter table public.notes enable row level security;\ncreate policy a on notes using (auth.uid() = owner);", ""},
		{"other database", "db/1.sql", "create table notes (id int);", ""},
		{"firebase", "firestore.rules", "match /a/{b} {\n  allow read, write: if true;\n}", "openpolicy:2"},
		{"firebase owner", "firestore.rules", "match /a/{b} {\n  allow write: if request.auth.uid == b;\n}", ""},
		{"nginx", "nginx.conf", "server {\n  autoindex on;\n  ssl_protocols TLSv1 TLSv1.2;\n  location /a {\n    alias /srv/a/;\n  }\n}", "listing:2 oldtls:3 alias:4"},
		{"robot", ".github/workflows/a.yml", "permissions: write-all\njobs:\n  a:\n    steps:\n      - uses: someone/thing@main", "robotall:1 unpinned:5"},
	} {
		var got []string
		l := Settings([]File{{c.path, []byte(c.text)}})
		for _, f := range l {
			if f.Level != "note" {
				got = append(got, f.Kind)
			}
			if f.Name == "" || f.Fix == "" || f.CWE == 0 || f.Text == "" {
				t.Errorf("%s: not explained: %+v", c.name, f)
			}
		}
		want := strings.Fields(c.bad)
		if len(got) != len(want) {
			t.Errorf("%s: got %v, want %v", c.name, got, want)
		}
		for _, w := range want {
			k, n, _ := strings.Cut(w, ":")
			if at, _ := strconv.Atoi(n); !has(l, k, at) {
				t.Errorf("%s: %s is missing in %v", c.name, w, got)
			}
		}
	}
}

func TestFind(t *testing.T) {
	for _, c := range []struct{ name, path, text, bad string }{
		{"js sql", "a.js", "app.get('/a', (req, res) => {\n  db.query('select * from a where b = ' + req.query.b)\n})", "sql"},
		{"js sql with values", "a.js", "app.get('/a', (req, res) => {\n  db.query('select * from a where b = ?', [req.query.b])\n})", ""},
		{"js command", "a.js", "const { exec } = require('child_process')\napp.get('/a', (req, res) => {\n  exec('ls ' + req.query.b)\n})", "cmd"},
		{"python path", "a.py", "from flask import request\n@app.route('/a')\ndef a():\n    return open('/srv/' + request.args.get('n')).read()", "path"},
		{"python number", "a.py", "from flask import request\n@app.route('/a')\ndef a():\n    n = int(request.args.get('n'))\n    return db.execute('select ' + str(n))", ""},
		{"php page", "a.php", "<?php\necho 'Hi ' . $_GET['n'];", "xss"},
		{"php escaped", "a.php", "<?php\necho 'Hi ' . htmlspecialchars($_GET['n']);", ""},
		{"php objects", "a.php", "<?php\nunserialize($_COOKIE['a']);", "object"},
		{"php no objects allowed", "a.php", "<?php\nunserialize($_COOKIE['a'], ['allowed_classes' => false]);", ""},
		{"php numbers of a list", "a.php", "<?php\n$l = array_map('intval', $_GET['l']);\nmysqli_query($c, 'select ' . implode(',', $l));", ""},
		{"go command", "a.go", "package a\n\nfunc a(w http.ResponseWriter, r *http.Request) {\n\texec.Command(\"sh\", \"-c\", \"ls \"+r.URL.Query().Get(\"a\")).Run()\n}", "cmd"},
		{"go redirect with a default", "a.go", "package a\n\nfunc a(w http.ResponseWriter, r *http.Request) {\n\tn := r.URL.Query().Get(\"n\")\n\tif n == \"\" {\n\t\tn = \"/\"\n\t}\n\thttp.Redirect(w, r, n, 302)\n}", "redirect"},
		{"go redirect inside the site", "a.go", "package a\n\nfunc a(w http.ResponseWriter, r *http.Request) {\n\thttp.Redirect(w, r, \"/a?n=\"+r.URL.Query().Get(\"n\"), 302)\n}", ""},
		{"sqlx", "a.go", "package a\n\nfunc a(w http.ResponseWriter, r *http.Request) {\n\tdb.QueryxContext(ctx, \"SELECT a FROM b WHERE c = '\"+r.URL.Query().Get(\"n\")+\"'\")\n}", "sql"},
		{"go page", "a.go", "package a\n\nfunc a(w http.ResponseWriter, r *http.Request) {\n\tfmt.Fprintf(w, \"<b>%s</b>\", r.FormValue(\"n\"))\n}", "xss"},
		{"vue", "a.vue", "<script setup>\nconst n = computed(() => new URLSearchParams(window.location.search).get(\"n\"))\n</script>\n<template><p v-html=\"n\" /></template>", "xss"},
		{"vue with a fixed text", "a.vue", "<script setup>\nconst n = computed(() => \"<b>a</b>\")\n</script>\n<template><p v-html=\"n\" /></template>", ""},
		{"prototype", "a.js", "const p = new URLSearchParams(location.search)\nconst o = { a: {}, b: {} }\nconst k = p.get(\"k\") || \"a\"\nconst s = o[k] || (o[k] = {})\ns[p.get(\"n\")] = p.get(\"v\")", "proto"},
		{"a list of words", "a.js", "const p = new URLSearchParams(location.search)\nconst o = { a: {}, b: {} }\no.a[p.get(\"k\")] = p.get(\"v\")", ""},
		{"merge", "a.js", "app.post(\"/a\", (req, res) => {\n  merge(settings, JSON.parse(req.body.m))\n})\nfunction merge(a, b) {\n  for (const k in b) {\n    if (b[k] instanceof Object) a[k] = merge(a[k], b[k])\n    else a[k] = b[k]\n  }\n  return a\n}", "proto"},
		{"nest", "a.ts", "@Controller(\"a\")\nexport class A {\n  @Get(\"b\")\n  b(@Query(\"f\") f = \"csv\") {\n    spawn(\"sh\", [\"-c\", `echo ${f}`])\n  }\n}", "cmd"},
		{"nest number", "a.ts", "@Controller(\"a\")\nexport class A {\n  @Get(\"b\")\n  b(@Query(\"f\", ParseIntPipe) f: number) {\n    spawn(\"sh\", [\"-c\", `echo ${f}`])\n  }\n}", ""},
		{"no shell", "a.js", "app.get(\"/a\", (req, res) => {\n  spawn(\"git\", [\"show\", req.query.n])\n})", ""},
		{"nuxt", "a.js", "export default defineEventHandler(async (event) => {\n  const q = getQuery(event)\n  return await fetch(String(q.url))\n})", "ssrf"},
		{"slow pattern", "a.js", "app.get(\"/a\", (req, res) => {\n  res.json(new RegExp(\"^([a-z0-9]+)+@\").test(req.query.n))\n})", "redos"},
		{"quick pattern", "a.js", "app.get(\"/a\", (req, res) => {\n  res.json(/^[a-z0-9]+(-[a-z]+)*@/.test(req.query.n))\n})", ""},
		{"answer of an AI", "a.js", "app.get(\"/a\", async (req, res) => {\n  const a = await openai.chat.completions.create({ model: \"x\" })\n  db.query(\"SELECT a FROM b WHERE c = '\" + a.choices[0].message.content + \"'\")\n})", "sql"},
		{"from the database into a page", "a.js", "app.get(\"/a\", async (req, res) => {\n  const u = await db.get(\"SELECT 1\")\n  res.send(`<b>${u.name}</b>`)\n})", "xss"},
		{"from the database as data", "a.js", "app.get(\"/a\", async (req, res) => {\n  const u = await db.get(\"SELECT 1\")\n  res.json(u)\n  res.send(u)\n})", ""},
		{"all fields", "a.py", "from flask import request\nclass U(db.Model):\n    pass\n@app.route(\"/a\")\ndef a():\n    U(**request.get_json())", "mass"},
		{"message of a window", "a.js", "window.addEventListener(\"message\", (e) => { document.body.innerHTML = e.data })", "xss"},
		{"message of a known window", "a.js", "window.addEventListener(\"message\", (e) => { if (e.origin !== \"https://a.b\") return; document.body.innerHTML = e.data })", ""},
		{"a test is not looked at", "a_test.go", "package a\n\nfunc a(w http.ResponseWriter, r *http.Request) {\n\texec.Command(\"sh\", \"-c\", \"ls \"+r.URL.Query().Get(\"a\")).Run()\n}", ""},
	} {
		var got []string
		for _, f := range Find([]File{{c.path, []byte(c.text)}}) {
			if f.Level != "note" {
				got = append(got, f.Kind)
			}
		}
		if c.bad == "" && len(got) > 0 || c.bad != "" && !strings.Contains(" "+strings.Join(got, " ")+" ", " "+c.bad+" ") {
			t.Errorf("%s: got %v, want %q", c.name, got, c.bad)
		}
	}
}

// A value travels through a function of another file.
func TestFindAcross(t *testing.T) {
	l := Find([]File{
		{"db.js", []byte("function load(n) {\n  return db.query('select * from a where n = ' + n)\n}\nmodule.exports = { load }")},
		{"web.js", []byte("const { load } = require('./db')\napp.get('/a', (req, res) => {\n  load(req.query.n)\n})")},
	})
	for _, f := range l {
		if f.Kind == "sql" && f.Path == "db.js" && f.Line == 2 && f.From != nil && f.From.Path == "web.js" {
			return
		}
	}
	t.Errorf("not followed: %+v", l)
}

// The same with "exports.x = ..." and with a method that is called on its class.
func TestFindAcrossNames(t *testing.T) {
	for _, l := range [][]File{
		{{"dns.js", []byte("const { exec } = require('child_process')\nexports.look = (n) => {\n  exec('host ' + n)\n}")},
			{"web.js", []byte("const dns = require('./dns')\napp.get('/a', (req, res) => {\n  dns.look(req.query.n)\n})")}},
		{{"front.py", []byte("import subprocess\nclass Front():\n    def look(url):\n        return subprocess.check_output('git ls-remote ' + url, shell=True)")},
			{"views.py", []byte("from .front import Front\nfrom django.views import View\nclass A(View):\n    def post(self, request):\n        return Front.look(request.POST.get('u'))")}},
	} {
		ok := false
		for _, f := range Find(l) {
			ok = ok || f.Kind == "cmd" && f.Path == l[0].Path && f.From != nil && f.From.Path == l[1].Path
		}
		if !ok {
			t.Errorf("%s: not followed", l[0].Path)
		}
	}
}

func TestTrySettings(t *testing.T) {
	d := os.Getenv("TRY_SETTINGS")
	if d == "" {
		t.Skip()
	}
	for _, root := range strings.Split(d, ",") {
		var l []File
		filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
			if rel, _ := filepath.Rel(root, p); err == nil && e.Type().IsRegular() && IsSetting(rel) {
				b, _ := os.ReadFile(p)
				l = append(l, File{rel, b})
			}
			return nil
		})
		n := map[string]int{}
		for _, f := range Settings(l) {
			n[f.Level]++
			if f.Level != "note" {
				t.Log(filepath.Base(root), f.Level, f.Kind, f.Path, f.Line, f.Text)
			}
		}
		t.Log("==", filepath.Base(root), len(l), n)
	}
}
