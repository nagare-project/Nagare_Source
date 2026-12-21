//go:build !windows && (!darwin || ios)

package netproxy

import (
	"net/http"
	"net/url"
)

func platformProxyForRequest(*http.Request) (*url.URL, error) {
	return nil, nil
}
