package main

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

type linkKind string

const (
	kindXStatus    linkKind = "x_status"
	kindXProfile   linkKind = "x_profile"
	kindReddit     linkKind = "reddit"
	kindInstagram  linkKind = "instagram"
	kindYouTube    linkKind = "youtube"
	kindBabylonBee linkKind = "babylonbee"
	kindNotTheBee  linkKind = "notthebee"
	kindFacebook   linkKind = "facebook"
	kindFallback   linkKind = "fallback"

	maxLinksPerPost = 10
)

type extractedLink struct {
	Raw         string // original URL from the post
	Resolved    string // resolved destination URL (same as Raw if not a shortener/share link)
	Kind        linkKind
	Host        string
	CanonicalID string // unified platform + content identity (e.g. "x:status:123", "reddit:abc123", "youtube:dQw4w9WgXcQ")
}

var (
	rawURLRe            = regexp.MustCompile(`(?i)https?://[^\s<>()\[\]"']+`)
	xStatusPathRe       = regexp.MustCompile(`(?i)^/(?:[A-Za-z0-9_]{1,20}|i(?:/web)?)/status(?:es)?/([0-9]{1,25})(?:/.*)?$`)
	xHandleRe           = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)
	redditPostRe        = regexp.MustCompile(`(?i)^/(?:(?:r|u|user)/[A-Za-z0-9_-]{1,30}/)?comments/([a-z0-9]{3,12})(?:/.*)?$`)
	redditShareRe       = regexp.MustCompile(`(?i)^/(?:r|u|user)/[A-Za-z0-9_-]{1,30}/s/[A-Za-z0-9]{4,20}/?$`)
	redditShortRe       = regexp.MustCompile(`(?i)^/([a-z0-9]{3,12})/?$`)
	igPostPathRe        = regexp.MustCompile(`(?i)^/(?:[A-Za-z0-9_.]{1,30}/)?(?:p|reel|reels|tv)/([A-Za-z0-9_-]{5,32})(?:/.*)?$`)
	igHandleRe          = regexp.MustCompile(`^[A-Za-z0-9_.]{1,30}$`)
	ytIDRe              = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	tiktokShareRe       = regexp.MustCompile(`(?i)^/t/[A-Za-z0-9_-]{4,32}/?$`)
	fbShareRe           = regexp.MustCompile(`(?i)^/share/(?:[rvp]/)?[A-Za-z0-9_.-]{4,64}/?$`)
	fbReelRe            = regexp.MustCompile(`(?i)^/reels?/([0-9]{5,25})/?$`)
	fbVideoPathRe       = regexp.MustCompile(`(?i)^/(?:[^/]+/)?videos/(?:[^/]+/)?([0-9]{5,25})/?$`)
	fbPostPathRe        = regexp.MustCompile(`(?i)^/(?:groups/[^/]+/(?:posts|permalink)|[^/]+/posts)/([A-Za-z0-9_.-]{5,120})/?$`)
	fbPhotoPathRe       = regexp.MustCompile(`(?i)^/[^/]+/photos/(?:[^/]+/)?([0-9]{5,25})/?$`)
	babylonBeeArticleRe = regexp.MustCompile(`(?i)^/news/([^/?#]+?)/?$`)
	notTheBeeArticleRe  = regexp.MustCompile(`(?i)^/article/([^/?#]+?)/?$`)
	notTheBeeShareRe    = regexp.MustCompile(`(?i)^/([A-Za-z0-9]{4,16})/?$`)
)

var reservedXPaths = map[string]bool{
	"home": true, "search": true, "i": true, "intent": true, "hashtag": true, "settings": true,
	"explore": true, "notifications": true, "messages": true, "compose": true, "login": true,
	"logout": true, "signup": true, "tos": true, "privacy": true, "about": true, "download": true,
	"jobs": true, "share": true, "account": true, "help": true,
}

var reservedIGPaths = map[string]bool{
	"explore": true, "accounts": true, "about": true, "developer": true, "legal": true,
	"direct": true, "stories": true, "reels": true, "reel": true, "p": true, "tv": true,
	"api": true, "graphql": true, "static": true, "challenge": true, "privacy": true,
}

var reservedBeePaths = map[string]bool{
	"login": true, "logout": true, "register": true, "signup": true, "about": true,
	"plans": true, "news": true, "article": true, "articles": true, "headline": true,
	"headlines": true, "video": true, "videos": true, "podcast": true, "podcasts": true,
	"shop": true, "store": true, "books": true, "search": true, "subscribe": true,
	"account": true, "privacy": true, "terms": true, "contact": true, "faq": true,
	"takes": true, "feed": true, "home": true, "support": true, "help": true,
	"categories": true, "authors": true, "community": true, "forum": true, "app": true,
	"jobs": true, "advertise": true,
}

var directMediaExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true,
	".bmp": true, ".ico": true, ".avif": true, ".heic": true, ".heif": true,
	".mp4": true, ".mov": true, ".webm": true, ".m4v": true, ".avi": true, ".mkv": true,
	".mp3": true, ".wav": true, ".ogg": true, ".m4a": true, ".flac": true,
	".pdf": true, ".zip": true, ".tar": true, ".gz": true,
}

var shortenerHosts = map[string]bool{
	"vt.tiktok.com": true, "vm.tiktok.com": true,
	"t.co": true, "bit.ly": true, "j.mp": true,
	"tinyurl.com": true, "amzn.to": true, "a.co": true,
	"lnkd.in": true, "goo.gl": true, "ow.ly": true,
	"is.gd": true, "v.gd": true, "buff.ly": true,
	"rb.gy": true, "cutt.ly": true, "shorturl.at": true,
	"rebrand.ly": true, "trib.al": true, "fb.me": true,
	"fb.watch": true, "tiny.cc": true, "s.id": true,
	"x.gd": true, "ift.tt": true, "dlvr.it": true,
	"apple.news": true, "spoti.fi": true, "nyti.ms": true,
	"wapo.st": true, "bbc.in": true, "reut.rs": true,
}

// isXNativeHost returns true for official x.com / twitter.com hosts (allowed for direct fetch).
func isXNativeHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "x.com", "www.x.com", "mobile.x.com", "m.x.com",
		"twitter.com", "www.twitter.com", "mobile.twitter.com", "m.twitter.com":
		return true
	}
	return false
}

// isXHost returns true for X/Twitter and known embed-mirror variants (fxtwitter, fixupx, vxtwitter, etc.).
// Previews are ALWAYS fetched directly from x.com, never from third-party mirrors.
func isXHost(rawHost string) bool {
	if isXNativeHost(rawHost) {
		return true
	}
	switch hostOf(rawHost) {
	case "fxtwitter.com", "www.fxtwitter.com",
		"fixupx.com", "www.fixupx.com",
		"vxtwitter.com", "www.vxtwitter.com",
		"fixvx.com", "www.fixvx.com",
		"twittpr.com", "www.twittpr.com":
		return true
	}
	return false
}

func isRedditHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "reddit.com", "www.reddit.com", "old.reddit.com", "np.reddit.com", "new.reddit.com",
		"m.reddit.com", "amp.reddit.com", "redd.it", "www.redd.it":
		return true
	}
	return false
}

func isInstagramHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "instagram.com", "www.instagram.com", "m.instagram.com", "instagr.am", "www.instagr.am":
		return true
	}
	return false
}

func isYouTubeHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com",
		"youtu.be", "www.youtu.be", "youtube-nocookie.com", "www.youtube-nocookie.com":
		return true
	}
	return false
}

func isTikTokHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "tiktok.com", "www.tiktok.com", "m.tiktok.com":
		return true
	}
	return false
}

func isFacebookHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "facebook.com", "www.facebook.com", "m.facebook.com", "mobile.facebook.com",
		"web.facebook.com", "mbasic.facebook.com", "touch.facebook.com":
		return true
	}
	return false
}

func isFacebookShortHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "fb.watch", "www.fb.watch", "fb.me", "www.fb.me":
		return true
	}
	return false
}

func isFacebookSiteDomain(rawHost string) bool {
	h := hostOf(rawHost)
	if h == "l.facebook.com" || h == "lm.facebook.com" {
		return false
	}
	return isSameSiteDomain(h, "facebook.com") || isSameSiteDomain(h, "fb.watch") || isSameSiteDomain(h, "fb.me")
}

func isAllowedSameSiteRedirect(fromHost, toHost string) bool {
	if isSameSiteDomain(fromHost, "babylonbee.com") {
		return isSameSiteDomain(toHost, "babylonbee.com")
	}
	if isSameSiteDomain(fromHost, "notthebee.com") {
		return isSameSiteDomain(toHost, "notthebee.com")
	}
	if isFacebookSiteDomain(fromHost) {
		return isFacebookSiteDomain(toHost)
	}
	return true
}

func isSameSiteDomain(rawHost, rootDomain string) bool {
	h := hostOf(rawHost)
	root := strings.ToLower(strings.TrimPrefix(rootDomain, "."))
	return h == root || strings.HasSuffix(h, "."+root)
}

func sameSiteRedirectDomain(rawHost string) string {
	if isSameSiteDomain(rawHost, "babylonbee.com") {
		return "babylonbee.com"
	}
	if isSameSiteDomain(rawHost, "notthebee.com") {
		return "notthebee.com"
	}
	return ""
}

func isBabylonBeeHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "babylonbee.com", "www.babylonbee.com", "m.babylonbee.com", "mobile.babylonbee.com":
		return true
	}
	return false
}

func isNotTheBeeHost(rawHost string) bool {
	switch hostOf(rawHost) {
	case "notthebee.com", "www.notthebee.com", "m.notthebee.com", "mobile.notthebee.com":
		return true
	}
	return false
}

func isNotTheBeeSharePath(p string) bool {
	m := notTheBeeShareRe.FindStringSubmatch(p)
	if len(m) != 2 {
		return false
	}
	return !reservedBeePaths[strings.ToLower(m[1])]
}

// isShortOrShareURL returns true if the URL is a known shortener or mobile share redirect
// whose Location header should be resolved before classifying the destination.
func isShortOrShareURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	h := hostOf(u.Host)
	if shortenerHosts[h] {
		return true
	}
	if isRedditHost(h) && redditShareRe.MatchString(u.Path) {
		return true
	}
	if isTikTokHost(h) && tiktokShareRe.MatchString(u.Path) {
		return true
	}
	if isFacebookShortHost(h) {
		return true
	}
	if isFacebookHost(h) && fbShareRe.MatchString(u.Path) {
		return true
	}
	if isNotTheBeeHost(h) && isNotTheBeeSharePath(u.Path) {
		return true
	}
	return false
}

func extractYouTubeID(u *url.URL) string {
	h := hostOf(u.Host)
	p := strings.Trim(u.Path, "/")
	if h == "youtu.be" || h == "www.youtu.be" {
		seg := strings.Split(p, "/")[0]
		if ytIDRe.MatchString(seg) {
			return seg
		}
		return ""
	}
	if p == "watch" {
		id := u.Query().Get("v")
		if ytIDRe.MatchString(id) {
			return id
		}
		return ""
	}
	parts := strings.Split(p, "/")
	if len(parts) >= 2 && (parts[0] == "shorts" || parts[0] == "embed" || parts[0] == "live" || parts[0] == "v") {
		if ytIDRe.MatchString(parts[1]) {
			return parts[1]
		}
	}
	return ""
}

func extractInstagramShortcode(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || !isInstagramHost(u.Host) {
		return ""
	}
	m := igPostPathRe.FindStringSubmatch(u.Path)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

func trimTrailingPunct(s string) string {
	return strings.TrimRight(s, ".,;:!?")
}

func isDirectMediaURL(u *url.URL) bool {
	ext := strings.ToLower(path.Ext(u.Path))
	return directMediaExts[ext]
}

func normalizeFallbackIdentity(u *url.URL) string {
	c := *u
	c.Scheme = strings.ToLower(c.Scheme)
	c.Host = hostOf(c.Host)
	c.Fragment = ""
	c.Path = strings.TrimRight(c.Path, "/")
	return "url:" + c.String()
}

func classifyURL(raw string) (extractedLink, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return extractedLink{}, false
	}
	h := hostOf(u.Host)
	if h == "" {
		return extractedLink{}, false
	}

	if isXHost(h) {
		if m := xStatusPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindXStatus,
				Host:        h,
				CanonicalID: "x:status:" + m[1],
			}, true
		}
		trimmed := strings.Trim(u.Path, "/")
		if trimmed != "" && !strings.Contains(trimmed, "/") && xHandleRe.MatchString(trimmed) && !reservedXPaths[strings.ToLower(trimmed)] {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindXProfile,
				Host:        h,
				CanonicalID: "x:profile:" + strings.ToLower(trimmed),
			}, true
		}
		return extractedLink{}, false
	}

	if isRedditHost(h) {
		if h == "redd.it" || h == "www.redd.it" {
			if m := redditShortRe.FindStringSubmatch(u.Path); len(m) == 2 {
				return extractedLink{
					Raw:         raw,
					Resolved:    raw,
					Kind:        kindReddit,
					Host:        h,
					CanonicalID: "reddit:" + strings.ToLower(m[1]),
				}, true
			}
			return extractedLink{}, false
		}
		if m := redditPostRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindReddit,
				Host:        h,
				CanonicalID: "reddit:" + strings.ToLower(m[1]),
			}, true
		}
		if redditShareRe.MatchString(u.Path) {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindReddit,
				Host:        h,
				CanonicalID: "reddit:share:" + strings.ToLower(strings.Trim(u.Path, "/")),
			}, true
		}
		return extractedLink{}, false
	}

	if isInstagramHost(h) {
		if m := igPostPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindInstagram,
				Host:        h,
				CanonicalID: "instagram:post:" + m[1],
			}, true
		}
		trimmed := strings.Trim(u.Path, "/")
		if trimmed != "" && !strings.Contains(trimmed, "/") && igHandleRe.MatchString(trimmed) && !reservedIGPaths[strings.ToLower(trimmed)] {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindInstagram,
				Host:        h,
				CanonicalID: "instagram:profile:" + strings.ToLower(trimmed),
			}, true
		}
		return extractedLink{}, false
	}

	if isYouTubeHost(h) {
		if id := extractYouTubeID(u); id != "" {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindYouTube,
				Host:        h,
				CanonicalID: "youtube:" + id,
			}, true
		}
		return extractedLink{}, false
	}

	if isBabylonBeeHost(h) {
		if m := babylonBeeArticleRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindBabylonBee,
				Host:        h,
				CanonicalID: "babylonbee:" + strings.ToLower(m[1]),
			}, true
		}
		return extractedLink{}, false
	}

	if isNotTheBeeHost(h) {
		if m := notTheBeeArticleRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindNotTheBee,
				Host:        h,
				CanonicalID: "notthebee:" + strings.ToLower(m[1]),
			}, true
		}
		if isNotTheBeeSharePath(u.Path) {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindNotTheBee,
				Host:        h,
				CanonicalID: "notthebee:share:" + strings.ToLower(strings.Trim(u.Path, "/")),
			}, true
		}
		return extractedLink{}, false
	}

	if isFacebookHost(h) || isFacebookShortHost(h) {
		if isFacebookShortHost(h) {
			trimmed := strings.Trim(u.Path, "/")
			if trimmed != "" {
				return extractedLink{
					Raw:         raw,
					Resolved:    raw,
					Kind:        kindFacebook,
					Host:        h,
					CanonicalID: "facebook:short:" + h + "/" + strings.ToLower(trimmed),
				}, true
			}
			return extractedLink{}, false
		}
		p := u.Path
		pl := strings.ToLower(strings.TrimRight(p, "/"))
		if m := fbReelRe.FindStringSubmatch(p); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindFacebook,
				Host:        h,
				CanonicalID: "facebook:video:" + m[1],
			}, true
		}
		if pl == "/watch" || pl == "/video.php" {
			if vid := strings.TrimSpace(u.Query().Get("v")); vid != "" {
				return extractedLink{
					Raw:         raw,
					Resolved:    raw,
					Kind:        kindFacebook,
					Host:        h,
					CanonicalID: "facebook:video:" + vid,
				}, true
			}
			return extractedLink{}, false
		}
		if m := fbVideoPathRe.FindStringSubmatch(p); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindFacebook,
				Host:        h,
				CanonicalID: "facebook:video:" + m[1],
			}, true
		}
		if pl == "/permalink.php" || pl == "/story.php" {
			if fbid := strings.TrimSpace(u.Query().Get("story_fbid")); fbid != "" {
				return extractedLink{
					Raw:         raw,
					Resolved:    raw,
					Kind:        kindFacebook,
					Host:        h,
					CanonicalID: "facebook:post:" + strings.ToLower(fbid),
				}, true
			}
			return extractedLink{}, false
		}
		if m := fbPostPathRe.FindStringSubmatch(p); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindFacebook,
				Host:        h,
				CanonicalID: "facebook:post:" + strings.ToLower(m[1]),
			}, true
		}
		if pl == "/photo" || pl == "/photo.php" {
			if fbid := strings.TrimSpace(u.Query().Get("fbid")); fbid != "" {
				return extractedLink{
					Raw:         raw,
					Resolved:    raw,
					Kind:        kindFacebook,
					Host:        h,
					CanonicalID: "facebook:photo:" + fbid,
				}, true
			}
			return extractedLink{}, false
		}
		if m := fbPhotoPathRe.FindStringSubmatch(p); len(m) == 2 {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindFacebook,
				Host:        h,
				CanonicalID: "facebook:photo:" + m[1],
			}, true
		}
		if fbShareRe.MatchString(p) {
			return extractedLink{
				Raw:         raw,
				Resolved:    raw,
				Kind:        kindFacebook,
				Host:        h,
				CanonicalID: "facebook:share:" + strings.ToLower(strings.Trim(p, "/")),
			}, true
		}
		return extractedLink{}, false
	}

	if isDirectMediaURL(u) {
		return extractedLink{}, false
	}

	return extractedLink{
		Raw:         raw,
		Resolved:    raw,
		Kind:        kindFallback,
		Host:        h,
		CanonicalID: normalizeFallbackIdentity(u),
	}, true
}

// extractRawURLs returns all distinct http/https URLs in the message in order of appearance.
func extractRawURLs(message string) []string {
	locs := rawURLRe.FindAllStringIndex(message, -1)
	if len(locs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, loc := range locs {
		if loc[0] > 0 {
			c := message[loc[0]-1]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
				continue
			}
		}
		raw := trimTrailingPunct(message[loc[0]:loc[1]])
		if raw == "" || seen[raw] {
			continue
		}
		seen[raw] = true
		out = append(out, raw)
		if len(out) >= maxLinksPerPost*2 {
			break
		}
	}
	return out
}

// extractLinks classifies and unifies all candidate URLs in the message without network calls.
// Duplicate variants of the same content (same CanonicalID) are collapsed to the first occurrence.
func extractLinks(message string) []extractedLink {
	raws := extractRawURLs(message)
	if len(raws) == 0 {
		return nil
	}
	seenCanon := map[string]bool{}
	var out []extractedLink
	for _, raw := range raws {
		link, ok := classifyURL(raw)
		if !ok {
			continue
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
