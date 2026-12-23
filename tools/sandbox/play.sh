# shellcheck shell=bash
# Run an untrusted game in a bubblewrap sandbox: no network, and no files beyond
# the game's own directory.
#
#   play [options] <launcher> [args...]
#
#   <launcher>    a Linux binary or script, or a *.exe (run under wine)
#   --name NAME   name of the private home (default: the game directory's name)
#   --wine        run under wine even if <launcher> isn't a .exe
#   --bluetooth   expose the system D-Bus socket so BlueZ works (trainers,
#                 heart-rate straps). This lets the game talk to every system
#                 D-Bus service that policy allows.
#   --x11         use Xwayland instead of Wayland. X11 clients can read other
#                 X11 clients' input and windows, so use it only when Wayland
#                 fails.
#   --shell       open a shell in the sandbox instead of the game
#   --forward-port PORT
#                 make the game's TCP PORT reachable at 127.0.0.1:PORT on the
#                 host (repeatable). Inbound only: the game still has no route
#                 out. Relayed by socat over a unix socket, so the sandbox keeps
#                 its own network namespace.
#
# The game sees, read-write: its own directory, at its real path, and a private
# $HOME in ${XDG_DATA_HOME:-~/.local/share}/play/<name>. Read-only: /nix/store,
# GPU drivers and fonts. Also the Wayland and PulseAudio sockets and /dev/dri.
#
# It doesn't see: the network (a fresh namespace with only loopback), the rest
# of your home or /etc, other games, other processes, D-Bus, X11 or your
# terminal.
#
# If kanban is installed and running, its "unreal" jobs, which use the same GPU,
# are held for as long as the game runs (see "kanban job hold --help"). The game
# starts either way.

set -euo pipefail

USE_X11=0
USE_BT=0
NAME=""
FORCE_WINE=0
SHELL_MODE=0
PORTS=()
while [[ $# -gt 0 ]]; do
	case "$1" in
	--x11)
		USE_X11=1
		shift
		;;
	--bluetooth)
		USE_BT=1
		shift
		;;
	--name)
		NAME="${2:?--name needs a value}"
		shift 2
		;;
	--wine)
		FORCE_WINE=1
		shift
		;;
	--shell)
		SHELL_MODE=1
		shift
		;;
	--forward-port)
		port="${2:?--forward-port needs a value}"
		if ! [[ $port =~ ^[0-9]+$ ]] || ((port < 1 || port > 65535)); then
			echo "bad port: $port" >&2
			exit 2
		fi
		PORTS+=("$port")
		shift 2
		;;
	-h | --help)
		echo "usage: play [--name NAME] [--wine] [--bluetooth] [--x11] [--shell] [--forward-port PORT]... <launcher> [args...]"
		exit 0
		;;
	--)
		shift
		break
		;;
	-*)
		echo "unknown option: $1" >&2
		exit 2
		;;
	*) break ;;
	esac
done

if [[ $# -lt 1 ]]; then
	echo "usage: play [--name NAME] [--wine] [--bluetooth] [--x11] [--shell] [--forward-port PORT]... <launcher> [args...]" >&2
	exit 2
fi

TARGET="$(realpath -- "$1")"
shift
[[ -e $TARGET ]] || {
	echo "not found: $TARGET" >&2
	exit 1
}
GAME_DIR="$(dirname -- "$TARGET")"
GAME_NAME="${NAME:-$(basename -- "$GAME_DIR")}"

# Refuse to jail-bind something silly like $HOME or /.
case "$GAME_DIR" in
/ | "$HOME" | /home | /nix | /nix/* | /etc | /etc/*)
	echo "refusing to expose $GAME_DIR" >&2
	exit 1
	;;
esac

SANDBOX_HOME_ROOT="${PLAY_HOMES:-${XDG_DATA_HOME:-$HOME/.local/share}/play}"
SBHOME="$SANDBOX_HOME_ROOT/$GAME_NAME"
mkdir -p "$SBHOME"

RUNDIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"

args=(
	--unshare-all # net, pid, ipc, uts, cgroup, user namespaces
	--die-with-parent
	--new-session # no TIOCSTI injection into your terminal
	--clearenv
	--cap-drop ALL
	--hostname sandbox

	--ro-bind /nix/store /nix/store
	--proc /proc
	--dev /dev
	--tmpfs /tmp
	--tmpfs /run
	--perms 0700 --dir "$RUNDIR"

	# FHS loader so prebuilt Linux binaries run on NixOS
	--ro-bind "$LOADER" /lib64/ld-linux-x86-64.so.2
	--symlink "$SH" /bin/sh
	--symlink "$COREUTILS/env" /usr/bin/env

	# minimal /etc
	--ro-bind-try /etc/fonts /etc/fonts
	--ro-bind-try /etc/localtime /etc/localtime
	--ro-bind-try /etc/machine-id /etc/machine-id

	# GPU
	--dev-bind-try /dev/dri /dev/dri
	--ro-bind-try /run/opengl-driver /run/opengl-driver
	--ro-bind-try /run/opengl-driver-32 /run/opengl-driver-32
	--ro-bind-try /sys/dev/char /sys/dev/char
	--ro-bind-try /sys/devices /sys/devices

	# private home + the game itself
	--bind "$SBHOME" "$HOME"
	--bind "$GAME_DIR" "$GAME_DIR"
	--chdir "$GAME_DIR"

	--setenv HOME "$HOME"
	--setenv USER "${USER:-player}"
	--setenv PATH "$WINE_BIN:$COREUTILS:/bin"
	--setenv XDG_RUNTIME_DIR "$RUNDIR"
	--setenv LANG "${LANG:-C.UTF-8}"
	--setenv TZ "${TZ:-:/etc/localtime}"
	--setenv LD_LIBRARY_PATH "$LIBPATH:/run/opengl-driver/lib"
	--setenv __EGL_VENDOR_LIBRARY_DIRS /run/opengl-driver/share/glvnd/egl_vendor.d
	--setenv LIBGL_DRIVERS_PATH /run/opengl-driver/lib/dri
	--setenv VK_DRIVER_FILES "$(printf '%s:' /run/opengl-driver/share/vulkan/icd.d/*.json | sed 's/:$//')"
)

# Cursor themes (for libxcursor / libwayland-cursor fallback)
if [[ -d /run/current-system/sw/share/icons ]]; then
	args+=(--ro-bind /run/current-system/sw/share/icons /usr/share/icons
		--setenv XCURSOR_PATH /usr/share/icons)
fi
[[ -n ${XCURSOR_THEME:-} ]] && args+=(--setenv XCURSOR_THEME "$XCURSOR_THEME")
[[ -n ${XCURSOR_SIZE:-} ]] && args+=(--setenv XCURSOR_SIZE "$XCURSOR_SIZE")

# Display: Wayland by default, or Xwayland when --x11 is requested.
# Keep Wayland hidden under --x11 so SDL3 and wine actually use X11.
if [[ $USE_X11 == 1 ]]; then
	xnum="${DISPLAY#:}"
	xnum="${xnum%%.*}"
	args+=(--ro-bind "/tmp/.X11-unix/X$xnum" "/tmp/.X11-unix/X$xnum"
		--setenv DISPLAY ":$xnum"
		--setenv SDL_VIDEODRIVER x11
		--setenv SDL_VIDEO_DRIVER x11)
	[[ -n ${XAUTHORITY:-} && -f $XAUTHORITY ]] &&
		args+=(--ro-bind "$XAUTHORITY" "$HOME/.Xauthority" --setenv XAUTHORITY "$HOME/.Xauthority")
else
	if [[ -n ${WAYLAND_DISPLAY:-} && -S "$RUNDIR/$WAYLAND_DISPLAY" ]]; then
		args+=(--ro-bind "$RUNDIR/$WAYLAND_DISPLAY" "$RUNDIR/$WAYLAND_DISPLAY"
			--setenv WAYLAND_DISPLAY "$WAYLAND_DISPLAY")
	fi
	args+=(--setenv SDL_VIDEODRIVER wayland
		--setenv SDL_VIDEO_DRIVER wayland)
fi

# Audio (PulseAudio protocol; served by pipewire-pulse)
if [[ -S "$RUNDIR/pulse/native" ]]; then
	args+=(--ro-bind "$RUNDIR/pulse/native" "$RUNDIR/pulse/native"
		--setenv PULSE_SERVER "unix:$RUNDIR/pulse/native"
		--setenv SDL_AUDIODRIVER pulseaudio)
fi

# System D-Bus, for BlueZ
if [[ $USE_BT == 1 ]]; then
	args+=(--ro-bind /run/dbus/system_bus_socket /run/dbus/system_bus_socket
		--setenv DBUS_SYSTEM_BUS_ADDRESS unix:path=/run/dbus/system_bus_socket)
fi

# Decide how to run it
case "$TARGET" in
*.exe | *.EXE) FORCE_WINE=1 ;;
esac

if [[ $FORCE_WINE == 1 ]]; then
	args+=(
		--setenv WINEPREFIX "$HOME/.wine"
		--setenv WINEDEBUG "-all"
		--setenv WINEDLLOVERRIDES "winemenubuilder.exe=d;mscoree=d;mshtml=d"
	)
	cmd=(wine "$TARGET" "$@")
else
	cmd=("$TARGET" "$@")
fi

[[ $SHELL_MODE == 1 ]] && cmd=(/bin/sh)

# The hold ends with this process: play, which becomes bwrap below or waits on it.
if command -v kanban >/dev/null; then
	if ! err="$(timeout 5 kanban job hold unreal --pid "$$" 2>&1 >/dev/null)"; then
		echo "sandbox: kanban jobs not held: ${err%%$'\n'*}" >&2
	fi
fi

echo "sandbox: game dir  = $GAME_DIR" >&2
echo "sandbox: home      = $SBHOME" >&2

if [[ ${#PORTS[@]} -eq 0 ]]; then
	echo "sandbox: network   = none" >&2
	exec bwrap "${args[@]}" -- "${cmd[@]}"
fi

# Port forwarding. The sandbox keeps its own network namespace; for each port, a
# socat inside listens on a unix socket and connects to the game on the
# sandbox's loopback, and a socat on the host listens on 127.0.0.1:PORT and
# connects to that socket. Connections only go host -> game.
FWD_DIR="$(mktemp -d "$RUNDIR/play-fwd.XXXXXX")"
host_relays=()
cleanup() {
	if ((${#host_relays[@]})); then
		kill "${host_relays[@]}" 2>/dev/null || true
	fi
	rm -rf -- "$FWD_DIR"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

for port in "${PORTS[@]}"; do
	"$SOCAT" "-lpplay-fwd-$port" \
		"TCP-LISTEN:$port,bind=127.0.0.1,reuseaddr,fork" \
		"UNIX-CONNECT:$FWD_DIR/$port.sock" &
	host_relays+=("$!")
done
sleep 0.2
for pid in "${host_relays[@]}"; do
	kill -0 "$pid" 2>/dev/null || {
		echo "sandbox: could not listen on a forwarded port (already in use?)" >&2
		exit 1
	}
done

# Inside: start a relay per port, then exec the game. LD_LIBRARY_PATH is for the
# game's prebuilt binaries, so keep it away from socat.
# shellcheck disable=SC2016 # expanded by the inner shell
inner='for p in $PLAY_PORTS; do
	"$COREUTILS/env" -u LD_LIBRARY_PATH "$SOCAT" \
		"UNIX-LISTEN:/run/play-fwd/$p.sock,fork,unlink-early" "TCP:127.0.0.1:$p" &
done
exec "$@"'
echo "sandbox: network   = none (inbound forwards only)" >&2
args+=(--bind "$FWD_DIR" /run/play-fwd
	--setenv PLAY_PORTS "${PORTS[*]}"
	--setenv SOCAT "$SOCAT"
	--setenv COREUTILS "$COREUTILS")

for port in "${PORTS[@]}"; do
	echo "sandbox: forward   = 127.0.0.1:$port -> game:$port" >&2
done
# Run bwrap as a job so a signal to play runs the traps right away; bash would
# hold them until a foreground child exits. --die-with-parent then stops the
# sandbox. The explicit <&0 keeps the terminal as stdin for --shell.
bwrap "${args[@]}" -- "$SH" -c "$inner" play "${cmd[@]}" <&0 &
wait "$!"
