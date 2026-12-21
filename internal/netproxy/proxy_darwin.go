//go:build darwin && !ios

package netproxy

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	darwinProxyCacheTTL   = 30 * time.Second
	darwinProxyCmdTimeout = 2 * time.Second
)

type darwinProxySnapshot struct {
	httpEnabled  bool
	httpHost     string
	httpPort     string
	httpsEnabled bool
	httpsHost    string
	httpsPort    string
	socksEnabled bool
	socksHost    string
	socksPort    string
	exceptions   []string
}

var (
	darwinProxyMu        sync.Mutex
	darwinProxyCached    darwinProxySnapshot
	darwinProxyFetchedAt time.Time
	darwinProxyNow       = time.Now
	darwinProxyReader    = readDarwinSystemProxy
	darwinProxyExec      = func(ctx context.Context) ([]byte, error) {
		return exec.CommandContext(ctx, "scutil", "--proxy").Output()
	}
)

func platformProxyForRequest(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	snap := cachedDarwinProxy()
	if matchDarwinExceptions(req.URL, snap.exceptions) {
		return nil, nil
	}

	scheme := strings.ToLower(strings.TrimSpace(req.URL.Scheme))
	switch scheme {
	case "https":
		if snap.httpsEnabled {
			if u := buildDarwinProxyURL("http", snap.httpsHost, snap.httpsPort); u != nil {
				return u, nil
			}
		}
	case "http":
		if snap.httpEnabled {
			if u := buildDarwinProxyURL("http", snap.httpHost, snap.httpPort); u != nil {
				return u, nil
			}
		}
	}

	if snap.socksEnabled {
		if u := buildDarwinProxyURL("socks5h", snap.socksHost, snap.socksPort); u != nil {
			return u, nil
		}
	}
	return nil, nil
}

func cachedDarwinProxy() darwinProxySnapshot {
	darwinProxyMu.Lock()
	defer darwinProxyMu.Unlock()
	now := darwinProxyNow()
	if !darwinProxyFetchedAt.IsZero() && !now.Before(darwinProxyFetchedAt) && now.Sub(darwinProxyFetchedAt) < darwinProxyCacheTTL {
		return darwinProxyCached
	}
	darwinProxyCached = darwinProxyReader()
	darwinProxyFetchedAt = now
	return darwinProxyCached
}

func readDarwinSystemProxy() darwinProxySnapshot {
	ctx, cancel := context.WithTimeout(context.Background(), darwinProxyCmdTimeout)
	defer cancel()

	out, err := darwinProxyExec(ctx)
	if err != nil || len(out) == 0 {
		return darwinProxySnapshot{}
	}
	return parseDarwinProxyOutput(string(out))
}

func parseDarwinProxyOutput(raw string) darwinProxySnapshot {
	var snap darwinProxySnapshot
	depth := 0
	rootSeen := false
	inExceptions := false
	exceptionsDepth := 0

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if trimmed == "}" {
			if inExceptions && depth == exceptionsDepth {
				inExceptions = false
			}
			if depth > 0 {
				depth--
			}
			continue
		}
		if strings.Contains(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
			continue
		}

		topDepth := 0
		if rootSeen {
			topDepth = 1
		}

		if strings.HasSuffix(trimmed, "{") {
			if !rootSeen && !strings.Contains(trimmed, ":") {
				rootSeen = true
				depth = 1
				continue
			}
			if depth == topDepth {
				if key, _, ok := strings.Cut(trimmed, ":"); ok && strings.TrimSpace(key) == "ExceptionsList" {
					inExceptions = true
					exceptionsDepth = depth + 1
				}
			}
			depth++
			continue
		}

		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)

		if inExceptions && depth == exceptionsDepth {
			if val != "" {
				snap.exceptions = append(snap.exceptions, val)
			}
			continue
		}

		if depth != topDepth {
			continue
		}

		switch key {
		case "HTTPEnable":
			snap.httpEnabled = parseDarwinBool(val)
		case "HTTPProxy":
			snap.httpHost = val
		case "HTTPPort":
			snap.httpPort = val
		case "HTTPSEnable":
			snap.httpsEnabled = parseDarwinBool(val)
		case "HTTPSProxy":
			snap.httpsHost = val
		case "HTTPSPort":
			snap.httpsPort = val
		case "SOCKSEnable":
			snap.socksEnabled = parseDarwinBool(val)
		case "SOCKSProxy":
			snap.socksHost = val
		case "SOCKSPort":
			snap.socksPort = val
		}
	}
	return snap
}

func parseDarwinBool(v string) bool {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	return err == nil && n != 0
}

func buildDarwinProxyURL(scheme, host, port string) *url.URL {
	host = stripBrackets(strings.TrimSpace(host))
	port = strings.TrimSpace(port)
	if host == "" || port == "" {
		return nil
	}
	if strings.ContainsAny(host, " \t\r\n@/?#\\") {
		return nil
	}
	portNum, err := strconv.Atoi(port)
	if err != nil || portNum <= 0 || portNum > 65535 {
		return nil
	}
	rawURL := scheme + "://" + net.JoinHostPort(host, strconv.Itoa(portNum))
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil
	}
	if err := validateProxyURL(u); err != nil {
		return nil
	}
	return u
}

func matchDarwinExceptions(u *url.URL, exceptions []string) bool {
	if u == nil || len(exceptions) == 0 {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	hostAddr, hostIsIP := parseIPAddr(host)

	for _, rawRule := range exceptions {
		rule := strings.ToLower(strings.TrimSpace(rawRule))
		if rule == "" {
			continue
		}
		if strings.Contains(rule, "/") {
			if prefix, ok := parseDarwinCIDR(rule); ok && hostIsIP && prefix.Contains(hostAddr) {
				return true
			}
			continue
		}

		pattern := stripBrackets(rule)
		if hostIsIP {
			if ruleAddr, ok := parseIPAddr(pattern); ok && ruleAddr == hostAddr {
				return true
			}
		}
		if strings.HasPrefix(pattern, ".") && strings.HasSuffix(host, pattern) {
			return true
		}
		if wildcardMatch(pattern, host) {
			return true
		}
	}
	return false
}

func parseIPAddr(s string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(stripBrackets(strings.TrimSpace(s)))
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}

func parseDarwinCIDR(rule string) (netip.Prefix, bool) {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return netip.Prefix{}, false
	}
	addrPart, bitsPart, ok := strings.Cut(rule, "/")
	if !ok {
		return netip.Prefix{}, false
	}
	addrPart = stripBrackets(strings.TrimSpace(addrPart))
	bitsPart = strings.TrimSpace(bitsPart)
	if addrPart == "" || bitsPart == "" {
		return netip.Prefix{}, false
	}

	if prefix, err := netip.ParsePrefix(addrPart + "/" + bitsPart); err == nil {
		return prefix, true
	}
	if strings.Contains(addrPart, ":") {
		return netip.Prefix{}, false
	}

	octets := strings.Split(addrPart, ".")
	if len(octets) == 0 || len(octets) >= 4 {
		return netip.Prefix{}, false
	}
	for _, oct := range octets {
		if oct == "" {
			return netip.Prefix{}, false
		}
	}
	for len(octets) < 4 {
		octets = append(octets, "0")
	}
	prefix, err := netip.ParsePrefix(strings.Join(octets, ".") + "/" + bitsPart)
	if err != nil {
		return netip.Prefix{}, false
	}
	return prefix, true
}
