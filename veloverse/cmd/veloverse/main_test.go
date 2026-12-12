package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Veloverse/Veloverse/internal/pqc"
	"github.com/ulikunitz/xz"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		cand, cur string
		want      bool
	}{
		{"1.0.0", "0.9.0", true},
		{"1.0.0", "1.0.0-rc.1", true},
		{"1.0.0-rc.10", "1.0.0-rc.2", true},
		{"1.0.0+abc", "0.9.0", true},
		{"0.9.0", "1.0.0", false},
		{"1.0.0", "1.0.0", false},
		{"1.0.0-rc.1", "1.0.0", false},
		{"not-a-ver", "0.9.0", false},
	}
	for _, tc := range cases {
		if got := isNewerVersion(tc.cand, tc.cur); got != tc.want {
			t.Errorf("isNewerVersion(%q, %q) = %v, want %v", tc.cand, tc.cur, got, tc.want)
		}
	}
}

func TestValidateManifestRejectsUnsafe(t *testing.T) {
	good := Manifest{
		Format:  1,
		Version: "0.9.0",
		Platforms: map[string]PlatformRelease{
			"linux-x86_64": {
				Parts: []Part{{
					Name:   "Veloverse-v0.9.0.tar.xz.part-aa",
					URL:    "https://github.com/Veloverse/Veloverse/releases/download/v0.9.0/p",
					SHA256: hex.EncodeToString(make([]byte, 32)),
					Bytes:  10,
				}},
			},
		},
	}
	if err := validateManifest(&good, false); err != nil {
		t.Fatalf("expected valid manifest, got %v", err)
	}

	badVer := good
	badVer.Version = "../../etc"
	if err := validateManifest(&badVer, false); err == nil {
		t.Error("expected error for path-traversal version")
	}

	badURL := good
	badURL.Platforms = map[string]PlatformRelease{
		"linux-x86_64": {Parts: []Part{{Name: "p", URL: "http://evil.example/p", SHA256: good.Platforms["linux-x86_64"].Parts[0].SHA256}}},
	}
	if err := validateManifest(&badURL, false); err == nil {
		t.Error("expected error for non-HTTPS URL")
	}
}

func makeFakeTarXZ(t *testing.T, ver string) []byte {
	t.Helper()
	var buf bytes.Buffer
	xzw, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(xzw)
	content := []byte("#!/bin/sh\necho " + ver + "\n")
	hdr := &tar.Header{
		Name: fmt.Sprintf("Veloverse-v%s-linux-x86_64/Veloverse.sh", ver),
		Mode: 0o755,
		Size: int64(len(content)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := xzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestEndToEndInstallUpgradeRollback(t *testing.T) {
	bundle, err := pqc.GenerateBundle("")
	if err != nil {
		t.Fatal(err)
	}
	edPubB64, pqPubB64, err := bundle.PublicKeys()
	if err != nil {
		t.Fatal(err)
	}

	www := t.TempDir()
	srv := httptest.NewServer(http.FileServer(http.Dir(www)))
	defer srv.Close()

	publish := func(ver string) {
		archive := makeFakeTarXZ(t, ver)
		archSum := sha256.Sum256(archive)
		mid := len(archive) / 2
		chunks := [][]byte{archive[:mid], archive[mid:]}
		var parts []Part
		for i, c := range chunks {
			name := fmt.Sprintf("Veloverse-v%s.tar.xz.part-a%c", ver, 'a'+i)
			if err := os.WriteFile(filepath.Join(www, name), c, 0o644); err != nil {
				t.Fatal(err)
			}
			s := sha256.Sum256(c)
			parts = append(parts, Part{
				Name:   name,
				URL:    srv.URL + "/" + name,
				SHA256: hex.EncodeToString(s[:]),
				Bytes:  int64(len(c)),
			})
		}
		m := Manifest{
			Format:   1,
			Version:  ver,
			Tag:      "v" + ver,
			NotesURL: "https://github.com/Veloverse/Veloverse/releases/tag/v" + ver,
			Platforms: map[string]PlatformRelease{
				"linux-x86_64": {
					Archive:       fmt.Sprintf("Veloverse-v%s.tar.xz", ver),
					ArchiveSHA256: hex.EncodeToString(archSum[:]),
					TotalBytes:    int64(len(archive)),
					UnpackedBytes: 4096,
					Parts:         parts,
				},
			},
		}
		mBytes, _ := json.MarshalIndent(m, "", "  ")
		sf, err := bundle.Sign(mBytes)
		if err != nil {
			t.Fatal(err)
		}
		sfBytes, _ := json.MarshalIndent(sf, "", "  ")
		_ = os.WriteFile(filepath.Join(www, "latest.json"), mBytes, 0o644)
		_ = os.WriteFile(filepath.Join(www, "latest.json.sig"), sfBytes, 0o644)
	}

	home := t.TempDir()
	root := filepath.Join(home, "veloverse")
	t.Setenv("VELOVERSE_MANIFEST_URL", srv.URL+"/latest.json")
	t.Setenv("VELOVERSE_PUBKEY_ED25519", edPubB64)
	t.Setenv("VELOVERSE_PUBKEY_MLDSA65", pqPubB64)
	t.Setenv("VELOVERSE_ALLOW_LOCAL_HTTP", "1")
	t.Setenv("VELOVERSE_HOME", root)
	t.Setenv("VELOVERSE_BIN_DIR", filepath.Join(home, "bin"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "share"))

	// 1. Fresh install 0.9.0
	publish("0.9.0")
	if err := run([]string{"--install"}); err != nil {
		t.Fatalf("install 0.9.0 failed: %v", err)
	}
	if got := readActiveVersion(root, "current"); got != "0.9.0" {
		t.Fatalf("current = %q, want 0.9.0", got)
	}

	// 2. Upgrade to 1.0.0
	publish("1.0.0")
	if err := run([]string{"--update"}); err != nil {
		t.Fatalf("upgrade 1.0.0 failed: %v", err)
	}
	if got := readActiveVersion(root, "current"); got != "1.0.0" {
		t.Fatalf("current = %q, want 1.0.0", got)
	}
	if got := readActiveVersion(root, "previous"); got != "0.9.0" {
		t.Fatalf("previous = %q, want 0.9.0", got)
	}

	// 2b. Re-running install.sh drops a plain launcher copy in the bin dir; --install with the
	// same version must link it back into the install root.
	binLauncher := filepath.Join(home, "bin", "veloverse")
	_ = os.Remove(binLauncher)
	if err := os.WriteFile(binLauncher, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--install"}); err != nil {
		t.Fatalf("reinstall 1.0.0 failed: %v", err)
	}
	if got, err := filepath.EvalSymlinks(binLauncher); err != nil || got != filepath.Join(root, "veloverse") {
		t.Fatalf("bin launcher resolves to %q (%v), want %s", got, err, filepath.Join(root, "veloverse"))
	}

	// 3. Downgrade guard rejects 0.9.0
	publish("0.9.0")
	if err := run([]string{"--update"}); err == nil {
		t.Fatal("expected downgrade guard error")
	}

	// 4. Atomic rollback to 0.9.0
	if err := run([]string{"--rollback"}); err != nil {
		t.Fatalf("rollback failed: %v", err)
	}
	if got := readActiveVersion(root, "current"); got != "0.9.0" {
		t.Fatalf("after rollback current = %q, want 0.9.0", got)
	}
}

func TestExtractPartsRejectsSymlinkEscape(t *testing.T) {
	var buf bytes.Buffer
	xzw, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(xzw)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "Veloverse-v1.0.0/escape",
		Typeflag: tar.TypeSymlink,
		Linkname: "/etc/passwd",
	}); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = xzw.Close()

	part := filepath.Join(t.TempDir(), "evil.part-aa")
	if err := os.WriteFile(part, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractParts([]string{part}, "", t.TempDir()); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
}
