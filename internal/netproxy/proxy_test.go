package netproxy

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestProxyForRequestPrefersEnvOverPlatform(t *testing.T) {
	origEnv := envProxyFunc
	origPlatform := platformProxyFunc
	t.Cleanup(func() {
		envProxyFunc = origEnv
		platformProxyFunc = origPlatform
	})

	envURL, _ := url.Parse("http://127.0.0.1:7890")
	platformURL, _ := url.Parse("socks5h://127.0.0.1:7891")
	envProxyFunc = func(*http.Request) (*url.URL, error) { return envURL, nil }
	platformProxyFunc = func(*http.Request) (*url.URL, error) { return platformURL, nil }

	req, _ := http.NewRequest(http.MethodGet, "https://nyaa.si/?page=rss", nil)
	got, err := ProxyForRequest(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got == nil || got.String() != envURL.String() {
		t.Fatalf("got %v, want %v", got, envURL)
	}
}

func TestProxyForRequestFallsBackToPlatformAndRejectsBadScheme(t *testing.T) {
	origEnv := envProxyFunc
	origPlatform := platformProxyFunc
	t.Cleanup(func() {
		envProxyFunc = origEnv
		platformProxyFunc = origPlatform
	})
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")

	platformURL, _ := url.Parse("socks5h://127.0.0.1:7891")
	envProxyFunc = func(*http.Request) (*url.URL, error) { return nil, nil }
	platformProxyFunc = func(*http.Request) (*url.URL, error) { return platformURL, nil }

	req, _ := http.NewRequest(http.MethodGet, "https://nyaa.si/?page=rss", nil)
	got, err := ProxyForRequest(req)
	if err != nil || got == nil || got.String() != platformURL.String() {
		t.Fatalf("got (%v, %v), want (%v, nil)", got, err, platformURL)
	}

	badURL, _ := url.Parse("file:///etc/passwd")
	envProxyFunc = func(*http.Request) (*url.URL, error) { return badURL, nil }
	if _, err := ProxyForRequest(req); err == nil {
		t.Fatal("expected unsupported scheme error")
	}
}

func TestSanitizeErrorRedactsCredentialsAndPreservesContextErrors(t *testing.T) {
	if !errors.Is(SanitizeError(context.DeadlineExceeded, nil), context.DeadlineExceeded) {
		t.Fatal("DeadlineExceeded should be preserved")
	}
	if !errors.Is(SanitizeError(context.Canceled, nil), context.Canceled) {
		t.Fatal("Canceled should be preserved")
	}
	proxyURL, _ := url.Parse("http://bob:topsecret@127.0.0.1:7890")
	raw := &url.Error{
		Op:  "Get",
		URL: "https://nyaa.si",
		Err: errors.New("proxyconnect tcp: dial http://bob:topsecret@127.0.0.1:7890: refused"),
	}
	clean := SanitizeError(raw, proxyURL)
	if strings.Contains(clean.Error(), "bob") || strings.Contains(clean.Error(), "topsecret") {
		t.Fatalf("credentials leaked: %v", clean)
	}
}
