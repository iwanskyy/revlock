// Package remote talks to dumb object storage: Revlock Cloud or any S3-compatible bucket.
// Objects are immutable except one manifest, which is replaced with compare-and-swap.
package remote

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

var (
	ErrNotFound = errors.New("object not found")
	ErrConflict = errors.New("someone else synced at the same moment")
)

type Store interface {
	Get(ctx context.Context, path string) (data []byte, etag string, err error)
	// PutNew writes an immutable object; writing one that already exists is not an error.
	PutNew(ctx context.Context, path string, data []byte) error
	// PutCAS replaces path only if its current ETag equals etag ("" = must not exist).
	PutCAS(ctx context.Context, path string, data []byte, etag string) error
	Delete(ctx context.Context, path string) error
}

type Creds struct {
	Token         string `json:"token,omitempty"`
	TeamKey       string `json:"team_key,omitempty"`
	KeyID         string `json:"key_id,omitempty"`
	DSN           string `json:"dsn,omitempty"`
	WebhookSecret string `json:"webhook_secret,omitempty"`
}

// Base converts revlock://host/id to its HTTP base. Plain http is allowed only for loopback.
func Base(remote string) (string, error) {
	u, err := url.Parse(remote)
	id := ""
	if u != nil {
		id = strings.Trim(u.Path, "/")
	}
	if err != nil || u.Scheme != "revlock" || u.Host == "" || id == "" || strings.Contains(id, "/") {
		return "", fmt.Errorf("invalid Revlock Cloud address %q", remote)
	}
	return HTTPOrigin(u.Host) + "/api/v1/p/" + id, nil
}

func HTTPOrigin(host string) string {
	h := host
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	if h == "localhost" || h == "127.0.0.1" {
		return "http://" + host
	}
	return "https://" + host
}

func Open(remote string, c Creds) (Store, error) {
	if strings.HasPrefix(remote, "revlock://") {
		b, err := Base(remote)
		if err != nil {
			return nil, err
		}
		if c.Token == "" {
			return nil, errors.New("no access token for this project on this machine: run `revlock join <invite>`")
		}
		return &cloud{b + "/store/", c.Token}, nil
	}
	u, err := url.Parse(remote)
	if err != nil || (u.Scheme != "r2" && u.Scheme != "s3") || u.Host == "" {
		return nil, fmt.Errorf("unsupported remote %q (use revlock://, r2:// or s3://)", remote)
	}
	s := &s3{bucket: u.Host, prefix: strings.Trim(u.Path, "/"), region: "auto",
		id: os.Getenv("REVLOCK_S3_ACCESS_KEY_ID"), secret: os.Getenv("REVLOCK_S3_SECRET_ACCESS_KEY"),
		endpoint: strings.TrimRight(os.Getenv("REVLOCK_S3_ENDPOINT"), "/")}
	if u.Scheme == "s3" {
		s.region = "us-east-1"
	}
	if r := os.Getenv("REVLOCK_S3_REGION"); r != "" {
		s.region = r
	}
	if s.endpoint == "" {
		if acc := os.Getenv("REVLOCK_R2_ACCOUNT_ID"); acc != "" && u.Scheme == "r2" {
			s.endpoint = "https://" + acc + ".r2.cloudflarestorage.com"
		}
	}
	if s.endpoint == "" || s.id == "" || s.secret == "" {
		return nil, errors.New("set REVLOCK_S3_ACCESS_KEY_ID, REVLOCK_S3_SECRET_ACCESS_KEY and REVLOCK_R2_ACCOUNT_ID (or REVLOCK_S3_ENDPOINT)")
	}
	return s, nil
}

var client = &http.Client{Timeout: 5 * time.Minute}

// do retries network errors and 5xx; every request here is safe to repeat.
func do(ctx context.Context, build func() (*http.Request, error)) (*http.Response, []byte, error) {
	var last error
	for try := 0; try < 4; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(time.Duration(300<<try) * time.Millisecond):
			}
		}
		req, err := build()
		if err != nil {
			return nil, nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			last = err
			continue
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			last = err
			continue
		}
		if resp.StatusCode >= 500 {
			last = fmt.Errorf("storage returned %s", resp.Status)
			continue
		}
		return resp, b, nil
	}
	return nil, nil, last
}

func check(resp *http.Response, body []byte) error {
	switch resp.StatusCode {
	case 200, 201, 204:
		return nil
	case 404:
		return ErrNotFound
	case 409, 412:
		return ErrConflict
	}
	var e struct{ Error string }
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return errors.New(e.Error)
	}
	msg := strings.TrimSpace(string(body))
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return fmt.Errorf("storage returned %s %s", resp.Status, msg)
}

type cloud struct{ base, token string }

func (c *cloud) call(ctx context.Context, method, path string, data []byte, hdr ...string) (*http.Response, []byte, error) {
	return do(ctx, func() (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		r.Header.Set("Authorization", "Bearer "+c.token)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		return r, nil
	})
}

func get(resp *http.Response, b []byte, err error) ([]byte, string, error) {
	if err != nil {
		return nil, "", err
	}
	if err := check(resp, b); err != nil {
		return nil, "", err
	}
	// Proxies may weaken an ETag when they compress; the value itself is unchanged.
	return b, strings.TrimPrefix(resp.Header.Get("ETag"), "W/"), nil
}

func put(resp *http.Response, b []byte, err error, immutable bool) error {
	if err != nil {
		return err
	}
	err = check(resp, b)
	if immutable && errors.Is(err, ErrConflict) {
		return nil
	}
	return err
}

func cond(etag string) (string, string) {
	if etag == "" {
		return "If-None-Match", "*"
	}
	return "If-Match", etag
}

func (c *cloud) Get(ctx context.Context, p string) ([]byte, string, error) {
	return get(c.call(ctx, "GET", p, nil))
}
func (c *cloud) PutNew(ctx context.Context, p string, d []byte) error {
	r, b, err := c.call(ctx, "PUT", p, d, "If-None-Match", "*")
	return put(r, b, err, true)
}
func (c *cloud) PutCAS(ctx context.Context, p string, d []byte, etag string) error {
	k, v := cond(etag)
	r, b, err := c.call(ctx, "PUT", p, d, k, v)
	return put(r, b, err, false)
}
func (c *cloud) Delete(ctx context.Context, p string) error {
	r, b, err := c.call(ctx, "DELETE", p, nil)
	return put(r, b, err, false)
}

// --- S3 / R2 with a small SigV4 signer ---

type s3 struct{ endpoint, bucket, prefix, region, id, secret string }

func hm(k []byte, s string) []byte {
	m := hmac.New(sha256.New, k)
	m.Write([]byte(s))
	return m.Sum(nil)
}

func (s *s3) call(ctx context.Context, method, path string, data []byte, hdr ...string) (*http.Response, []byte, error) {
	return do(ctx, func() (*http.Request, error) {
		key := path
		if s.prefix != "" {
			key = s.prefix + "/" + path
		}
		seg := strings.Split(s.bucket+"/"+key, "/")
		for i := range seg {
			seg[i] = strings.ReplaceAll(url.QueryEscape(seg[i]), "+", "%20")
		}
		uri := "/" + strings.Join(seg, "/")
		r, err := http.NewRequestWithContext(ctx, method, s.endpoint+uri, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		now := time.Now().UTC()
		amz, day := now.Format("20060102T150405Z"), now.Format("20060102")
		sum := sha256.Sum256(data)
		ph := hex.EncodeToString(sum[:])
		r.Header.Set("x-amz-date", amz)
		r.Header.Set("x-amz-content-sha256", ph)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		canon := strings.Join([]string{method, uri, "", "host:" + r.URL.Host, "x-amz-content-sha256:" + ph, "x-amz-date:" + amz, "", "host;x-amz-content-sha256;x-amz-date", ph}, "\n")
		ch := sha256.Sum256([]byte(canon))
		scope := day + "/" + s.region + "/s3/aws4_request"
		sts := "AWS4-HMAC-SHA256\n" + amz + "\n" + scope + "\n" + hex.EncodeToString(ch[:])
		k := hm(hm(hm(hm([]byte("AWS4"+s.secret), day), s.region), "s3"), "aws4_request")
		r.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.id+"/"+scope+", SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature="+hex.EncodeToString(hm(k, sts)))
		return r, nil
	})
}
func (s *s3) Get(ctx context.Context, p string) ([]byte, string, error) {
	return get(s.call(ctx, "GET", p, nil))
}
func (s *s3) PutNew(ctx context.Context, p string, d []byte) error {
	r, b, err := s.call(ctx, "PUT", p, d, "If-None-Match", "*")
	return put(r, b, err, true)
}
func (s *s3) PutCAS(ctx context.Context, p string, d []byte, etag string) error {
	k, v := cond(etag)
	r, b, err := s.call(ctx, "PUT", p, d, k, v)
	return put(r, b, err, false)
}
func (s *s3) Delete(ctx context.Context, p string) error {
	r, b, err := s.call(ctx, "DELETE", p, nil)
	return put(r, b, err, false)
}

// --- encryption ---

const magic = "RVLK"

func NewTeamKey() (key, id string) {
	b := make([]byte, 32)
	rand.Read(b)
	s := sha256.Sum256(append([]byte("revlock-key-id"), b...))
	return base64.StdEncoding.EncodeToString(b), "team-" + hex.EncodeToString(s[:4])
}

func gcm(teamKey string) (cipher.AEAD, error) {
	k, err := base64.StdEncoding.DecodeString(teamKey)
	if err != nil || len(k) != 32 {
		return nil, errors.New("the team key for this project is missing or damaged")
	}
	blk, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// Seal encrypts with AES-256-GCM. Header, project and object kind are authenticated, so an object
// cannot be moved to another project or passed off as a different type.
// Format: magic(4) ver(1) keyIDLen(2) keyID nonce(12) ciphertext+tag
func Seal(c Creds, project, kind string, plain []byte) ([]byte, error) {
	a, err := gcm(c.TeamKey)
	if err != nil {
		return nil, err
	}
	h := append([]byte(magic), 1)
	h = binary.BigEndian.AppendUint16(h, uint16(len(c.KeyID)))
	h = append(h, c.KeyID...)
	nonce := make([]byte, 12)
	rand.Read(nonce)
	h = append(h, nonce...)
	aad := append(append([]byte{}, h...), "\x00"+project+"\x00"+kind...)
	return a.Seal(h, nonce, plain, aad), nil
}

func Unseal(c Creds, project, kind string, data []byte) ([]byte, error) {
	bad := errors.New("cannot decrypt: wrong team key, wrong project or damaged data")
	if len(data) < 7 || string(data[:4]) != magic || data[4] != 1 {
		return nil, bad
	}
	n := 7 + int(binary.BigEndian.Uint16(data[5:7]))
	if len(data) < n+12+16 {
		return nil, bad
	}
	a, err := gcm(c.TeamKey)
	if err != nil {
		return nil, err
	}
	h := data[:n+12]
	aad := append(append([]byte{}, h...), "\x00"+project+"\x00"+kind...)
	out, err := a.Open(nil, data[n:n+12], data[n+12:], aad)
	if err != nil {
		return nil, bad
	}
	return out, nil
}
