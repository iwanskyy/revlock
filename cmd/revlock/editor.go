package main

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

//go:embed editor/package.json
var editorAbout []byte

//go:embed editor/extension.js
var editorCode []byte

const editorKinds = `<?xml version="1.0" encoding="utf-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension=".json" ContentType="application/json"/><Default Extension=".js" ContentType="application/javascript"/><Default Extension=".vsixmanifest" ContentType="text/xml"/></Types>`

const editorManifest = `<?xml version="1.0" encoding="utf-8"?><PackageManifest Version="2.0.0" xmlns="http://schemas.microsoft.com/developer/vsx-schema/2011"><Metadata><Identity Language="en-US" Id="revlock" Version="0.14.0" Publisher="revlock"/><DisplayName>Revlock</DisplayName><Description xml:space="preserve">Shows the holes that Revlock finds, right in the line.</Description><Categories>Linters,Other</Categories><Properties><Property Id="Microsoft.VisualStudio.Code.Engine" Value="^1.75.0"/></Properties></Metadata><Installation><InstallationTarget Id="Microsoft.VisualStudio.Code"/></Installation><Dependencies/><Assets><Asset Type="Microsoft.VisualStudio.Code.Manifest" Path="extension/package.json" Addressable="true"/></Assets></PackageManifest>`

func vsix() ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range []struct {
		name string
		text []byte
	}{{"[Content_Types].xml", []byte(editorKinds)}, {"extension.vsixmanifest", []byte(editorManifest)}, {"extension/package.json", editorAbout}, {"extension/extension.js", editorCode}} {
		w, err := z.Create(f.name)
		if err == nil {
			_, err = w.Write(f.text)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// editorCmd puts the marks of Revlock into the editors on this computer.
func editorCmd(ctx context.Context, args []string) error {
	z, err := vsix()
	if err != nil {
		return err
	}
	if len(args) == 1 {
		if err := os.WriteFile(args[0], z, 0o644); err != nil {
			return err
		}
		fmt.Println("Saved: " + args[0] + ". In the editor: Extensions, Install from VSIX.")
		return nil
	}
	dir, err := os.MkdirTemp("", "revlock-editor-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "revlock.vsix")
	if err := os.WriteFile(p, z, 0o600); err != nil {
		return err
	}
	n := 0
	for _, x := range [][2]string{{"code", "Visual Studio Code"}, {"cursor", "Cursor"}, {"windsurf", "Windsurf"}, {"codium", "VSCodium"}} {
		bin, err := exec.LookPath(x[0])
		if err != nil && runtime.GOOS == "darwin" {
			bin = "/Applications/" + x[1] + ".app/Contents/Resources/app/bin/" + x[0]
			_, err = os.Stat(bin)
		}
		if err != nil {
			continue
		}
		if out, err := exec.CommandContext(ctx, bin, "--install-extension", p, "--force").CombinedOutput(); err != nil {
			fmt.Println(yellow(x[1]+": ") + string(out))
			continue
		}
		fmt.Println(green("✓ ") + x[1])
		n++
	}
	if n == 0 {
		fmt.Println("No editor was found. Save the extension with: revlock editor revlock.vsix")
	}
	return nil
}
