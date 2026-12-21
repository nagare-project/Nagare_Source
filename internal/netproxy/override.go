package netproxy

import (
	"net"
	"net/url"
	"strings"
)

func matchProxyOverride(u *url.URL, override string) bool {
	if u == nil || strings.TrimSpace(override) == "" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	var hostPort string
	if port != "" {
		hostPort = strings.ToLower(net.JoinHostPort(host, port))
	}

	for _, raw := range strings.Split(override, ";") {
		rule := strings.ToLower(strings.TrimSpace(raw))
		if rule == "" {
			continue
		}
		if rule == "<local>" {
			if !strings.Contains(host, ".") && !strings.Contains(host, ":") {
				return true
			}
			continue
		}
		if ruleScheme, rest, ok := strings.Cut(rule, "://"); ok {
			if ruleScheme != scheme {
				continue
			}
			rule = rest
		}
		if idx := strings.IndexByte(rule, '/'); idx >= 0 {
			rule = rule[:idx]
		}
		if rule == "" {
			continue
		}

		if hasExplicitPort(rule) {
			if hostPort != "" && wildcardMatch(rule, hostPort) {
				return true
			}
			if port == "" && strings.HasSuffix(rule, ":*") {
				base := stripBrackets(strings.TrimSuffix(rule, ":*"))
				if wildcardMatch(base, host) {
					return true
				}
			}
			continue
		}

		pattern := stripBrackets(rule)
		if wildcardMatch(pattern, host) {
			return true
		}
	}
	return false
}

func stripBrackets(s string) string {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		return s[1 : len(s)-1]
	}
	return s
}

func hasExplicitPort(rule string) bool {
	if strings.HasPrefix(rule, "[") {
		idx := strings.IndexByte(rule, ']')
		return idx >= 0 && idx+1 < len(rule) && rule[idx+1] == ':'
	}
	return strings.Count(rule, ":") == 1
}

func wildcardMatch(pattern, s string) bool {
	pIdx, sIdx := 0, 0
	starIdx, matchIdx := -1, 0
	for sIdx < len(s) {
		if pIdx < len(pattern) && pattern[pIdx] == s[sIdx] {
			pIdx++
			sIdx++
		} else if pIdx < len(pattern) && pattern[pIdx] == '*' {
			starIdx = pIdx
			matchIdx = sIdx
			pIdx++
		} else if starIdx != -1 {
			pIdx = starIdx + 1
			matchIdx++
			sIdx = matchIdx
		} else {
			return false
		}
	}
	for pIdx < len(pattern) && pattern[pIdx] == '*' {
		pIdx++
	}
	return pIdx == len(pattern)
}
