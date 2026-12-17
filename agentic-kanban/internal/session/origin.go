package session

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
)

// allowedHostEntry is one host configured via [server].allowed_hosts or
// KANBAN_ALLOWED_HOSTS. An empty port allows any port on that host.
type allowedHostEntry struct {
	host string
	ip   net.IP
	port string
}

var (
	allowedHostsMu sync.RWMutex
	allowedHosts   []allowedHostEntry
)

// SetAllowedHosts installs the hostnames (optionally host:port) that may
// appear in a Host header besides loopback names. Servers update this at
// startup from [server].allowed_hosts / KANBAN_ALLOWED_HOSTS so deployments
// behind a reverse proxy (tailscale serve, nginx, kanban web) can name the
// public host while DNS-rebinding Host headers stay rejected.
func SetAllowedHosts(hosts []string) {
	entries := make([]allowedHostEntry, 0, len(hosts))
	for _, raw := range hosts {
		if e, ok := parseAllowedHost(raw); ok {
			entries = append(entries, e)
		}
	}
	allowedHostsMu.Lock()
	allowedHosts = entries
	allowedHostsMu.Unlock()
}

func configuredAllowedHosts() []allowedHostEntry {
	allowedHostsMu.RLock()
	entries := append([]allowedHostEntry(nil), allowedHosts...)
	allowedHostsMu.RUnlock()
	if raw := os.Getenv("KANBAN_ALLOWED_HOSTS"); raw != "" {
		for part := range strings.SplitSeq(raw, ",") {
			if e, ok := parseAllowedHost(part); ok {
				entries = append(entries, e)
			}
		}
	}
	return entries
}

func parseAllowedHost(raw string) (allowedHostEntry, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return allowedHostEntry{}, false
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return allowedHostEntry{}, false
		}
		s = u.Host
	}
	host, port, ok := splitHostPort(s)
	if !ok || host == "" {
		return allowedHostEntry{}, false
	}
	if port != "" && !validPort(port) {
		return allowedHostEntry{}, false
	}
	canon, ip := canonicalHost(host)
	return allowedHostEntry{host: canon, ip: ip, port: canonicalPort(port)}, true
}

// AllowedHost reports whether hostport (an HTTP Host header value) is a
// loopback name or one of the configured hosts. This is the Host allowlist
// that keeps DNS-rebinding requests (attacker-controlled Host) out even when
// Origin matches Host.
func AllowedHost(hostport string) bool {
	host, port, ok := splitHostPort(strings.TrimSpace(hostport))
	if !ok || host == "" {
		return false
	}
	if port != "" && !validPort(port) {
		return false
	}
	canon, ip := canonicalHost(host)
	if canon == "localhost" || (ip != nil && ip.IsLoopback()) {
		return true
	}
	for _, e := range configuredAllowedHosts() {
		if e.ip != nil && ip != nil {
			if !e.ip.Equal(ip) {
				continue
			}
		} else if e.host != canon {
			continue
		}
		if e.port != "" && e.port != canonicalPort(port) {
			continue
		}
		return true
	}
	return false
}

// CheckSameOrigin rejects WebSocket upgrades whose Origin header is missing,
// unparseable, doesn't match the request scheme, or points at a host other
// than the request's allowlisted Host. Matching only Origin to the
// attacker-controlled Host header would allow DNS rebinding; requiring the
// Host itself to be loopback or explicitly configured closes that.
func CheckSameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || !AllowedHost(r.Host) {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Path != "" && u.Path != "/" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	if scheme != RequestScheme(r) {
		return false
	}
	return sameHostPort(u.Host, r.Host, scheme)
}

// RequestScheme is the scheme the browser used to reach this server. TLS
// terminates at a reverse proxy (tailscale serve, nginx, kanban web) in the
// documented deployments, so X-Forwarded-Proto is honored when present.
func RequestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if xfp := r.Header.Get("X-Forwarded-Proto"); xfp != "" {
		first := strings.TrimSpace(strings.Split(xfp, ",")[0])
		if strings.EqualFold(first, "https") {
			return "https"
		}
	}
	return "http"
}

func sameHostPort(aHostPort, bHostPort, scheme string) bool {
	ah, ap, aok := splitHostPort(aHostPort)
	bh, bp, bok := splitHostPort(bHostPort)
	if !aok || !bok || ah == "" || bh == "" {
		return false
	}
	if ap != "" && !validPort(ap) {
		return false
	}
	if bp != "" && !validPort(bp) {
		return false
	}
	ac, aip := canonicalHost(ah)
	bc, bip := canonicalHost(bh)
	if aip != nil || bip != nil {
		if aip == nil || bip == nil || !aip.Equal(bip) {
			return false
		}
	} else if ac != bc {
		return false
	}
	aPort := canonicalPort(ap)
	if aPort == "" {
		aPort = defaultPort(scheme)
	}
	bPort := canonicalPort(bp)
	if bPort == "" {
		bPort = defaultPort(scheme)
	}
	return aPort == bPort
}

func splitHostPort(hostport string) (host, port string, ok bool) {
	if hostport == "" {
		return "", "", false
	}
	if strings.HasPrefix(hostport, "[") {
		if h, p, err := net.SplitHostPort(hostport); err == nil {
			return h, p, true
		}
		if strings.HasSuffix(hostport, "]") {
			return hostport[1 : len(hostport)-1], "", true
		}
		return "", "", false
	}
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		return h, p, true
	}
	if strings.Contains(hostport, ":") {
		if ip := net.ParseIP(hostport); ip != nil {
			return hostport, "", true
		}
		return "", "", false
	}
	return hostport, "", true
}

func canonicalHost(host string) (string, net.IP) {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if ip := net.ParseIP(h); ip != nil {
		return ip.String(), ip
	}
	return h, nil
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535
}

func canonicalPort(port string) string {
	if port == "" {
		return ""
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return port
	}
	return strconv.Itoa(n)
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}
