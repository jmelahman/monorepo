// Package pqc implements hybrid Ed25519 + NIST FIPS 204 ML-DSA-65 signing and verification
// in pure Go (zero CGO, zero OpenSSL).
package pqc

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"strings"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
)

// MLDSA65Context is the FIPS 204 domain-separation context string for Veloverse manifests.
var MLDSA65Context = []byte("veloverse-manifest-v1")

// KeyBundle stores the hybrid signing seeds (keep outside git, mode 0600).
type KeyBundle struct {
	Format      int    `json:"format"`
	Ed25519Seed string `json:"ed25519_seed"` // 32 bytes base64
	MLDSA65Seed string `json:"mldsa65_seed"` // 32 bytes base64
}

// SigFile is the JSON format of latest.json.sig.
type SigFile struct {
	Format     int               `json:"format"`
	Signatures map[string]string `json:"signatures"`
	PublicKeys map[string]string `json:"public_keys,omitempty"`
}

// GenerateBundle creates a fresh hybrid Ed25519 + ML-DSA-65 key bundle.
// If existingEd25519PEM is non-empty, the existing Ed25519 private key is imported so older
// releases verifying Ed25519 continue to trust the same public key.
func GenerateBundle(existingEd25519PEM string) (*KeyBundle, error) {
	var edSeed []byte
	if existingEd25519PEM != "" {
		raw, err := os.ReadFile(existingEd25519PEM)
		if err != nil {
			return nil, fmt.Errorf("read Ed25519 PEM: %w", err)
		}
		block, _ := pem.Decode(raw)
		if block == nil {
			return nil, fmt.Errorf("invalid PEM in %s", existingEd25519PEM)
		}
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse PKCS8 Ed25519 key: %w", err)
		}
		edPriv, ok := k.(ed25519.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("%s is not an Ed25519 private key", existingEd25519PEM)
		}
		edSeed = edPriv.Seed()
	} else {
		edSeed = make([]byte, ed25519.SeedSize)
		if _, err := rand.Read(edSeed); err != nil {
			return nil, err
		}
	}

	pqSeed := make([]byte, mldsa65.SeedSize)
	if _, err := rand.Read(pqSeed); err != nil {
		return nil, err
	}
	return &KeyBundle{
		Format:      1,
		Ed25519Seed: base64.StdEncoding.EncodeToString(edSeed),
		MLDSA65Seed: base64.StdEncoding.EncodeToString(pqSeed),
	}, nil
}

// LoadBundle reads a hybrid KeyBundle JSON file (or a legacy Ed25519 PKCS8 PEM file).
func LoadBundle(path string) (*KeyBundle, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "-----BEGIN ") {
		block, _ := pem.Decode(raw)
		if block == nil {
			return nil, fmt.Errorf("invalid PEM key %s", path)
		}
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		edPriv, ok := k.(ed25519.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("%s is not an Ed25519 private key", path)
		}
		return &KeyBundle{
			Format:      1,
			Ed25519Seed: base64.StdEncoding.EncodeToString(edPriv.Seed()),
		}, nil
	}
	var b KeyBundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, fmt.Errorf("parse key bundle %s: %w", path, err)
	}
	if b.Format != 1 {
		return nil, fmt.Errorf("unsupported key bundle format %d in %s", b.Format, path)
	}
	return &b, nil
}

// HasMLDSA65 reports whether the bundle contains an ML-DSA-65 seed.
func (b *KeyBundle) HasMLDSA65() bool {
	return strings.TrimSpace(b.MLDSA65Seed) != ""
}

func (b *KeyBundle) ed25519Key() (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b.Ed25519Seed))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("invalid ed25519_seed")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func (b *KeyBundle) mldsa65Key() (*mldsa65.PublicKey, *mldsa65.PrivateKey, error) {
	if !b.HasMLDSA65() {
		return nil, nil, nil
	}
	seedBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b.MLDSA65Seed))
	if err != nil || len(seedBytes) != mldsa65.SeedSize {
		return nil, nil, fmt.Errorf("invalid mldsa65_seed")
	}
	var seed [mldsa65.SeedSize]byte
	copy(seed[:], seedBytes)
	pk, sk := mldsa65.NewKeyFromSeed(&seed)
	return pk, sk, nil
}

// PublicKeys returns the base64-encoded public keys (ed25519 and optional ml-dsa-65).
func (b *KeyBundle) PublicKeys() (edPubB64, pqPubB64 string, err error) {
	edPriv, err := b.ed25519Key()
	if err != nil {
		return "", "", err
	}
	edPubB64 = base64.StdEncoding.EncodeToString(edPriv.Public().(ed25519.PublicKey))

	pqPub, _, err := b.mldsa65Key()
	if err != nil {
		return "", "", err
	}
	if pqPub != nil {
		pqBytes, err := pqPub.MarshalBinary()
		if err != nil {
			return "", "", err
		}
		pqPubB64 = base64.StdEncoding.EncodeToString(pqBytes)
	}
	return edPubB64, pqPubB64, nil
}

// Sign creates a SigFile with Ed25519 and (when present in bundle) NIST FIPS 204 ML-DSA-65 signatures.
func (b *KeyBundle) Sign(payload []byte) (*SigFile, error) {
	edPriv, err := b.ed25519Key()
	if err != nil {
		return nil, err
	}
	edSig := ed25519.Sign(edPriv, payload)
	edPubB64, pqPubB64, err := b.PublicKeys()
	if err != nil {
		return nil, err
	}

	sf := &SigFile{
		Format: 1,
		Signatures: map[string]string{
			"ed25519": base64.StdEncoding.EncodeToString(edSig),
		},
		PublicKeys: map[string]string{
			"ed25519": edPubB64,
		},
	}

	_, pqPriv, err := b.mldsa65Key()
	if err != nil {
		return nil, err
	}
	if pqPriv != nil {
		pqSig := make([]byte, mldsa65.SignatureSize)
		if err := mldsa65.SignTo(pqPriv, payload, MLDSA65Context, false, pqSig); err != nil {
			return nil, fmt.Errorf("ml-dsa-65 sign: %w", err)
		}
		sf.Signatures["ml-dsa-65"] = base64.StdEncoding.EncodeToString(pqSig)
		sf.PublicKeys["ml-dsa-65"] = pqPubB64
	}
	return sf, nil
}

// VerifyEd25519 verifies a base64 Ed25519 signature over payload.
func VerifyEd25519(payload []byte, sigB64, pubB64 string) error {
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid Ed25519 public key")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("invalid Ed25519 signature encoding")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), payload, sig) {
		return fmt.Errorf("Ed25519 signature verification FAILED")
	}
	return nil
}

// VerifyMLDSA65 verifies a base64 NIST FIPS 204 ML-DSA-65 signature over payload.
func VerifyMLDSA65(payload []byte, sigB64, pubB64 string) error {
	pubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubB64))
	if err != nil || len(pubBytes) != mldsa65.PublicKeySize {
		return fmt.Errorf("invalid ML-DSA-65 public key")
	}
	var pk mldsa65.PublicKey
	if err := pk.UnmarshalBinary(pubBytes); err != nil {
		return fmt.Errorf("unmarshal ML-DSA-65 public key: %w", err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil || len(sig) != mldsa65.SignatureSize {
		return fmt.Errorf("invalid ML-DSA-65 signature encoding")
	}
	if !mldsa65.Verify(&pk, payload, MLDSA65Context, sig) {
		return fmt.Errorf("ML-DSA-65 (FIPS 204) signature verification FAILED")
	}
	return nil
}

// VerifySigFile fails closed if no public keys are provided, and verifies every configured key.
func VerifySigFile(payload []byte, sf *SigFile, edPubB64, pqPubB64 string) error {
	if sf.Format != 1 {
		return fmt.Errorf("unsupported signature file format %d", sf.Format)
	}
	if edPubB64 == "" && pqPubB64 == "" {
		return fmt.Errorf("no verification public keys configured")
	}
	if edPubB64 != "" {
		sig := sf.Signatures["ed25519"]
		if sig == "" {
			return fmt.Errorf("signature file missing ed25519 entry")
		}
		if err := VerifyEd25519(payload, sig, edPubB64); err != nil {
			return err
		}
	}
	if pqPubB64 != "" {
		sig := sf.Signatures["ml-dsa-65"]
		if sig == "" {
			return fmt.Errorf("signature file missing ml-dsa-65 (FIPS 204) entry")
		}
		if err := VerifyMLDSA65(payload, sig, pqPubB64); err != nil {
			return err
		}
	}
	return nil
}
