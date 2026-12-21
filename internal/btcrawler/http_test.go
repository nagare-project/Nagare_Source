package btcrawler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestHTTPFetcherUsesConfiguredProxyForAllowedHost(t *testing.T) {
	var seenHost string
	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHost = r.Host
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer proxyServer.Close()

	proxyURL, err := url.Parse(proxyServer.URL)
	if err != nil {
		t.Fatalf("parse proxy url: %v", err)
	}
	fetcher := HTTPFetcher{
		Proxy: func(*http.Request) (*url.URL, error) {
			return proxyURL, nil
		},
	}
	resp, err := fetcher.Fetch(context.Background(), Request{
		Method:       http.MethodGet,
		URL:          "http://api.example.test/feed",
		AllowedHosts: []string{"api.example.test"},
		MaxRedirects: 3,
		MaxBytes:     1024,
		TimeoutMS:    5000,
	})
	if err != nil {
		t.Fatalf("expected proxied request to succeed, got %v", err)
	}
	if seenHost != "api.example.test" {
		t.Fatalf("expected proxy to receive host api.example.test, got %q", seenHost)
	}
	if string(resp.Body) != `{"ok":true}` {
		t.Fatalf("unexpected body %q", string(resp.Body))
	}
}

func TestHTTPFetcherProxyStillBlocksDisallowedHostAndRedirects(t *testing.T) {
	called := 0
	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		if r.Host == "api.example.test" {
			http.Redirect(w, r, "http://evil.test/steal", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer proxyServer.Close()

	proxyURL, _ := url.Parse(proxyServer.URL)
	fetcher := HTTPFetcher{
		Proxy: func(*http.Request) (*url.URL, error) {
			return proxyURL, nil
		},
	}

	if _, err := fetcher.Fetch(context.Background(), Request{
		Method:       http.MethodGet,
		URL:          "http://evil.test/feed",
		AllowedHosts: []string{"api.example.test"},
		MaxRedirects: 3,
		MaxBytes:     1024,
		TimeoutMS:    5000,
	}); err == nil || !strings.Contains(err.Error(), "outside allowed_hosts") {
		t.Fatalf("expected disallowed host to be blocked before proxy, got %v", err)
	}
	if called != 0 {
		t.Fatalf("proxy should not be called for disallowed host, called=%d", called)
	}

	if _, err := fetcher.Fetch(context.Background(), Request{
		Method:       http.MethodGet,
		URL:          "http://127.0.0.1/feed",
		AllowedHosts: []string{"127.0.0.1"},
		MaxRedirects: 3,
		MaxBytes:     1024,
		TimeoutMS:    5000,
	}); err == nil || !strings.Contains(err.Error(), "non-public IP") {
		t.Fatalf("expected non-public IP target to be blocked even with proxy, got %v", err)
	}

	if _, err := fetcher.Fetch(context.Background(), Request{
		Method:       http.MethodGet,
		URL:          "http://api.example.test/start",
		AllowedHosts: []string{"api.example.test"},
		MaxRedirects: 3,
		MaxBytes:     1024,
		TimeoutMS:    5000,
	}); err == nil || !strings.Contains(err.Error(), "outside allowed_hosts") {
		t.Fatalf("expected redirect to disallowed host to be blocked, got %v", err)
	}
	if called != 1 {
		t.Fatalf("proxy should only see the initial allowed request, called=%d", called)
	}
}

func TestHTTPFetcherSanitizesProxyCredentialsOnError(t *testing.T) {
	proxyURL, _ := url.Parse("http://alice:super-secret@127.0.0.1:1")
	fetcher := HTTPFetcher{
		Proxy: func(*http.Request) (*url.URL, error) {
			return proxyURL, nil
		},
	}
	_, err := fetcher.Fetch(context.Background(), Request{
		Method:       http.MethodGet,
		URL:          "http://api.example.test/feed",
		AllowedHosts: []string{"api.example.test"},
		MaxRedirects: 3,
		MaxBytes:     1024,
		TimeoutMS:    2000,
	})
	if err == nil {
		t.Fatal("expected error when proxy port is closed")
	}
	if strings.Contains(err.Error(), "super-secret") || strings.Contains(err.Error(), "alice") {
		t.Fatalf("error leaked proxy credentials: %v", err)
	}

	atPassProxy, _ := url.Parse("http://alice:p@ssword@127.0.0.1:1")
	fetcherAt := HTTPFetcher{
		Proxy: func(*http.Request) (*url.URL, error) {
			return atPassProxy, nil
		},
	}
	_, err = fetcherAt.Fetch(context.Background(), Request{
		Method:       http.MethodGet,
		URL:          "http://api.example.test/feed",
		AllowedHosts: []string{"api.example.test"},
		MaxRedirects: 3,
		MaxBytes:     1024,
		TimeoutMS:    2000,
	})
	if err == nil {
		t.Fatal("expected error when proxy port is closed")
	}
	if strings.Contains(err.Error(), "ssword") || strings.Contains(err.Error(), "alice") {
		t.Fatalf("error leaked proxy password containing @: %v", err)
	}
}

func TestHTTPFetcherRedirectDowngradeToDirectStillEnforcesDirectChecks(t *testing.T) {
	proxyHits := 0
	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits++
		http.Redirect(w, r, "http://direct.example.test/next", http.StatusFound)
	}))
	defer proxyServer.Close()

	proxyURL, _ := url.Parse(proxyServer.URL)
	fetcher := HTTPFetcher{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if req.URL.Hostname() == "api.example.test" {
				return proxyURL, nil
			}
			// Second hop downgrades to direct (e.g. NO_PROXY match).
			return nil, nil
		},
	}
	_, err := fetcher.Fetch(context.Background(), Request{
		Method:       http.MethodGet,
		URL:          "http://api.example.test/start",
		AllowedHosts: []string{"api.example.test", "direct.example.test"},
		MaxRedirects: 3,
		MaxBytes:     1024,
		TimeoutMS:    3000,
	})
	if err == nil {
		t.Fatal("expected direct hop to fail")
	}
	if proxyHits != 1 {
		t.Fatalf("expected second hop to bypass proxy and use direct transport, proxyHits=%d", proxyHits)
	}
}
