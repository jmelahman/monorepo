package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func usage() {
	fmt.Fprint(os.Stderr, `Veloverse launcher & atomic in-place updater.

Usage:
  veloverse [-- game args...]       Launch Veloverse (or install if not yet installed)
  veloverse --install               Install the latest release
  veloverse --update                Upgrade in-place to the latest release
  veloverse --check-update          Check installed vs latest release version
  veloverse --rollback              Atomically revert to the previous version
  veloverse --verify-manifest FILE  Verify a local manifest + .sig with embedded keys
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
	verifyPath := ""
	relaunch := false
	force := false
	var gameArgs []string

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			gameArgs = append(gameArgs, args[i+1:]...)
			break
		}
		switch a {
		case "--install":
			mode = "install"
		case "--update", "--upgrade":
			mode = "upgrade"
		case "--check-update", "--check":
			mode = "check"
		case "--rollback":
			mode = "rollback"
		case "--verify-manifest":
			i++
			if i >= len(args) {
				return fmt.Errorf("--verify-manifest requires a file path")
			}
			mode = "verify-manifest"
			verifyPath = args[i]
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

	// Redirect stdout/stderr via Dup3 so errors returned to main() still land in logFile.
	if logFile != "" {
		if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		_ = syscall.Dup3(int(f.Fd()), int(os.Stdout.Fd()), 0)
		_ = syscall.Dup3(int(f.Fd()), int(os.Stderr.Fd()), 0)
		_ = f.Close()
	}

	if mode == "verify-manifest" {
		if err := verifyLocalManifestFile(verifyPath); err != nil {
			return err
		}
		fmt.Printf("Verified %s with embedded launcher keys\n", verifyPath)
		return nil
	}

	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}

	switch mode {
	case "version":
		cur := readSymlinkVersion(root, "current")
		if cur == "" {
			fmt.Println("Veloverse (not installed)")
		} else {
			fmt.Printf("Veloverse %s (%s)\n", cur, filepath.Join(root, "current"))
		}
		return nil

	case "launch":
		if readSymlinkVersion(root, "current") != "" {
			return launchGame(root, gameArgs, false)
		}
		mode = "install"
	}

	// Always serialize mutating operations with a root-level installer lock, separate from the
	// running game's --lock-file.
	var installLock *os.File
	if mode == "install" || mode == "upgrade" || mode == "rollback" {
		var err error
		installLock, err = acquireLockWait(filepath.Join(root, ".install.lock"), 60*time.Second)
		if err != nil {
			return err
		}
		defer func() { releaseLock(installLock) }()
	}

	gameLock, err := acquireLockWait(lockFile, 60*time.Second)
	if err != nil {
		return err
	}
	defer func() { releaseLock(gameLock) }()

	cur := readSymlinkVersion(root, "current")

	if mode == "rollback" {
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

	url := manifestURL()
	allowLocal := devMode() && os.Getenv("VELOVERSE_ALLOW_LOCAL_HTTP") == "1"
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
		releaseLock(gameLock)
		gameLock = nil
		releaseLock(installLock)
		installLock = nil
		if relaunch {
			return launchGame(root, nil, true)
		}
		return nil
	}

	// Downgrade guard applies to both --install and --update whenever a version is already installed.
	if !force && cur != "" && !isNewerVersion(manifest.Version, cur) {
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
	partFiles, err := downloadParts(dlDir, rel.Parts, allowLocal)
	if err != nil {
		return err
	}

	// If the signed manifest carries a new static launcher binary, download & verify it too so
	// the launcher self-updates on every upgrade.
	newLauncherPath := ""
	if rel.Launcher != nil {
		dlLauncher := filepath.Join(dlDir, rel.Launcher.Name)
		client := newSecureHTTPClient(0, allowLocal)
		if err := downloadVerifiedPart(client, *rel.Launcher, dlLauncher, 1, 1); err != nil {
			return fmt.Errorf("download launcher: %w", err)
		}
		newLauncherPath = dlLauncher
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

	// Install verified new launcher (or /proc/self/exe fallback) as staging/veloverse-updater.
	launcherSrc := newLauncherPath
	if launcherSrc == "" {
		launcherSrc = "/proc/self/exe"
	}
	_ = copyFileAtomic(launcherSrc, filepath.Join(staging, "veloverse-updater"), 0o755)
	syncDir(staging)

	// Safe swap: if finalDir already exists (e.g. --force reinstall of same version), move it
	// aside BEFORE moving staging into place so `current` is never left dangling on crash.
	finalDir := filepath.Join(versionsDir, manifest.Version)
	oldAside := ""
	if _, err := os.Stat(finalDir); err == nil {
		oldAside = filepath.Join(versionsDir, fmt.Sprintf(".old-%s-%d", manifest.Version, os.Getpid()))
		_ = os.RemoveAll(oldAside)
		if err := os.Rename(finalDir, oldAside); err != nil {
			return err
		}
	}
	if err := os.Rename(staging, finalDir); err != nil {
		if oldAside != "" {
			_ = os.Rename(oldAside, finalDir)
		}
		return err
	}
	syncDir(versionsDir)

	if cur != "" && cur != manifest.Version {
		_ = flipSymlink(root, "previous", cur)
	}
	if err := flipSymlink(root, "current", manifest.Version); err != nil {
		return err
	}
	if oldAside != "" {
		_ = os.RemoveAll(oldAside)
	}
	if err := installLauncherAndDesktop(newLauncherPath, root, binDir, appDir); err != nil {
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
			if v != manifest.Version && v != keepPrev && !strings.HasPrefix(v, ".staging-") && !strings.HasPrefix(v, ".old-") {
				_ = os.RemoveAll(filepath.Join(versionsDir, v))
			}
		}
	}

	releaseLock(gameLock)
	gameLock = nil
	releaseLock(installLock)
	installLock = nil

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
