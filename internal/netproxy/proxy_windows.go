//go:build windows

package netproxy

import (
	"net/http"
	"net/url"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

const (
	winInternetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	winProxyCacheTTL       = 30 * time.Second
)

type winProxySnapshot struct {
	enabled  bool
	server   string
	override string
}

var (
	winProxyMu        sync.Mutex
	winProxyCached    winProxySnapshot
	winProxyFetchedAt time.Time
	winProxyNow       = time.Now
	winProxyReader    = readWindowsRegistryProxy
)

func platformProxyForRequest(req *http.Request) (*url.URL, error) {
	snap := cachedWindowsProxy()
	if !snap.enabled || snap.server == "" {
		return nil, nil
	}
	if matchProxyOverride(req.URL, snap.override) {
		return nil, nil
	}
	return parseWindowsProxyServer(snap.server, req.URL.Scheme)
}

func cachedWindowsProxy() winProxySnapshot {
	winProxyMu.Lock()
	defer winProxyMu.Unlock()
	now := winProxyNow()
	if !winProxyFetchedAt.IsZero() && !now.Before(winProxyFetchedAt) && now.Sub(winProxyFetchedAt) < winProxyCacheTTL {
		return winProxyCached
	}
	winProxyCached = winProxyReader()
	winProxyFetchedAt = now
	return winProxyCached
}

func readWindowsRegistryProxy() winProxySnapshot {
	k, err := registry.OpenKey(registry.CURRENT_USER, winInternetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		return winProxySnapshot{}
	}
	defer k.Close()

	enable, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enable == 0 {
		return winProxySnapshot{}
	}
	server, _, err := k.GetStringValue("ProxyServer")
	if err != nil || server == "" {
		return winProxySnapshot{}
	}
	override, _, _ := k.GetStringValue("ProxyOverride")
	return winProxySnapshot{
		enabled:  true,
		server:   server,
		override: override,
	}
}
