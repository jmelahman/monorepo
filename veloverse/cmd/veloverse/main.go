package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func usage() {
	fmt.Fprint(os.Stderr, `Veloverse launcher & atomic in-place updater.

Usage:
  veloverse [game args...]          Launch Veloverse (or install if not yet installed)
  veloverse --install               Install the latest release
  veloverse --update                Upgrade in-place to the latest release
  veloverse --check-update          Check installed vs latest release version
  veloverse --rollback              Atomically revert to the previous version
  veloverse --version               Print installed version

Options (for --install / --update / --rollback):
  --dir DIR                         Install root (default: ~/.local/share/veloverse)
  --lock-file FILE                  Wait for running game flock before swapping
  --log FILE                        Append updater output to FILE
  --relaunch                        Relaunch Veloverse after upgrading
  --force                           Allow reinstalling same or older version
`)
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "veloverse: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	mode := "launch"
	root := defaultInstallRoot()
	binDir := defaultBinDir()
	appDir := defaultAppDir()
	lockFile := ""
	logFile := ""
	relaunch := false
	force := false
	var gameArgs []string

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--install":
			mode = "install"
		case "--update", "--upgrade":
			mode = "upgrade"
		case "--check-update", "--check":
			mode = "check"
		case "--rollback":
			mode = "rollback"
		case "--version":
			mode = "version"
		case "--relaunch":
			relaunch = true
		case "--force":
			force = true
		case "--dir":
			i++
			if i >= len(args) {
				return fmt.Errorf("--dir requires a path")
			}
			root = filepath.Clean(args[i])
		case "--lock-file":
			i++
			if i >= len(args) {
				return fmt.Errorf("--lock-file requires a path")
			}
			lockFile = args[i]
		case "--log":
			i++
			if i >= len(args) {
				return fmt.Errorf("--log requires a path")
			}
			logFile = args[i]
		case "-h", "--help":
			if mode == "launch" && len(args) == 1 {
				usage()
				return nil
			}
			gameArgs = append(gameArgs, a)
		default:
			gameArgs = append(gameArgs, a)
		}
	}

	if logFile != "" {
		if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		os.Stdout = f
		os.Stderr = f
	}

	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}

	cur := readSymlinkVersion(root, "current")

	switch mode {
	case "version":
		if cur == "" {
			fmt.Println("Veloverse (not installed)")
		} else {
			fmt.Printf("Veloverse %s (%s)\n", cur, filepath.Join(root, "current"))
		}
		return nil

	case "launch":
		if cur != "" {
			return launchGame(root, gameArgs, false)
		}
		// First run with no install yet: fall through to install!
		mode = "install"

	case "rollback":
		lf, err := acquireLockWait(lockFile, 60*time.Second)
		if err != nil {
			return err
		}
		defer releaseLock(lf)
		prev := readSymlinkVersion(root, "previous")
		if prev == "" {
			return fmt.Errorf("no previous version recorded in %s", filepath.Join(root, "previous"))
		}
		if prev == cur {
			return fmt.Errorf("previous version equals current (%s)", cur)
		}
		if err := flipSymlink(root, "current", prev); err != nil {
			return err
		}
		if cur != "" {
			_ = flipSymlink(root, "previous", cur)
		}
		fmt.Printf("Rolled back Veloverse: %s -> %s\n", cur, prev)
		return nil
	}

	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return fmt.Errorf("Veloverse installer currently supports linux/amd64 (detected %s/%s)", runtime.GOOS, runtime.GOARCH)
	}

	lf, err := acquireLockWait(lockFile, 60*time.Second)
	if err != nil {
		return err
	}
	defer releaseLock(lf)

	url := manifestURL()
	allowLocal := os.Getenv("VELOVERSE_ALLOW_LOCAL_HTTP") == "1"
	fmt.Printf("Checking %s...\n", url)
	manifest, err := fetchAndVerifyManifest(url, pubKeyEd25519(), pubKeyMLDSA65(), allowLocal)
	if err != nil {
		return err
	}

	if mode == "check" {
		if cur == "" {
			fmt.Println("Installed: none")
		} else {
			fmt.Printf("Installed: %s\n", cur)
		}
		fmt.Printf("Latest:    %s\n", manifest.Version)
		if manifest.NotesURL != "" {
			fmt.Printf("Notes:     %s\n", manifest.NotesURL)
		}
		return nil
	}

	if !force && cur != "" && cur == manifest.Version {
		fmt.Printf("Veloverse %s is already installed at %s.\n", manifest.Version, filepath.Join(root, "current"))
		releaseLock(lf)
		lf = nil
		if relaunch {
			return launchGame(root, nil, true)
		}
		return nil
	}

	if mode == "upgrade" && !force && cur != "" && !isNewerVersion(manifest.Version, cur) {
		return fmt.Errorf("refusing to downgrade from %s to %s (pass --force to override)", cur, manifest.Version)
	}

	rel := manifest.Platforms["linux-x86_64"]
	versionsDir := filepath.Join(root, "versions")
	dlDir := filepath.Join(root, ".download", manifest.Version)
	if err := os.MkdirAll(versionsDir, 0o755); err != nil {
		return err
	}

	needBytes := rel.TotalBytes + rel.UnpackedBytes + (512 << 20)
	if err := checkDiskSpace(root, needBytes); err != nil {
		return err
	}

	fmt.Printf("Downloading Veloverse %s (%d part(s))...\n", manifest.Version, len(rel.Parts))
	partFiles, err := downloadParts(dlDir, rel.Parts)
	if err != nil {
		return err
	}

	staging := filepath.Join(versionsDir, fmt.Sprintf(".staging-%s-%d", manifest.Version, os.Getpid()))
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	fmt.Printf("Extracting Veloverse %s...\n", manifest.Version)
	if err := extractParts(partFiles, rel.ArchiveSHA256, staging); err != nil {
		return err
	}

	// Copy the static launcher into the version directory as `veloverse-updater` so in-game upgrades
	// always have a self-contained static binary beside the install.
	if exe, err := os.Executable(); err == nil {
		_ = copyFileAtomic(exe, filepath.Join(staging, "veloverse-updater"), 0o755)
	}

	finalDir := filepath.Join(versionsDir, manifest.Version)
	_ = os.RemoveAll(finalDir)
	if err := os.Rename(staging, finalDir); err != nil {
		return err
	}

	if cur != "" && cur != manifest.Version {
		_ = flipSymlink(root, "previous", cur)
	}
	if err := flipSymlink(root, "current", manifest.Version); err != nil {
		return err
	}
	if err := installSelfAndDesktop(root, binDir, appDir); err != nil {
		fmt.Fprintf(os.Stderr, "veloverse: warning: could not write launcher/desktop entry: %v\n", err)
	}

	_ = os.RemoveAll(dlDir)
	_ = os.Remove(filepath.Join(root, ".download"))

	// Prune versions other than current and previous.
	keepPrev := readSymlinkVersion(root, "previous")
	if entries, err := os.ReadDir(versionsDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			v := e.Name()
			if v != manifest.Version && v != keepPrev && !strings.HasPrefix(v, ".staging-") {
				_ = os.RemoveAll(filepath.Join(versionsDir, v))
			}
		}
	}

	releaseLock(lf)
	lf = nil

	fmt.Printf("Installed Veloverse %s -> %s\n", manifest.Version, filepath.Join(root, "current"))
	if !strings.Contains(":"+os.Getenv("PATH")+":", ":"+binDir+":") {
		fmt.Printf("Note: %s is not in your PATH. Add it or run: %s\n", binDir, filepath.Join(binDir, "veloverse"))
	} else {
		fmt.Println("Run 'veloverse' to ride.")
	}

	if relaunch {
		fmt.Printf("Relaunching Veloverse %s...\n", manifest.Version)
		return launchGame(root, nil, true)
	}
	return nil
}
