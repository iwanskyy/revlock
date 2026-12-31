package scan

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/url"
	"testing"
	"time"
)

func TestSignerOfAnImage(t *testing.T) {
	if _, err := sigstoreRoots(sigstorePEM); err != nil {
		t.Fatal(err)
	}
	key := func() *ecdsa.PrivateKey { k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader); return k }
	ca, leaf, log, now := key(), key(), key(), time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "root"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	rb, _ := x509.CreateCertificate(rand.Reader, root, root, &ca.PublicKey, ca)
	u, _ := url.Parse("https://github.com/a/b/.github/workflows/x.yml@refs/heads/main")
	cb, _ := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: now.Add(-20 * time.Minute), NotAfter: now.Add(-10 * time.Minute), URIs: []*url.URL{u}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}}, root, &leaf.PublicKey, ca)
	lk, _ := x509.MarshalPKIXPublicKey(&log.PublicKey)
	roots, err := sigstoreRoots(append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rb}), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: lk})...))
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + hex.EncodeToString(make([]byte, 32))
	text := []byte(`{"critical":{"image":{"docker-manifest-digest":"` + digest + `"}}}`)
	sum := sha256.Sum256(text)
	sig, _ := ecdsa.SignASN1(rand.Reader, leaf, sum[:])
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cb})
	make := func(at time.Time) map[string]string {
		body, _ := json.Marshal(map[string]any{"spec": map[string]any{"data": map[string]any{"hash": map[string]any{"value": hex.EncodeToString(sum[:])}}, "signature": map[string]any{"content": sig, "publicKey": map[string]any{"content": cert}}}})
		p := map[string]any{"body": base64.StdEncoding.EncodeToString(body), "integratedTime": at.Unix(), "logIndex": 5, "logID": "ab"}
		pb, _ := json.Marshal(p)
		h := sha256.Sum256(pb)
		set, _ := ecdsa.SignASN1(rand.Reader, log, h[:])
		b, _ := json.Marshal(map[string]any{"SignedEntryTimestamp": set, "Payload": p})
		return map[string]string{"dev.sigstore.cosign/certificate": string(cert), "dev.cosignproject.cosign/signature": base64.StdEncoding.EncodeToString(sig), "dev.sigstore.cosign/bundle": string(b)}
	}
	good := make(now.Add(-15 * time.Minute))
	if who, err := roots.check(digest, text, good); err != nil || who != "github.com/a/b/.github/workflows/x.yml@refs/heads/main" {
		t.Fatal(who, err)
	}
	if _, err := roots.check("sha256:"+hex.EncodeToString(sum[:]), text, good); err == nil {
		t.Error("the signature of another image passed")
	}
	if _, err := roots.check(digest, append(text, ' '), good); err == nil {
		t.Error("changed text passed")
	}
	if _, err := roots.check(digest, text, make(now)); err == nil {
		t.Error("a certificate used after its time passed")
	}
	real, _ := sigstoreRoots(sigstorePEM)
	if _, err := real.check(digest, text, good); err == nil {
		t.Error("a home-made authority passed for Sigstore")
	}
	bare := make(now.Add(-15 * time.Minute))
	delete(bare, "dev.sigstore.cosign/bundle")
	if _, err := roots.check(digest, text, bare); err == nil {
		t.Error("passed without the log")
	}
}
