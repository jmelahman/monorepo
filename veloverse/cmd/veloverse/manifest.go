package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Veloverse/Veloverse/internal/pqc"
)

const defaultManifestURL = "https://github.com/Veloverse/Veloverse/releases/latest/download/latest.json"

// 32-byte Ed25519 release signing public key (not a secret).
var embeddedPubKeyEd25519Bytes = []byte{
	0x60, 0xec, 0x39, 0x6c, 0x4c, 0x53, 0xff, 0x53,
	0x97, 0x29, 0x90, 0xbc, 0xdc, 0x40, 0x94, 0xac,
	0x42, 0x2d, 0xb5, 0x91, 0x4d, 0x97, 0x8c, 0x9e,
	0x7b, 0x7f, 0x90, 0x67, 0xdb, 0x5b, 0x22, 0x7f,
}

// 1952-byte NIST FIPS 204 ML-DSA-65 release signing public key (set once generated with
// `veloverse-sign keygen --import-ed25519 ~/.config/veloverse/release-signing.key`).
var embeddedPubKeyMLDSA65Bytes []byte

type Manifest struct {
	Format    int                        `json:"format"`
	Version   string                     `json:"version"`
	Tag       string                     `json:"tag"`
	NotesURL  string                     `json:"notes_url"`
	Platforms map[string]PlatformRelease `json:"platforms"`
}

type PlatformRelease struct {
	Archive       string `json:"archive"`
	ArchiveSHA256 string `json:"archive_sha256"`
	TotalBytes    int64  `json:"total_bytes"`
	UnpackedBytes int64  `json:"unpacked_bytes"`
	Parts         []Part `json:"parts"`
}

type Part struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

func manifestURL() string {
	if v := os.Getenv("VELOVERSE_MANIFEST_URL"); v != "" {
		return v
	}
	return defaultManifestURL
}

func pubKeyEd25519() string {
	if v, ok := os.LookupEnv("VELOVERSE_PUBKEY_ED25519"); ok {
		return v
	}
	return base64.StdEncoding.EncodeToString(embeddedPubKeyEd25519Bytes)
}

func pubKeyMLDSA65() string {
	if v, ok := os.LookupEnv("VELOVERSE_PUBKEY_MLDSA65"); ok {
		return v
	}
	if len(embeddedPubKeyMLDSA65Bytes) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(embeddedPubKeyMLDSA65Bytes)
}

func fetchBytes(client *http.Client, url string, maxBytes int64) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, url)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response from %s exceeds %d bytes", url, maxBytes)
	}
	return data, nil
}

func fetchAndVerifyManifest(url, edPub, pqPub string, allowLocalHTTP bool) (*Manifest, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	raw, err := fetchBytes(client, url, 1<<20)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}
	if edPub != "" || pqPub != "" {
		sigRaw, err := fetchBytes(client, url+".sig", 256<<10)
		if err != nil {
			return nil, fmt.Errorf("fetch manifest signature: %w", err)
		}
		var sf pqc.SigFile
		if err := json.Unmarshal(sigRaw, &sf); err != nil {
			return nil, fmt.Errorf("parse manifest signature: %w", err)
		}
		if err := pqc.VerifySigFile(raw, &sf, edPub, pqPub); err != nil {
			return nil, err
		}
	}

	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if err := validateManifest(&m, allowLocalHTTP); err != nil {
		return nil, err
	}
	return &m, nil
}

func validateManifest(m *Manifest, allowLocalHTTP bool) error {
	if !versionRe.MatchString(m.Version) {
		return fmt.Errorf("invalid manifest version %q", m.Version)
	}
	rel, ok := m.Platforms["linux-x86_64"]
	if !ok || len(rel.Parts) == 0 {
		return fmt.Errorf("manifest has no linux-x86_64 parts")
	}
	if rel.ArchiveSHA256 != "" && !sha256Re.MatchString(rel.ArchiveSHA256) {
		return fmt.Errorf("invalid archive_sha256 %q", rel.ArchiveSHA256)
	}
	for _, p := range rel.Parts {
		if !partNameRe.MatchString(p.Name) {
			return fmt.Errorf("invalid part name %q", p.Name)
		}
		if !strings.HasPrefix(p.URL, "https://") &&
			!(allowLocalHTTP && strings.HasPrefix(p.URL, "http://127.0.0.1:")) {
			return fmt.Errorf("unsafe part URL %q", p.URL)
		}
		if !sha256Re.MatchString(p.SHA256) {
			return fmt.Errorf("invalid sha256 for part %q", p.Name)
		}
	}
	return nil
}
