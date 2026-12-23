# play

`play` runs a game you don't trust in a [bubblewrap](https://github.com/containers/bubblewrap)
sandbox on NixOS. The game gets no network and can't see any files outside its own
directory. It still draws to Wayland, plays sound and uses the GPU. Windows `.exe`s
run under wine 11 with its Wayland driver.

It is meant for builds from itch.io, Patreon and similar sites, and for testing
Veloverse demo builds the way a player would get them: an unpacked tarball on a
machine with no developer setup.

## Use it

```bash
nix run ./tools/sandbox -- ~/Games/SomeGame/SomeGame.sh
nix run ./tools/sandbox -- ~/Games/Other/Other.exe            # runs under wine

nix profile install ./tools/sandbox                           # or install it as `play`
play --name veloverse ~/Games/package_snap/Linux/Veloverse.sh

# Veloverse's phone BLE bridge, reachable on the host (and via tailscale serve)
play --name veloverse --x11 --forward-port 8765 ~/Games/package_snap/Linux/Veloverse.sh
```

| Option | Effect |
| --- | --- |
| `--name NAME` | Names the private home. The default is the game directory's name, which is too generic for Unreal builds (`Linux`, `Windows`). |
| `--wine` | Runs the launcher under wine even if it isn't a `.exe`. |
| `--bluetooth` | Exposes the system D-Bus socket, so BlueZ works for trainers and heart-rate straps (Veloverse's `-RideTrainer=ble`). |
| `--x11` | Uses Xwayland instead of Wayland, for games that fail on Wayland (e.g. SDL3/Unreal cursor bugs). |
| `--shell` | Opens a shell in the sandbox instead of the game, to see what it sees. |
| `--forward-port PORT` | Makes a TCP port the game listens on reachable at `127.0.0.1:PORT` on the host, for example Veloverse's phone bridge on 8765. Repeatable. Connections go only from the host into the game; the game still can't open connections out. |

## Kanban jobs wait while you play

If `kanban` is on your `PATH` and its server runs, play holds the `unreal`
resource for as long as the game runs: no job that uses it starts, and a running
one is frozen until you quit. It runs `kanban job hold unreal --pid $$`, so the
hold ends with play, also after a crash. `kanban job release unreal` ends it by
hand. Without kanban, or if it refuses, the game starts all the same.

## What the game can reach

| | |
| --- | --- |
| Read-write | The launcher's directory, at its real path, and a private `$HOME` in `~/.local/share/play/<name>`, where saves and the wine prefix go. Set `PLAY_HOMES` to keep them elsewhere. |
| Read-only | `/nix/store`, `/run/opengl-driver`, `/etc/fonts`, `/etc/localtime`, `/etc/machine-id`, and `/sys/devices` so Mesa can find the GPU |
| Sockets and devices | Wayland, PulseAudio (served by pipewire-pulse), `/dev/dri` |
| Not visible | The network (loopback only, plus any `--forward-port` relays), the rest of `$HOME` and `/etc`, other games, other processes, D-Bus, X11, and your terminal (`--new-session`) |

Prebuilt Linux binaries expect `/lib64/ld-linux-x86-64.so.2` and libraries in
FHS paths, which NixOS doesn't have. The sandbox binds glibc's loader there and
puts the libraries that SDL and Unreal load at run time on `LD_LIBRARY_PATH`. If a
game fails with a missing `.so`, add its package to `runtimeLibs` in
[`flake.nix`](flake.nix).

## Limits

- The PulseAudio socket allows recording as well as playback, so a game could use
  the microphone.
- `--bluetooth` exposes the whole system bus, not just BlueZ. What the game can do
  with it is whatever D-Bus policy allows your user.
- `--forward-port` relays through socat: one inside the sandbox listening on a unix
  socket in a private directory, one on the host listening on `127.0.0.1:PORT`.
  Anything on the host that can reach that port can talk to the game.
- `--x11` lets the game read input to, and the contents of, other X11 windows.
- This is namespace isolation, the same kind Docker and Flatpak use. A kernel or GPU
  driver exploit gets out. Use a VM for anything you think is actually malicious.
