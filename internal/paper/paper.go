// Package paper reads the text of documents that people have lying around: PDF, Word, PowerPoint, Excel, web pages and,
// on a Mac, pictures. Files come from anywhere, so every size is limited and nothing in them is ever run.
package paper

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const most = 64 << 20 // what may come out of one compressed part

var ErrKind = errors.New("this kind of file cannot be read. PDF, Word, PowerPoint, Excel, CSV, web pages, text and, on a Mac, pictures work")

// Text returns the words of a document as Markdown.
func Text(ctx context.Context, name string, b []byte) (string, error) {
	s, err := text(ctx, strings.ToLower(path.Ext(name)), b)
	if err != nil {
		return "", err
	}
	if s = tidy(s); s == "" {
		return "", errors.New("there is no text in this file. A scanned page is a picture: save it as PNG and add that")
	}
	return s, nil
}

func text(ctx context.Context, ext string, b []byte) (string, error) {
	switch {
	case bytes.HasPrefix(b, []byte("%PDF-")) || ext == ".pdf":
		return pdf(b)
	case ext == ".docx", ext == ".pptx", ext == ".xlsx":
		return office(ext, b)
	case ext == ".csv", ext == ".tsv":
		return table(ext, b)
	case ext == ".html", ext == ".htm":
		return web(string(b)), nil
	case slices.Contains([]string{".png", ".jpg", ".jpeg", ".heic", ".webp", ".tiff", ".gif"}, ext):
		return picture(ctx, ext, b)
	case utf8.Valid(b) && !bytes.ContainsRune(b, 0):
		return string(b), nil
	}
	return "", ErrKind
}

var (
	gaps   = regexp.MustCompile(`[ \t\x{a0}]+\n`)
	blanks = regexp.MustCompile(`\n{3,}`)
)

func tidy(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= ' ' && r != 0x7f && r != utf8.RuneError {
			return r
		}
		return -1
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	return strings.TrimSpace(blanks.ReplaceAllString(gaps.ReplaceAllString(s, "\n"), "\n\n"))
}

func table(ext string, b []byte) (string, error) {
	c := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(b, []byte("\ufeff"))))
	c.FieldsPerRecord, c.LazyQuotes = -1, true
	if first, _, _ := bytes.Cut(b, []byte("\n")); ext == ".tsv" {
		c.Comma = '\t'
	} else if bytes.Count(first, []byte(";")) > bytes.Count(first, []byte(",")) {
		c.Comma = ';'
	}
	rows, err := c.ReadAll()
	return Markdown(rows), err
}

// Markdown writes rows as a table. The first row holds the names.
func Markdown(rows [][]string) string {
	n := 0
	for _, r := range rows {
		n = max(n, len(r))
	}
	if n == 0 {
		return ""
	}
	var s strings.Builder
	cell := strings.NewReplacer("|", "\\|", "\n", " ", "\r", "")
	for i, r := range rows {
		s.WriteString("|")
		for j := range n {
			v := ""
			if j < len(r) {
				v = cell.Replace(strings.TrimSpace(r[j]))
			}
			s.WriteString(" " + v + " |")
		}
		s.WriteString("\n")
		if i == 0 {
			s.WriteString("|" + strings.Repeat(" --- |", n) + "\n")
		}
	}
	return s.String()
}

var (
	noShow   = regexp.MustCompile(`(?is)<(script|style|noscript|template|svg)\b.*?</(script|style|noscript|template|svg)>|<!--.*?-->`)
	heads    = regexp.MustCompile(`(?i)<h([1-6])\b[^>]*>`)
	items    = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	ends     = regexp.MustCompile(`(?i)</?(p|div|section|article|tr|ul|ol|h[1-6]|table|blockquote|header|footer|main)\b[^>]*>|<br\s*/?>`)
	tags     = regexp.MustCompile(`(?s)<[^>]*>`)
	cellEnds = regexp.MustCompile(`(?i)</t[dh]>`)
	spaces   = regexp.MustCompile(`[ \t\r\n]+`)
)

func web(s string) string {
	s = spaces.ReplaceAllString(noShow.ReplaceAllString(s, " "), " ")
	s = heads.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.Atoi(heads.FindStringSubmatch(m)[1])
		return "\n\n" + strings.Repeat("#", n) + " "
	})
	s = cellEnds.ReplaceAllString(s, " ")
	s = ends.ReplaceAllString(items.ReplaceAllString(s, "\n- "), "\n")
	return html.UnescapeString(tags.ReplaceAllString(s, ""))
}

func unpack(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, most+1))
	if len(b) > most {
		return nil, errors.New("this file unpacks to far more than it should")
	}
	return b, err
}

var digits = regexp.MustCompile(`\d+`)

func office(ext string, b []byte) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return "", errors.New("this file is damaged")
	}
	parts := map[string]*zip.File{}
	var names []string
	for _, f := range z.File {
		n := path.Clean(f.Name)
		parts[n] = f
		if ext == ".docx" && n == "word/document.xml" || ext == ".pptx" && path.Dir(n) == "ppt/slides" || ext == ".xlsx" && path.Dir(n) == "xl/worksheets" {
			if strings.HasSuffix(n, ".xml") {
				names = append(names, n)
			}
		}
	}
	num := func(s string) int { n, _ := strconv.Atoi(digits.FindString(path.Base(s))); return n }
	slices.SortFunc(names, func(a, b string) int { return num(a) - num(b) })
	var shared []string
	if f := parts["xl/sharedStrings.xml"]; f != nil && ext == ".xlsx" {
		x, err := unpack(f)
		if err != nil {
			return "", err
		}
		shared = strs(x)
	}
	var out strings.Builder
	for i, n := range names {
		x, err := unpack(parts[n])
		if err != nil {
			return "", err
		}
		switch ext {
		case ".xlsx":
			if len(names) > 1 {
				fmt.Fprintf(&out, "\n## %d\n\n", i+1)
			}
			out.WriteString(sheet(x, shared))
		case ".pptx":
			fmt.Fprintf(&out, "\n## %d\n\n%s\n", i+1, words(x))
		default:
			out.WriteString(words(x))
		}
	}
	return out.String(), nil
}

func attr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// words reads the paragraphs and tables of Word and PowerPoint.
func words(b []byte) string {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	var out, p strings.Builder
	var row []string
	var rows [][]string
	head, list, on, deep := 0, false, false, 0
	for {
		t, err := d.Token()
		if err != nil {
			return out.String()
		}
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				on = true
			case "tab":
				p.WriteString("\t")
			case "br":
				p.WriteString("\n")
			case "pStyle":
				if v := strings.ToLower(attr(t, "val")); strings.HasPrefix(v, "heading") || strings.HasPrefix(v, "nag") || v == "title" {
					head = 1
					if n, err := strconv.Atoi(digits.FindString(v)); err == nil {
						head = max(1, min(6, n))
					}
				}
			case "numPr":
				list = true
			case "tbl":
				deep++
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				on = false
			case "p":
				s := strings.TrimSpace(p.String())
				if deep > 0 {
					p.WriteString(" ")
					break
				}
				if s != "" {
					if head > 0 {
						s = strings.Repeat("#", head) + " " + s
					} else if list {
						s = "- " + s
					}
					out.WriteString(s + "\n")
					if !list {
						out.WriteString("\n")
					}
				}
				p.Reset()
				head, list = 0, false
			case "tc":
				if deep == 1 {
					row = append(row, p.String())
					p.Reset()
				}
			case "tr":
				if deep == 1 {
					rows, row = append(rows, row), nil
				}
			case "tbl":
				if deep--; deep == 0 {
					out.WriteString("\n" + Markdown(rows) + "\n")
					rows = nil
				}
			}
		case xml.CharData:
			if on {
				p.Write(t)
			}
		}
	}
}

func strs(b []byte) (l []string) {
	d := xml.NewDecoder(bytes.NewReader(b))
	var s strings.Builder
	on := false
	for {
		t, err := d.Token()
		if err != nil {
			return l
		}
		switch t := t.(type) {
		case xml.StartElement:
			on = t.Name.Local == "t"
		case xml.EndElement:
			on = false
			if t.Name.Local == "si" {
				l = append(l, s.String())
				s.Reset()
			}
		case xml.CharData:
			if on {
				s.Write(t)
			}
		}
	}
}

func sheet(b []byte, shared []string) string {
	d := xml.NewDecoder(bytes.NewReader(b))
	var rows [][]string
	var row []string
	kind, on, col := "", false, 0
	var v strings.Builder
	for {
		t, err := d.Token()
		if err != nil {
			return Markdown(rows)
		}
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row = nil
			case "c":
				kind, col = attr(t, "t"), 0
				for _, c := range attr(t, "r") {
					if c < 'A' || c > 'Z' {
						break
					}
					col = col*26 + int(c-'A') + 1
				}
				v.Reset()
			case "v", "t":
				on = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				on = false
			case "c":
				s := v.String()
				if n, err := strconv.Atoi(s); kind == "s" && err == nil && n >= 0 && n < len(shared) {
					s = shared[n]
				}
				for len(row) < col-1 && len(row) < 200 {
					row = append(row, "")
				}
				if len(row) < 200 {
					row = append(row, s)
				}
			case "row":
				if len(rows) < 5000 && strings.TrimSpace(strings.Join(row, "")) != "" {
					rows = append(rows, row)
				}
			}
		case xml.CharData:
			if on {
				v.Write(t)
			}
		}
	}
}

// The words in a picture are read by macOS itself, on this computer.
const eyes = `ObjC.import('Vision');ObjC.import('Foundation');
function run(a){const q=$.VNRecognizeTextRequest.alloc.init;q.recognitionLevel=0;q.usesLanguageCorrection=true;try{q.automaticallyDetectsLanguage=true}catch(e){}
const h=$.VNImageRequestHandler.alloc.initWithURLOptions($.NSURL.fileURLWithPath(a[0]),$());h.performRequestsError($([q]),null);
const r=q.results,o=[];for(let i=0;i<r.count;i++){const c=r.objectAtIndex(i).topCandidates(1);if(c.count)o.push(ObjC.unwrap(c.objectAtIndex(0).string))}return o.join('\n')}`

func picture(ctx context.Context, ext string, b []byte) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", errors.New("words in pictures can be read on a Mac only")
	}
	dir, err := os.MkdirTemp("", "revlock-look")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "p"+ext)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	// Letters on a see-through background would be black on black.
	if j := filepath.Join(dir, "q.jpg"); exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "jpeg", p, "--out", j).Run() == nil {
		p = j
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", eyes, p).Output()
	if err != nil {
		return "", errors.New("macOS could not read this picture")
	}
	return string(out), nil
}
