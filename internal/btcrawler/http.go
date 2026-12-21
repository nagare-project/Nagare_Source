package btcrawler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nagare-project/Nagare_Source/internal/netproxy"
)

// StaticFetcher feeds a saved response through the same extraction path as a
// network request. It is intended for offline fixtures and CI self-tests.
type StaticFetcher struct {
	Response Response
}

func (fetcher StaticFetcher) Fetch(_ context.Context, request Request) (Response, error) {
	response := fetcher.Response
	if int64(len(response.Body)) > request.MaxBytes {
		return Response{}, fmt.Errorf("response exceeds %d bytes", request.MaxBytes)
	}
	if response.URL == "" {
		response.URL = request.URL
	}
	return response, nil
}

// HTTPFetcher executes a Source Spec request with redirect, DNS, timeout, and
// response-size enforcement. Outbound requests honor environment proxy settings
// and OS system proxy settings (macOS/Windows) while still enforcing
// allowed_hosts and target validation on the initial URL and every redirect.
type HTTPFetcher struct {
	// Proxy overrides proxy resolution for tests; nil uses netproxy.ProxyForRequest.
	Proxy func(*http.Request) (*url.URL, error)
}

func (fetcher HTTPFetcher) Fetch(ctx context.Context, request Request) (Response, error) {
	if err := validateRequestTarget(request.URL, request.AllowedHosts); err != nil {
		return Response{}, err
	}
	timeout := time.Duration(request.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	requestContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	proxyFunc := fetcher.Proxy
	if proxyFunc == nil {
		proxyFunc = netproxy.ProxyForRequest
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	directTransport := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if !hostAllowed(strings.ToLower(strings.TrimRight(host, ".")), request.AllowedHosts) {
				return nil, fmt.Errorf("host %q is outside allowed_hosts", host)
			}
			addresses, err := resolvePublic(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastError error
			for _, resolved := range addresses {
				connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(resolved.String(), port))
				if err == nil {
					return connection, nil
				}
				lastError = err
			}
			return nil, lastError
		},
	}
	defer directTransport.CloseIdleConnections()

	rt := &perHopProxyTransport{
		direct:          directTransport,
		proxyFunc:       proxyFunc,
		dialer:          dialer,
		timeout:         timeout,
		proxyTransports: map[string]*http.Transport{},
	}
	defer rt.CloseIdleConnections()

	client := &http.Client{
		Transport: rt,
		Timeout:   timeout,
		CheckRedirect: func(next *http.Request, previous []*http.Request) error {
			if len(previous) > request.MaxRedirects {
				return fmt.Errorf("redirect limit %d exceeded", request.MaxRedirects)
			}
			return validateRequestTarget(next.URL.String(), request.AllowedHosts)
		},
	}
	httpRequest, err := http.NewRequestWithContext(requestContext, request.Method, request.URL, bytes.NewReader(request.Body))
	if err != nil {
		return Response{}, err
	}
	httpRequest.Header = request.Headers.Clone()
	if httpRequest.Header == nil {
		httpRequest.Header = make(http.Header)
	}
	if httpRequest.Header.Get("User-Agent") == "" {
		httpRequest.Header.Set("User-Agent", "Nagare-Source/1 (+https://github.com/nagare-project/Nagare_Source)")
	}
	for key := range httpRequest.Header {
		if strings.EqualFold(key, "Authorization") || strings.EqualFold(key, "Cookie") {
			return Response{}, fmt.Errorf("fixed %s header is forbidden", key)
		}
	}
	response, err := client.Do(httpRequest)
	if err != nil {
		return Response{}, sanitizeRequestErrorWithProxies(err, rt.SeenProxies())
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Response{}, fmt.Errorf("HTTP status %d", response.StatusCode)
	}
	if response.ContentLength > request.MaxBytes {
		return Response{}, fmt.Errorf("response content length %d exceeds %d bytes", response.ContentLength, request.MaxBytes)
	}
	reader := io.LimitReader(response.Body, request.MaxBytes+1)
	body, err := io.ReadAll(reader)
	if err != nil {
		return Response{}, err
	}
	if int64(len(body)) > request.MaxBytes {
		return Response{}, fmt.Errorf("response exceeds %d bytes", request.MaxBytes)
	}
	return Response{URL: response.Request.URL.String(), Body: body}, nil
}

// perHopProxyTransport routes each request hop independently: direct hops always
// use directTransport (Proxy: nil + hostAllowed + resolvePublic), while proxied
// hops use a transport pinned to that hop's proxy URL so direct and proxied
// dialing can never be confused across redirects.
type perHopProxyTransport struct {
	direct    *http.Transport
	proxyFunc func(*http.Request) (*url.URL, error)
	dialer    *net.Dialer
	timeout   time.Duration

	mu              sync.Mutex
	proxyTransports map[string]*http.Transport
	seenProxies     []*url.URL
}

func (t *perHopProxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxyURL, err := t.proxyFunc(req)
	if err != nil {
		return nil, err
	}
	if proxyURL == nil {
		return t.direct.RoundTrip(req)
	}
	tr := t.transportForProxy(proxyURL)
	return tr.RoundTrip(req)
}

func (t *perHopProxyTransport) transportForProxy(proxyURL *url.URL) *http.Transport {
	key := proxyURL.String()
	t.mu.Lock()
	defer t.mu.Unlock()
	if existing, ok := t.proxyTransports[key]; ok {
		return existing
	}
	cloned := *proxyURL
	t.seenProxies = append(t.seenProxies, &cloned)
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(&cloned),
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   t.timeout,
		ResponseHeaderTimeout: t.timeout,
		DialContext:           t.dialer.DialContext,
	}
	t.proxyTransports[key] = tr
	return tr
}

func (t *perHopProxyTransport) SeenProxies() []*url.URL {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]*url.URL, len(t.seenProxies))
	copy(out, t.seenProxies)
	return out
}

func (t *perHopProxyTransport) CloseIdleConnections() {
	t.mu.Lock()
	transports := make([]*http.Transport, 0, len(t.proxyTransports))
	for _, tr := range t.proxyTransports {
		transports = append(transports, tr)
	}
	t.mu.Unlock()
	for _, tr := range transports {
		tr.CloseIdleConnections()
	}
}

func sanitizeRequestError(err error) error {
	return sanitizeRequestErrorWithProxies(err, nil)
}

func sanitizeRequestErrorWithProxies(err error, proxies []*url.URL) error {
	operation := "HTTP"
	cur := err
	for range 8 {
		var urlError *url.Error
		if !errors.As(cur, &urlError) {
			break
		}
		if urlError.Op != "" {
			operation = urlError.Op
		}
		if urlError.Err == nil {
			break
		}
		cur = urlError.Err
	}
	sanitized := netproxy.SanitizeError(cur, nil)
	for _, proxyURL := range proxies {
		sanitized = netproxy.SanitizeError(sanitized, proxyURL)
	}
	return fmt.Errorf("%s request failed: %w", operation, sanitized)
}

func validateRequestTarget(rawURL string, allowedHosts []string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("scheme %q is not allowed", parsed.Scheme)
	}
	if parsed.User != nil {
		return errors.New("URL credentials are forbidden")
	}
	host := strings.ToLower(strings.TrimRight(parsed.Hostname(), "."))
	if host == "" {
		return errors.New("URL has no host")
	}
	if strings.Contains(host, "%") {
		return fmt.Errorf("host %q with zone identifier is forbidden", host)
	}
	if !hostAllowed(host, allowedHosts) {
		return fmt.Errorf("host %q is outside allowed_hosts", host)
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicIP(ip) {
		return fmt.Errorf("non-public IP %q is forbidden", host)
	}
	if host == "localhost" || host == "local" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return fmt.Errorf("local host %q is forbidden", host)
	}
	port := parsed.Port()
	if port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return errors.New("URL port is invalid")
		}
	}
	return nil
}

func resolvePublic(ctx context.Context, host string) ([]net.IP, error) {
	if parsed := net.ParseIP(host); parsed != nil {
		if !isPublicIP(parsed) {
			return nil, fmt.Errorf("non-public IP %q is forbidden", host)
		}
		return []net.IP{parsed}, nil
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", host, err)
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("host %q resolved to no addresses", host)
	}
	result := make([]net.IP, 0, len(addresses))
	for _, address := range addresses {
		if !isPublicIP(address.IP) {
			return nil, fmt.Errorf("host %q resolved to forbidden address %s", host, address.IP)
		}
		result = append(result, address.IP)
	}
	return result, nil
}

var (
	cgnatPrefix     = netip.MustParsePrefix("100.64.0.0/10")
	thisNetV4Prefix = netip.MustParsePrefix("0.0.0.0/8")
)

func isPublicIP(ip net.IP) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if addr.Is4() && (cgnatPrefix.Contains(addr) || thisNetV4Prefix.Contains(addr)) {
		return false
	}
	return true
}

func hostAllowed(host string, allowedHosts []string) bool {
	for _, allowed := range allowedHosts {
		allowed = strings.ToLower(strings.TrimSuffix(allowed, "."))
		if host == allowed {
			return true
		}
		if strings.HasPrefix(allowed, "*.") {
			suffix := strings.TrimPrefix(allowed, "*")
			if strings.HasSuffix(host, suffix) && host != strings.TrimPrefix(suffix, ".") {
				return true
			}
		}
	}
	return false
}
