package box

import (
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

//go:embed base.sb
var base string

const program = "/usr/bin/sandbox-exec"

func Available() error {
	if !exists(program) {
		return fmt.Errorf("this Mac has no %s, so agents cannot be started safely", program)
	}
	return nil
}

func q(p string) string { return strconv.Quote(p) }

func profile(o Options) string {
	var b strings.Builder
	b.WriteString(base)
	both := func(rule string, l []string) {
		for _, p := range l {
			fmt.Fprintf(&b, "(%s (subpath %s))\n", rule, q(real(p)))
		}
	}
	// Reading: the system and installed tools, but of the home folder only what is listed. Later rules win, but only between the same
	// kinds of access, so file-read-data is named everywhere.
	fmt.Fprintf(&b, "(allow file-read*)\n(deny file-read-data (subpath %s))\n(deny file-read-data (subpath \"/Volumes\"))\n(allow file-read-metadata)\n", q(real(o.Home)))
	both("allow file-read-data", o.Read)
	both("allow file-read-data file-write*", append([]string{o.Dir}, o.Write...))
	// getcwd lists the folders above. Their names can be seen, what is in them cannot.
	for d := filepath.Dir(real(o.Dir)); len(d) >= len(real(o.Home)); d = filepath.Dir(d) {
		fmt.Fprintf(&b, "(allow file-read-data (literal %s))\n", q(d))
	}
	both("deny file-write*", o.Keep)
	both("deny file-read-data file-write*", o.Deny)
	// Git runs programs named in a repository's settings. A .git in the folder could bring its own, and Revlock's git
	// outside the box would obey them.
	fmt.Fprintf(&b, "(deny file-write* (regex #\"^%s/(.*/)?\\.[gG][iI][tT](/|$)\"))\n", strings.ReplaceAll(regexp.QuoteMeta(real(o.Dir)), `"`, `\"`))
	b.WriteString("(allow pseudo-tty)\n(allow file-ioctl file-read* file-write* (literal \"/dev/ptmx\") (regex #\"^/dev/ttys\"))\n(allow file-write-data (literal \"/dev/dtracehelper\"))\n")
	b.WriteString("(if (defined? 'TIOCSTI) (deny file-ioctl (ioctl-command TIOCSTI)))\n")
	fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%d\"))\n(allow system-socket (socket-domain AF_UNIX))\n", o.Proxy)
	if o.Socket != "" {
		fmt.Fprintf(&b, "(allow network-outbound (remote unix-socket (path-literal %s)))\n", q(real(o.Socket)))
	}
	return b.String()
}

// Command prepares a program in the box. The function it returns has to be called when the program has ended.
func Command(ctx context.Context, o Options, args ...string) (*exec.Cmd, func(), error) {
	if err := Available(); err != nil {
		return nil, nil, err
	}
	c := exec.CommandContext(ctx, program, append([]string{"-p", profile(o)}, args...)...)
	c.Dir = o.Dir
	return c, func() {}, nil
}

// Main is for systems where a helper runs inside the box.
func Main() {}
