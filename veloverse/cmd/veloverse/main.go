package main

import (
	"errors"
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
  --no-gui                          Disable progress window on Windows
`)
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, errCanceled) {
			os.Exit(2)
		}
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
	noGUI := false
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
		case "--no-gui":
			noGUI = true
			os.Setenv("VELOVERSE_NO_GUI", "1") // and no dialog if the game fails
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
		if err := redirectLogFile(logFile); err != nil {
			return err
		}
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
		cur := readActiveVersion(root, "current")
		if cur == "" {
			fmt.Println("Veloverse (not installed)")
		} else {
			fmt.Printf("Veloverse %s (%s)\n", cur, filepath.Join(root, "versions", cur))
		}
		return nil

	case "launch":
		if readActiveVersion(root, "current") != "" {
			return launchGame(root, gameArgs, false)
		}
		mode = "install"
	}

	var ui progressUI = noopUI{}
	if shouldShowGUI(mode, noGUI) {
		ui = startProgressUI(mode)
		defer ui.Close()
	}

	// Always serialize mutating operations with a root-level installer lock, separate from the
	// running game's --lock-file.
	var installLock *os.File
	if mode == "install" || mode == "upgrade" || mode == "rollback" {
		ui.SetStatus("Preparing Veloverse...", "Waiting for installer lock")
		var err error
		installLock, err = acquireLockWait(filepath.Join(root, ".install.lock"), 60*time.Second)
		if err != nil {
			ui.ShowError("Veloverse", err.Error())
			return err
		}
		defer func() { releaseLock(installLock) }()
	}

	if lockFile != "" {
		ui.SetStatus("Preparing update...", "Waiting for Veloverse to close")
	}
	gameLock, err := acquireLockWait(lockFile, 60*time.Second)
	if err != nil {
		ui.ShowError("Veloverse", err.Error())
		return err
	}
	defer func() { releaseLock(gameLock) }()

	cur := readActiveVersion(root, "current")

	if mode == "rollback" {
		prev := readActiveVersion(root, "previous")
		if prev == "" {
			return fmt.Errorf("no previous version recorded in %s", root)
		}
		if prev == cur {
			return fmt.Errorf("previous version equals current (%s)", cur)
		}
		if err := setActiveVersion(root, "current", prev); err != nil {
			return err
		}
		if cur != "" {
			_ = setActiveVersion(root, "previous", cur)
		}
		fmt.Printf("Rolled back Veloverse: %s -> %s\n", cur, prev)
		return nil
	}

	if (runtime.GOOS != "linux" && runtime.GOOS != "windows") || runtime.GOARCH != "amd64" {
		return fmt.Errorf("Veloverse installer supports linux/amd64 and windows/amd64 (detected %s/%s)", runtime.GOOS, runtime.GOARCH)
	}

	url := manifestURL()
	allowLocal := devMode() && os.Getenv("VELOVERSE_ALLOW_LOCAL_HTTP") == "1"
	fmt.Printf("Checking %s...\n", url)
	ui.SetStatus("Checking for latest release...", "Verifying signed release manifest")
	ui.SetProgress(-1)
	manifest, err := fetchAndVerifyManifest(url, pubKeyEd25519(), pubKeyMLDSA65(), allowLocal)
	if err != nil {
		ui.ShowError("Veloverse", fmt.Sprintf("Could not check for updates:\n\n%v", err))
		return err
	}
	if ui.Canceled() {
		return errCanceled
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
		// A re-run of install.sh leaves a fresh launcher copy in the bin dir; link it back into
		// the install root so it finds the game wherever it runs (sandboxes resolve the link).
		if err := installLauncherAndDesktop("", root, binDir, appDir); err != nil {
			fmt.Fprintf(os.Stderr, "veloverse: warning: could not write launcher/desktop entry: %v\n", err)
		}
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

	rel, ok := manifest.Platforms[platformKey]
	if !ok {
		return fmt.Errorf("release %s does not include a %s build yet", manifest.Version, platformKey)
	}
	versionsDir := filepath.Join(root, "versions")
	dlDir := filepath.Join(root, ".download", manifest.Version)
	if err := os.MkdirAll(versionsDir, 0o755); err != nil {
		return err
	}

	needBytes := rel.TotalBytes + rel.UnpackedBytes + (512 << 20)
	if err := checkDiskSpace(root, needBytes); err != nil {
		ui.ShowError("Veloverse", err.Error())
		return err
	}

	ui.SetTitle(fmt.Sprintf("Veloverse %s", manifest.Version))
	ui.SetStatus(fmt.Sprintf("Downloading Veloverse %s...", manifest.Version), fmt.Sprintf("0 / %d parts", len(rel.Parts)))
	ui.SetProgress(0)
	fmt.Printf("Downloading Veloverse %s (%d part(s))...\n", manifest.Version, len(rel.Parts))
	partFiles, err := downloadPartsWithUI(dlDir, rel.Parts, allowLocal, manifest.Version, ui)
	if err != nil {
		if !errors.Is(err, errCanceled) {
			ui.ShowError("Veloverse", fmt.Sprintf("Download failed:\n\n%v", err))
		}
		return err
	}

	// If the signed manifest carries a new static launcher binary, download & verify it too so
	// the launcher self-updates on every upgrade.
	newLauncherPath := ""
	if rel.Launcher != nil {
		dlLauncher := filepath.Join(dlDir, rel.Launcher.Name)
		client := newSecureHTTPClient(0, allowLocal, nil)
		if err := downloadVerifiedPart(client, *rel.Launcher, dlLauncher, 1, 1); err != nil {
			ui.ShowError("Veloverse", fmt.Sprintf("Could not download launcher:\n\n%v", err))
			return fmt.Errorf("download launcher: %w", err)
		}
		newLauncherPath = dlLauncher
	}

	staging := filepath.Join(versionsDir, fmt.Sprintf(".staging-%s-%d", manifest.Version, os.Getpid()))
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		ui.ShowError("Veloverse", err.Error())
		return err
	}
	defer os.RemoveAll(staging)

	fmt.Printf("Extracting Veloverse %s...\n", manifest.Version)
	ui.SetStatus(fmt.Sprintf("Verifying & extracting Veloverse %s...", manifest.Version), "Checking archive integrity")
	ui.SetProgress(0.76)
	if err := extractPartsWithUI(partFiles, rel.ArchiveSHA256, staging, manifest.Version, ui); err != nil {
		if !errors.Is(err, errCanceled) {
			ui.ShowError("Veloverse", fmt.Sprintf("Installation failed:\n\n%v", err))
		}
		return err
	}

	ui.SetStatus(fmt.Sprintf("Finishing Veloverse %s...", manifest.Version), "Activating installed version")
	ui.SetProgress(0.99)

	// Install verified new launcher (or self executable fallback) as staging/veloverse-updater.
	launcherSrc := newLauncherPath
	if launcherSrc == "" {
		launcherSrc = selfExecutablePath()
	}
	if launcherSrc != "" {
		_ = copyFileAtomic(launcherSrc, filepath.Join(staging, updaterBinaryName()), 0o755)
	}
	syncDir(staging)

	// Safe swap: if finalDir already exists (e.g. --force reinstall of same version), move it
	// aside BEFORE moving staging into place so `current` is never left dangling on crash.
	// Retry renames briefly to tolerate Windows Defender scanning newly extracted binaries.
	renameWithRetry := func(src, dst string) error {
		var lastErr error
		for attempt := 0; attempt < 6; attempt++ {
			if err := os.Rename(src, dst); err == nil {
				return nil
			} else {
				lastErr = err
				time.Sleep(500 * time.Millisecond)
			}
		}
		return lastErr
	}
	finalDir := filepath.Join(versionsDir, manifest.Version)
	oldAside := ""
	if _, err := os.Stat(finalDir); err == nil {
		oldAside = filepath.Join(versionsDir, fmt.Sprintf(".old-%s-%d", manifest.Version, os.Getpid()))
		_ = os.RemoveAll(oldAside)
		if err := renameWithRetry(finalDir, oldAside); err != nil {
			return err
		}
	}
	if err := renameWithRetry(staging, finalDir); err != nil {
		if oldAside != "" {
			_ = renameWithRetry(oldAside, finalDir)
		}
		return err
	}
	syncDir(versionsDir)

	if cur != "" && cur != manifest.Version {
		_ = setActiveVersion(root, "previous", cur)
	}
	if err := setActiveVersion(root, "current", manifest.Version); err != nil {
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
	keepPrev := readActiveVersion(root, "previous")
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

	fmt.Printf("Installed Veloverse %s -> %s\n", manifest.Version, finalDir)
	inPath := false
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(p) == filepath.Clean(binDir) {
			inPath = true
			break
		}
	}
	if runtime.GOOS == "linux" {
		if !inPath {
			fmt.Printf("Note: %s is not in your PATH. Add it or run: %s\n", binDir, filepath.Join(binDir, "veloverse"))
		} else {
			fmt.Println("Run 'veloverse' to ride.")
		}
	}

	if relaunch {
		ui.SetStatus(fmt.Sprintf("Launching Veloverse %s...", manifest.Version), "Ready to ride")
		ui.SetProgress(1.0)
		fmt.Printf("Relaunching Veloverse %s...\n", manifest.Version)
		return launchGame(root, nil, true)
	}
	ui.SetStatus(fmt.Sprintf("Veloverse %s installed", manifest.Version), "Ready to ride")
	ui.SetProgress(1.0)
	return nil
}
