package daemon

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// autostartFile is what the system reads when the person logs in. Only this one file is written, and only on request.
func autostartFile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", "app.revlock.daemon.plist"), nil
	case "linux":
		dir := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(home, ".config")
		}
		return filepath.Join(dir, "autostart", "revlock.desktop"), nil
	}
	return "", errors.New("starting with the computer works on macOS and Linux")
}

func autostarts() bool {
	p, err := autostartFile()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// setAutostart makes Revlock start at login, or stops that. A running Revlock is not touched.
func setAutostart(on bool, home string) error {
	p, err := autostartFile()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(autostartText(runtime.GOOS, exe, home)), 0o644)
}

func autostartText(system, exe, home string) string {
	if system == "linux" {
		q := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`)
		return fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Revlock\nExec=env \"REVLOCK_HOME=%s\" \"%s\" daemon\nNoDisplay=true\n", q.Replace(home), q.Replace(exe))
	}
	x := func(s string) string { var b bytes.Buffer; xml.EscapeText(&b, []byte(s)); return b.String() }
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>app.revlock.daemon</string>
<key>ProgramArguments</key><array><string>%s</string><string>daemon</string></array>
<key>EnvironmentVariables</key><dict><key>REVLOCK_HOME</key><string>%s</string></dict>
<key>WorkingDirectory</key><string>%[2]s</string>
<key>StandardOutPath</key><string>%[3]s</string>
<key>StandardErrorPath</key><string>%[3]s</string>
<key>RunAtLoad</key><true/>
</dict></plist>
`, x(exe), x(home), x(filepath.Join(home, "daemon.log")))
}
