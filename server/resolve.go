package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	maxRedirectHops = 5
	resolveTimeout  = 5 * time.Second
)

// newNoRedirectSafeClient returns an HTTP client that uses the public-safe transport
// and NEVER automatically follows redirects, so we can inspect Location headers hop by hop
// without ever fetching the final destination page.
func newNoRedirectSafeClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: newPublicSafeTransport(),
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func isRedirectStatus(code int) bool {
	return code == http.StatusMovedPermanently ||
		code == http.StatusFound ||
		code == http.StatusSeeOther ||
		code == http.StatusTemporaryRedirect ||
		code == http.StatusPermanentRedirect
}

// resolveShortOrShareURL follows ONLY shortener and share-link redirect hops (Location headers),
// stopping immediately once a non-shortener/non-share destination URL is reached.
// It NEVER fetches the destination page, enforces netguard internal-host checks on every hop,
// respects BlockedDomains, and caps redirect hops at maxRedirectHops.
func (p *Plugin) resolveShortOrShareURL(rawURL string, cfg *EffectiveConfig) (string, error) {
	if !isShortOrShareURL(rawURL) {
		return rawURL, nil
	}
	client := p.noRedirectClient
	if client == nil {
		client = newNoRedirectSafeClient(resolveTimeout)
	}
	current := rawURL
	for hop := 0; hop < maxRedirectHops; hop++ {
		if !isShortOrShareURL(current) {
			return current, nil
		}
		u, err := url.Parse(current)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return "", fmt.Errorf("invalid URL %q", current)
		}
		if isInternalHost(u.Host) {
			return "", fmt.Errorf("refused redirect to internal host %q", u.Host)
		}
		if cfg != nil && cfg.isDomainBlocked(u.Host) {
			return "", fmt.Errorf("blocked domain %q", u.Host)
		}

		loc, redirected, err := singleRedirectHop(client, current)
		if err != nil {
			return current, err
		}
		if !redirected {
			return current, nil
		}
		nextU, err := u.Parse(loc)
		if err != nil || (nextU.Scheme != "http" && nextU.Scheme != "https") {
			return "", fmt.Errorf("invalid redirect target %q", loc)
		}
		if isInternalHost(nextU.Host) {
			return "", fmt.Errorf("refused redirect to internal host %q", nextU.Host)
		}
		if !isAllowedSameSiteRedirect(u.Host, nextU.Host) {
			return "", fmt.Errorf("refused cross-site redirect from %q to %q", u.Host, nextU.Host)
		}
		if cfg != nil && cfg.isDomainBlocked(nextU.Host) {
			return "", fmt.Errorf("redirect target %q is blocked", nextU.Host)
		}
		current = nextU.String()
	}
	return current, nil
}

func singleRedirectHop(client *http.Client, target string) (string, bool, error) {
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		ctx, cancel := context.WithTimeout(context.Background(), resolveTimeout)
		req, err := http.NewRequestWithContext(ctx, method, target, nil)
		if err != nil {
			cancel()
			return "", false, err
		}
		ua := twitterbotUA
		if req.URL != nil && isFacebookSiteDomain(req.URL.Host) {
			ua = facebookExternalHitUA
		}
		req.Header.Set("User-Agent", ua)
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			return "", false, err
		}
		// Never read the body; close immediately so we only inspect Location headers.
		resp.Body.Close()
		cancel()

		if isRedirectStatus(resp.StatusCode) {
			loc := resp.Header.Get("Location")
			if loc == "" {
				return "", false, nil
			}
			return loc, true, nil
		}
		if method == http.MethodHead && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotImplemented) {
			continue // some shorteners reject HEAD; retry once with GET (body unread)
		}
		return "", false, nil
	}
	return "", false, nil
}

// resolveAndUnifyLinks resolves any shortener/share links in the message, re-classifies
// their destinations, filters out blocked/disabled/internal links, and unifies duplicate
// platform variants by CanonicalID.
func (p *Plugin) resolveAndUnifyLinks(message string, cfg *EffectiveConfig) []extractedLink {
	raws := extractRawURLs(message)
	if len(raws) == 0 {
		return nil
	}
	seenCanon := map[string]bool{}
	var out []extractedLink
	for _, raw := range raws {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		if isInternalHost(u.Host) || cfg.isDomainBlocked(u.Host) {
			continue
		}

		target := raw
		if isShortOrShareURL(raw) {
			resolved, err := p.resolveShortOrShareURL(raw, cfg)
			if err != nil {
				// If resolution was refused for security/blocking reasons, skip completely.
				if resolved == "" {
					continue
				}
				// Otherwise keep original URL if it's a known platform (e.g. Reddit /s/ fallback).
				target = resolved
			} else if resolved != "" {
				target = resolved
			}
		}

		link, ok := classifyURL(target)
		if !ok {
			continue
		}
		link.Raw = raw
		link.Resolved = target

		if isInternalHost(link.Host) || cfg.isDomainBlocked(link.Host) {
			continue
		}
		switch link.Kind {
		case kindYouTube:
			if !cfg.EnableYouTubePreviews {
				continue
			}
		case kindFallback:
			if !cfg.EnableFallbackPreviews {
				continue
			}
		}

		if seenCanon[link.CanonicalID] {
			continue
		}
		seenCanon[link.CanonicalID] = true
		out = append(out, link)
		if len(out) >= maxLinksPerPost {
			break
		}
	}
	return out
}
