package paper

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
)

func zipped(files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, _ := z.Create(n)
		w.Write([]byte(s))
	}
	z.Close()
	return b.Bytes()
}

func TestOffice(t *testing.T) {
	doc := zipped(map[string]string{"word/document.xml": `<w:document xmlns:w="w"><w:body><w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>Zażółć</w:t></w:r></w:p><w:p><w:r><w:t>One </w:t></w:r><w:r><w:t>line</w:t></w:r></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>B</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>1</w:t></w:r></w:p></w:tc><w:tc><w:p/></w:tc></w:tr></w:tbl></w:body></w:document>`})
	xls := zipped(map[string]string{"xl/sharedStrings.xml": `<sst><si><t>Name</t></si><si><r><t>An</t></r><r><t>na</t></r></si></sst>`, "xl/worksheets/sheet1.xml": `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="C1"><v>5</v></c></row><row><c r="A2" t="s"><v>1</v></c><c r="C2" t="inlineStr"><is><t>x|y</t></is></c></row></sheetData></worksheet>`})
	for _, c := range []struct {
		name string
		b    []byte
		want string
	}{{"a.docx", doc, "## Zażółć\n\nOne line\n\n| A | B |\n| --- | --- |\n| 1 |  |"}, {"a.xlsx", xls, "| Name |  | 5 |\n| --- | --- | --- |\n| Anna |  | x\\|y |"},
		{"a.csv", []byte("a;b\n1;\"x;y\""), "| a | b |\n| --- | --- |\n| 1 | x;y |"}, {"a.html", []byte("<h1>T</h1><script>no</script><p>a &amp; b</p><ul><li>c</ul>"), "# T\n\na & b\n\n- c"}} {
		if s, err := Text(t.Context(), c.name, c.b); err != nil || s != c.want {
			t.Errorf("%s: %q %v", c.name, s, err)
		}
	}
	if _, err := Text(t.Context(), "a.bin", []byte{0, 1, 2}); err == nil {
		t.Error("anything goes")
	}
}

func TestPDF(t *testing.T) {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write([]byte("BT /F1 12 Tf 72 700 Td (Hello) Tj ( \\(world\\)) Tj 0 -14 Td [(Se) 20 (cond) -600 (line)] TJ /F2 12 Tf 0 -40 Td <00010002> Tj ET"))
	w.Close()
	cmap := "2 beginbfchar <0001> <017C> <0002> <00F3> endbfchar"
	b := []byte("%PDF-1.4\n1 0 obj <</Type/Catalog/Pages 2 0 R>> endobj\n2 0 obj <</Type/Pages/Kids[3 0 R]/Count 1/Resources<</Font<</F1 5 0 R/F2 6 0 R>>>>>> endobj\n3 0 obj <</Type/Page/Parent 2 0 R/Contents 4 0 R>> endobj\n")
	b = append(b, fmt.Sprintf("4 0 obj <</Length %d/Filter/FlateDecode>> stream\n", z.Len())...)
	b = append(append(b, z.Bytes()...), "\nendstream endobj\n5 0 obj <</Type/Font/Subtype/Type1>> endobj\n6 0 obj <</Type/Font/Subtype/Type0/ToUnicode 7 0 R>> endobj\n"...)
	b = append(b, fmt.Sprintf("7 0 obj <</Length %d>> stream\n%s\nendstream endobj", len(cmap), cmap)...)
	s, err := Text(t.Context(), "a.pdf", b)
	if err != nil || s != "Hello (world)\nSecond line\n\nżó" {
		t.Fatalf("%q %v", s, err)
	}
	// Broken files must end with an error or some text, never with a crash or an endless run.
	for i := 0; i < len(b); i += 7 {
		Text(t.Context(), "a.pdf", b[:i])
		c := bytes.Clone(b)
		c[i] ^= 0x15
		Text(t.Context(), "a.pdf", c)
	}
	Text(t.Context(), "a.pdf", []byte("%PDF-1.4\n1 0 obj "+strings.Repeat("[<<", 100000)))
}
