package scan

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// rpms reads the list of installed packages of Red Hat Enterprise Linux 9 and newer, Rocky, Alma and Fedora.
// Older ones keep it in the format of Berkeley DB, which is not read here.
func rpms(b []byte) (out []Package, err error) {
	if len(b) == 0 {
		return nil, fmt.Errorf("the list of packages is too big")
	}
	dir, err := os.MkdirTemp("", "revlock-rpm-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "rpmdb.sqlite")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(p)+"?mode=ro&immutable=1&_pragma=trusted_schema(0)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT blob FROM Packages LIMIT 20000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h []byte
		if err := rows.Scan(&h); err != nil {
			return out, err
		}
		if p, ok := rpmHead(h); ok {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// rpmHead reads one entry: a table of tags, and behind it the values.
func rpmHead(b []byte) (Package, bool) {
	if len(b) < 8 {
		return Package{}, false
	}
	n, size := int64(binary.BigEndian.Uint32(b)), int64(binary.BigEndian.Uint32(b[4:]))
	if n > 1<<16 || 8+16*n+size > int64(len(b)) {
		return Package{}, false
	}
	data := b[8+16*n:]
	f, epoch := map[uint32]string{}, uint32(0)
	for i := range n {
		e := b[8+16*i:]
		tag, kind, at := binary.BigEndian.Uint32(e), binary.BigEndian.Uint32(e[4:]), int64(binary.BigEndian.Uint32(e[8:]))
		if at >= int64(len(data)) {
			continue
		}
		if tag == 1003 && kind == 4 && at+4 <= int64(len(data)) {
			epoch = binary.BigEndian.Uint32(data[at:])
		} else if kind == 6 && (tag >= 1000 && tag <= 1002 || tag == 1044) {
			s, _, _ := strings.Cut(string(data[at:min(at+300, int64(len(data)))]), "\x00")
			f[tag] = s
		}
	}
	if f[1000] == "" || f[1001] == "" || f[1000] == "gpg-pubkey" {
		return Package{}, false
	}
	return rpmPackage(f[1000], fmt.Sprintf("%d:%s-%s", epoch, f[1001], f[1002]), f[1044]), true
}

func rpmPackage(name, version, source string) Package {
	p := Package{Eco: "rpm", Name: name, Version: version}
	if l := strings.Split(source, "-"); len(l) > 2 { // openssl-3.0.7-1.el9.src.rpm
		p.From = strings.Join(l[:len(l)-2], "-")
	}
	return p
}

// systemOf names the list of a system at osv.dev. Red Hat keeps two for each version.
func systemOf(id, release string) []string {
	major, _, _ := strings.Cut(release, ".")
	switch id {
	case "alpine":
		if x := strings.Split(release, "."); len(x) > 1 {
			return []string{"Alpine:v" + x[0] + "." + x[1]}
		}
	case "debian":
		return []string{"Debian:" + major}
	case "ubuntu":
		return []string{"Ubuntu:" + release}
	case "wolfi":
		return []string{"Wolfi"}
	case "chainguard":
		return []string{"Chainguard"}
	case "rocky":
		return []string{"Rocky Linux:" + major}
	case "almalinux":
		return []string{"AlmaLinux:" + major}
	case "rhel":
		return []string{"Red Hat:enterprise_linux:" + major + "::baseos", "Red Hat:enterprise_linux:" + major + "::appstream"}
	}
	return nil
}

// ofSystem gives a package of the system the names it has in the public list.
func ofSystem(p Package, id, release string) (out []Package) {
	for _, e := range systemOf(id, release) {
		q := p
		q.Eco = e
		if id == "rocky" && p.From != "" { // listed by its source
			q.Name = p.From
		}
		q.From = ""
		out = append(out, q)
	}
	return
}
