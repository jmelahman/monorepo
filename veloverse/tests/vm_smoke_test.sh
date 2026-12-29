#!/usr/bin/env bash
# Run the actual smoke script with simulated VM/guest responses. No libvirt or Unreal access.
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/scripts/windows" "$tmp/depot/Veloverse/Binaries/Win64"
cp "$here/../scripts/windows/vm_smoke.sh" "$tmp/scripts/windows/"
: >"$tmp/depot/Veloverse/Binaries/Win64/Veloverse.exe"
: >"$tmp/scripts/ue_env.sh"

cat >"$tmp/scripts/windows/vm_lib.sh" <<'STUB'
virsh=(fake_virsh)
ps_start_detached=
fake_virsh() {
	case $1 in
	dumpxml) echo '<domain/>' ;;
	attach-device) ;;
	*) return 1 ;;
	esac
}
say() { echo "$*"; }
ps_quote() { printf "'%s'" "$1"; }
vm_preflight() { :; }
vm_boot() { vm_started=1; }
stop_vm() { echo "VM shut down"; }
guest_cleanup() { echo "guest cleaned up"; }
guest_ps() {
	local script
	script=$(cat)
	case $script in
	*'# run null'*)
		case "$TEST_NULL" in
		crashed)
			printf 'RESULT exit code -1073741819 (0xC0000005) after 8s\r\n'
			echo 'EVENT 1000: Faulting application Veloverse.exe'
			;;
		hung)
			echo 'RESULT still running at the 180s limit; stopped.'
			echo 'FILE C:\smoke\null\game.log'
			;;
		clean) printf 'RESULT exit code 0 (0x00000000) after 32s\r\n' ;;
		missing) echo 'no process status recorded' ;;
		esac
		;;
	*'# run warp'*)
		echo 'RESULT still running at the 300s limit; stopped.'
		if [ "$TEST_WARP" = with-shot ]; then
			echo 'FILE C:\smoke\warp\menu_0_start.png'
		fi
		;;
	esac
	return 0
}
recv_file() {
	case $1 in
	*game.log)
		{
			echo 'Pointer on ../../../Veloverse/Content/Paks/pakchunk0-Windows.pak Failed 10676496/10986451: LastError==999: Error performing inpage operation.'
			for ((i = 0; i < 10; i++)); do echo 'more game log'; done
		} >"$2"
		;;
	*menu_0_start.png) echo 'fake nonempty image' >"$2" ;;
	*) return 1 ;;
	esac
}
STUB

run() {
	local want=$1 null=$2 warp=$3 got=0
	VM_OUT="$tmp/out" VM_MIN_DISK_GB=0 VM_SMOKE_RUNS='null warp' VM_NULL_TIMEOUT=180 VM_WARP_TIMEOUT=300 TEST_NULL="$null" TEST_WARP="$warp" bash "$tmp/scripts/windows/vm_smoke.sh" "$tmp/depot" >"$tmp/output" 2>&1 || got=$?
	if [ "$want" -ne "$got" ]; then
		cat "$tmp/output" >&2
		echo "FAIL: $null/$warp: expected exit $want, got $got" >&2
		exit 1
	fi
	says 'VM shut down'
	says 'guest cleaned up'
}
says() { grep -qF -- "$1" "$tmp/output" || {
	cat "$tmp/output" >&2
	echo "FAIL: missing $1" >&2
	exit 1
}; }

run 1 crashed with-shot
says 'ERROR: null: RESULT exit code -1073741819 (0xC0000005)'
says 'EVENT 1000: Faulting application Veloverse.exe'
says 'warp: timed out after writing menu_0_start.png; accepted'

run 1 hung with-shot
says 'ERROR: null: RESULT still running at the 180s limit'
says 'LastError==999: Error performing inpage operation.'

run 1 missing with-shot
says 'ERROR: null: no game exit status'

run 0 clean with-shot
says 'warp: timed out after writing menu_0_start.png; accepted'
# Reuse VM_OUT: a stale screenshot from the successful run cannot pass the next timeout.
run 1 clean no-shot
says 'ERROR: warp: RESULT still running at the 300s limit'

echo 'vm_smoke: ok'
