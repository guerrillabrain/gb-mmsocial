package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	twitterbotUA          = "Twitterbot/1.0"
	facebookExternalHitUA = "facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)"
	mmDefaultUA           = "Go-http-client/1.1"
	fetchTimeout          = 6 * time.Second
	maxBodyBytes          = 3 << 20
)

type Preview struct {
	Title       string
	Description string
	Image       string
	FullImage   string
	Author      string
	SiteName    string
	Type        string
	Color       string
	Footer      string
}

func (pr *Preview) attachment(link string) *model.MessageAttachment {
	title := pr.Title
	if title == "" {
		title = link
	}
	footer := pr.Footer
	if footer == "" {
		footer = pr.SiteName
	}
	color := pr.Color
	if color == "" {
		color = "#6b7280"
	}
	// Always use ImageURL (never ThumbURL) so Mattermost renders the full image rather than a small thumbnail.
	return &model.MessageAttachment{
		Fallback:   title,
		Color:      color,
		AuthorName: pr.Author,
		Title:      title,
		TitleLink:  link,
		Text:       pr.Description,
		ImageURL:   pr.Image,
		Footer:     footer,
	}
}

func isRedditImageHost(rawHost string) bool {
	h := hostOf(rawHost)
	return h == "redd.it" || strings.HasSuffix(h, ".redd.it") || h == "redditmedia.com" || strings.HasSuffix(h, ".redditmedia.com")
}

func isFullRedditImageURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || hostOf(u.Host) != "i.redd.it" {
		return false
	}
	p := strings.ToLower(u.Path)
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".gif", ".webp"} {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

func (p *Plugin) headIsImage(client *http.Client, rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || isInternalHost(u.Host) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", twitterbotUA)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	return strings.HasPrefix(ct, "image/")
}

// upgradeXImageURL upgrades X media/profile image URLs to full-size uncropped variants when available.
func (p *Plugin) upgradeXImageURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" {
		return raw
	}
	h := hostOf(u.Host)
	if h != "pbs.twimg.com" {
		return raw
	}
	if strings.HasPrefix(u.Path, "/media/") {
		q := u.Query()
		for _, size := range []string{"orig", "large"} {
			if q.Get("name") == size {
				return u.String()
			}
			qCopy := u.Query()
			qCopy.Set("name", size)
			cand := *u
			cand.RawQuery = qCopy.Encode()
			if p.headIsImage(p.publicClient, cand.String()) {
				return cand.String()
			}
		}
		return raw
	}
	if strings.HasPrefix(u.Path, "/profile_images/") && strings.Contains(u.Path, "_normal.") {
		fullPath := strings.Replace(u.Path, "_normal.", ".", 1)
		cand := *u
		cand.Path = fullPath
		if p.headIsImage(p.publicClient, cand.String()) {
			return cand.String()
		}
		bigPath := strings.Replace(u.Path, "_normal.", "_400x400.", 1)
		cand.Path = bigPath
		if p.headIsImage(p.publicClient, cand.String()) {
			return cand.String()
		}
	}
	return raw
}

func (p *Plugin) fetchXPreview(link string, kind linkKind) (*Preview, error) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !isXHost(u.Host) {
		return nil, fmt.Errorf("not an X URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://x.com"+u.Path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", twitterbotUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := p.xClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("X returned HTTP %d", resp.StatusCode)
	}
	pr, err := ParseHTMLPreview(io.LimitReader(resp.Body, maxBodyBytes), u)
	if err != nil {
		return nil, err
	}
	if kind == kindXProfile && pr.Type != "" && pr.Type != "profile" {
		return nil, fmt.Errorf("X page is not a profile (og:type %q)", pr.Type)
	}
	if pr.Image != "" {
		pr.Image = p.upgradeXImageURL(pr.Image)
	}
	pr.Color = "#1d9bf0"
	pr.Footer = "X (formerly Twitter)"
	return pr, nil
}

func redditFetchTargets(link string) []string {
	u, err := url.Parse(link)
	if err != nil {
		return nil
	}
	primary := "https://" + u.Host + u.EscapedPath()
	if u.RawQuery != "" {
		primary += "?" + u.RawQuery
	}
	h := hostOf(u.Host)
	if h != "redd.it" && h != "www.redd.it" && redditPostRe.MatchString(u.Path) && !redditShareRe.MatchString(u.Path) {
		return []string{"https://old.reddit.com" + u.EscapedPath(), primary}
	}
	return []string{primary}
}

func (p *Plugin) fetchRedditPreview(link string) (*Preview, error) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !isRedditHost(u.Host) {
		return nil, fmt.Errorf("not a Reddit URL")
	}
	var lastErr error
	for _, target := range redditFetchTargets(link) {
		pr, err := p.fetchRedditOne(target)
		if err != nil {
			lastErr = err
			continue
		}
		if pr.Title == "" && pr.Description == "" {
			lastErr = fmt.Errorf("no preview tags from %s", target)
			continue
		}
		pr.Color = "#ff4500"
		pr.Footer = "Reddit"
		return pr, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no fetch target")
	}
	return nil, lastErr
}

func (p *Plugin) fetchRedditOne(target string) (*Preview, error) {
	return p.fetchRedditOneDepth(target, 0)
}

func (p *Plugin) fetchRedditOneDepth(target string, depth int) (*Preview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", twitterbotUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := p.redditClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Reddit returned HTTP %d", resp.StatusCode)
	}
	// If a mobile /s/ share link or redd.it short link redirected to a comments post on www.reddit.com,
	// fetch the old.reddit.com version so we get the full i.redd.it image and rich metadata.
	if depth == 0 && resp.Request != nil && resp.Request.URL != nil {
		finalU := resp.Request.URL
		if hostOf(finalU.Host) != "old.reddit.com" && redditPostRe.MatchString(finalU.Path) {
			oldTarget := "https://old.reddit.com" + finalU.EscapedPath()
			if oldPr, err := p.fetchRedditOneDepth(oldTarget, 1); err == nil && (oldPr.Title != "" || oldPr.Description != "") {
				return oldPr, nil
			}
		}
	}
	pr, err := ParseRedditHTML(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, err
	}
	if pr.FullImage != "" && p.headIsImage(p.redditImgClient, pr.FullImage) {
		pr.Image = pr.FullImage
	}
	return pr, nil
}

// ParseRedditHTML extracts og/twitter tags plus the full original i.redd.it image URL for image posts.
func ParseRedditHTML(r io.Reader) (*Preview, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}
	meta := map[string]string{}
	var fullImage string
	seenPost := false

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "meta":
				extractMeta(n, meta)
			case "div":
				if !seenPost {
					var dataType, fullname, dataURL, isGallery, kind, spoiler string
					for _, a := range n.Attr {
						switch strings.ToLower(a.Key) {
						case "data-type":
							dataType = strings.ToLower(a.Val)
						case "data-fullname":
							fullname = strings.ToLower(a.Val)
						case "data-url":
							dataURL = strings.TrimSpace(a.Val)
						case "data-is-gallery":
							isGallery = strings.ToLower(a.Val)
						case "data-kind":
							kind = strings.ToLower(a.Val)
						case "data-spoiler":
							spoiler = strings.ToLower(a.Val)
						}
					}
					if dataType == "link" && strings.HasPrefix(fullname, "t3_") {
						seenPost = true
						if isGallery != "true" && kind != "video" && spoiler != "true" && isFullRedditImageURL(dataURL) {
							fullImage = dataURL
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	pr := buildPreviewFromMeta(meta, nil)
	pr.FullImage = fullImage
	if pr.Image != "" {
		if iu, err := url.Parse(pr.Image); err != nil || iu.Scheme != "https" || !isRedditImageHost(iu.Host) {
			pr.Image = ""
		}
	}
	return pr, nil
}

func (p *Plugin) fetchInstagramPreview(link string) (*Preview, error) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !isInstagramHost(u.Host) {
		return nil, fmt.Errorf("not an Instagram URL")
	}
	// For post/reel/tv links, try /embed/captioned/ first: it returns the full uncropped image and full caption.
	if shortcode := extractInstagramShortcode(link); shortcode != "" {
		embedURL := fmt.Sprintf("https://www.instagram.com/p/%s/embed/captioned/", shortcode)
		if pr, err := p.fetchInstagramEmbed(embedURL); err == nil && (pr.Title != "" || pr.Description != "" || pr.Image != "") {
			pr.Color = "#e1306c"
			pr.Footer = "Instagram"
			return pr, nil
		}
	}
	// Fallback to direct page fetch as Twitterbot (handles profiles and posts without embed data).
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.instagram.com"+u.EscapedPath(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", twitterbotUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := p.igClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Instagram returned HTTP %d", resp.StatusCode)
	}
	pr, err := ParseHTMLPreview(io.LimitReader(resp.Body, maxBodyBytes), u)
	if err != nil {
		return nil, err
	}
	pr.Color = "#e1306c"
	pr.Footer = "Instagram"
	return pr, nil
}

func (p *Plugin) fetchInstagramEmbed(embedURL string) (*Preview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, embedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", twitterbotUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := p.igClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Instagram embed returned HTTP %d", resp.StatusCode)
	}
	return ParseInstagramEmbed(io.LimitReader(resp.Body, maxBodyBytes))
}

func hasClass(n *html.Node, want string) bool {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, "class") {
			for _, cls := range strings.Fields(a.Val) {
				if cls == want {
					return true
				}
			}
		}
	}
	return false
}

func attrVal(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func collectCaptionText(n *html.Node, b *strings.Builder) {
	if n.Type == html.ElementNode {
		// Skip the username link and the "View all comments" footer inside Caption.
		if hasClass(n, "CaptionUsername") || hasClass(n, "CaptionComments") {
			return
		}
		if n.Data == "br" {
			b.WriteByte('\n')
			return
		}
	}
	if n.Type == html.TextNode {
		b.WriteString(n.Data)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectCaptionText(c, b)
	}
}

var multiBlankRe = regexp.MustCompile(`\n{3,}`)

// ParseInstagramEmbed extracts the username, full caption, and full uncropped EmbeddedMediaImage src.
func ParseInstagramEmbed(r io.Reader) (*Preview, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}
	pr := &Preview{}
	var username, caption, imgURL string

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if username == "" && hasClass(n, "UsernameText") {
				var sb strings.Builder
				collectCaptionText(n, &sb)
				username = strings.TrimSpace(sb.String())
			}
			if imgURL == "" && n.Data == "img" && hasClass(n, "EmbeddedMediaImage") {
				src := attrVal(n, "src")
				if iu, err := url.Parse(src); err == nil && iu.Scheme == "https" {
					imgURL = src
				}
			}
			if caption == "" && n.Data == "div" && hasClass(n, "Caption") {
				var sb strings.Builder
				collectCaptionText(n, &sb)
				c := strings.TrimSpace(sb.String())
				c = multiBlankRe.ReplaceAllString(c, "\n\n")
				caption = c
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if username != "" {
		pr.Title = "@" + strings.TrimPrefix(username, "@") + " on Instagram"
	} else if caption != "" || imgURL != "" {
		pr.Title = "Instagram"
	}
	pr.Description = caption
	pr.Image = imgURL
	return pr, nil
}

func (p *Plugin) fetchYouTubePreview(link string) (*Preview, error) {
	u, err := url.Parse(link)
	if err != nil || !isYouTubeHost(u.Host) {
		return nil, fmt.Errorf("not a YouTube URL")
	}
	vid := extractYouTubeID(u)
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", twitterbotUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := p.publicClient.Do(req)
	var pr *Preview
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			pr, _ = ParseHTMLPreview(io.LimitReader(resp.Body, maxBodyBytes), u)
		}
	}
	if pr == nil || pr.Title == "" {
		oembedURL := "https://www.youtube.com/oembed?format=json&url=" + url.QueryEscape(link)
		pr2, err2 := p.fetchOEmbedJSON(oembedURL)
		if err2 != nil {
			if pr == nil {
				return nil, err2
			}
		} else {
			if pr == nil {
				pr = pr2
			} else {
				if pr.Title == "" {
					pr.Title = pr2.Title
				}
				if pr.Author == "" {
					pr.Author = pr2.Author
				}
				if pr.Image == "" {
					pr.Image = pr2.Image
				}
			}
		}
	}
	if vid != "" {
		maxres := fmt.Sprintf("https://i.ytimg.com/vi/%s/maxresdefault.jpg", vid)
		if p.headIsImage(p.publicClient, maxres) {
			pr.Image = maxres
		}
	}
	pr.Color = "#ff0000"
	pr.Footer = "YouTube"
	return pr, nil
}

func (p *Plugin) fetchBabylonBeePreview(link string) (*Preview, error) {
	return p.fetchBeePreview(link, "babylonbee.com", "#d98a00", "Babylon Bee")
}

func (p *Plugin) fetchNotTheBeePreview(link string) (*Preview, error) {
	return p.fetchBeePreview(link, "notthebee.com", "#d91616", "Not the Bee")
}

func (p *Plugin) fetchBeePreview(link, requiredSite, brandColor, footer string) (*Preview, error) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid URL")
	}
	if isInternalHost(u.Host) || !isSameSiteDomain(u.Host, requiredSite) {
		return nil, fmt.Errorf("disallowed host %q for %s", u.Host, requiredSite)
	}

	transport := http.RoundTripper(nil)
	if p.publicClient != nil && p.publicClient.Transport != nil {
		transport = p.publicClient.Transport
	} else {
		transport = newPublicSafeTransport()
	}
	sameSiteClient := &http.Client{
		Timeout:   fetchTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirectHops {
				return fmt.Errorf("stopped after %d redirects", maxRedirectHops)
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("disallowed redirect scheme %q", req.URL.Scheme)
			}
			if isInternalHost(req.URL.Host) {
				return fmt.Errorf("refused redirect to internal host %q", req.URL.Host)
			}
			if !isSameSiteDomain(req.URL.Host, requiredSite) {
				return fmt.Errorf("refused cross-site redirect to %q", req.URL.Host)
			}
			if strings.HasPrefix(strings.ToLower(req.URL.Path), "/login") {
				return fmt.Errorf("refused redirect to login page")
			}
			return nil
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", twitterbotUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := sameSiteClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned HTTP %d", requiredSite, resp.StatusCode)
	}

	finalURL := u
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL
		if !isSameSiteDomain(finalURL.Host, requiredSite) {
			return nil, fmt.Errorf("refused cross-site final URL %q", finalURL.Host)
		}
		if strings.HasPrefix(strings.ToLower(finalURL.Path), "/login") {
			return nil, fmt.Errorf("%s redirected to login page", requiredSite)
		}
	}

	pr, err := ParseHTMLPreview(io.LimitReader(resp.Body, maxBodyBytes), finalURL)
	if err != nil {
		return nil, err
	}
	if pr.Title == "" && pr.Description == "" && pr.Image == "" {
		return nil, fmt.Errorf("empty %s preview", requiredSite)
	}
	pr.Color = brandColor
	pr.Footer = footer
	return pr, nil
}

func isFacebookLoginTitle(title string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	return t == "log into facebook" || t == "log in to facebook" ||
		t == "facebook – log in or sign up" || t == "facebook - log in or sign up" ||
		t == "log into facebook | facebook" || t == "facebook"
}

func isFacebookLoginPath(p string) bool {
	pl := strings.ToLower(strings.TrimSpace(p))
	return strings.HasPrefix(pl, "/login") || strings.HasPrefix(pl, "/checkpoint") || strings.HasPrefix(pl, "/recover")
}

func (p *Plugin) fetchFacebookPreview(link string) (*Preview, error) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid URL")
	}
	if isInternalHost(u.Host) || !isFacebookSiteDomain(u.Host) {
		return nil, fmt.Errorf("disallowed Facebook host %q", u.Host)
	}

	transport := http.RoundTripper(nil)
	if p.publicClient != nil && p.publicClient.Transport != nil {
		transport = p.publicClient.Transport
	} else {
		transport = newPublicSafeTransport()
	}
	fbClient := &http.Client{
		Timeout:   fetchTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirectHops {
				return fmt.Errorf("stopped after %d redirects", maxRedirectHops)
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("disallowed redirect scheme %q", req.URL.Scheme)
			}
			if isInternalHost(req.URL.Host) {
				return fmt.Errorf("refused redirect to internal host %q", req.URL.Host)
			}
			if !isFacebookSiteDomain(req.URL.Host) {
				return fmt.Errorf("refused cross-site redirect to %q", req.URL.Host)
			}
			if isFacebookLoginPath(req.URL.Path) {
				return fmt.Errorf("refused redirect to Facebook login/checkpoint page")
			}
			return nil
		},
	}

	// Prefer facebookexternalhit/1.1 because Facebook serves full og:title, og:description,
	// and high-resolution og:image (and follows /share/ redirects) to it without credentials.
	// Fall back to Twitterbot/1.0 if needed.
	var lastErr error
	for _, ua := range []string{facebookExternalHitUA, twitterbotUA} {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")

		resp, err := fbClient.Do(req)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			cancel()
			lastErr = fmt.Errorf("facebook returned HTTP %d", resp.StatusCode)
			continue
		}
		finalURL := u
		if resp.Request != nil && resp.Request.URL != nil {
			finalURL = resp.Request.URL
			if !isFacebookSiteDomain(finalURL.Host) || isFacebookLoginPath(finalURL.Path) {
				resp.Body.Close()
				cancel()
				lastErr = fmt.Errorf("facebook redirected to disallowed URL %q", finalURL.String())
				continue
			}
		}
		pr, err := ParseHTMLPreview(io.LimitReader(resp.Body, maxBodyBytes), finalURL)
		resp.Body.Close()
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		if pr == nil || (pr.Title == "" && pr.Description == "" && pr.Image == "") {
			lastErr = fmt.Errorf("empty Facebook preview")
			continue
		}
		if isFacebookLoginTitle(pr.Title) && pr.Description == "" && pr.Image == "" {
			lastErr = fmt.Errorf("facebook returned login page")
			continue
		}
		pr.Color = "#1877f2"
		pr.Footer = "Facebook"
		return pr, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no Facebook preview available")
	}
	return nil, lastErr
}

// mattermostPreviewWorks probes the URL using Mattermost's default HTTP client profile
// (Go-http-client/1.1) to see if Mattermost's built-in link previewer already succeeds.
func (p *Plugin) mattermostPreviewWorks(post *model.Post, rawURL string) bool {
	if post != nil && post.Metadata != nil {
		for _, emb := range post.Metadata.Embeds {
			if emb == nil {
				continue
			}
			if (emb.Type == model.PostEmbedOpengraph || emb.Type == model.PostEmbedImage) && emb.URL == rawURL {
				return true
			}
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil || isInternalHost(u.Host) {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", mmDefaultUA)
	resp, err := p.publicClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "image/") {
		return true
	}
	if !strings.Contains(ct, "html") && !strings.Contains(ct, "xml") {
		return false
	}
	pr, err := ParseStrictOpenGraph(io.LimitReader(resp.Body, 512<<10))
	if err != nil || pr == nil {
		return false
	}
	return pr.Title != "" || pr.Description != "" || pr.Image != ""
}

func (p *Plugin) fetchFallbackPreview(post *model.Post, rawURL string, cfg *EffectiveConfig) (*Preview, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid URL")
	}
	if isInternalHost(u.Host) {
		return nil, fmt.Errorf("internal host skipped")
	}
	if p.mattermostPreviewWorks(post, rawURL) {
		return nil, nil // Mattermost natively previews this URL; do not duplicate.
	}

	// Step 1: Direct fetch as Twitterbot/1.0 for OpenGraph / Twitter / HTML tags.
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err == nil {
		req.Header.Set("User-Agent", twitterbotUA)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		if resp, err := p.publicClient.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ct := strings.ToLower(resp.Header.Get("Content-Type"))
				if strings.Contains(ct, "html") || strings.Contains(ct, "xml") || ct == "" {
					if pr, err := ParseHTMLPreview(io.LimitReader(resp.Body, maxBodyBytes), u); err == nil {
						if pr.Title != "" || pr.Description != "" || pr.Image != "" {
							if pr.Footer == "" {
								pr.Footer = hostOf(u.Host)
							}
							pr.Color = "#4b5563"
							return pr, nil
						}
					}
				}
			}
		}
	}

	// Step 2: Last-resort noembed.com (strictly public, non-internal, non-blocked URLs only).
	if cfg.EnableNoembedFallback && !isInternalHost(u.Host) && !cfg.isDomainBlocked(u.Host) {
		noembedURL := "https://noembed.com/embed?url=" + url.QueryEscape(rawURL)
		if pr, err := p.fetchOEmbedJSON(noembedURL); err == nil && (pr.Title != "" || pr.Image != "") {
			if pr.Footer == "" {
				pr.Footer = hostOf(u.Host)
			}
			pr.Color = "#4b5563"
			return pr, nil
		}
	}

	return nil, fmt.Errorf("no fallback preview available")
}

type oembedResponse struct {
	Title        string `json:"title"`
	AuthorName   string `json:"author_name"`
	ProviderName string `json:"provider_name"`
	ThumbnailURL string `json:"thumbnail_url"`
	Error        string `json:"error"`
}

func (p *Plugin) fetchOEmbedJSON(endpoint string) (*Preview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", twitterbotUA)
	req.Header.Set("Accept", "application/json")
	resp, err := p.publicClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oEmbed returned HTTP %d", resp.StatusCode)
	}
	var oe oembedResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&oe); err != nil {
		return nil, err
	}
	if oe.Error != "" {
		return nil, fmt.Errorf("oEmbed error: %s", oe.Error)
	}
	pr := &Preview{
		Title:    strings.TrimSpace(oe.Title),
		Author:   strings.TrimSpace(oe.AuthorName),
		SiteName: strings.TrimSpace(oe.ProviderName),
		Footer:   strings.TrimSpace(oe.ProviderName),
	}
	if img := strings.TrimSpace(oe.ThumbnailURL); img != "" {
		if iu, err := url.Parse(img); err == nil && (iu.Scheme == "https" || iu.Scheme == "http") && !isInternalHost(iu.Host) {
			pr.Image = img
		}
	}
	return pr, nil
}

func extractMeta(n *html.Node, meta map[string]string) {
	var key, content string
	for _, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "property", "name":
			if key == "" {
				key = strings.ToLower(strings.TrimSpace(a.Val))
			}
		case "content":
			content = a.Val
		}
	}
	if key != "" {
		if _, seen := meta[key]; !seen {
			meta[key] = content
		}
	}
}

// ParseStrictOpenGraph parses only og:* tags, matching Mattermost's native OpenGraph parser.
func ParseStrictOpenGraph(r io.Reader) (*Preview, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}
	meta := map[string]string{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "meta" {
			extractMeta(n, meta)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return &Preview{
		Title:       strings.TrimSpace(meta["og:title"]),
		Description: strings.TrimSpace(meta["og:description"]),
		Image:       strings.TrimSpace(meta["og:image"]),
	}, nil
}

func buildPreviewFromMeta(meta map[string]string, baseURL *url.URL) *Preview {
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(meta[k]); v != "" {
				return v
			}
		}
		return ""
	}
	pr := &Preview{
		Title:       pick("og:title", "twitter:title", "_html_title"),
		Description: pick("og:description", "twitter:description", "description"),
		Image:       pick("og:image:secure_url", "og:image", "twitter:image", "twitter:image:src"),
		SiteName:    pick("og:site_name"),
		Type:        strings.ToLower(pick("og:type")),
	}
	if pr.Image != "" {
		if iu, err := url.Parse(pr.Image); err == nil {
			if !iu.IsAbs() && baseURL != nil {
				iu = baseURL.ResolveReference(iu)
			}
			if (iu.Scheme == "https" || iu.Scheme == "http") && !isInternalHost(iu.Host) {
				pr.Image = iu.String()
			} else {
				pr.Image = ""
			}
		} else {
			pr.Image = ""
		}
	}
	return pr
}

// ParseHTMLPreview extracts full OpenGraph, Twitter Card, and HTML <title>/<meta description> tags without truncating text.
func ParseHTMLPreview(r io.Reader, baseURL *url.URL) (*Preview, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}
	meta := map[string]string{}
	var htmlTitle string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "meta":
				extractMeta(n, meta)
			case "title":
				if htmlTitle == "" && n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
					htmlTitle = strings.TrimSpace(n.FirstChild.Data)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if htmlTitle != "" {
		meta["_html_title"] = htmlTitle
	}
	return buildPreviewFromMeta(meta, baseURL), nil
}
