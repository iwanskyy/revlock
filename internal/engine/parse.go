package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strings"
)

// Parsing is local and deterministic. Go files go through the real parser; other languages are read
// line by line for the few forms that matter here: what a file declares and what it refers to.

type Symbol struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Line int    `json:"line"`
}

type Remark struct {
	Tag  string `json:"tag"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

type parsed struct {
	lines   int
	symbols []Symbol
	imports []string          // as written in the source
	alias   map[string]string // Go: package name used in the file -> import path
	refs    map[string]bool   // Go: "pkg.Name" and "Name"; type languages: capitalised words
	remarks []Remark
	fields  map[string]bool // Go: struct field names, which look like method names from outside
	words   []wordCount     // everything written in the file, as numbers
	parts   [][]wordCount   // the same for each declaration
}

var langs = map[string]string{
	".go": "go", ".ts": "js", ".tsx": "js", ".js": "js", ".jsx": "js", ".mjs": "js", ".cjs": "js", ".mts": "js", ".vue": "js", ".svelte": "js", ".astro": "js",
	".py": "py", ".rs": "rs", ".c": "c", ".h": "c", ".cc": "c", ".cpp": "c", ".hpp": "c", ".m": "c", ".mm": "c",
	".java": "types", ".kt": "types", ".swift": "types", ".cs": "types", ".php": "types", ".rb": "types", ".dart": "types", ".scala": "types",
	".ex": "other", ".exs": "other", ".erl": "other", ".lua": "other", ".zig": "other", ".jl": "other", ".hs": "other", ".clj": "other", ".cljs": "other", ".groovy": "types", ".r": "other", ".pl": "other", ".pm": "other",
	".sol": "other", ".proto": "other", ".graphql": "other", ".gql": "other", ".tf": "other", ".fs": "types", ".ps1": "other", ".nim": "other", ".ml": "other", ".cr": "types", ".vb": "types", ".prisma": "other", ".move": "other", ".gd": "other",
	".html": "web", ".css": "web", ".scss": "web", ".md": "doc", ".mdx": "doc", ".sql": "sql", ".sh": "text", ".toml": "text", ".yaml": "text", ".yml": "text",
}

var (
	remarkRe = regexp.MustCompile(`(?://|#|--|/?\*|<!--)\s*(WHY|NOTE|DECISION|HACK|TODO|FIXME)\b[:(]?\s*(.{3,200})`)
	jsImport = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(?\s*|\brequire\s*\(\s*)["']([^"'\n]+)["']`)
	jsDecl   = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(?:async\s+)?(function|class|const|let|interface|type|enum)\b\*?\s+([A-Za-z_$][\w$]*)`)
	pyFrom   = regexp.MustCompile(`^\s*from\s+([.\w]+)\s+import\s+(.+)`)
	pyImport = regexp.MustCompile(`^\s*import\s+([\w., ]+)`)
	pyDecl   = regexp.MustCompile(`^(?:async\s+)?(def|class)\s+(\w+)`)
	rsUse    = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:mod\s+(\w+)\s*;|use\s+(crate|super|self)::([\w:]+))`)
	rsDecl   = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(fn|struct|enum|trait|type|const|static)\s+(\w+)`)
	cInclude = regexp.MustCompile(`^\s*#\s*(?:include|import)\s+"([^"]+)"`)
	cDecl    = regexp.MustCompile(`^(?:typedef\s+)?(struct|class|enum|@interface|@implementation)\s+(\w+)`)
	tDecl    = regexp.MustCompile(`^\s*(?:(?:public|private|internal|protected|open|final|abstract|sealed|data|static|partial|indirect|@\w+)\s+)*(class|struct|enum|interface|protocol|trait|object|actor|record|module|mixin)\s+([A-Z]\w*)`)
	tFunc    = regexp.MustCompile(`^\s*(?:(?:public|private|internal|protected|open|final|static|override|suspend|async)\s+)*(func|fun|function|def)\s+(\w+)`)
	word     = regexp.MustCompile(`\b[A-Z]\w{3,}\b`)
	webRef   = regexp.MustCompile(`(?:\b(?:src|href)\s*=\s*|@import\s+(?:url\()?|\burl\()["']?([^"')\s>]+)`)
	docLink  = regexp.MustCompile("\\]\\(([^)#\\s]+)|`([\\w./-]+\\.\\w{1,5})`")
	oDecl    = regexp.MustCompile(`^\s*(?:(?:pub|export|local|private|public|async|abstract|inline|noinline|const)\s+)*\(?(defmodule|defprotocol|defp?|defmacro|defn-?|deftype|defrecord|function|func|fun|fn|proc|sub|contract|library|interface|message|service|enum|type|input|union|scalar|struct|module|resource|variable|output|data|model|class|class_name|let|package)\s+"?([A-Za-z_][\w.!?-]*)"?(?:\s+"([\w-]+)")?`)
	oImport  = regexp.MustCompile(`^\s*(?:import|require|include|source|using|dofile|loadfile|use)\b[^"'\n]*["']([^"'\n]+)["']|@import\("([^"]+)"\)|\brequire\s*\(?\s*["']([^"'\n]+)["']|\b(?:preload|load)\("res://([^"]+)"\)`)
	wiki     = regexp.MustCompile(`\[\[([^\]\[|#\n]{1,120})(?:[|#][^\]\n]*)?\]\]`)
	sqlDecl  = regexp.MustCompile(`(?i)^\s*create\s+(?:or\s+replace\s+)?(table|view|function)\s+(?:if\s+not\s+exists\s+)?["\x60]?([\w.]+)`)
)

func parseFile(name string, src []byte) *parsed {
	p := parseText(name, src)
	p.parts = partWords(string(src), p.symbols)
	return p
}

func parseText(name string, src []byte) *parsed {
	lang := langs[strings.ToLower(path.Ext(name))]
	p := &parsed{lines: strings.Count(string(src), "\n"), words: countWords(string(src))}
	if n := len(src); n > 0 && src[n-1] != '\n' {
		p.lines++
	}
	if lang == "go" && p.parseGo(src) {
		return p
	}
	if lang == "types" {
		p.refs = map[string]bool{}
	}
	add := func(kind, name string, line int) {
		if len(p.symbols) < 400 {
			p.symbols = append(p.symbols, Symbol{name, kind, line})
		}
	}
	for i, l := range strings.Split(string(src), "\n") {
		if len(l) > 2000 {
			continue
		}
		n := i + 1
		if lang != "doc" && lang != "web" {
			p.remark(l, n)
		}
		switch lang {
		case "js":
			for _, m := range jsImport.FindAllStringSubmatch(l, -1) {
				p.imports = append(p.imports, m[1])
			}
			if m := jsDecl.FindStringSubmatch(l); m != nil {
				add(m[1], m[2], n)
			}
		case "py":
			if m := pyFrom.FindStringSubmatch(l); m != nil {
				p.imports = append(p.imports, m[1])
				for _, x := range strings.Split(strings.Trim(m[2], "()"), ",") {
					if f := strings.Fields(x); len(f) > 0 {
						p.imports = append(p.imports, strings.TrimSuffix(m[1], ".")+"."+f[0])
					}
				}
			} else if m := pyImport.FindStringSubmatch(l); m != nil {
				for _, x := range strings.Split(m[1], ",") {
					if f := strings.Fields(x); len(f) > 0 {
						p.imports = append(p.imports, f[0])
					}
				}
			}
			if m := pyDecl.FindStringSubmatch(l); m != nil {
				add(m[1], m[2], n)
			}
		case "rs":
			if m := rsUse.FindStringSubmatch(l); m != nil {
				if m[1] != "" {
					p.imports = append(p.imports, "mod::"+m[1])
				} else {
					p.imports = append(p.imports, m[2]+"::"+m[3])
				}
			}
			if m := rsDecl.FindStringSubmatch(l); m != nil {
				add(m[1], m[2], n)
			}
		case "c":
			if m := cInclude.FindStringSubmatch(l); m != nil {
				p.imports = append(p.imports, m[1])
			}
			if m := cDecl.FindStringSubmatch(l); m != nil {
				add(strings.TrimPrefix(m[1], "@"), m[2], n)
			}
		case "types":
			if m := tDecl.FindStringSubmatch(l); m != nil {
				add(m[1], m[2], n)
			} else if m := tFunc.FindStringSubmatch(l); m != nil {
				add(m[1], m[2], n)
			}
			if t := strings.TrimSpace(l); !strings.HasPrefix(t, "//") && !strings.HasPrefix(t, "*") && !strings.HasPrefix(t, "#") {
				for _, w := range word.FindAllString(l, -1) {
					p.refs[w] = true
				}
			}
		case "other":
			if m := oDecl.FindStringSubmatch(l); m != nil {
				n1 := m[2]
				if m[3] != "" { // Terraform: resource "aws_s3_bucket" "logs"
					n1 += "." + m[3]
				}
				add(m[1], n1, n)
			}
			if m := oImport.FindStringSubmatch(l); m != nil {
				p.imports = append(p.imports, m[1]+m[2]+m[3]+m[4])
			}
		case "web":
			for _, m := range webRef.FindAllStringSubmatch(l, -1) {
				p.imports = append(p.imports, m[1])
			}
		case "doc":
			for _, m := range wiki.FindAllStringSubmatch(l, -1) {
				if !strings.Contains(path.Base(m[1]), ".") {
					m[1] += ".md"
				}
				p.imports = append(p.imports, m[1])
			}
			for _, m := range docLink.FindAllStringSubmatch(l, -1) {
				p.imports = append(p.imports, m[1]+m[2])
			}
			if strings.HasPrefix(l, "# ") || strings.HasPrefix(l, "## ") {
				add("heading", strings.TrimSpace(strings.TrimLeft(l, "# ")), n)
			}
		case "sql":
			if m := sqlDecl.FindStringSubmatch(l); m != nil {
				add(strings.ToLower(m[1]), m[2], n)
			}
		}
	}
	return p
}

func (p *parsed) remark(l string, n int) {
	if m := remarkRe.FindStringSubmatch(l); m != nil && len(p.remarks) < 50 {
		p.remarks = append(p.remarks, Remark{m[1], n, strings.TrimRight(strings.TrimSpace(m[2]), "*/-> ")})
	}
}

func (p *parsed) parseGo(src []byte) bool {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", src, parser.ParseComments)
	if f == nil || (err != nil && len(f.Decls) == 0) {
		return false
	}
	p.alias, p.refs, p.fields = map[string]string{}, map[string]bool{}, map[string]bool{}
	for _, x := range f.Unresolved { // names this file uses but does not declare
		p.refs[x.Name] = true
	}
	line := func(x token.Pos) int { return fs.Position(x).Line }
	for _, c := range f.Comments {
		for _, x := range c.List {
			p.remark(x.Text, line(x.Pos()))
		}
	}
	for _, i := range f.Imports {
		s := strings.Trim(i.Path.Value, `"`)
		n := path.Base(s)
		if i.Name != nil {
			n = i.Name.Name
		}
		p.alias[n] = s
		p.imports = append(p.imports, s)
	}
	add := func(kind, name string, pos token.Pos) { p.symbols = append(p.symbols, Symbol{name, kind, line(pos)}) }
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			k := "func"
			if d.Recv != nil {
				k = "method"
			}
			add(k, d.Name.Name, d.Pos())
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					add("type", s.Name.Name, s.Pos())
				case *ast.ValueSpec:
					for _, n := range s.Names {
						if n.Name != "_" {
							add(d.Tok.String(), n.Name, n.Pos())
						}
					}
				}
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && p.alias[id.Name] != "" {
				p.refs[id.Name+"."+x.Sel.Name] = true
				return false
			}
			p.refs["."+x.Sel.Name] = true
		case *ast.StructType:
			for _, y := range x.Fields.List {
				for _, n := range y.Names {
					p.fields[n.Name] = true
				}
			}
		}
		return true
	})
	return true
}
