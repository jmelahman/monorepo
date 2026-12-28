#!/usr/bin/env bash
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
stage=$here/scripts/chart_content.sh
src=$here/Veloverse/Content/Charts
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
bash "$stage" copy "$src" "$tmp/Linux/Veloverse/Content/Charts"
tar -C "$tmp" -czf "$tmp/game.tgz" Linux
tar -tzf "$tmp/game.tgz" >"$tmp/paths"
dest=$tmp/Linux/Veloverse/Content/Charts
bash "$stage" check "$src" "$dest" "$tmp/paths" Linux
grep -v '/calendar.chart.json$' "$tmp/paths" >"$tmp/incomplete"
if bash "$stage" check "$src" "$dest" "$tmp/incomplete" Linux; then exit 1; fi
rm "$dest/calendar.chart.json"
if bash "$stage" check "$src" "$dest"; then exit 1; fi
echo 'chart content: copied an archive; missing loose and missing archived chart rejected'
