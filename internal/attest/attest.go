// Package attest signs and verifies local CI results (DSSE-style envelope, Ed25519).
package attest

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

const (
	domain      = "revlock-attestation-v1\n"
	PayloadType = "application/vnd.revlock.attestation.v1+json"
)

type Step struct {
	Name       string `json:"name"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	LogSHA256  string `json:"log_sha256"`
}

type Artifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size_bytes"`
	Exec   bool   `json:"executable,omitempty"`
}

type Payload struct {
	Version      int    `json:"version"`
	Project      string `json:"project"`
	CommitSHA    string `json:"commit_sha"`
	TreeSHA      string `json:"tree_sha"`
	ConfigSHA256 string `json:"config_sha256"`
	Status       string `json:"status"`
	Timestamp    string `json:"timestamp"`
	Environment  struct {
		RunnerImage       string `json:"runner_image"`
		RunnerImageDigest string `json:"runner_image_digest"`
		HostOS            string `json:"host_os"`
		HostArch          string `json:"host_arch"`
	} `json:"environment"`
	Steps     []Step     `json:"steps"`
	Artifacts []Artifact `json:"artifacts"`
}

type Envelope struct {
	SchemaVersion int    `json:"schema_version"`
	PayloadType   string `json:"payload_type"`
	PayloadB64    string `json:"payload_b64"`
	Signature     struct {
		Algorithm string `json:"algorithm"`
		KeyID     string `json:"key_id"`
		SigB64    string `json:"sig_b64"`
	} `json:"signature"`
}

func KeyID(pub ed25519.PublicKey) string {
	s := sha256.Sum256(pub)
	return "ed25519:" + hex.EncodeToString(s[:8])
}

// Store keeps files sealed.
type Store interface {
	Read(name string) ([]byte, error)
	Write(name string, b []byte) error
}

const keyFile = "identity.key"

// LoadOrCreateKey returns the key this machine signs with. The caller holds a lock while the key may be new.
func LoadOrCreateKey(st Store) (ed25519.PrivateKey, error) {
	b, err := st.Read(keyFile)
	if err == nil {
		seed, derr := base64.StdEncoding.DecodeString(string(b))
		if derr != nil || len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("%s is damaged", keyFile)
		}
		return ed25519.NewKeyFromSeed(seed), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return priv, st.Write(keyFile, []byte(base64.StdEncoding.EncodeToString(priv.Seed())))
}

func input(ptype string, payload []byte) []byte {
	return append([]byte(domain+ptype+"\n"), payload...)
}

func Sign(p Payload, key ed25519.PrivateKey) (*Envelope, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	e := &Envelope{SchemaVersion: 1, PayloadType: PayloadType, PayloadB64: base64.StdEncoding.EncodeToString(raw)}
	e.Signature.Algorithm = "ed25519"
	e.Signature.KeyID = KeyID(key.Public().(ed25519.PublicKey))
	e.Signature.SigB64 = base64.StdEncoding.EncodeToString(ed25519.Sign(key, input(PayloadType, raw)))
	return e, nil
}

// Verify checks the envelope against a set of trusted keys (key id -> public key).
func Verify(e *Envelope, trusted map[string]ed25519.PublicKey) (*Payload, error) {
	if e.PayloadType != PayloadType || e.Signature.Algorithm != "ed25519" {
		return nil, errors.New("unsupported attestation format")
	}
	pub, ok := trusted[e.Signature.KeyID]
	if !ok {
		return nil, fmt.Errorf("signer %s is not trusted", e.Signature.KeyID)
	}
	if KeyID(pub) != e.Signature.KeyID {
		return nil, errors.New("key id does not match the public key")
	}
	raw, err := base64.StdEncoding.DecodeString(e.PayloadB64)
	if err != nil {
		return nil, errors.New("damaged payload")
	}
	sig, err := base64.StdEncoding.DecodeString(e.Signature.SigB64)
	if err != nil || !ed25519.Verify(pub, input(e.PayloadType, raw), sig) {
		return nil, errors.New("invalid signature")
	}
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}
