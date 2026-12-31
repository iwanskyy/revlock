package scan

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
	"time"
)

// The public roots of Sigstore, from github.com/sigstore/root-signing: the two certificates of its authority, and the key of its open log.
//
//go:embed sigstore.pem
var sigstorePEM []byte

type sigRoots struct {
	root, mid *x509.CertPool
	log       *ecdsa.PublicKey
}

func sigstoreRoots(b []byte) (*sigRoots, error) {
	r := &sigRoots{root: x509.NewCertPool(), mid: x509.NewCertPool()}
	for {
		var p *pem.Block
		if p, b = pem.Decode(b); p == nil {
			break
		}
		if p.Type == "CERTIFICATE" {
			c, err := x509.ParseCertificate(p.Bytes)
			if err != nil {
				return nil, err
			}
			if c.CheckSignatureFrom(c) == nil {
				r.root.AddCert(c)
			} else {
				r.mid.AddCert(c)
			}
			continue
		}
		k, err := x509.ParsePKIXPublicKey(p.Bytes)
		if err != nil {
			return nil, err
		}
		r.log, _ = k.(*ecdsa.PublicKey)
	}
	if r.log == nil {
		return nil, errors.New("the key of the log is missing")
	}
	return r, nil
}

// signer checks the signature of cosign next to an image and says who made it: the build job or the person that the certificate
// names. The certificate only lives for minutes, so the open log has to confirm that it was used in that time.
func (g *registry) signer(ctx context.Context, digest string, roots *sigRoots) (string, error) {
	b, err := g.small(ctx, "/manifests/"+strings.Replace(digest, ":", "-", 1)+".sig", "")
	if err != nil {
		return "", err
	}
	var m struct {
		Layers []struct {
			layerRef
			Annotations map[string]string
		}
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return "", err
	}
	bad := errors.New("nothing in it can be checked")
	for i, l := range m.Layers {
		if i == 20 {
			break
		}
		if !digestRe.MatchString(l.Digest) || l.Size > 1<<20 || l.Annotations["dev.sigstore.cosign/certificate"] == "" {
			continue // signed with a key of its own, which nobody but its owner can check
		}
		text, err := g.small(ctx, "/blobs/"+l.Digest, l.Digest)
		if err != nil {
			bad = err
			continue
		}
		who, err := roots.check(digest, text, l.Annotations)
		if err == nil {
			return who, nil
		}
		bad = err
	}
	return "", bad
}

func (r *sigRoots) check(digest string, text []byte, notes map[string]string) (string, error) {
	var says struct {
		Critical struct {
			Image struct {
				Digest string `json:"docker-manifest-digest"`
			}
		}
	}
	if json.Unmarshal(text, &says) != nil || says.Critical.Image.Digest != digest {
		return "", errors.New("the signature belongs to another image")
	}
	p, _ := pem.Decode([]byte(notes["dev.sigstore.cosign/certificate"]))
	if p == nil {
		return "", errors.New("the certificate is damaged")
	}
	cert, err := x509.ParseCertificate(p.Bytes)
	if err != nil {
		return "", errors.New("the certificate is damaged")
	}
	sig, err := base64.StdEncoding.DecodeString(notes["dev.cosignproject.cosign/signature"])
	if err != nil {
		return "", errors.New("the signature is damaged")
	}
	key, ok := cert.PublicKey.(*ecdsa.PublicKey)
	sum := sha256.Sum256(text)
	if !ok || !ecdsa.VerifyASN1(key, sum[:], sig) {
		return "", errors.New("the signature does not fit the image")
	}
	// What the log confirms: this signature, with this certificate, at this time.
	var in struct {
		SignedEntryTimestamp []byte
		Payload              struct {
			Body           string `json:"body"`
			IntegratedTime int64  `json:"integratedTime"`
			LogID          string `json:"logID"`
			LogIndex       int64  `json:"logIndex"`
		}
	}
	if json.Unmarshal([]byte(notes["dev.sigstore.cosign/bundle"]), &in) != nil {
		return "", errors.New("the open log does not confirm the signature")
	}
	said, _ := json.Marshal(in.Payload) // the fields stand in the order of the alphabet, as the log signs them
	h := sha256.Sum256(said)
	if !ecdsa.VerifyASN1(r.log, h[:], in.SignedEntryTimestamp) {
		return "", errors.New("the open log does not confirm the signature")
	}
	var entry struct {
		Spec struct {
			Data      struct{ Hash struct{ Value string } }
			Signature struct {
				Content   []byte
				PublicKey struct{ Content []byte }
			}
		}
	}
	body, _ := base64.StdEncoding.DecodeString(in.Payload.Body)
	if json.Unmarshal(body, &entry) != nil {
		return "", errors.New("the open log does not confirm the signature")
	}
	logged, _ := pem.Decode(entry.Spec.Signature.PublicKey.Content)
	if entry.Spec.Data.Hash.Value != hex.EncodeToString(sum[:]) || string(entry.Spec.Signature.Content) != string(sig) || logged == nil || string(logged.Bytes) != string(cert.Raw) {
		return "", errors.New("the open log confirms another signature")
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: r.root, Intermediates: r.mid, CurrentTime: time.Unix(in.Payload.IntegratedTime, 0), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}}); err != nil {
		return "", errors.New("the certificate was not made by Sigstore, or was used after its time")
	}
	who := ""
	if len(cert.URIs) > 0 {
		who = cert.URIs[0].String()
	} else if len(cert.EmailAddresses) > 0 {
		who = cert.EmailAddresses[0]
	}
	if who == "" {
		return "", errors.New("the certificate names nobody")
	}
	return strings.TrimPrefix(who, "https://"), nil
}
