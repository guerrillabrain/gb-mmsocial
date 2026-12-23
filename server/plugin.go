package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

const (
	pluginVersion = "26.12.7"
	markerProp    = "gb_mmsocial_urls"
	// legacyMarkerProp is the marker written by earlier builds. It is still read so
	// cards on posts created before the rename stay recognized, and it is removed
	// whenever the plugin rewrites a post.
	legacyMarkerProp = "bohica_social_urls"
)

type Plugin struct {
	plugin.MattermostPlugin

	xClient          *http.Client
	redditClient     *http.Client
	redditImgClient  *http.Client
	igClient         *http.Client
	publicClient     *http.Client
	noRedirectClient *http.Client

	configMu sync.RWMutex
	config   *EffectiveConfig

	mu               sync.Mutex
	inflight         map[string]bool
	heicRefreshFiles map[string]time.Time
	silentEditPosts  map[string]int
}

func (p *Plugin) initClients() {
	p.xClient = newPublicSafeClient(fetchTimeout, isXNativeHost)
	p.redditClient = newPublicSafeClient(fetchTimeout, isRedditHost)
	p.redditImgClient = newPublicSafeClient(fetchTimeout, isRedditImageHost)
	p.igClient = newPublicSafeClient(fetchTimeout, isInstagramHost)
	p.publicClient = newPublicSafeClient(fetchTimeout, nil)
	p.noRedirectClient = newNoRedirectSafeClient(resolveTimeout)
}

func (p *Plugin) OnActivate() error {
	p.initClients()
	p.inflight = map[string]bool{}
	p.heicRefreshFiles = map[string]time.Time{}
	p.silentEditPosts = map[string]int{}
	if err := p.OnConfigurationChange(); err != nil {
		p.API.LogWarn("GB.mmsocial failed to load initial config; using defaults", "error", err.Error())
		p.configMu.Lock()
		p.config = defaultEffectiveConfig()
		p.configMu.Unlock()
	}
	if err := p.registerSlashCommand(); err != nil {
		p.API.LogError("GB.mmsocial failed to register slash command", "error", err.Error())
		return err
	}
	p.API.LogInfo("GB.mmsocial plugin activated", "version", pluginVersion)
	return nil
}

func (p *Plugin) MessageWillBePosted(_ *plugin.Context, post *model.Post) (*model.Post, string) {
	if post == nil || post.DeleteAt != 0 || post.Type != "" || len(post.FileIds) == 0 {
		return post, ""
	}
	return p.convertPostHEICFiles(post), ""
}

func (p *Plugin) MessageHasBeenPosted(_ *plugin.Context, post *model.Post) {
	p.maybeScheduleHEICRefresh(post)
	p.schedule(post)
}


func (p *Plugin) MessageWillBeUpdated(_ *plugin.Context, newPost, oldPost *model.Post) (*model.Post, string) {
	if newPost == nil || oldPost == nil {
		return newPost, ""
	}
	if !p.isSilentEditInFlight(newPost.Id) {
		return newPost, ""
	}
	// Only preserve oldPost.EditAt when the message text and file attachments
	// did not change — i.e., this is strictly GB.mmsocial attaching/removing
	// its own preview cards, never a concurrent user edit.
	if newPost.Message != oldPost.Message || !oldPost.FileIds.Equals(newPost.FileIds) {
		return newPost, ""
	}
	if newPost.EditAt != oldPost.EditAt {
		out := newPost.Clone()
		out.EditAt = oldPost.EditAt
		return out, ""
	}
	return newPost, ""
}

func (p *Plugin) updatePostSilently(post *model.Post) (*model.Post, *model.AppError) {
	if post == nil || post.Id == "" {
		return p.API.UpdatePost(post)
	}
	p.mu.Lock()
	if p.silentEditPosts == nil {
		p.silentEditPosts = map[string]int{}
	}
	p.silentEditPosts[post.Id]++
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		if p.silentEditPosts[post.Id] <= 1 {
			delete(p.silentEditPosts, post.Id)
		} else {
			p.silentEditPosts[post.Id]--
		}
		p.mu.Unlock()
	}()
	return p.API.UpdatePost(post)
}

func (p *Plugin) isSilentEditInFlight(postID string) bool {
	if postID == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.silentEditPosts[postID] > 0
}

func (p *Plugin) MessageHasBeenUpdated(_ *plugin.Context, newPost, _ *model.Post) {
	p.schedule(newPost)
}

func (p *Plugin) maybeScheduleHEICRefresh(post *model.Post) {
	if post == nil || post.Id == "" || len(post.FileIds) == 0 {
		return
	}
	matched := false
	p.mu.Lock()
	for _, fid := range post.FileIds {
		if _, ok := p.heicRefreshFiles[fid]; ok {
			delete(p.heicRefreshFiles, fid)
			matched = true
		}
	}
	// Prune stale entries older than 5 minutes.
	cutoff := time.Now().Add(-5 * time.Minute)
	for k, ts := range p.heicRefreshFiles {
		if ts.Before(cutoff) {
			delete(p.heicRefreshFiles, k)
		}
	}
	p.mu.Unlock()

	if !matched {
		return
	}
	postID := post.Id
	go func() {
		time.Sleep(2 * time.Second)
		latest, appErr := p.API.GetPost(postID)
		if appErr != nil || latest == nil || latest.DeleteAt != 0 {
			return
		}
		// Re-save unchanged so the poster's client swaps its local .heic for the converted .jpg
		// without changing Message (so Mattermost does not mark the post as edited).
		if _, appErr := p.API.UpdatePost(latest.Clone()); appErr != nil {
			p.API.LogWarn("GB.mmsocial HEIC post refresh failed", "post_id", postID, "error", appErr.Error())
		}
	}()
}

func removeLinkPreview(post *model.Post) bool {
	v := post.GetProp("remove_link_preview")
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(strings.TrimSpace(t), "true")
	}
	return false
}

func readMarkerURLs(post *model.Post) []string {
	raw, _ := post.GetProp(markerProp).(string)
	if raw == "" {
		raw, _ = post.GetProp(legacyMarkerProp).(string)
	}
	if raw == "" {
		return nil
	}
	var urls []string
	if err := json.Unmarshal([]byte(raw), &urls); err != nil {
		return nil
	}
	return urls
}

func encodeMarkerURLs(urls []string) string {
	b, _ := json.Marshal(urls)
	return string(b)
}

func (p *Plugin) schedule(post *model.Post) {
	if post == nil || post.DeleteAt != 0 || post.Type != "" {
		return
	}
	existing := readMarkerURLs(post)
	raws := extractRawURLs(post.Message)
	if len(raws) == 0 && len(existing) == 0 {
		return
	}
	id := post.Id
	p.mu.Lock()
	if p.inflight[id] {
		p.mu.Unlock()
		return
	}
	p.inflight[id] = true
	p.mu.Unlock()

	go func() {
		defer func() {
			p.mu.Lock()
			delete(p.inflight, id)
			p.mu.Unlock()
			if r := recover(); r != nil {
				p.API.LogError("GB.mmsocial panic", "recover", fmt.Sprint(r))
			}
		}()
		p.process(id)
	}()
}

func (p *Plugin) process(postID string) {
	post, appErr := p.API.GetPost(postID)
	if appErr != nil || post == nil || post.DeleteAt != 0 {
		return
	}
	cfg := p.getConfig()
	existing := readMarkerURLs(post)

	if removeLinkPreview(post) || p.isChannelExcluded(post.ChannelId, cfg) {
		if len(existing) > 0 {
			p.removeOwnCards(post, existing)
		}
		return
	}

	links := p.resolveAndUnifyLinks(post.Message, cfg)
	if len(links) == 0 {
		if len(existing) > 0 {
			p.removeOwnCards(post, existing)
		}
		return
	}

	var wantedURLs []string
	var wantedCanons []string
	for _, l := range links {
		wantedURLs = append(wantedURLs, l.Resolved)
		wantedCanons = append(wantedCanons, l.CanonicalID)
	}
	if len(existing) > 0 && sameCanonicalSet(existing, wantedCanons) && hasAllCardsByCanonical(post, wantedCanons) {
		return
	}

	var newAtts []*model.MessageAttachment
	var attachedURLs []string
	for _, l := range links {
		pr, err := p.fetchForLink(post, l, cfg)
		if err != nil {
			p.API.LogWarn("GB.mmsocial preview fetch failed", "post_id", postID, "kind", string(l.Kind), "url", l.Resolved, "error", err.Error())
			continue
		}
		if pr == nil || (pr.Title == "" && pr.Description == "" && pr.Image == "") {
			continue
		}
		newAtts = append(newAtts, pr.attachment(l.Resolved))
		attachedURLs = append(attachedURLs, l.Resolved)
	}

	if len(newAtts) == 0 {
		if len(existing) > 0 {
			p.removeOwnCards(post, existing)
		}
		return
	}

	// Re-read right before writing so concurrent edits are respected.
	post, appErr = p.API.GetPost(postID)
	if appErr != nil || post == nil || post.DeleteAt != 0 || removeLinkPreview(post) {
		return
	}
	oldMarker := readMarkerURLs(post)
	if len(oldMarker) > 0 && reflect.DeepEqual(oldMarker, attachedURLs) && hasAllCards(post, oldMarker) {
		return
	}

	updated := post.Clone()
	preserved := stripOwnCards(updated.Attachments(), oldMarker)
	preserved = append(preserved, newAtts...)
	updated.AddProp(model.PostPropsAttachments, preserved)
	updated.AddProp(markerProp, encodeMarkerURLs(attachedURLs))
	updated.DelProp(legacyMarkerProp)
	if _, appErr = p.updatePostSilently(updated); appErr != nil {
		p.API.LogError("GB.mmsocial post update failed", "post_id", postID, "error", appErr.Error())
	}
}

func (p *Plugin) fetchForLink(post *model.Post, l extractedLink, cfg *EffectiveConfig) (*Preview, error) {
	switch l.Kind {
	case kindXStatus, kindXProfile:
		return p.fetchXPreview(l.Resolved, l.Kind)
	case kindReddit:
		return p.fetchRedditPreview(l.Resolved)
	case kindInstagram:
		return p.fetchInstagramPreview(l.Resolved)
	case kindYouTube:
		return p.fetchYouTubePreview(l.Resolved)
	case kindBabylonBee:
		return p.fetchBabylonBeePreview(l.Resolved)
	case kindNotTheBee:
		return p.fetchNotTheBeePreview(l.Resolved)
	case kindFacebook:
		return p.fetchFacebookPreview(l.Resolved)
	case kindFallback:
		return p.fetchFallbackPreview(post, l.Resolved, cfg)
	default:
		return nil, nil
	}
}

func canonicalOfURL(raw string) string {
	if l, ok := classifyURL(raw); ok {
		return l.CanonicalID
	}
	return raw
}

func sameCanonicalSet(existingURLs []string, wantedCanons []string) bool {
	if len(existingURLs) != len(wantedCanons) {
		return false
	}
	for i, u := range existingURLs {
		if canonicalOfURL(u) != wantedCanons[i] {
			return false
		}
	}
	return true
}

func hasAllCards(post *model.Post, urls []string) bool {
	present := map[string]bool{}
	for _, a := range post.Attachments() {
		if a != nil && a.TitleLink != "" {
			present[a.TitleLink] = true
		}
	}
	for _, u := range urls {
		if !present[u] {
			return false
		}
	}
	return true
}

func hasAllCardsByCanonical(post *model.Post, canons []string) bool {
	present := map[string]bool{}
	for _, a := range post.Attachments() {
		if a != nil && a.TitleLink != "" {
			present[canonicalOfURL(a.TitleLink)] = true
		}
	}
	for _, c := range canons {
		if !present[c] {
			return false
		}
	}
	return true
}

func stripOwnCards(atts []*model.MessageAttachment, ownURLs []string) []*model.MessageAttachment {
	if len(ownURLs) == 0 {
		return atts
	}
	counts := map[string]int{}
	for _, u := range ownURLs {
		counts[u]++
	}
	var out []*model.MessageAttachment
	for _, a := range atts {
		if a == nil {
			continue
		}
		if counts[a.TitleLink] > 0 {
			counts[a.TitleLink]--
			continue
		}
		out = append(out, a)
	}
	return out
}

func (p *Plugin) removeOwnCards(post *model.Post, ownURLs []string) {
	updated := post.Clone()
	atts := stripOwnCards(updated.Attachments(), ownURLs)
	if len(atts) == 0 {
		updated.DelProp(model.PostPropsAttachments)
	} else {
		updated.AddProp(model.PostPropsAttachments, atts)
	}
	updated.DelProp(markerProp)
	updated.DelProp(legacyMarkerProp)
	if _, appErr := p.updatePostSilently(updated); appErr != nil {
		p.API.LogError("GB.mmsocial card removal failed", "post_id", post.Id, "error", appErr.Error())
	}
}

func main() {
	plugin.ClientMain(&Plugin{})
}
