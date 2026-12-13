package booktracker

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

const dialTimeout = 15 * time.Second

func parseProxyURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q", u.Scheme)
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("proxy host is empty")
	}
	if u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), proxyDefaultPort(u.Scheme))
	}
	return u, nil
}

func proxyDefaultPort(scheme string) string {
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return "1080"
	}
}

func applyProxy(transport *http.Transport, u *url.URL) {
	if u == nil {
		return
	}
	if u.Scheme != "socks5" && u.Scheme != "socks5h" {
		transport.Proxy = http.ProxyURL(u)
		return
	}
	var auth *proxy.Auth
	if u.User != nil {
		auth = &proxy.Auth{User: u.User.Username()}
		if pw, ok := u.User.Password(); ok {
			auth.Password = pw
		}
	}
	dialer, err := proxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{Timeout: dialTimeout})
	if err != nil {
		return
	}
	cd, ok := dialer.(proxy.ContextDialer)
	if !ok {
		return
	}
	transport.DialContext = cd.DialContext
}
