package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"testing"
)

func TestVsix(t *testing.T) {
	b, err := vsix()
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(z.File) != 4 {
		t.Fatal(err)
	}
	var v struct{ Main, Version string }
	if err := json.Unmarshal(editorAbout, &v); err != nil || v.Main != "./extension.js" || !bytes.Contains([]byte(editorManifest), []byte(`Version="`+v.Version+`"`)) {
		t.Fatal(v, err)
	}
}
