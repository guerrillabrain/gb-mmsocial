package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

var (
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	benchPrefix = netip.MustParsePrefix("198.18.0.0/15")
)

func hostOf(rawHost string) string {
	h := strings.TrimSpace(strings.ToLower(rawHost))
	if h == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	h = strings.TrimSuffix(h, ".")
	return h
}

func isPrivateOrReservedIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	if ip.Is4() {
		if cgnatPrefix.Contains(ip) || benchPrefix.Contains(ip) {
			return true
		}
	}
	return false
}

// isInternalHost returns true for any host that must never be fetched for fallback previews
// or sent to noembed.com: tailnet (*.ts.net), *.example.lan, *.intranet.example, localhost,
// single-label hostnames, .local/.internal/.home.arpa, and private/reserved IP literals.
func isInternalHost(rawHost string) bool {
	h := hostOf(rawHost)
	if h == "" {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return isPrivateOrReservedIP(ip)
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") ||
		h == "ts.net" || strings.HasSuffix(h, ".ts.net") ||
		h == "example.lan" || strings.HasSuffix(h, ".example.lan") ||
		h == "intranet.example" || strings.HasSuffix(h, ".intranet.example") ||
		strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal") ||
		strings.HasSuffix(h, ".home.arpa") ||
		strings.HasSuffix(h, ".lan") {
		return true
	}
	if !strings.Contains(h, ".") {
		return true
	}
	return false
}

func newPublicSafeTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   4 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   4 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if isInternalHost(host) {
				return nil, fmt.Errorf("refused connection to internal host %q", host)
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if isPrivateOrReservedIP(ip) {
					return nil, fmt.Errorf("refused connection to non-public IP %s for host %q", ip.String(), host)
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, fmt.Errorf("no public IP addresses for host %q", host)
		},
	}
}

func newPublicSafeClient(timeout time.Duration, hostAllowFn func(host string) bool) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: newPublicSafeTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
				return fmt.Errorf("unsupported redirect scheme %q", req.URL.Scheme)
			}
			if isInternalHost(req.URL.Host) {
				return fmt.Errorf("redirect to internal host %q refused", req.URL.Host)
			}
			if hostAllowFn != nil && !hostAllowFn(req.URL.Host) {
				return fmt.Errorf("redirect outside allowed host %q refused", req.URL.Host)
			}
			return nil
		},
	}
}
