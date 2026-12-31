package scan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Server is what a computer somewhere else says about itself. It is asked over SSH, with commands that only read.
type Server struct {
	OS, Release, Kernel string
	Packages            []Package
	Open                []string // what listens on every address
	Root, Password      bool     // SSH lets root in, or takes passwords
	Restart             bool     // a repair waits for a restart
	Firewall            string
}

// Ask is the one command that is sent to the server. It changes nothing and needs no special rights.
const Ask = `export LC_ALL=C; s() { echo "@@ $1"; }
s os; cat /etc/os-release 2>/dev/null; s kernel; uname -r
s dpkg; cat /var/lib/dpkg/status 2>/dev/null; s apk; cat /lib/apk/db/installed 2>/dev/null
s rpm; command -v rpm >/dev/null && [ ! -e /var/lib/dpkg/status ] && rpm -qa --qf '%{NAME}\t%{EPOCHNUM}:%{VERSION}-%{RELEASE}\t%{SOURCERPM}\n' 2>/dev/null
s ports; (ss -H -ltn || netstat -ltn) 2>/dev/null
s ssh; cat /etc/ssh/sshd_config.d/*.conf /etc/ssh/sshd_config 2>/dev/null | grep -iE '^[[:space:]]*(PermitRootLogin|PasswordAuthentication)[[:space:]]'
s restart; ls /var/run/reboot-required 2>/dev/null
s end`

// HostName is what may be asked: a name from the SSH settings, or user@host. It never starts with a dash, which would be an option.
var HostName = regexp.MustCompile(`^(?:[A-Za-z0-9_][\w.-]{0,63}@)?[A-Za-z0-9][\w.:-]{0,252}$`)

var ports = map[string]string{"5432": "PostgreSQL", "3306": "MySQL", "6379": "Redis", "27017": "MongoDB", "9200": "Elasticsearch", "11211": "Memcached", "5984": "CouchDB", "1433": "SQL Server", "2375": "Docker without a password", "10250": "Kubernetes", "2379": "etcd", "8086": "InfluxDB", "9042": "Cassandra", "15672": "RabbitMQ"}

// PortName says which service usually answers on a port that strangers should not reach.
func PortName(p string) string { return ports[p] }

func ReadServer(b []byte) (*Server, error) {
	part, now := map[string]*strings.Builder{}, ""
	for _, l := range strings.SplitAfter(string(b), "\n") {
		if x, ok := strings.CutPrefix(l, "@@ "); ok {
			now = strings.TrimSpace(x)
			part[now] = &strings.Builder{}
		} else if now != "" {
			part[now].WriteString(l)
		}
	}
	if part["end"] == nil {
		return nil, fmt.Errorf("the server did not answer in full")
	}
	of := func(k string) string {
		if part[k] == nil {
			return ""
		}
		return part[k].String()
	}
	s := &Server{Kernel: strings.TrimSpace(of("kernel")), Restart: strings.TrimSpace(of("restart")) != ""}
	s.OS, s.Release = osRelease([]byte(of("os")))
	l := append(apk([]byte(of("apk"))), dpkg([]byte(of("dpkg")))...)
	for _, x := range strings.Split(of("rpm"), "\n") {
		if f := strings.Split(strings.TrimSpace(x), "\t"); len(f) == 3 && f[0] != "gpg-pubkey" {
			l = append(l, rpmPackage(f[0], f[1], f[2]))
		}
	}
	seen := map[Package]bool{}
	for _, p := range l {
		p.License = ""
		for _, q := range ofSystem(p, s.OS, s.Release) {
			if !seen[q] {
				seen[q] = true
				s.Packages = append(s.Packages, q)
			}
		}
	}
	for _, x := range strings.Split(of("ports"), "\n") {
		f := strings.Fields(x)
		if len(f) < 4 {
			continue
		}
		i := strings.LastIndex(f[3], ":")
		if i < 0 {
			continue
		}
		a, p := strings.Trim(f[3][:i], "[]"), f[3][i+1:]
		if (a == "*" || a == "0.0.0.0" || a == "::" || a == "") && !slices.Contains(s.Open, p) {
			s.Open = append(s.Open, p)
		}
	}
	first := map[string]string{} // the first line counts for SSH
	for _, x := range strings.Split(of("ssh"), "\n") {
		if f := strings.Fields(strings.ToLower(x)); len(f) > 1 && first[f[0]] == "" {
			first[f[0]] = f[1]
		}
	}
	s.Root = first["permitrootlogin"] == "yes"
	s.Password = first["passwordauthentication"] == "yes" // when nothing is written, nobody can say for sure
	return s, nil
}

func osRelease(b []byte) (id, release string) {
	for _, l := range strings.Split(string(b), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			id = v
		case "VERSION_ID":
			release = v
		}
	}
	return
}
