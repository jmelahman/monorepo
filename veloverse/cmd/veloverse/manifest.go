package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Veloverse/Veloverse/internal/pqc"
)

const defaultManifestURL = "https://github.com/Veloverse/Veloverse/releases/latest/download/latest.json"

// Enabled only in `go test` or `-tags dev` builds so production binaries cannot have
// signature verification or manifest URLs hijacked via environment variables.
var allowDevOverrides = false

// 32-byte Ed25519 release signing public key (not a secret).
var embeddedPubKeyEd25519Bytes = []byte{
	0x60, 0xec, 0x39, 0x6c, 0x4c, 0x53, 0xff, 0x53,
	0x97, 0x29, 0x90, 0xbc, 0xdc, 0x40, 0x94, 0xac,
	0x42, 0x2d, 0xb5, 0x91, 0x4d, 0x97, 0x8c, 0x9e,
	0x7b, 0x7f, 0x90, 0x67, 0xdb, 0x5b, 0x22, 0x7f,
}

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
	Launcher      *Part  `json:"launcher,omitempty"`
	Parts         []Part `json:"parts"`
}

type Part struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

func devMode() bool {
	return allowDevOverrides || testing.Testing()
}

func manifestURL() string {
	if devMode() {
		if v := os.Getenv("VELOVERSE_MANIFEST_URL"); v != "" {
			return v
		}
	}
	return defaultManifestURL
}

func pubKeyEd25519() string {
	if devMode() {
		if v, ok := os.LookupEnv("VELOVERSE_PUBKEY_ED25519"); ok {
			return v
		}
	}
	return base64.StdEncoding.EncodeToString(embeddedPubKeyEd25519Bytes)
}

func pubKeyMLDSA65() string {
	if devMode() {
		if v, ok := os.LookupEnv("VELOVERSE_PUBKEY_MLDSA65"); ok {
			return v
		}
	}
	if len(embeddedPubKeyMLDSA65Bytes) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(embeddedPubKeyMLDSA65Bytes)
}

func newSecureHTTPClient(timeout time.Duration, allowLocalHTTP bool, onGitHubURL func(*url.URL)) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			u := req.URL
			if u.Scheme == "https" {
				if onGitHubURL != nil && strings.EqualFold(u.Hostname(), "github.com") {
					cp := *u
					cp.RawQuery = ""
					cp.Fragment = ""
					onGitHubURL(&cp)
				}
				return nil
			}
			if allowLocalHTTP && u.Scheme == "http" && u.Hostname() == "127.0.0.1" {
				if onGitHubURL != nil {
					cp := *u
					cp.RawQuery = ""
					cp.Fragment = ""
					onGitHubURL(&cp)
				}
				return nil
			}
			return fmt.Errorf("refusing insecure redirect to %s", u.Redacted())
		},
	}
}

func fetchBytesWithURL(client *http.Client, rawURL string, maxBytes int64) ([]byte, *url.URL, error) {
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, nil, fmt.Errorf("response from %s exceeds %d bytes", rawURL, maxBytes)
	}
	return data, resp.Request.URL, nil
}

func fetchAndVerifyManifest(rawURL, edPub, pqPub string, allowLocalHTTP bool) (*Manifest, error) {
	if edPub == "" {
		return nil, fmt.Errorf("Ed25519 verification key is empty (failing closed)")
	}
	// Track the last github.com URL before redirecting to the signed CDN (release-assets.githubusercontent.com)
	// so appending ".sig" resolves the exact same release tag without corrupting CDN query params.
	var resolvedBaseURL *url.URL
	client := newSecureHTTPClient(30*time.Second, allowLocalHTTP, func(u *url.URL) {
		resolvedBaseURL = u
	})
	raw, _, err := fetchBytesWithURL(client, rawURL, 1<<20)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}

	sigBase := rawURL
	if resolvedBaseURL != nil {
		sigBase = resolvedBaseURL.String()
	}
	sigURL := sigBase + ".sig"
	sigRaw, _, err := fetchBytesWithURL(client, sigURL, 256<<10)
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

	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if err := validateManifest(&m, allowLocalHTTP); err != nil {
		return nil, err
	}
	return &m, nil
}

// verifyLocalManifestFile verifies a local manifest + .sig against the launcher's embedded keys.
func verifyLocalManifestFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sigRaw, err := os.ReadFile(path + ".sig")
	if err != nil {
		return err
	}
	var sf pqc.SigFile
	if err := json.Unmarshal(sigRaw, &sf); err != nil {
		return fmt.Errorf("parse signature: %w", err)
	}
	if err := pqc.VerifySigFile(raw, &sf, pubKeyEd25519(), pubKeyMLDSA65()); err != nil {
		return err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("parse manifest: %w", err)
	}
	return validateManifest(&m, false)
}

func validatePart(p Part, allowLocalHTTP bool) error {
	if !partNameRe.MatchString(p.Name) {
		return fmt.Errorf("invalid part name %q", p.Name)
	}
	if p.Bytes <= 0 {
		return fmt.Errorf("invalid byte size %d for part %q", p.Bytes, p.Name)
	}
	if !strings.HasPrefix(p.URL, "https://") &&
		!(allowLocalHTTP && strings.HasPrefix(p.URL, "http://127.0.0.1:")) {
		return fmt.Errorf("unsafe part URL %q", p.URL)
	}
	if !sha256Re.MatchString(p.SHA256) {
		return fmt.Errorf("invalid sha256 for part %q", p.Name)
	}
	return nil
}

func validateManifest(m *Manifest, allowLocalHTTP bool) error {
	if m.Format != 1 {
		return fmt.Errorf("unsupported manifest format %d", m.Format)
	}
	if !versionRe.MatchString(m.Version) {
		return fmt.Errorf("invalid manifest version %q", m.Version)
	}
	if len(m.Platforms) == 0 {
		return fmt.Errorf("manifest has no platforms")
	}
	for plat, rel := range m.Platforms {
		if len(rel.Parts) == 0 {
			return fmt.Errorf("manifest platform %q has no parts", plat)
		}
		if rel.ArchiveSHA256 != "" && !sha256Re.MatchString(rel.ArchiveSHA256) {
			return fmt.Errorf("invalid archive_sha256 %q for %s", rel.ArchiveSHA256, plat)
		}
		if rel.Launcher != nil {
			if err := validatePart(*rel.Launcher, allowLocalHTTP); err != nil {
				return fmt.Errorf("%s launcher: %w", plat, err)
			}
		}
		seen := make(map[string]struct{}, len(rel.Parts))
		for _, p := range rel.Parts {
			if err := validatePart(p, allowLocalHTTP); err != nil {
				return err
			}
			if _, dup := seen[p.Name]; dup {
				return fmt.Errorf("duplicate part name %q", p.Name)
			}
			seen[p.Name] = struct{}{}
		}
	}
	return nil
}
