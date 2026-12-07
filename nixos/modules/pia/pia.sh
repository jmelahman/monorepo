# shellcheck shell=bash
# pia: Private Internet Access over WireGuard, as a NetworkManager connection.
#
# PIA has no static WireGuard configs: each connect logs in for a token,
# registers a fresh key with a server in the chosen region (its addKey API),
# and (re)creates the "PIA" connection from the reply. The flow follows
# https://github.com/pia-foss/manual-connections.
#
# Credentials live in the login keyring (`pia login`); the region in
# ~/.local/state/pia/region. Waybar's custom/pia module shows `pia waybar`.

con=PIA
iface=pia
default_region=us_chicago
serverlist=https://serverlist.piaservers.net/vpninfo/servers/v6
state=${XDG_STATE_HOME:-$HOME/.local/state}/pia
run=${XDG_RUNTIME_DIR:-/tmp}/pia
mkdir -p "$state" "$run"
chmod 700 "$run"

usage() {
	cat >&2 <<EOF
usage: pia <command>
  login             store your PIA username and password in the keyring
  connect [REGION]  connect (to REGION, or the last one used)
  disconnect
  toggle
  pick              choose a region from a menu, then connect
  regions           list region ids and names
  status
  waybar            status as Waybar JSON
EOF
	exit 2
}

# NixOS wraps Waybar, so its process is named .waybar-wrapped.
refresh_bar() { pkill -RTMIN+9 -x '\.?waybar(-wrapped)?' || true; }

notify() {
	echo "$1" >&2
	# Only from Waybar (no terminal) would the message otherwise go unseen.
	if [ ! -t 2 ]; then notify-send -a PIA "PIA VPN" "$1" || true; fi
}

region() { cat "$state/region" 2>/dev/null || echo "$default_region"; }

is_up() { nmcli -t -f NAME connection show --active | grep -qx "$con"; }

server_list() {
	# The first line is the JSON; a signature follows it.
	curl -fsS --max-time 15 "$serverlist" | head -1
}

login() {
	if [ ! -t 0 ]; then
		echo "pia login needs a terminal to prompt in." >&2
		exit 1
	fi
	read -rp "PIA username: " user
	read -rsp "PIA password: " pass
	echo
	printf '%s:%s' "$user" "$pass" |
		secret-tool store --label="Private Internet Access" service pia-vpn
	echo "saved to the login keyring"
}

connect() {
	local region creds user pass token list data n i cn ip priv pub reply peer_ip dns
	region=${1:-$(region)}
	if ! creds=$(secret-tool lookup service pia-vpn); then
		notify "No PIA credentials saved. Run: pia login"
		return 1
	fi
	user=${creds%%:*}
	pass=${creds#*:}

	touch "$run/connecting"
	refresh_bar
	# Leave the old tunnel first, so the API calls go out the real interface.
	nmcli connection down "$con" >/dev/null 2>&1 || true

	if ! list=$(server_list) || [ -z "$list" ]; then
		notify "Couldn't fetch PIA's server list."
		return 1
	fi
	data=$(jq -c --arg r "$region" '.regions[] | select(.id == $r)' <<<"$list")
	if [ -z "$data" ]; then
		notify "Unknown PIA region: $region (see: pia regions)"
		return 1
	fi
	n=$(jq '.servers.wg | length' <<<"$data")
	if [ "$n" -eq 0 ]; then
		notify "PIA region $region has no WireGuard servers."
		return 1
	fi
	i=$((RANDOM % n))
	cn=$(jq -r ".servers.wg[$i].cn" <<<"$data")
	ip=$(jq -r ".servers.wg[$i].ip" <<<"$data")

	# The password goes over stdin rather than on the command line.
	if ! token=$(printf '%s' "$pass" |
		curl -fsS --max-time 15 -X POST \
			--form-string "username=$user" -F 'password=<-' \
			https://www.privateinternetaccess.com/api/client/v2/token |
		jq -er '.token'); then
		notify "PIA login failed. Check your credentials with: pia login"
		return 1
	fi

	priv=$(wg genkey)
	pub=$(wg pubkey <<<"$priv")
	# The server's certificate is for its hostname (cn), signed by PIA's CA.
	if ! reply=$(curl -fsS --max-time 15 -G \
		--connect-to "$cn::$ip:" --cacert "@ca@" \
		--data-urlencode "pt=$token" --data-urlencode "pubkey=$pub" \
		"https://$cn:1337/addKey") ||
		[ "$(jq -r '.status' <<<"$reply")" != OK ]; then
		notify "PIA server $cn refused the WireGuard key."
		return 1
	fi
	peer_ip=$(jq -r '.peer_ip' <<<"$reply")
	dns=$(jq -r '.dns_servers | join(", ")' <<<"$reply")

	# nmcli names the connection and interface after the file.
	(
		umask 077
		cat >"$run/$iface.conf" <<EOF
[Interface]
Address = ${peer_ip%/*}/32
PrivateKey = $priv
DNS = $dns

[Peer]
PublicKey = $(jq -r '.server_key' <<<"$reply")
AllowedIPs = 0.0.0.0/0
Endpoint = $ip:$(jq -r '.server_port' <<<"$reply")
PersistentKeepalive = 25
EOF
	)
	nmcli connection delete "$con" >/dev/null 2>&1 || true
	nmcli connection delete "$iface" >/dev/null 2>&1 || true
	if ! nmcli connection import type wireguard file "$run/$iface.conf" >/dev/null; then
		notify "NetworkManager couldn't import the PIA connection."
		return 1
	fi
	rm -f "$run/$iface.conf"

	# - dns-priority < 0: use only PIA's resolvers while up, so lookups don't
	#   leak to the LAN's. Tailscale's MagicDNS then forwards to them too.
	# - The /32 routes in the main table: tailscaled's own sockets bypass the
	#   VPN (they look up the main table), so send its forwarded lookups to
	#   PIA's resolvers through the tunnel rather than out the LAN.
	# - IPv6: PIA's WireGuard servers are IPv4-only, so refuse IPv6 outright
	#   (fails fast, so apps fall back to IPv4) instead of leaking it past the
	#   tunnel. Rules run in priority order; Tailscale's (5210-5270) come first.
	nmcli connection modify "$iface" \
		connection.id "$con" \
		connection.autoconnect no \
		ipv4.dns-priority -50 \
		ipv4.routes "$(jq -r '[.dns_servers[] | "\(.)/32 table=254"] | join(", ")' <<<"$reply")" \
		ipv6.method ignore \
		ipv6.routing-rules "priority 30000 from all type unreachable"

	if ! nmcli connection up "$con" >/dev/null; then
		notify "NetworkManager couldn't bring up the PIA connection."
		return 1
	fi

	echo "$region" >"$state/region"
	jq -r '.name' <<<"$data" >"$state/name"
	echo "$cn ($ip)" >"$state/server"
	notify "Connected to $(jq -r '.name' <<<"$data")."
}

disconnect() {
	if is_up; then
		nmcli connection down "$con" >/dev/null
		notify "Disconnected."
	fi
}

pick() {
	local list choice id
	if ! list=$(server_list) || [ -z "$list" ]; then
		notify "Couldn't fetch PIA's server list."
		return 1
	fi
	choice=$(jq -r '.regions[] | select(.offline | not) | "\(.name) (\(.id))"' <<<"$list" |
		sort | wmenu -i -l 20 -p "PIA region") || return 0
	id=${choice##*(}
	id=${id%)}
	[ -n "$id" ] || return 0
	# connect saves the region once it has connected.
	connect "$id"
}

name() { cat "$state/name" 2>/dev/null || region; }

status() {
	if is_up; then
		echo "connected: $(name), via $(cat "$state/server" 2>/dev/null)"
	elif [ -e "$run/connecting" ]; then
		echo "connecting"
	else
		echo "disconnected (region: $(name))"
	fi
}

waybar() {
	local hint="Click: connect/disconnect · Right-click: change region"
	if is_up; then
		jq -cn --arg n "$(name)" --arg s "$(cat "$state/server" 2>/dev/null)" --arg h "$hint" \
			'{text: $n, alt: "connected", class: "connected", tooltip: "PIA: \($n)\n\($s)\n\($h)"}'
	elif [ -e "$run/connecting" ]; then
		jq -cn '{text: "Connecting…", alt: "connecting", class: "connecting", tooltip: "PIA: connecting"}'
	else
		jq -cn --arg n "$(name)" --arg h "$hint" \
			'{text: "VPN", alt: "disconnected", class: "disconnected", tooltip: "PIA: disconnected (\($n))\n\($h)"}'
	fi
}

# Serialize changes, so a double click doesn't race two connects.
locked() {
	exec 9>"$run/lock"
	if ! flock -n 9; then
		notify "Already busy; try again in a moment."
		exit 1
	fi
	# Also drop the key-bearing config if a connect failed partway.
	trap 'rm -f "$run/connecting" "$run/$iface.conf"; refresh_bar' EXIT
	"$@"
}

case "${1:-}" in
login) login ;;
connect) locked connect "${2:-}" ;;
disconnect) locked disconnect ;;
toggle) if is_up; then locked disconnect; else locked connect; fi ;;
pick) locked pick ;;
regions) server_list | jq -r '.regions[] | "\(.id)\t\(.name)"' | sort ;;
status) status ;;
waybar) waybar ;;
*) usage ;;
esac
