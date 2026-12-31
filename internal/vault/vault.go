// Package vault keeps Revlock's own keys away from other programs on this computer, agents included, and asks the
// person in front of it to confirm what an agent must not decide.
package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"revlock/internal/sys"
)

func lockFile(p string) (func(), error) {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for !sys.TryLock(f) {
		time.Sleep(20 * time.Millisecond)
	}
	return func() { f.Close() }, nil
}

var magic = []byte("RLVAULT1")

// Vault seals files under one master key. On a Mac the key is in the login keychain, elsewhere in a file only this user
// can read.
type Vault struct {
	home     string
	key      []byte
	Keychain bool // the key is out of reach of other programs
	mu       sync.Mutex
}

// accountHome is the home folder the account has. Without cgo, os/user answers from $HOME on Linux, so the account list is
// read first.
func accountHome() string {
	id := strconv.Itoa(os.Getuid())
	if runtime.GOOS == "linux" {
		b, _ := os.ReadFile("/etc/passwd")
		for l := range strings.Lines(string(b)) {
			if f := strings.Split(strings.TrimSpace(l), ":"); len(f) == 7 && f[2] == id {
				return f[5]
			}
		}
	}
	if x, err := user.LookupId(id); err == nil {
		return x.HomeDir
	}
	return ""
}

// Default says whether home is the person's own Revlock folder. Test folders get no keychain and no questions.
func Default(home string) bool {
	// From the account, not from $HOME: whoever starts Revlock with another environment must not get another answer.
	u, err := os.UserHomeDir()
	if h := accountHome(); h != "" {
		u, err = h, nil
	}
	if err != nil {
		return true
	}
	a, _ := filepath.EvalSymlinks(home)
	b, _ := filepath.EvalSymlinks(filepath.Join(u, ".revlock"))
	return a != "" && a == b || filepath.Clean(home) == filepath.Join(u, ".revlock")
}

// Open loads the master key, making one on first use. files are then sealed once; from there on an unsealed one is
// refused, so nobody can swap a key by writing a plain file.
func Open(home string, files ...string) (*Vault, error) {
	unlock, err := lockFile(filepath.Join(home, "locks", "vault"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	v := &Vault{home: home, Keychain: runtime.GOOS == "darwin" && Default(home)}
	if v.Keychain {
		keeperIn(home)
	}
	raw, err := v.load()
	if err != nil {
		return nil, err
	}
	if raw == nil {
		for _, f := range files {
			if b, err := os.ReadFile(filepath.Join(home, f)); err == nil && bytes.HasPrefix(b, magic) {
				return nil, errors.New("the key to your Revlock data is not in the keychain any more. Put it back with `revlock key restore`")
			}
		}
		raw = make([]byte, 33) // the first byte turns 1 when every file is sealed
		rand.Read(raw[1:])
		if err := v.save(raw); err != nil {
			return nil, err
		}
	}
	if len(raw) != 33 {
		return nil, errors.New("the master key is damaged. Put it back with `revlock key restore`")
	}
	v.key = raw[1:]
	if raw[0] == 0 {
		for _, f := range files {
			p := filepath.Join(home, f)
			b, err := os.ReadFile(p)
			if errors.Is(err, os.ErrNotExist) || bytes.HasPrefix(b, magic) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if err := v.Write(f, b); err != nil {
				return nil, err
			}
		}
		raw[0] = 1
		if err := v.save(raw); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (v *Vault) keyFile() string { return filepath.Join(v.home, "master.key") }

func (v *Vault) load() ([]byte, error) {
	if v.Keychain {
		b, err := ownGet("master")
		if errors.Is(err, errNone) {
			return nil, nil
		}
		return b, err
	}
	b, err := os.ReadFile(v.keyFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

func (v *Vault) save(b []byte) error {
	if v.Keychain {
		return ownSet("master", b)
	}
	return replace(v.keyFile(), b)
}

func replace(p string, b []byte) error {
	var r [4]byte
	rand.Read(r[:])
	tmp := p + "." + hex.EncodeToString(r[:])
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (v *Vault) derive(what string) []byte {
	k, err := hkdf.Key(sha256.New, v.key, nil, "revlock "+what, 32)
	if err != nil {
		panic(err) // only for impossible lengths
	}
	return k
}

func (v *Vault) aead() cipher.AEAD {
	b, err := aes.NewCipher(v.derive("files"))
	if err != nil {
		panic(err)
	}
	g, _ := cipher.NewGCM(b)
	return g
}

// Write seals b as the named file. The name is part of the seal, so files cannot be swapped for one another.
func (v *Vault) Write(name string, b []byte) error {
	n := make([]byte, 12)
	rand.Read(n)
	out := append(append([]byte{}, magic...), n...)
	return replace(filepath.Join(v.home, name), v.aead().Seal(out, n, b, []byte(name)))
}

// Read opens a sealed file. The error is os.ErrNotExist when there is none.
func (v *Vault) Read(name string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(v.home, name))
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(b, magic) || len(b) < len(magic)+12 {
		return nil, fmt.Errorf("%s was replaced by something Revlock did not write", name)
	}
	b = b[len(magic):]
	out, err := v.aead().Open(nil, b[:12], b[12:], []byte(name))
	if err != nil {
		return nil, fmt.Errorf("%s is damaged or was changed by another program", name)
	}
	return out, nil
}

// MAC marks rows of the open database, so that changes made behind Revlock's back show.
func (v *Vault) MAC(what string, parts ...string) string {
	h := hmac.New(sha256.New, v.derive("mac "+what))
	for _, p := range parts {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(p)))
		h.Write(n[:])
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func Same(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }

// Anchor keeps a short value beside the master key, where a program that rewrites files cannot reach.
func (v *Vault) Anchor(name string) (string, error) {
	if v.Keychain {
		b, err := ownGet("anchor " + name)
		if errors.Is(err, errNone) {
			return "", nil
		}
		return string(b), err
	}
	b, err := v.Read("anchor-" + name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

func (v *Vault) SetAnchor(name, val string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.Keychain {
		return ownSet("anchor "+name, []byte(val))
	}
	return v.Write("anchor-"+name, []byte(val))
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// Code is the master key for a person to keep somewhere safe.
func (v *Vault) Code() string {
	sum := sha256.Sum256(v.key)
	s := b32.EncodeToString(append(append([]byte{}, v.key...), sum[:3]...))
	var out []string
	for len(s) > 0 {
		n := min(8, len(s))
		out, s = append(out, s[:n]), s[n:]
	}
	return strings.Join(out, "-")
}

// Restore puts a master key back that was written down before.
func Restore(home, code string) error {
	b, err := b32.DecodeString(strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code))))
	if err != nil || len(b) != 35 {
		return errors.New("that is not a Revlock key")
	}
	if sum := sha256.Sum256(b[:32]); !bytes.Equal(sum[:3], b[32:]) {
		return errors.New("there is a typing mistake in that key")
	}
	v := &Vault{home: home, key: b[:32], Keychain: runtime.GOOS == "darwin" && Default(home)}
	if v.Keychain {
		keeperIn(home)
	}
	if _, err := v.Read("identity.key"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("this key does not open the data in " + home)
	}
	return v.save(append([]byte{1}, v.key...))
}
