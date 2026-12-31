package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"revlock/internal/paper"
)

// docKind says what a document is: a canvas is kept in the open JSON Canvas format, a table is nothing but a Markdown table.
func docKind(body string) string {
	if strings.HasPrefix(body, "{") {
		var c canvas
		if json.Unmarshal([]byte(body), &c) == nil && c.Nodes != nil {
			return "canvas"
		}
	}
	if strings.HasPrefix(body, "|") {
		for l := range strings.Lines(body) {
			if !strings.HasPrefix(strings.TrimSpace(l), "|") {
				return "text"
			}
		}
		return "table"
	}
	return "text"
}

type canvas struct {
	Nodes []struct {
		ID, Type, Text, File, URL, Label, Color string
		X, Y, Width, Height                     float64
	}
	Edges []struct{ FromNode, ToNode, Label string }
}

// withFiles adds what a canvas shows as a file to the text, written like any other link.
func withFiles(body string) string {
	var c canvas
	if docKind(body) == "canvas" && json.Unmarshal([]byte(body), &c) == nil {
		for _, n := range c.Nodes {
			if n.File != "" {
				body += "\n[[" + strings.TrimSuffix(filepath.Base(n.File), ".md") + "]]"
			}
		}
	}
	return body
}

// AddFile reads a file, or a folder of notes such as an Obsidian vault, and keeps the text as documents.
func (e *Engine) AddFile(ctx context.Context, r *Repo, p string) (added []string, skipped []string, err error) {
	have, err := e.Docs(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	ids := map[string]string{}
	for _, d := range have {
		ids[strings.ToLower(d.Title)] = d.ID
	}
	one := func(p string) error {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 20<<20 {
			return errors.New("too large, or not a file")
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		s, err := paper.Text(ctx, filepath.Base(p), b)
		if err != nil {
			return err
		}
		t := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		d, err := e.SaveDoc(ctx, r, ids[strings.ToLower(t)], t, s)
		if err == nil {
			ids[strings.ToLower(t)] = d.ID
			added = append(added, t)
		}
		return err
	}
	st, err := os.Stat(p)
	if err != nil {
		return nil, nil, err
	}
	if !st.IsDir() {
		return added, nil, one(p)
	}
	err = filepath.WalkDir(p, func(f string, d os.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		if d.IsDir() && f != p && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if !slices.Contains([]string{".md", ".canvas", ".txt", ".pdf", ".docx", ".pptx", ".xlsx", ".csv"}, strings.ToLower(filepath.Ext(f))) {
			return nil
		}
		if len(added) >= 2000 {
			return errors.New("these are more than 2000 files. Add a smaller folder")
		}
		if err := one(f); err != nil {
			skipped = append(skipped, filepath.Base(f)+": "+err.Error())
		}
		return nil
	})
	return added, skipped, err
}

const siteCSS = `:root{color-scheme:light dark;--b:light-dark(#fff,#0f1011);--t:light-dark(#1a1b1e,#e4e6ea);--d:light-dark(#5c6068,#9a9fa8);--l:light-dark(#e3e4e8,#26282c)}*{box-sizing:border-box}body{margin:0;background:var(--b);color:var(--t);font:16px/1.65 system-ui,sans-serif;display:grid;grid-template-columns:260px minmax(0,1fr);min-height:100vh}nav{border-right:1px solid var(--l);padding:28px 20px;font-size:14.5px}nav b{display:block;margin-bottom:14px;font-size:16px}nav a{display:block;padding:5px 0;color:var(--d);text-decoration:none;overflow-wrap:anywhere}nav a:hover,nav a[aria-current]{color:var(--t)}main{padding:44px 48px 80px;max-width:820px;overflow-wrap:anywhere}h1{font-size:32px;line-height:1.15;letter-spacing:-.02em;margin:0 0 24px;text-wrap:balance}h2,h3{line-height:1.25;margin:32px 0 10px}a{color:inherit;text-underline-offset:3px}pre{overflow:auto;padding:14px 16px;border:1px solid var(--l);border-radius:8px;font-size:14px}.w{overflow-x:auto}table{border-collapse:collapse;font-size:15px}td,th{border-bottom:1px solid var(--l);padding:8px 16px 8px 0;text-align:left;vertical-align:top}.back{margin-top:48px;padding-top:16px;border-top:1px solid var(--l);color:var(--d);font-size:14.5px}.cv{position:relative;overflow:auto;border:1px solid var(--l);border-radius:10px;height:70vh}.cv svg{position:absolute;left:0;top:0;pointer-events:none}.cv div{position:absolute;border:1px solid var(--l);border-radius:8px;background:var(--b);padding:10px 12px;font-size:14px;overflow:auto;white-space:pre-wrap}@media(max-width:760px){body{display:block}nav{border:0;border-bottom:1px solid var(--l);max-height:40vh;overflow:auto}main{padding:28px 20px 60px}}`

var (
	notSlug = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	boldRe  = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	codeRe  = regexp.MustCompile("`([^`\n]+)`")
	webRe   = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^\s)"<>]+|mailto:[^\s)"<>]+)\)`)
	wikiRe  = regexp.MustCompile(`\[\[([^\]\n|]+)(?:\|([^\]\n]+))?\]\]`)
	headRe  = regexp.MustCompile(`^(#{1,6})\s+(.*)`)
	itemRe  = regexp.MustCompile(`^\s*(?:[-*]|\d+[.)])\s+(.*)`)
	lineRe  = regexp.MustCompile(`^\|[\s:|-]+\|?$`)
)

// Site writes the picked documents as a small website: one page each, with links both ways. It has no scripts and loads
// nothing from anywhere, so any free host can serve the folder as it is.
func (e *Engine) Site(ctx context.Context, r *Repo, dir string, ids []string) (int, error) {
	all, err := e.Docs(ctx, r)
	if err != nil {
		return 0, err
	}
	type pageOf struct {
		d    *Doc
		file string
	}
	var pages []*pageOf
	byName, taken := map[string]*pageOf{}, map[string]bool{"index": true}
	for _, d := range all {
		if len(ids) > 0 && !slices.Contains(ids, d.ID) {
			continue
		}
		if d, err = e.Doc(ctx, r, d.ID); err != nil {
			return 0, err
		}
		base := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(d.Title), "-"), "-")
		if base = string([]rune(base)[:min(60, len([]rune(base)))]); base == "" {
			base = "page"
		}
		f := base
		for i := 2; taken[f]; i++ {
			f = fmt.Sprintf("%s-%d", base, i)
		}
		taken[f] = true
		p := &pageOf{d, f + ".html"}
		pages = append(pages, p)
		byName[strings.ToLower(d.Title)] = p
	}
	if len(pages) == 0 {
		return 0, errors.New("there is no document to make a website from")
	}
	slices.SortFunc(pages, func(a, b *pageOf) int { return strings.Compare(strings.ToLower(a.d.Title), strings.ToLower(b.d.Title)) })
	// A folder that already holds something else is left alone.
	const mark = ".revlock-site"
	if l, err := os.ReadDir(dir); err == nil && len(l) > 0 {
		if _, err := os.Stat(filepath.Join(dir, mark)); err != nil {
			return 0, fmt.Errorf("%s is not empty. Choose a new folder", dir)
		}
		for _, x := range l {
			if strings.HasSuffix(x.Name(), ".html") {
				os.Remove(filepath.Join(dir, x.Name()))
			}
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	back := map[string][]*pageOf{}
	for _, p := range pages {
		for _, m := range wikiRe.FindAllStringSubmatch(withFiles(p.d.Body), 500) {
			if to := byName[strings.ToLower(strings.TrimSpace(m[1]))]; to != nil && to != p && !slices.Contains(back[to.file], p) {
				back[to.file] = append(back[to.file], p)
			}
		}
	}
	line := func(s string) string {
		s = html.EscapeString(s)
		var code []string
		s = codeRe.ReplaceAllStringFunc(s, func(m string) string {
			code = append(code, m[1:len(m)-1])
			return fmt.Sprintf("\x00%d\x00", len(code)-1)
		})
		s = boldRe.ReplaceAllString(s, "<b>$1</b>")
		s = webRe.ReplaceAllString(s, `<a href="$2" rel="noopener">$1</a>`)
		s = wikiRe.ReplaceAllStringFunc(s, func(m string) string {
			x := wikiRe.FindStringSubmatch(m)
			w := x[2]
			if w == "" {
				w = x[1]
			}
			if to := byName[strings.ToLower(html.UnescapeString(strings.TrimSpace(x[1])))]; to != nil {
				return `<a href="` + html.EscapeString(to.file) + `">` + w + `</a>`
			}
			return w
		})
		for i, c := range code {
			s = strings.Replace(s, fmt.Sprintf("\x00%d\x00", i), "<code>"+c+"</code>", 1)
		}
		return s
	}
	name := html.EscapeString(r.Name)
	write := func(file, title, body string, now *pageOf) error {
		var s strings.Builder
		fmt.Fprintf(&s, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'"><title>%s</title><style>%s</style></head><body><nav><b>%s</b>`, html.EscapeString(title), siteCSS, name)
		for _, p := range pages {
			cur := ""
			if p == now {
				cur = ` aria-current="page"`
			}
			fmt.Fprintf(&s, `<a href="%s"%s>%s</a>`, html.EscapeString(p.file), cur, html.EscapeString(p.d.Title))
		}
		s.WriteString("</nav><main>" + body + "</main></body></html>")
		return os.WriteFile(filepath.Join(dir, file), []byte(s.String()), 0o644)
	}
	for _, p := range pages {
		b := "<h1>" + html.EscapeString(p.d.Title) + "</h1>"
		if docKind(p.d.Body) == "canvas" {
			b += canvasHTML(p.d.Body, line)
		} else {
			b += markHTML(p.d.Body, line)
		}
		if l := back[p.file]; len(l) > 0 {
			b += `<div class="back">Linked from: `
			for i, q := range l {
				if i > 0 {
					b += ", "
				}
				b += `<a href="` + html.EscapeString(q.file) + `">` + html.EscapeString(q.d.Title) + `</a>`
			}
			b += "</div>"
		}
		if err := write(p.file, p.d.Title, b, p); err != nil {
			return 0, err
		}
		if p == pages[0] || slices.Contains([]string{"home", "start", "index", "readme", "strona główna"}, strings.ToLower(p.d.Title)) {
			if err := write("index.html", r.Name, b, p); err != nil {
				return 0, err
			}
		}
	}
	return len(pages), os.WriteFile(filepath.Join(dir, mark), nil, 0o644)
}

func cells(l string) []string {
	l = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(l), "|"), "|")
	c := strings.Split(strings.ReplaceAll(l, `\|`, "\x01"), "|")
	for i := range c {
		c[i] = strings.TrimSpace(strings.ReplaceAll(c[i], "\x01", "|"))
	}
	return c
}

func markHTML(body string, line func(string) string) string {
	var s strings.Builder
	open := ""
	shut := func() {
		if open != "" {
			s.WriteString("</" + open + ">")
			if open == "table" {
				s.WriteString("</div>")
			}
			open = ""
		}
	}
	for l := range strings.SplitSeq(body, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			if open == "pre" {
				shut()
			} else {
				shut()
				open = "pre"
				s.WriteString("<pre>")
			}
			continue
		}
		if open == "pre" {
			s.WriteString(html.EscapeString(l) + "\n")
			continue
		}
		if strings.HasPrefix(t, "|") {
			tag := "td"
			if open != "table" {
				shut()
				open, tag = "table", "th"
				s.WriteString(`<div class="w"><table>`)
			} else if lineRe.MatchString(t) {
				continue
			}
			s.WriteString("<tr>")
			for _, c := range cells(t) {
				s.WriteString("<" + tag + ">" + line(c) + "</" + tag + ">")
			}
			s.WriteString("</tr>")
			continue
		}
		if m := headRe.FindStringSubmatch(t); m != nil {
			shut()
			n := min(6, len(m[1])+1)
			fmt.Fprintf(&s, "<h%d>%s</h%d>", n, line(m[2]), n)
		} else if m := itemRe.FindStringSubmatch(l); m != nil {
			if open != "ul" {
				shut()
				open = "ul"
				s.WriteString("<ul>")
			}
			x := strings.NewReplacer("[ ] ", "☐ ", "[x] ", "☑ ", "[X] ", "☑ ").Replace(m[1])
			s.WriteString("<li>" + line(x) + "</li>")
		} else if t == "" {
			shut()
		} else {
			if open != "p" {
				shut()
				open = "p"
				s.WriteString("<p>")
			} else {
				s.WriteString(" ")
			}
			s.WriteString(line(t))
		}
	}
	shut()
	return s.String()
}

func canvasHTML(body string, line func(string) string) string {
	var c canvas
	if json.Unmarshal([]byte(body), &c) != nil || len(c.Nodes) == 0 {
		return ""
	}
	x0, y0, x1, y1 := c.Nodes[0].X, c.Nodes[0].Y, c.Nodes[0].X, c.Nodes[0].Y
	at := map[string][2]float64{}
	for _, n := range c.Nodes {
		x0, y0, x1, y1 = min(x0, n.X), min(y0, n.Y), max(x1, n.X+n.Width), max(y1, n.Y+n.Height)
		at[n.ID] = [2]float64{n.X + n.Width/2, n.Y + n.Height/2}
	}
	x0, y0 = x0-20, y0-20
	var s strings.Builder
	fmt.Fprintf(&s, `<div class="cv"><svg width="%.0f" height="%.0f" stroke="currentColor" opacity=".45">`, x1-x0+20, y1-y0+20)
	for _, l := range c.Edges {
		a, ok1 := at[l.FromNode]
		b, ok2 := at[l.ToNode]
		if ok1 && ok2 {
			fmt.Fprintf(&s, `<line x1="%.0f" y1="%.0f" x2="%.0f" y2="%.0f"/>`, a[0]-x0, a[1]-y0, b[0]-x0, b[1]-y0)
		}
	}
	s.WriteString("</svg>")
	for _, n := range c.Nodes {
		t := n.Text + n.Label + n.URL
		if n.File != "" {
			t = "[[" + strings.TrimSuffix(filepath.Base(n.File), ".md") + "]]"
		}
		fmt.Fprintf(&s, `<div style="left:%.0fpx;top:%.0fpx;width:%.0fpx;height:%.0fpx">%s</div>`, n.X-x0, n.Y-y0, n.Width, n.Height, line(t))
	}
	return s.String() + "</div>"
}
