package sandbox

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// dialArg makes the test binary connect to each socket named after it, so a
// sandboxed process can try them.
const dialArg = "kanban-test-dial"

func dialSockets(paths []string) int {
	for _, p := range paths {
		conn, err := net.Dial("unix", p)
		if err != nil {
			fmt.Printf("%s: hidden\n", p)
			continue
		}
		_ = conn.Close()
		fmt.Printf("%s: open\n", p)
	}
	return 0
}

// runtimeFixture points the server at a runtime directory of fake sockets, so
// no test reaches the real session bus or user manager. It returns the
// directory and a copy of the test binary the sandbox can see.
func runtimeFixture(t *testing.T) (dir, dialer string) {
	t.Helper()
	if err := Available(); err != nil {
		t.Skipf("bwrap not available: %v", err)
	}
	if out, err := exec.Command("bwrap", "--unshare-pid", "--ro-bind", "/", "/", "true").CombinedOutput(); err != nil {
		t.Skipf("bwrap cannot run in this environment: %v: %s", err, out)
	}
	base := ""
	for _, candidate := range []string{"/dev/shm", "/var/tmp"} {
		//nolint:usetesting // bwrap mounts a private /tmp, so the fixtures must live outside it.
		if d, err := os.MkdirTemp(candidate, "kanban-run-*"); err == nil {
			base = d
			break
		}
	}
	if base == "" {
		t.Skip("no writable temp dir outside /tmp for bwrap test")
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	dir = filepath.Join(base, "run")
	home := filepath.Join(base, "home")
	for _, d := range []string{dir, home} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	dialer = filepath.Join(base, "dialer")
	dst, err := os.OpenFile(dialer, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", "/tmp")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "bus"))
	t.Setenv("KANBAN_AGENTS_BIN", "")
	return dir, dialer
}

func listenUnix(t *testing.T, path string, serve func(net.Conn)) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				if serve != nil {
					serve(c)
				}
			}()
		}
	}()
}

func startBus(t *testing.T, dir string) {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not installed")
	}
	bus := filepath.Join(dir, "bus")
	// Its own config: no service directories, so nothing can be activated.
	conf := filepath.Join(t.TempDir(), "bus.conf")
	writeTestFile(t, conf, `<busconfig><type>session</type><listen>unix:path=`+bus+`</listen>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow own="*"/><allow eavesdrop="true"/></policy></busconfig>`)
	startProcess(t, daemon, "--config-file="+conf, "--nofork", "--nopidfile")
	waitFor(t, "the temporary bus", func() bool { return isSocket(bus) })
}

func startProcess(t *testing.T, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestSandboxHidesRuntimeSockets(t *testing.T) {
	dir, dialer := runtimeFixture(t)
	startBus(t, dir)
	hidden := []string{"systemd/private", "systemd/io.systemd.Manager", "podman/podman.sock", "docker.sock", "wayland-1", "sway-ipc.sock", "pipewire-0"}
	socks := make([]string, 0, len(hidden)+1)
	socks = append(socks, filepath.Join(dir, "bus"))
	for _, rel := range hidden {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		listenUnix(t, p, nil)
		socks = append(socks, p)
	}
	dial := append([]string{dialer, dialArg}, socks...)

	// Control: a read-only mount alone leaves every one of them open.
	out, err := exec.Command("bwrap", append([]string{"--unshare-pid", "--ro-bind", "/", "/", "--dev-bind", "/dev", "/dev", "--"}, dial...)...).CombinedOutput()
	if err != nil || strings.Count(string(out), ": open") != len(socks) {
		t.Fatalf("control: err %v, want %d sockets open:\n%s", err, len(socks), out)
	}

	state, err := RestrictedStateHome(t.TempDir(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	for name, spec := range map[string]Spec{
		"default":    {Dir: "/"},
		"restricted": {Dir: "/", StateHome: state},
	} {
		t.Run(name, func(t *testing.T) {
			sb := &Sandbox{Spec: spec}
			out, err := sb.Run(context.Background(), dial, "/")
			if err != nil || strings.Count(out, ": hidden") != len(socks) {
				t.Fatalf("err %v, want %d sockets hidden:\n%s", err, len(socks), out)
			}
			// Listing only: the machine's real runtime directory is empty too.
			out, err = sb.Run(context.Background(), []string{"sh", "-c", `
				ls -A "$XDG_RUNTIME_DIR" && touch "$XDG_RUNTIME_DIR/ok"
				for d in /run/user/*/; do [ ! -d "$d" ] || ls -A "$d" | grep -vx gnupg; done; true`}, "/")
			if err != nil || strings.TrimSpace(out) != "" {
				t.Fatalf("runtime directory: err %v, out %q, want writable and empty", err, out)
			}
			if exists(filepath.Join(dir, "ok")) {
				t.Fatal("the sandbox wrote to the host's runtime directory")
			}
		})
	}

	t.Run("ro_binds exposes one on purpose", func(t *testing.T) {
		pipewire := filepath.Join(dir, "pipewire-0")
		sb := &Sandbox{Spec: Spec{Dir: "/", ROBinds: []string{pipewire}}}
		out, err := sb.Run(context.Background(), dial, "/")
		if err != nil || !strings.Contains(out, pipewire+": open") || strings.Count(out, ": open") != 1 {
			t.Fatalf("err %v, want only %s open:\n%s", err, pipewire, out)
		}
	})
}

func TestSandboxStartsWithoutRuntimeSockets(t *testing.T) {
	dir, _ := runtimeFixture(t)
	for name, env := range map[string][2]string{
		"empty directory":   {dir, filepath.Join(dir, "gone.sock")},
		"missing directory": {filepath.Join(dir, "gone"), filepath.Join(dir, "gone", "agent")},
		"unset":             {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", env[0])
			t.Setenv("SSH_AUTH_SOCK", env[1])
			sb := &Sandbox{Spec: Spec{Dir: "/", SecretService: true}}
			if out, err := sb.Run(context.Background(), []string{"echo", "ok"}, "/"); err != nil || strings.TrimSpace(out) != "ok" {
				t.Fatalf("out %q, err %v", out, err)
			}
		})
	}
}

func TestSandboxKeepsSSHAgentForSigning(t *testing.T) {
	dir, dialer := runtimeFixture(t)
	for _, tool := range []string{"git", "ssh-keygen"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	// Reached through a symlink, as /var/run/user/<uid> is.
	link := filepath.Join(filepath.Dir(dir), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	listenUnix(t, filepath.Join(dir, "ssh-agent"), func(c net.Conn) { _ = agent.ServeAgent(keyring, c) })
	gpg := filepath.Join(dir, "gnupg", "S.gpg-agent")
	listenUnix(t, gpg, nil)
	private := filepath.Join(dir, "systemd", "private")
	listenUnix(t, private, nil)
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(link, "ssh-agent"))

	repo := filepath.Join(filepath.Dir(dir), "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	// A board variable can't choose what is mounted.
	sb := &Sandbox{Spec: Spec{Dir: repo, Binds: []string{repo}}}
	out, err := sb.Run(context.Background(), []string{"sh", "-ec", `
		git init -q .
		git -c user.name=T -c user.email=t@example.com -c gpg.format=ssh -c user.signingkey="key::$1" \
			commit -q -S --allow-empty -m signed
		git cat-file commit HEAD`, "sh", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))}, repo)
	if err != nil || !strings.Contains(out, "BEGIN SSH SIGNATURE") {
		t.Fatalf("signed commit in the sandbox: err %v\n%s", err, out)
	}

	sb.Spec.Env = map[string]string{"SSH_AUTH_SOCK": private}
	out, err = sb.Run(context.Background(), []string{dialer, dialArg, gpg, private}, repo)
	if err != nil || !strings.Contains(out, gpg+": open") || !strings.Contains(out, private+": hidden") {
		t.Fatalf("err %v, want gpg-agent open and systemd/private hidden:\n%s", err, out)
	}
}

// Antigravity reads its login from the keyring, so it gets a session bus that
// carries the Secret Service and nothing else.
func TestSecretBusReachesOnlyTheKeyring(t *testing.T) {
	dir, dialer := runtimeFixture(t)
	for _, tool := range []string{"xdg-dbus-proxy", "dbus-test-tool", "dbus-send"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	startBus(t, dir)
	const manager = "org.freedesktop.systemd1"
	for _, name := range []string{secretServiceName, manager} {
		startProcess(t, "dbus-test-tool", "echo", "--session", "--name="+name)
	}
	private := filepath.Join(dir, "systemd", "private")
	listenUnix(t, private, nil)
	call := func(dest string) []string {
		return []string{"dbus-send", "--session", "--print-reply", "--reply-timeout=5000", "--dest=" + dest, "/x", "test.Iface.Call"}
	}
	// Control: both names answer on the unfiltered bus.
	for _, name := range []string{secretServiceName, manager} {
		waitFor(t, name, func() bool {
			c := call(name)
			return exec.Command(c[0], c[1:]...).Run() == nil
		})
	}
	sb := &Sandbox{Spec: Spec{
		Dir:           "/",
		SecretService: true,
		Env:           map[string]string{"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(dir, "bus")},
	}}
	ctx := context.Background()
	if out, err := sb.Run(ctx, call(secretServiceName), "/"); err != nil {
		t.Fatalf("keyring call: %v\n%s", err, out)
	}
	if out, err := sb.Run(ctx, call(manager), "/"); err == nil {
		t.Fatalf("the user manager answered a sandboxed call:\n%s", out)
	}
	if out, err := sb.Run(ctx, []string{dialer, dialArg, private}, "/"); err != nil || !strings.Contains(out, ": hidden") {
		t.Fatalf("systemd/private: err %v\n%s", err, out)
	}
	// Neither the pipe that ties the proxy to bwrap nor the exit status is
	// disturbed.
	if out, err := sb.Run(ctx, []string{"sh", "-c", "[ ! -e /proc/self/fd/3 ] || echo leaked; exit 7"}, "/"); err == nil || strings.Contains(out, "leaked") {
		t.Fatalf("err %v, out %q, want exit status 7 and no fd 3", err, out)
	}
	proxies := func() int {
		left, _ := filepath.Glob(filepath.Join(dir, "kanban-bus-*"))
		return len(left)
	}
	waitFor(t, "the proxies to exit", func() bool { return proxies() == 0 })

	// An agent runs on a terminal; hanging it up must end its proxy too.
	hangUp := func(t *testing.T, started func(*PTY)) {
		t.Helper()
		p, err := sb.StartPTY([]string{"sh", "-c", "echo up; sleep 60"}, "/", nil)
		if err != nil {
			t.Fatal(err)
		}
		started(p)
		if err := p.End(ctx, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the terminal's proxy to exit", func() bool { return proxies() == 0 })
	}
	hangUp(t, func(p *PTY) {
		if _, err := p.Read(make([]byte, 16)); err != nil || proxies() != 1 {
			t.Fatalf("err %v, %d proxies, want a running sandbox with one", err, proxies())
		}
	})
	t.Run("hung up while the proxy starts", func(t *testing.T) {
		proxy, err := exec.LookPath("xdg-dbus-proxy")
		if err != nil {
			t.Fatal(err)
		}
		slow := t.TempDir()
		writeTestFile(t, filepath.Join(slow, "xdg-dbus-proxy"), "#!/bin/sh\nsleep 0.3\nexec "+proxy+" \"$@\"\n")
		if err := os.Chmod(filepath.Join(slow, "xdg-dbus-proxy"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", slow+":"+os.Getenv("PATH"))
		for range 5 {
			hangUp(t, func(*PTY) {
				waitFor(t, "the proxy's directory", func() bool { return proxies() == 1 })
			})
		}
	})

	t.Run("without the proxy there is no bus", func(t *testing.T) {
		bin := t.TempDir()
		for _, tool := range []string{"sh", "bwrap", "mkdir", "mkfifo", "head", "rm"} {
			p, err := exec.LookPath(tool)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", bin)
		out, err := sb.Run(ctx, []string{dialer, dialArg, filepath.Join(dir, "bus")}, "/")
		if err != nil || !strings.Contains(out, ": hidden") {
			t.Fatalf("err %v\n%s", err, out)
		}
	})
}

func TestSecretBusOnlyForAntigravityAndDirectors(t *testing.T) {
	for _, tc := range []struct {
		spec Spec
		argv []string
		want bool
	}{
		{Spec{}, []string{"/nix/store/x/bin/agy", "--model", "m"}, true},
		{Spec{}, []string{"claude"}, false},
		{Spec{}, []string{"sh", "-c", "agy"}, false},
		{Spec{SecretService: true}, []string{"claude"}, true},
	} {
		if got := (&Sandbox{Spec: tc.spec}).needsSecretService(tc.argv); got != tc.want {
			t.Errorf("needsSecretService(%+v, %v) = %v, want %v", tc.spec, tc.argv, got, tc.want)
		}
	}
}

func TestSandboxMountsHideRuntimeDir(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if !slices.Contains((&Sandbox{}).sandboxMounts(), mountOverlay{dest: dir, synthetic: true}) {
		t.Fatalf("sandboxMounts doesn't mirror the mask over %s", dir)
	}
	if got := escapeBusPath("/run/a b,c"); got != "/run/a%20b%2cc" {
		t.Fatalf("escapeBusPath = %q", got)
	}
}
