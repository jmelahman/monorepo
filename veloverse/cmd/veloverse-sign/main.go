// Pure-Go hybrid Ed25519 + NIST FIPS 204 ML-DSA-65 manifest signing tool (zero OpenSSL).
//
// Usage:
//
//	veloverse-sign keygen [--import-ed25519 PEM] [KEY_PATH]
//	veloverse-sign pubkey [KEY_PATH]
//	veloverse-sign sign   FILE [KEY_PATH]
//	veloverse-sign verify FILE [ED25519_PUB_B64 [MLDSA65_PUB_B64]]
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Veloverse/Veloverse/internal/pqc"
)

func defaultKeyPath() string {
	if v := os.Getenv("VELOVERSE_SIGN_KEY"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	pq := filepath.Join(home, ".config", "veloverse", "release-signing-pq.json")
	if _, err := os.Stat(pq); err == nil {
		return pq
	}
	return filepath.Join(home, ".config", "veloverse", "release-signing.key")
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "veloverse-sign: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: veloverse-sign {keygen|pubkey|sign|verify} ...")
	}
	switch args[0] {
	case "keygen":
		importEd := ""
		rest := args[1:]
		if len(rest) >= 2 && rest[0] == "--import-ed25519" {
			importEd = rest[1]
			rest = rest[2:]
		}
		home, _ := os.UserHomeDir()
		outPath := filepath.Join(home, ".config", "veloverse", "release-signing-pq.json")
		if len(rest) >= 1 {
			outPath = rest[0]
		}
		if _, err := os.Stat(outPath); err == nil {
			return fmt.Errorf("key already exists at %s (remove it first to regenerate)", outPath)
		}
		bundle, err := pqc.GenerateBundle(importEd)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
			return err
		}
		data, err := json.MarshalIndent(bundle, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(outPath, append(data, '\n'), 0o600); err != nil {
			return err
		}
		edPub, pqPub, err := bundle.PublicKeys()
		if err != nil {
			return err
		}
		fmt.Printf("Hybrid key bundle written to: %s (keep out of git and backed up safely)\n", outPath)
		fmt.Printf("Ed25519 public key (base64, 32 bytes):\n%s\n", edPub)
		fmt.Printf("ML-DSA-65 (FIPS 204) public key (base64, 1952 bytes):\n%s\n", pqPub)
		return nil

	case "pubkey":
		keyPath := defaultKeyPath()
		if len(args) >= 2 {
			keyPath = args[1]
		}
		b, err := pqc.LoadBundle(keyPath)
		if err != nil {
			return err
		}
		edPub, pqPub, err := b.PublicKeys()
		if err != nil {
			return err
		}
		fmt.Println(edPub)
		if pqPub != "" {
			fmt.Println(pqPub)
		}
		return nil

	case "sign":
		if len(args) < 2 {
			return fmt.Errorf("usage: veloverse-sign sign FILE [KEY_PATH]")
		}
		file := args[1]
		keyPath := defaultKeyPath()
		if len(args) >= 3 {
			keyPath = args[2]
		}
		payload, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		b, err := pqc.LoadBundle(keyPath)
		if err != nil {
			return err
		}
		sf, err := b.Sign(payload)
		if err != nil {
			return err
		}
		out, err := json.MarshalIndent(sf, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(file+".sig", append(out, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Printf("Signed %s -> %s.sig (algos:", file, file)
		for k := range sf.Signatures {
			fmt.Printf(" %s", k)
		}
		fmt.Println(")")
		return nil

	case "verify":
		if len(args) < 3 {
			return fmt.Errorf("usage: veloverse-sign verify FILE ED25519_PUB_B64 [MLDSA65_PUB_B64]")
		}
		file := args[1]
		edPub := args[2]
		pqPub := ""
		if len(args) >= 4 {
			pqPub = args[3]
		}
		payload, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		sigRaw, err := os.ReadFile(file + ".sig")
		if err != nil {
			return err
		}
		var sf pqc.SigFile
		if err := json.Unmarshal(sigRaw, &sf); err != nil {
			return err
		}
		if err := pqc.VerifySigFile(payload, &sf, edPub, pqPub); err != nil {
			return err
		}
		if pqPub != "" {
			fmt.Println("Hybrid Ed25519 + ML-DSA-65 (FIPS 204) Signature Verified Successfully")
		} else {
			fmt.Println("Ed25519 Signature Verified Successfully")
		}
		return nil

	default:
		return fmt.Errorf("unknown command %q (expected keygen|pubkey|sign|verify)", args[0])
	}
}
