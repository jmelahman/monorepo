# Moving `~/.cache/opencycle` to `~/.cache/veloverse`

Corrected 22 Dec; replaces section 8 of the cache audit. A plain `mv` is wrong: `~/.cache/veloverse`
already exists (it holds `unreal/`, the shared shader cache and homes), so `mv` would nest the old
folder inside it. [scripts/move_cache.py](../scripts/move_cache.py) merges the contents by renames
only, so it needs no free space and frees none.

Code finds the folder with [scripts/cache_dir.sh](../scripts/cache_dir.sh) or `cache_dir.py`: the
old one while it is a folder of its own, else the new one. So the code can land before the move.

## The move, in order

Run on amber, from a host terminal (not a kanban session or `vv`), in `/home/jamison/code/monorepo`.

1. Land this branch on `master` and update the checkouts kanban jobs run from. Nothing moves yet.
2. Pick a quiet moment: no kanban jobs running or queued to start, no worker sessions working on
   Veloverse, no Unreal, editor or packaged game.
3. Stop what keeps the folder mounted:
   - `sudo systemctl stop github-runners-veloverse` (check no release is running first)
   - shut the Windows VM down, if it is on
   - close Veloverse devcontainers
4. Dry run: `python3 -I veloverse/scripts/move_cache.py`. Expect 0 clashes and no `in use:` line.
5. Move: `python3 -I veloverse/scripts/move_cache.py --apply`. Kanban sessions left open make it
   refuse; once they are idle, add `--idle-sessions-ok`. It must end with `moved`. If it stops part
   way, fix what it names and run it again before anything else uses the folder.
6. Check: `ls -l ~/.cache/opencycle` shows `-> veloverse`, and
   `bash veloverse/scripts/cache_dir.sh` prints `/home/jamison/.cache/veloverse`.
7. `sudo nixos-rebuild switch --flake ./nixos#amber` (the user runs it): new runner paths and
   `windows-vm-create`. It should start the runner again; if not,
   `sudo systemctl start github-runners-veloverse`.
8. Restart kanban sessions and devcontainers that were open before the move.

## Later, when convenient

- `veloverse/.config/kanban/config.toml`: change the mount source to `.cache/veloverse`.
- The existing Windows VM still names the old path and relies on the link. To change it,
  `virsh edit` the domain's `veloverse-content` share.
- Keep the `~/.cache/opencycle` link: the 1030 ride-test links no longer need it, but older tags,
  older worktrees and logs name the old path.
