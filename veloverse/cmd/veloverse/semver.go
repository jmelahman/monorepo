package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	versionRe  = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)
	partNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	sha256Re   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type semVer struct {
	major int
	minor int
	patch int
	pre   []string
}

func parseSemVer(raw string) (semVer, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre []string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		if p := s[idx+1:]; p != "" {
			pre = strings.Split(p, ".")
		}
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semVer{}, fmt.Errorf("invalid semver %q", raw)
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil {
		return semVer{}, fmt.Errorf("invalid semver %q", raw)
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil {
		return semVer{}, fmt.Errorf("invalid semver %q", raw)
	}
	pat := 0
	if len(parts) == 3 {
		pat, err = strconv.Atoi(parts[2])
		if err != nil {
			return semVer{}, fmt.Errorf("invalid semver %q", raw)
		}
	}
	return semVer{major: maj, minor: min, patch: pat, pre: pre}, nil
}

// compareSemVer returns 1 if a > b, -1 if a < b, 0 if equal.
func compareSemVer(a, b semVer) int {
	if a.major != b.major {
		if a.major > b.major {
			return 1
		}
		return -1
	}
	if a.minor != b.minor {
		if a.minor > b.minor {
			return 1
		}
		return -1
	}
	if a.patch != b.patch {
		if a.patch > b.patch {
			return 1
		}
		return -1
	}
	if len(a.pre) == 0 && len(b.pre) == 0 {
		return 0
	}
	// Release (no pre-release) > any pre-release.
	if len(a.pre) == 0 {
		return 1
	}
	if len(b.pre) == 0 {
		return -1
	}
	n := len(a.pre)
	if len(b.pre) < n {
		n = len(b.pre)
	}
	for i := 0; i < n; i++ {
		ai, aErr := strconv.ParseInt(a.pre[i], 10, 64)
		bi, bErr := strconv.ParseInt(b.pre[i], 10, 64)
		switch {
		case aErr == nil && bErr == nil:
			if ai != bi {
				if ai > bi {
					return 1
				}
				return -1
			}
		case aErr == nil && bErr != nil:
			return -1
		case aErr != nil && bErr == nil:
			return 1
		default:
			if a.pre[i] != b.pre[i] {
				if a.pre[i] > b.pre[i] {
					return 1
				}
				return -1
			}
		}
	}
	if len(a.pre) > len(b.pre) {
		return 1
	}
	if len(a.pre) < len(b.pre) {
		return -1
	}
	return 0
}

func isNewerVersion(candidate, current string) bool {
	a, errA := parseSemVer(candidate)
	b, errB := parseSemVer(current)
	if errA != nil || errB != nil {
		return false
	}
	return compareSemVer(a, b) > 0
}
