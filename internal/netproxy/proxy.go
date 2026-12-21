// Package netproxy 解析出站请求的代理配置（环境变量优先，Windows / macOS 回退到系统代理）。
//
// 当前支持：
//   - 标准环境变量 HTTP_PROXY / HTTPS_PROXY / NO_PROXY（含小写形式，与 net/http.ProxyFromEnvironment 对齐）
//   - Windows 注册表 HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings
//     的固定系统代理（ProxyEnable=1、ProxyServer、ProxyOverride），带 30 秒缓存
//   - macOS 系统代理（通过 scutil --proxy 读取 HTTPEnable/HTTPSEnable/SOCKSEnable 与
//     ExceptionsList 绕过列表），带 30 秒缓存
package netproxy

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
)

var allowedProxySchemes = map[string]bool{
	"http":    true,
	"https":   true,
	"socks5":  true,
	"socks5h": true,
}

var urlUserinfoRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s?#]+)@`)

var (
	envProxyFunc      = http.ProxyFromEnvironment
	platformProxyFunc = platformProxyForRequest
)

// ProxyForRequest 返回给定请求应使用的代理地址；直连返回 (nil, nil)。
// 环境变量优先；若当前请求协议对应的代理环境变量已配置（如命中 NO_PROXY 绕过），则不再回退系统代理配置。
func ProxyForRequest(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	proxyURL, err := envProxyFunc(req)
	if err != nil {
		return nil, SanitizeError(err, nil)
	}
	if proxyURL != nil {
		if err := validateProxyURL(proxyURL); err != nil {
			return nil, err
		}
		return proxyURL, nil
	}
	if hasEnvProxyForScheme(req.URL.Scheme) {
		return nil, nil
	}
	return platformProxyFunc(req)
}

func hasEnvProxyForScheme(scheme string) bool {
	switch strings.ToLower(strings.TrimSpace(scheme)) {
	case "https":
		return strings.TrimSpace(os.Getenv("HTTPS_PROXY")) != "" ||
			strings.TrimSpace(os.Getenv("https_proxy")) != ""
	case "http":
		return strings.TrimSpace(os.Getenv("HTTP_PROXY")) != "" ||
			strings.TrimSpace(os.Getenv("http_proxy")) != ""
	default:
		return false
	}
}

func validateProxyURL(u *url.URL) error {
	if u == nil {
		return nil
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if !allowedProxySchemes[scheme] {
		return errors.New("unsupported proxy scheme")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return errors.New("proxy URL missing host")
	}
	u.Scheme = scheme
	return nil
}

// parseWindowsProxyServer 解析 Windows 注册表 ProxyServer 字段。
func parseWindowsProxyServer(raw, reqScheme string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	reqScheme = strings.ToLower(strings.TrimSpace(reqScheme))

	if !strings.Contains(raw, "=") {
		return parseSingleProxy(raw, "http")
	}

	entries := map[string]string{}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		proto, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		proto = strings.ToLower(strings.TrimSpace(proto))
		val = strings.TrimSpace(val)
		if proto != "" && val != "" {
			entries[proto] = val
		}
	}

	if val, ok := entries[reqScheme]; ok {
		return parseSingleProxy(val, "http")
	}
	if val, ok := entries["socks"]; ok {
		return parseSingleProxy(val, "socks5h")
	}
	return nil, nil
}

func parseSingleProxy(raw, defaultScheme string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	candidate := raw
	if strings.Contains(candidate, "://") {
		scheme, rest, _ := strings.Cut(candidate, "://")
		lowerScheme := strings.ToLower(strings.TrimSpace(scheme))
		if lowerScheme == "socks" {
			candidate = "socks5h://" + rest
		}
	} else {
		candidate = defaultScheme + "://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil {
		return nil, errors.New("invalid system proxy configuration")
	}
	if err := validateProxyURL(u); err != nil {
		return nil, err
	}
	return u, nil
}

// SanitizeError 剥离错误链中所有嵌套 *url.Error 的 URL 以及可能泄露的代理账号密码与原始代理地址。
// 保留 context.Canceled / context.DeadlineExceeded 语义。
func SanitizeError(err error, proxyURL *url.URL) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	cur := err
	for {
		var ue *url.Error
		if errors.As(cur, &ue) && ue.Err != nil {
			cur = ue.Err
			continue
		}
		break
	}
	msg := cur.Error()
	if proxyURL != nil {
		if s := proxyURL.String(); s != "" {
			msg = strings.ReplaceAll(msg, s, "<proxy>")
		}
		if proxyURL.User != nil {
			if rawUser := proxyURL.User.String(); rawUser != "" {
				msg = strings.ReplaceAll(msg, rawUser, "<redacted>")
			}
			if user := proxyURL.User.Username(); user != "" {
				msg = strings.ReplaceAll(msg, user, "<redacted>")
				if esc := url.User(user).String(); esc != "" && esc != user {
					msg = strings.ReplaceAll(msg, esc, "<redacted>")
				}
			}
			if pass, hasPass := proxyURL.User.Password(); hasPass && pass != "" {
				msg = strings.ReplaceAll(msg, pass, "<redacted>")
				if esc := url.QueryEscape(pass); esc != "" && esc != pass {
					msg = strings.ReplaceAll(msg, esc, "<redacted>")
				}
				if esc := url.PathEscape(pass); esc != "" && esc != pass {
					msg = strings.ReplaceAll(msg, esc, "<redacted>")
				}
			}
		}
	}
	msg = urlUserinfoRe.ReplaceAllString(msg, "${1}<redacted>@")
	return errors.New(msg)
}
