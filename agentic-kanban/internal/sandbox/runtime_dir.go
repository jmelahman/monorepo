package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/harness"
)

// userRuntimeRoot holds each logged-in user's runtime directory. A read-only
// mount doesn't stop a process from connecting to a socket, and the ones here
// control the host: the D-Bus session bus and systemd/private start units
// outside the sandbox, and podman, docker and the compositor's IPC run
// commands.
const userRuntimeRoot = "/run/user"

// runtimeMasks returns the directories covered with an empty tmpfs, and the
// runtime directories to recreate inside them. userRuntimeRoot is masked as a
// whole so a runtime directory mounted after the sandbox started stays hidden
// too. Both are empty on a machine without runtime directories.
func runtimeMasks() (masks, dirs []string) {
	if isRealDir(userRuntimeRoot) {
		masks = append(masks, userRuntimeRoot)
		if own := filepath.Join(userRuntimeRoot, strconv.Itoa(os.Getuid())); isRealDir(own) {
			dirs = append(dirs, own)
		}
	}
	dir := serverRuntimeDir()
	switch {
	case dir == "" || dir == "/":
	case within(dir, userRuntimeRoot):
		if dir != userRuntimeRoot && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	default:
		masks = append(masks, dir)
	}
	return masks, dirs
}

// runtimeDirArgs returns the bwrap arguments that hide the runtime directory,
// leaving a private writable one with only what commit signing needs: the SSH
// agent's socket and gpg-agent's directory. They go before the other binds, so
// [sandbox].ro_binds can expose another socket on purpose.
func runtimeDirArgs() []string {
	masks, dirs := runtimeMasks()
	var args []string
	for _, m := range masks {
		args = append(args, "--tmpfs", m)
	}
	for _, d := range dirs {
		args = append(args, "--dir", d)
	}
	masked := func(p string) bool {
		return slices.ContainsFunc(masks, func(m string) bool { return p != m && within(p, m) })
	}
	for _, d := range append(slices.Clone(masks), dirs...) {
		if gnupg := filepath.Join(d, "gnupg"); d != userRuntimeRoot && isRealDir(gnupg) {
			args = append(args, "--ro-bind-try", gnupg, gnupg)
		}
	}
	// Only the server's own SSH_AUTH_SOCK: Spec.Env carries board variables,
	// which must not be able to name another socket here.
	if sock := os.Getenv("SSH_AUTH_SOCK"); filepath.IsAbs(sock) {
		// The mount point is inside the mask, where no symlink survives.
		if parent, err := filepath.EvalSymlinks(filepath.Dir(sock)); err == nil {
			dest := filepath.Join(parent, filepath.Base(sock))
			src, err := filepath.EvalSymlinks(dest)
			if err == nil && masked(dest) && isSocket(src) {
				// -try: the agent may exit before bwrap mounts it.
				args = append(args, "--ro-bind-try", src, dest)
			}
		}
	}
	return args
}

// secretServiceName is the only D-Bus name a filtered session bus lets
// through.
const secretServiceName = "org.freedesktop.secrets"

// secretBusScript starts a filtering D-Bus proxy on the host and then becomes
// bwrap, keeping its pid. The proxy reports on fd 3 when it listens, and exits
// when the last reader of that pipe, bwrap, is gone. It ignores the terminal's
// signals, which reach its process group too. Until the handover the shell
// only notes them, so a hangup during start-up leaves nothing behind. fd 4
// keeps the pipe open at both ends until each side has its own. If the proxy
// can't start, the sandbox runs without a bus. Tools are absolute paths because
// this runs outside the sandbox with an environment that board variables can
// set.
const secretBusScript = `_kb_dir=$1 _kb_src=$2 _kb_proxy=$3 _kb_mkdir=$4 _kb_mkfifo=$5 _kb_head=$6 _kb_rm=$7 _kb_sig=
shift 7
trap '_kb_sig=1' HUP INT QUIT TERM
if "$_kb_mkdir" -m 700 "$_kb_dir" && "$_kb_mkfifo" "$_kb_dir/ready"; then
	exec 4<>"$_kb_dir/ready"
	(
		(
			trap '' HUP INT QUIT TERM
			exec 3>"$_kb_dir/ready" 4<&-
			"$_kb_proxy" --fd=3 "$_kb_src" "$_kb_dir/bus" --filter --talk=` + secretServiceName + `
			"$_kb_rm" -rf "$_kb_dir"
		) &
	) </dev/null >/dev/null 2>&1
	exec 3<"$_kb_dir/ready" 4<&-
	"$_kb_head" -c 1 <&3 >/dev/null
else
	exec 3</dev/null
fi
if [ -n "$_kb_sig" ]; then
	exec 3<&-
	"$_kb_rm" -rf "$_kb_dir"
	exit 129
fi
trap - HUP INT QUIT TERM
exec "$@"
`

// secretBus describes the filtered session bus of one sandboxed process.
type secretBus struct {
	prefix []string // the script, its arguments and bwrap's path
	args   []string // bwrap arguments that mount the filtered socket
}

// needsSecretService reports whether argv runs Antigravity. It keeps its login
// in the desktop keyring, which it reaches over the session bus; without one
// it is signed out.
func (s *Sandbox) needsSecretService(argv []string) bool {
	return s.Spec.SecretService || (len(argv) > 0 && filepath.Base(argv[0]) == "agy")
}

// newSecretBus returns nil when the host has no session bus or something the
// proxy needs is missing. The unfiltered bus is never used instead.
func newSecretBus() *secretBus {
	runtime := serverRuntimeDir()
	if runtime == "" || runtime == "/" {
		return nil
	}
	bus := filepath.Join(runtime, "bus")
	if !isSocket(bus) {
		return nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && within(runtime, filepath.Clean(home)) {
		return nil // hidden by the home mount
	}
	proxy, err := busProxyPath()
	if err != nil {
		log.Printf("sandbox: no keyring access, so Antigravity (agy) may be signed out: %v", err)
		return nil
	}
	tools := make([]string, 0, 6)
	for _, name := range []string{"sh", "mkdir", "mkfifo", "head", "rm", "bwrap"} {
		p, err := exec.LookPath(name)
		if err != nil {
			log.Printf("sandbox: no keyring access: %v", err)
			return nil
		}
		tools = append(tools, p)
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	// In the real runtime directory, which the sandbox can't see.
	dir := filepath.Join(runtime, "kanban-bus-"+hex.EncodeToString(id))
	return &secretBus{
		prefix: slices.Concat(
			[]string{tools[0], "-c", secretBusScript, "kanban-bus", dir, "unix:path=" + escapeBusPath(bus), proxy},
			tools[1:],
		),
		args: []string{"--ro-bind-try", filepath.Join(dir, "bus"), bus, "--sync-fd", "3"},
	}
}

// busProxyPath finds xdg-dbus-proxy next to the pinned agent CLIs, where the
// flake's agents package puts it, or on PATH.
func busProxyPath() (string, error) {
	const name = "xdg-dbus-proxy"
	if dir := harness.AgentsBinDir(); dir != "" {
		if p := filepath.Join(dir, name); checkExecutable(p) == nil {
			return p, nil
		}
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("find the D-Bus filter: %w", err)
	}
	return p, nil
}

// escapeBusPath percent-encodes a path for a D-Bus address.
func escapeBusPath(p string) string {
	var b strings.Builder
	for _, c := range []byte(p) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte(`-_/.\`, c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02x", c)
		}
	}
	return b.String()
}

// serverRuntimeDir is the server's XDG_RUNTIME_DIR with symlinks resolved, or
// "" when it is unset or missing.
func serverRuntimeDir() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return ""
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil || !isRealDir(dir) {
		return ""
	}
	return dir
}

func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

func isRealDir(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.IsDir()
}

func isSocket(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode()&os.ModeSocket != 0
}
