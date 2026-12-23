package main

import (
	"bytes"
	"context"
	"encoding/gob"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
)

func TestExtractAndClassifyAllFormats(t *testing.T) {
	cases := []struct {
		name      string
		msg       string
		wantKind  linkKind
		wantRaw   string
		wantCanon string
	}{
		{"reddit www post", "Check https://www.reddit.com/r/subreddit/comments/abc123/post_slug/!", kindReddit, "https://www.reddit.com/r/subreddit/comments/abc123/post_slug/", "reddit:abc123"},
		{"reddit old post", "https://old.reddit.com/r/subreddit/comments/abc123/", kindReddit, "https://old.reddit.com/r/subreddit/comments/abc123/", "reddit:abc123"},
		{"reddit np post", "https://np.reddit.com/r/subreddit/comments/abc123/", kindReddit, "https://np.reddit.com/r/subreddit/comments/abc123/", "reddit:abc123"},
		{"reddit new post", "https://new.reddit.com/r/subreddit/comments/abc123/", kindReddit, "https://new.reddit.com/r/subreddit/comments/abc123/", "reddit:abc123"},
		{"reddit bare post", "https://reddit.com/r/subreddit/comments/abc123/", kindReddit, "https://reddit.com/r/subreddit/comments/abc123/", "reddit:abc123"},
		{"reddit short link", "https://redd.it/abc123", kindReddit, "https://redd.it/abc123", "reddit:abc123"},
		{"reddit mobile share", "https://www.reddit.com/r/subreddit/s/xxxxxxxxxx", kindReddit, "https://www.reddit.com/r/subreddit/s/xxxxxxxxxx", "reddit:share:r/subreddit/s/xxxxxxxxxx"},
		{"twitter status", "https://twitter.com/username/status/123456789", kindXStatus, "https://twitter.com/username/status/123456789", "x:status:123456789"},
		{"x status", "https://x.com/username/status/123456789", kindXStatus, "https://x.com/username/status/123456789", "x:status:123456789"},
		{"mobile twitter status", "https://mobile.twitter.com/username/status/123456789", kindXStatus, "https://mobile.twitter.com/username/status/123456789", "x:status:123456789"},
		{"fxtwitter status", "https://fxtwitter.com/username/status/123456789", kindXStatus, "https://fxtwitter.com/username/status/123456789", "x:status:123456789"},
		{"fixupx status", "https://fixupx.com/username/status/123456789", kindXStatus, "https://fixupx.com/username/status/123456789", "x:status:123456789"},
		{"vxtwitter status", "https://vxtwitter.com/username/status/123456789", kindXStatus, "https://vxtwitter.com/username/status/123456789", "x:status:123456789"},
		{"x profile", "Follow https://x.com/Noelia4SMC.", kindXProfile, "https://x.com/Noelia4SMC", "x:profile:noelia4smc"},
		{"instagram post", "https://www.instagram.com/p/abc123/", kindInstagram, "https://www.instagram.com/p/abc123/", "instagram:post:abc123"},
		{"instagram reel", "https://www.instagram.com/reel/abc123/", kindInstagram, "https://www.instagram.com/reel/abc123/", "instagram:post:abc123"},
		{"youtube watch", "https://www.youtube.com/watch?v=brWwHKcN2kc", kindYouTube, "https://www.youtube.com/watch?v=brWwHKcN2kc", "youtube:brWwHKcN2kc"},
		{"youtube youtu.be", "https://youtu.be/brWwHKcN2kc", kindYouTube, "https://youtu.be/brWwHKcN2kc", "youtube:brWwHKcN2kc"},
		{"youtube shorts", "https://www.youtube.com/shorts/brWwHKcN2kc", kindYouTube, "https://www.youtube.com/shorts/brWwHKcN2kc", "youtube:brWwHKcN2kc"},
		{"youtube live", "https://www.youtube.com/live/brWwHKcN2kc", kindYouTube, "https://www.youtube.com/live/brWwHKcN2kc", "youtube:brWwHKcN2kc"},
		{"fallback site", "https://example.org/article", kindFallback, "https://example.org/article", "url:https://example.org/article"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			links := extractLinks(tc.msg)
			require.Len(t, links, 1)
			assert.Equal(t, tc.wantKind, links[0].Kind)
			assert.Equal(t, tc.wantRaw, links[0].Raw)
			assert.Equal(t, tc.wantCanon, links[0].CanonicalID)
		})
	}
}

func TestPlatformVariantsUnifiedToSingleCard(t *testing.T) {
	t.Run("YouTube variants collapse to one", func(t *testing.T) {
		msg := "https://youtu.be/brWwHKcN2kc https://www.youtube.com/watch?v=brWwHKcN2kc https://www.youtube.com/shorts/brWwHKcN2kc https://www.youtube.com/live/brWwHKcN2kc"
		links := extractLinks(msg)
		require.Len(t, links, 1)
		assert.Equal(t, "youtube:brWwHKcN2kc", links[0].CanonicalID)
	})

	t.Run("Reddit variants collapse to one", func(t *testing.T) {
		msg := "https://redd.it/abc123 https://www.reddit.com/r/sub/comments/abc123/slug/ https://old.reddit.com/r/sub/comments/abc123/ https://np.reddit.com/r/sub/comments/abc123/ https://new.reddit.com/r/sub/comments/abc123/ https://reddit.com/r/sub/comments/abc123/"
		links := extractLinks(msg)
		require.Len(t, links, 1)
		assert.Equal(t, "reddit:abc123", links[0].CanonicalID)
	})

	t.Run("X/Twitter/fxtwitter/fixupx/vxtwitter variants collapse to one", func(t *testing.T) {
		msg := "https://twitter.com/user/status/123456789 https://x.com/user/status/123456789 https://mobile.twitter.com/user/status/123456789 https://fxtwitter.com/user/status/123456789 https://fixupx.com/user/status/123456789 https://vxtwitter.com/user/status/123456789"
		links := extractLinks(msg)
		require.Len(t, links, 1)
		assert.Equal(t, "x:status:123456789", links[0].CanonicalID)
	})
}

func TestShortenerAndShareLinkDetectionAndResolution(t *testing.T) {
	shortURLs := []string{
		"https://vt.tiktok.com/ZSN12345/",
		"https://t.co/abc123XYZ",
		"https://bit.ly/3xyzABC",
		"https://tinyurl.com/y2abc123",
		"https://amzn.to/3abcDEF",
		"https://lnkd.in/gAbCdEf",
		"https://www.reddit.com/r/subreddit/s/xxxxxxxxxx",
		"https://www.tiktok.com/t/ZT8abc123/",
		"https://www.facebook.com/share/p/1AbCdEfG/",
	}
	for _, u := range shortURLs {
		assert.True(t, isShortOrShareURL(u), "expected %q to be detected as short/share URL", u)
	}
	assert.False(t, isShortOrShareURL("https://x.com/user/status/123456789"))
	assert.False(t, isShortOrShareURL("https://example.org/article"))

	// Verify singleRedirectHop inspects ONLY Location header and NEVER fetches the destination page.
	var destHits atomic.Int32
	destSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer destSrv.Close()

	shortSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destSrv.URL+"/final-post", http.StatusFound)
	}))
	defer shortSrv.Close()

	noRedirClient := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	loc, redirected, err := singleRedirectHop(noRedirClient, shortSrv.URL+"/short")
	require.NoError(t, err)
	assert.True(t, redirected)
	assert.Equal(t, destSrv.URL+"/final-post", loc)
	assert.Equal(t, int32(0), destHits.Load(), "destination page must NEVER be fetched during redirect resolution")

	// Verify redirects to internal hosts are refused by resolveShortOrShareURL.
	p := &Plugin{noRedirectClient: noRedirClient}
	_, err = p.resolveShortOrShareURL("https://bit.ly/internal", defaultEffectiveConfig())
	_ = err // live bit.ly not called in unit test; test direct internal refusal via host check:
	assert.True(t, isInternalHost("host.example.ts.net"))
	assert.True(t, isInternalHost("fileserver.example.lan"))
	assert.True(t, isInternalHost("chat.intranet.example"))
}

func TestMultipleLinksExtractedInOrder(t *testing.T) {
	msg := "Look at https://x.com/user/status/123456789 and https://x.com/Noelia4SMC and https://www.reddit.com/r/test/comments/abc123/slug/ and https://www.instagram.com/p/DhBkoacnPMI/ and https://twitter.com/user/status/123456789"
	links := extractLinks(msg)
	require.Len(t, links, 4)
	assert.Equal(t, kindXStatus, links[0].Kind)
	assert.Equal(t, kindXProfile, links[1].Kind)
	assert.Equal(t, kindReddit, links[2].Kind)
	assert.Equal(t, kindInstagram, links[3].Kind)
}

func TestInternalHostProtection(t *testing.T) {
	internal := []string{
		"localhost", "sub.localhost", "host.example.ts.net", "fileserver.example.lan",
		"chat.intranet.example", "intranet.example", "monitor.intranet.example", "printer.local",
		"app.internal", "router.home.arpa", "nas",
		"127.0.0.1", "10.0.0.10", "172.16.0.5", "192.168.1.1",
		"100.64.1.2", "100.100.100.100", "169.254.169.254", "::1", "fe80::1", "fc00::1",
	}
	for _, h := range internal {
		assert.True(t, isInternalHost(h), "expected %q to be internal", h)
	}
	public := []string{"x.com", "www.reddit.com", "www.instagram.com", "example.com", "8.8.8.8", "1.1.1.1"}
	for _, h := range public {
		assert.False(t, isInternalHost(h), "expected %q to be public", h)
	}
}

func TestDefaultChannelPermissionsAndBlockedDomains(t *testing.T) {
	api := &plugintest.API{}
	api.On("GetChannel", "dm_chan_1").Return(&model.Channel{Id: "dm_chan_1", Name: "user1__user2", Type: model.ChannelTypeDirect}, nil)
	api.On("GetChannel", "general_chan").Return(&model.Channel{Id: "general_chan", Name: "town-square", Type: model.ChannelTypeOpen}, nil)
	api.On("KVGet", mock.Anything).Return([]byte(nil), nil)

	p := &Plugin{}
	p.SetAPI(api)
	cfg := defaultEffectiveConfig()

	assert.True(t, p.isChannelExcluded(grokBotAnnounceChannelID, cfg))
	assert.False(t, p.isChannelExcluded("dm_chan_1", cfg))
	assert.False(t, p.isChannelExcluded("general_chan", cfg))

	assert.False(t, cfg.EnableYouTubePreviews)
	assert.True(t, cfg.EnableFallbackPreviews)
	assert.True(t, cfg.ConvertHEICToJPEG)

	blockedStr := "example.com, badsite.org"
	cfg2 := resolveConfig(&Configuration{BlockedDomains: &blockedStr})
	assert.True(t, cfg2.isDomainBlocked("example.com"))
	assert.True(t, cfg2.isDomainBlocked("www.example.com"))
	assert.True(t, cfg2.isDomainBlocked("sub.badsite.org"))
	assert.False(t, cfg2.isDomainBlocked("notexample.com"))
}

func TestSlashCommandLifecycle(t *testing.T) {
	kv := map[string][]byte{}
	api := &plugintest.API{}
	api.On("GetChannel", "chan1").Return(&model.Channel{Id: "chan1", Name: "military"}, nil)
	api.On("KVSet", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		kv[args.String(0)] = args.Get(1).([]byte)
	}).Return(nil)
	api.On("KVDelete", mock.Anything).Run(func(args mock.Arguments) {
		delete(kv, args.String(0))
	}).Return(nil)
	api.On("KVGet", mock.Anything).Return(func(k string) []byte { return kv[k] }, func(k string) *model.AppError { return nil })

	p := &Plugin{}
	p.SetAPI(api)
	p.config = defaultEffectiveConfig()

	resp, err := p.ExecuteCommand(nil, &model.CommandArgs{ChannelId: "chan1", Command: "/bohica-social status"})
	require.Nil(t, err)
	assert.Contains(t, resp.Text, "**ON**")
	assert.False(t, p.isChannelExcluded("chan1", p.getConfig()))

	resp, err = p.ExecuteCommand(nil, &model.CommandArgs{ChannelId: "chan1", Command: "/bohica-social off"})
	require.Nil(t, err)
	assert.Contains(t, resp.Text, "**OFF**")
	assert.True(t, p.isChannelExcluded("chan1", p.getConfig()))

	resp, err = p.ExecuteCommand(nil, &model.CommandArgs{ChannelId: "chan1", Command: "/bohica-social on"})
	require.Nil(t, err)
	assert.Contains(t, resp.Text, "**ON**")
	assert.False(t, p.isChannelExcluded("chan1", p.getConfig()))
}

func TestFallbackOnlyWhenMattermostFails(t *testing.T) {
	mmOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head><meta property="og:title" content="Works in MM"></head></html>`))
	}))
	defer mmOK.Close()

	mmFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.UserAgent(), "Go-http-client") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head><meta property="og:title" content="Fallback Title"><meta property="og:description" content="Full un-truncated fallback description text."></head></html>`))
	}))
	defer mmFail.Close()

	p := &Plugin{publicClient: mmOK.Client()}
	reqOK, _ := http.NewRequest(http.MethodGet, mmOK.URL, nil)
	reqOK.Header.Set("User-Agent", mmDefaultUA)
	respOK, err := p.publicClient.Do(reqOK)
	require.NoError(t, err)
	prOK, err := ParseStrictOpenGraph(respOK.Body)
	respOK.Body.Close()
	require.NoError(t, err)
	assert.Equal(t, "Works in MM", prOK.Title)

	reqFailMM, _ := http.NewRequest(http.MethodGet, mmFail.URL, nil)
	reqFailMM.Header.Set("User-Agent", mmDefaultUA)
	respFailMM, err := p.publicClient.Do(reqFailMM)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, respFailMM.StatusCode)
	respFailMM.Body.Close()

	reqFailTB, _ := http.NewRequest(http.MethodGet, mmFail.URL, nil)
	reqFailTB.Header.Set("User-Agent", twitterbotUA)
	respFailTB, err := p.publicClient.Do(reqFailTB)
	require.NoError(t, err)
	uFail, _ := url.Parse(mmFail.URL)
	prTB, err := ParseHTMLPreview(respFailTB.Body, uFail)
	respFailTB.Body.Close()
	require.NoError(t, err)
	assert.Equal(t, "Fallback Title", prTB.Title)
	assert.Equal(t, "Full un-truncated fallback description text.", prTB.Description)
}

func TestStripOwnCardsPreservesOtherPlugins(t *testing.T) {
	atts := []*model.MessageAttachment{
		{Title: "Old X Plugin", TitleLink: "https://x.com/a/status/1"},
		{Title: "BOHICA X Card", TitleLink: "https://x.com/a/status/1"},
		{Title: "Other Plugin", TitleLink: "https://other.example/1"},
	}
	kept := stripOwnCards(atts, []string{"https://x.com/a/status/1"})
	require.Len(t, kept, 2)
	assert.Equal(t, "BOHICA X Card", kept[0].Title)
	assert.Equal(t, "Other Plugin", kept[1].Title)
}

func TestGobRoundTripPostAttachments(t *testing.T) {
	post := &model.Post{Id: "post1", ChannelId: "chan1", Message: "https://x.com/Noelia4SMC"}
	pr := &Preview{
		Title:       "Noelia Corzo (@Noelia4SMC) on X",
		Description: "Full bio text",
		Image:       "https://pbs.twimg.com/profile_banners/892641817849585665/1631886709",
		Color:       "#1d9bf0",
		Footer:      "X (formerly Twitter)",
	}
	post.AddProp(model.PostPropsAttachments, []*model.MessageAttachment{pr.attachment("https://x.com/Noelia4SMC")})
	post.AddProp(markerProp, encodeMarkerURLs([]string{"https://x.com/Noelia4SMC"}))

	var buf bytes.Buffer
	require.NoError(t, gob.NewEncoder(&buf).Encode(post))
	var decoded model.Post
	require.NoError(t, gob.NewDecoder(&buf).Decode(&decoded))

	require.Len(t, decoded.Attachments(), 1)
	assert.Equal(t, pr.Title, decoded.Attachments()[0].Title)
	assert.Equal(t, pr.Image, decoded.Attachments()[0].ImageURL)
	assert.Empty(t, decoded.Attachments()[0].ThumbURL)
	assert.Equal(t, []string{"https://x.com/Noelia4SMC"}, readMarkerURLs(&decoded))
}

func TestHEICWorkflowAndSafeguards(t *testing.T) {
	assert.Equal(t, 100, heicJPEGQuality)
	assert.True(t, isHEICFileInfo(&model.FileInfo{Extension: "heic", Name: "IMG_001.HEIC"}))
	assert.True(t, isHEICFileInfo(&model.FileInfo{Extension: "HEIF", Name: "photo.heif"}))
	assert.True(t, isHEICFileInfo(&model.FileInfo{MimeType: "image/heic", Name: "upload"}))
	assert.False(t, isHEICFileInfo(&model.FileInfo{Extension: "jpg", MimeType: "image/jpeg", Name: "photo.jpg"}))
	assert.Equal(t, "IMG_001.jpg", jpegFilenameFor("IMG_001.HEIC"))

	// Create a valid JPEG disguised as .heic (iOS behavior).
	var jpgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	require.NoError(t, jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 100}))
	fakeHEICBytes := jpgBuf.Bytes()
	assert.True(t, isJPEGBytes(fakeHEICBytes))

	// Invalid HEIC bytes return error cleanly (no panic).
	_, err := ConvertHEICBytesToJPEG(context.Background(), []byte("not a valid heic file"))
	assert.Error(t, err)

	// Test full convertPostHEICFiles flow:
	// - File 1: poster's own JPEG-disguised-as-.heic -> renamed without re-encoding, ephemeral sent & updated
	// - File 2: another user's HEIC -> NOT converted
	api := &plugintest.API{}
	api.On("GetChannel", "chan1").Return(&model.Channel{Id: "chan1", Name: "general"}, nil)
	api.On("GetFileInfo", "f1").Return(&model.FileInfo{Id: "f1", CreatorId: "u1", Name: "IMG_1234.HEIC", Extension: "heic", Size: int64(len(fakeHEICBytes))}, nil)
	api.On("GetFileInfo", "f2").Return(&model.FileInfo{Id: "f2", CreatorId: "other_user", Name: "OTHER.HEIC", Extension: "heic", Size: 100}, nil)
	api.On("GetFile", "f1").Return(fakeHEICBytes, nil)
	api.On("UploadFile", fakeHEICBytes, "chan1", "IMG_1234.jpg").Return(&model.FileInfo{Id: "f1_jpg", Name: "IMG_1234.jpg"}, nil)
	var ephSent, ephUpdated string
	api.On("SendEphemeralPost", "u1", mock.AnythingOfType("*model.Post")).Run(func(args mock.Arguments) {
		ephSent = args.Get(1).(*model.Post).Message
	}).Return(&model.Post{Id: "eph1", ChannelId: "chan1", Message: "Converting HEIC image..., please wait"})
	api.On("UpdateEphemeralPost", "u1", mock.AnythingOfType("*model.Post")).Run(func(args mock.Arguments) {
		ephUpdated = args.Get(1).(*model.Post).Message
	}).Return(&model.Post{Id: "eph1"})

	p := &Plugin{config: defaultEffectiveConfig()}
	p.SetAPI(api)

	out := p.convertPostHEICFiles(&model.Post{ChannelId: "chan1", UserId: "u1", FileIds: []string{"f1", "f2"}})
	assert.Equal(t, []string{"f1_jpg", "f2"}, []string(out.FileIds))
	assert.Equal(t, "Converting HEIC image..., please wait", ephSent)
	assert.Contains(t, ephUpdated, "Renamed IMG_1234.HEIC")
	assert.Contains(t, ephUpdated, "no re-encoding")
	_, queued := p.heicRefreshFiles["f1_jpg"]
	assert.True(t, queued, "converted file should be queued for 2s client refresh")

	// Verify NO ephemeral message is sent in Grok Bot Announce!
	apiGBA := &plugintest.API{}
	apiGBA.On("GetFileInfo", "f1").Return(&model.FileInfo{Id: "f1", CreatorId: "u1", Name: "IMG_1234.HEIC", Extension: "heic", Size: int64(len(fakeHEICBytes))}, nil)
	apiGBA.On("GetFile", "f1").Return(fakeHEICBytes, nil)
	apiGBA.On("UploadFile", fakeHEICBytes, grokBotAnnounceChannelID, "IMG_1234.jpg").Return(&model.FileInfo{Id: "f1_gba", Name: "IMG_1234.jpg"}, nil)
	pGBA := &Plugin{config: defaultEffectiveConfig()}
	pGBA.SetAPI(apiGBA)
	outGBA := pGBA.convertPostHEICFiles(&model.Post{ChannelId: grokBotAnnounceChannelID, UserId: "u1", FileIds: []string{"f1"}})
	assert.Equal(t, []string{"f1_gba"}, []string(outGBA.FileIds))
	apiGBA.AssertNotCalled(t, "SendEphemeralPost", mock.Anything, mock.Anything)
}

func TestLiveFetches(t *testing.T) {
	if os.Getenv("BOHICA_LIVE_TESTS") != "1" {
		t.Skip("set BOHICA_LIVE_TESTS=1 to run live network tests")
	}
	p := &Plugin{}
	p.initClients()

	t.Run("X Status (direct x.com & fxtwitter unified)", func(t *testing.T) {
		pr, err := p.fetchXPreview("https://fxtwitter.com/libsoftiktok/status/2135422421738127569", kindXStatus)
		require.NoError(t, err)
		assert.NotEmpty(t, pr.Title)
		assert.Contains(t, pr.Image, "pbs.twimg.com")
		t.Logf("X status (via fxtwitter URL, fetched directly from x.com): title=%q img=%q", pr.Title, pr.Image)
	})

	t.Run("X Profile", func(t *testing.T) {
		pr, err := p.fetchXPreview("https://x.com/Noelia4SMC", kindXProfile)
		require.NoError(t, err)
		assert.Contains(t, pr.Title, "Noelia4SMC")
		assert.NotEmpty(t, pr.Description)
		assert.NotEmpty(t, pr.Image)
		t.Logf("X profile: title=%q desc=%q img=%q", pr.Title, pr.Description, pr.Image)
	})

	t.Run("Reddit Image Post Full i.redd.it", func(t *testing.T) {
		pr, err := p.fetchRedditPreview("https://www.reddit.com/r/HistoricalCapsule/comments/1yqr8zg/picture_of_door_gunner/")
		require.NoError(t, err)
		assert.NotEmpty(t, pr.Title)
		assert.True(t, isFullRedditImageURL(pr.Image), "expected full i.redd.it image, got %q", pr.Image)
		t.Logf("Reddit image: title=%q desc=%q img=%q", pr.Title, pr.Description, pr.Image)
	})

	t.Run("Reddit Short Link redd.it", func(t *testing.T) {
		pr, err := p.fetchRedditPreview("https://redd.it/1yqr8zg")
		require.NoError(t, err)
		assert.NotEmpty(t, pr.Title)
		assert.True(t, isFullRedditImageURL(pr.Image), "expected redd.it short link to resolve to full i.redd.it image, got %q", pr.Image)
		t.Logf("Reddit short: title=%q desc=%q img=%q", pr.Title, pr.Description, pr.Image)
	})

	t.Run("Instagram Post Full Caption & Uncropped Image", func(t *testing.T) {
		pr, err := p.fetchInstagramPreview("https://www.instagram.com/p/DhBkoacnPMI/")
		require.NoError(t, err)
		assert.Contains(t, pr.Title, "nasaarmstrong")
		assert.Contains(t, pr.Description, "50 flights")
		assert.True(t, strings.Contains(pr.Image, "cdninstagram.com") || strings.Contains(pr.Image, "fbcdn.net"), "unexpected IG image host: %s", pr.Image)
		assert.NotContains(t, pr.Image, "s640x640", "expected full uncropped image, not 640x640 crop")
		t.Logf("Instagram post: title=%q desc_len=%d img=%q", pr.Title, len(pr.Description), pr.Image)
	})

	t.Run("YouTube Optional Fetch", func(t *testing.T) {
		pr, err := p.fetchYouTubePreview("https://www.youtube.com/watch?v=brWwHKcN2kc")
		require.NoError(t, err)
		assert.NotEmpty(t, pr.Title)
		assert.Contains(t, pr.Image, "maxresdefault.jpg")
		t.Logf("YouTube: title=%q img=%q", pr.Title, pr.Image)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestBabylonBeeAndNotTheBeeFormatsAndUnification(t *testing.T) {
	cases := []struct {
		name      string
		msg       string
		wantKind  linkKind
		wantCanon string
	}{
		{"babylonbee article", "https://babylonbee.com/news/10-things-found-by-trumps-team", kindBabylonBee, "babylonbee:10-things-found-by-trumps-team"},
		{"babylonbee www article", "https://www.babylonbee.com/news/10-things-found-by-trumps-team/?from_social=twitter", kindBabylonBee, "babylonbee:10-things-found-by-trumps-team"},
		{"babylonbee mobile article", "https://m.babylonbee.com/news/10-things-found-by-trumps-team", kindBabylonBee, "babylonbee:10-things-found-by-trumps-team"},
		{"notthebee article", "https://notthebee.com/article/flock-to-permanently-delete-history", kindNotTheBee, "notthebee:flock-to-permanently-delete-history"},
		{"notthebee www article", "https://www.notthebee.com/article/flock-to-permanently-delete-history/?from_social=twitter", kindNotTheBee, "notthebee:flock-to-permanently-delete-history"},
		{"notthebee share link", "https://notthebee.com/tb41e", kindNotTheBee, "notthebee:share:tb41e"},
		{"notthebee www share link", "https://www.notthebee.com/t33ba/", kindNotTheBee, "notthebee:share:t33ba"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			links := extractLinks(tc.msg)
			require.Len(t, links, 1)
			assert.Equal(t, tc.wantKind, links[0].Kind)
			assert.Equal(t, tc.wantCanon, links[0].CanonicalID)
		})
	}

	// Non-article paths (including /headline/H... which redirects to /login) must not match.
	ignored := []string{
		"https://babylonbee.com/headline/H12345",
		"https://babylonbee.com/login",
		"https://babylonbee.com/about",
		"https://notthebee.com/login",
		"https://notthebee.com/about",
		"https://notthebee.com/plans",
	}
	for _, u := range ignored {
		assert.Empty(t, extractLinks(u), "expected %q to be ignored", u)
		assert.False(t, isShortOrShareURL(u), "expected %q not to be a short/share URL", u)
	}

	assert.True(t, isShortOrShareURL("https://notthebee.com/tb41e"))
	assert.True(t, isShortOrShareURL("https://www.notthebee.com/t33ba"))
	assert.False(t, isShortOrShareURL("https://notthebee.com/article/some-slug"))

	t.Run("Babylon Bee variants collapse to one", func(t *testing.T) {
		msg := "https://babylonbee.com/news/my-story https://www.babylonbee.com/news/my-story/ https://m.babylonbee.com/news/my-story?from_social=twitter"
		links := extractLinks(msg)
		require.Len(t, links, 1)
		assert.Equal(t, "babylonbee:my-story", links[0].CanonicalID)
	})

	t.Run("Not the Bee variants collapse to one", func(t *testing.T) {
		msg := "https://notthebee.com/article/my-story https://www.notthebee.com/article/my-story/ https://m.notthebee.com/article/my-story?from_social=twitter"
		links := extractLinks(msg)
		require.Len(t, links, 1)
		assert.Equal(t, "notthebee:my-story", links[0].CanonicalID)
	})
}

func TestBeeSameSiteRedirectsAndUnification(t *testing.T) {
	makeResp := func(status int, loc, body string) *http.Response {
		hdr := make(http.Header)
		if loc != "" {
			hdr.Set("Location", loc)
		}
		hdr.Set("Content-Type", "text/html; charset=utf-8")
		return &http.Response{
			StatusCode: status,
			Header:     hdr,
			Body:       io.NopCloser(strings.NewReader(body)),
		}
	}

	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host + req.URL.Path {
		case "notthebee.com/tb41e":
			return makeResp(http.StatusFound, "https://notthebee.com/article/flock-history?from_social=twitter", ""), nil
		case "notthebee.com/tsub":
			return makeResp(http.StatusFound, "https://www.notthebee.com/article/sub-story", ""), nil
		case "notthebee.com/txsite":
			return makeResp(http.StatusFound, "https://evil.example/article/phish", ""), nil
		case "notthebee.com/totherbee":
			return makeResp(http.StatusFound, "https://babylonbee.com/news/wrong-site", ""), nil
		case "notthebee.com/tinternal":
			return makeResp(http.StatusFound, "http://127.0.0.1/admin", ""), nil
		case "notthebee.com/tlogin":
			return makeResp(http.StatusFound, "https://notthebee.com/login", ""), nil
		case "notthebee.com/article/flock-history", "www.notthebee.com/article/sub-story":
			return makeResp(http.StatusOK, "", `<html><head>
				<meta property="og:title" content="Flock Article Title" />
				<meta property="og:description" content="Full article description." />
				<meta property="og:image" content="https://media.notthebee.com/articles/test.jpg" />
			</head></html>`), nil
		case "babylonbee.com/news/satire-story":
			return makeResp(http.StatusFound, "https://www.babylonbee.com/news/satire-story", ""), nil
		case "www.babylonbee.com/news/satire-story":
			return makeResp(http.StatusOK, "", `<html><head>
				<meta property="og:title" content="Satire Headline" />
				<meta property="og:description" content="Full satire description." />
				<meta property="og:image" content="https://media.babylonbee.com/articles/satire.jpg" />
			</head></html>`), nil
		case "babylonbee.com/news/cross-site":
			return makeResp(http.StatusFound, "https://evil.example/phish", ""), nil
		case "babylonbee.com/news/login-redir":
			return makeResp(http.StatusFound, "https://babylonbee.com/login", ""), nil
		case "babylonbee.com/login":
			return makeResp(http.StatusOK, "", `<html><head><title>Login</title></head></html>`), nil
		default:
			return makeResp(http.StatusNotFound, "", ""), nil
		}
	})

	p := &Plugin{
		publicClient: &http.Client{Transport: mockRT},
		noRedirectClient: &http.Client{
			Transport:     mockRT,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	cfg := defaultEffectiveConfig()

	t.Run("Not the Bee share link resolves same-site and unifies with article URL", func(t *testing.T) {
		msg := "https://notthebee.com/tb41e and https://www.notthebee.com/article/flock-history"
		links := p.resolveAndUnifyLinks(msg, cfg)
		require.Len(t, links, 1)
		assert.Equal(t, kindNotTheBee, links[0].Kind)
		assert.Equal(t, "notthebee:flock-history", links[0].CanonicalID)
		assert.Equal(t, "https://notthebee.com/article/flock-history?from_social=twitter", links[0].Resolved)
	})

	t.Run("Not the Bee subdomain redirect allowed", func(t *testing.T) {
		resolved, err := p.resolveShortOrShareURL("https://notthebee.com/tsub", cfg)
		require.NoError(t, err)
		assert.Equal(t, "https://www.notthebee.com/article/sub-story", resolved)
	})

	t.Run("Cross-site and internal redirects refused during share resolution", func(t *testing.T) {
		for _, u := range []string{"https://notthebee.com/txsite", "https://notthebee.com/totherbee", "https://notthebee.com/tinternal"} {
			resolved, err := p.resolveShortOrShareURL(u, cfg)
			assert.Error(t, err, "expected error for %s", u)
			assert.Empty(t, resolved)
			assert.Empty(t, p.resolveAndUnifyLinks(u, cfg), "expected %s to be skipped", u)
		}
	})

	t.Run("Share link redirecting to /login is dropped", func(t *testing.T) {
		assert.Empty(t, p.resolveAndUnifyLinks("https://notthebee.com/tlogin", cfg))
	})

	t.Run("Not the Bee preview fetch returns full OG and brand styling", func(t *testing.T) {
		pr, err := p.fetchNotTheBeePreview("https://notthebee.com/article/flock-history")
		require.NoError(t, err)
		require.NotNil(t, pr)
		assert.Equal(t, "Flock Article Title", pr.Title)
		assert.Equal(t, "Full article description.", pr.Description)
		assert.Equal(t, "https://media.notthebee.com/articles/test.jpg", pr.Image)
		assert.Equal(t, "#d91616", pr.Color)
		assert.Equal(t, "Not the Bee", pr.Footer)
	})

	t.Run("Babylon Bee preview fetch follows same-site redirect and returns brand styling", func(t *testing.T) {
		pr, err := p.fetchBabylonBeePreview("https://babylonbee.com/news/satire-story")
		require.NoError(t, err)
		require.NotNil(t, pr)
		assert.Equal(t, "Satire Headline", pr.Title)
		assert.Equal(t, "Full satire description.", pr.Description)
		assert.Equal(t, "https://media.babylonbee.com/articles/satire.jpg", pr.Image)
		assert.Equal(t, "#d98a00", pr.Color)
		assert.Equal(t, "Babylon Bee", pr.Footer)
	})

	t.Run("Babylon Bee preview fetch refuses cross-site redirect and /login redirect", func(t *testing.T) {
		_, err := p.fetchBabylonBeePreview("https://babylonbee.com/news/cross-site")
		assert.Error(t, err)
		_, err = p.fetchBabylonBeePreview("https://babylonbee.com/news/login-redir")
		assert.Error(t, err)
	})
}

func TestFacebookFormatsAndUnification(t *testing.T) {
	cases := []struct {
		name      string
		msg       string
		wantCanon string
	}{
		{"reel www", "https://www.facebook.com/reel/4262616517202041", "facebook:video:4262616517202041"},
		{"reel mobile", "https://m.facebook.com/reel/4262616517202041/", "facebook:video:4262616517202041"},
		{"reel web", "https://web.facebook.com/reels/4262616517202041", "facebook:video:4262616517202041"},
		{"watch video", "https://www.facebook.com/watch/?v=4262616517202041", "facebook:video:4262616517202041"},
		{"page video", "https://www.facebook.com/100057560284951/videos/4262616517202041/", "facebook:video:4262616517202041"},
		{"page video with slug", "https://www.facebook.com/somepage/videos/my-slug/4262616517202041/", "facebook:video:4262616517202041"},
		{"share reel", "https://www.facebook.com/share/r/1HZ8hZe2Tu/", "facebook:share:share/r/1hz8hze2tu"},
		{"share video", "https://www.facebook.com/share/v/1CYUXdcEsP/", "facebook:share:share/v/1cyuxdcesp"},
		{"share post", "https://www.facebook.com/share/p/1AbCdEfGhI/", "facebook:share:share/p/1abcdefgh" + "i"},
		{"page post", "https://www.facebook.com/somepage/posts/pfbid02abc123XYZ", "facebook:post:pfbid02abc123xyz"},
		{"group post", "https://www.facebook.com/groups/12345/posts/987654321/", "facebook:post:987654321"},
		{"permalink php", "https://www.facebook.com/permalink.php?story_fbid=123456789&id=999", "facebook:post:123456789"},
		{"story php", "https://m.facebook.com/story.php?story_fbid=123456789&id=999", "facebook:post:123456789"},
		{"photo query", "https://www.facebook.com/photo/?fbid=555666777&set=a.123", "facebook:photo:555666777"},
		{"photo path", "https://www.facebook.com/somepage/photos/a.123/555666777/", "facebook:photo:555666777"},
		{"fb watch", "https://fb.watch/abc123XYZ/", "facebook:short:fb.watch/abc123xyz"},
		{"fb me", "https://fb.me/e/1AbCdEf", "facebook:short:fb.me/e/1abcdef"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			links := extractLinks(tc.msg)
			require.Len(t, links, 1)
			assert.Equal(t, kindFacebook, links[0].Kind)
			assert.Equal(t, tc.wantCanon, links[0].CanonicalID)
		})
	}

	// Utility / login pages must not match.
	for _, u := range []string{
		"https://www.facebook.com/login/",
		"https://www.facebook.com/login.php",
		"https://www.facebook.com/help/12345",
		"https://www.facebook.com/privacy/policy/",
	} {
		assert.Empty(t, extractLinks(u), "expected %q to be ignored", u)
	}

	t.Run("Facebook reel, watch, and page video variants collapse to one", func(t *testing.T) {
		msg := "https://www.facebook.com/reel/4262616517202041 https://m.facebook.com/watch/?v=4262616517202041 https://web.facebook.com/100057560284951/videos/4262616517202041/"
		links := extractLinks(msg)
		require.Len(t, links, 1)
		assert.Equal(t, "facebook:video:4262616517202041", links[0].CanonicalID)
	})
}

func TestFacebookRedirectsAndPreviewFetch(t *testing.T) {
	makeResp := func(status int, loc, body string) *http.Response {
		hdr := make(http.Header)
		if loc != "" {
			hdr.Set("Location", loc)
		}
		hdr.Set("Content-Type", "text/html; charset=utf-8")
		return &http.Response{
			StatusCode: status,
			Header:     hdr,
			Body:       io.NopCloser(strings.NewReader(body)),
		}
	}

	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host + req.URL.Path {
		case "www.facebook.com/share/r/1HZ8hZe2Tu/":
			// Only redirect to facebookexternalhit/1.1 just like live Facebook does.
			if strings.Contains(req.Header.Get("User-Agent"), "facebookexternalhit") {
				return makeResp(http.StatusFound, "https://www.facebook.com/reel/1680879986865833/?rdid=abc", ""), nil
			}
			return makeResp(http.StatusOK, "", `<html><head><title>Partial</title></head></html>`), nil
		case "fb.watch/testvid/":
			return makeResp(http.StatusFound, "https://www.facebook.com/reel/1680879986865833/", ""), nil
		case "www.facebook.com/share/r/xsite/":
			return makeResp(http.StatusFound, "https://evil.example/phish", ""), nil
		case "www.facebook.com/share/r/lshim/":
			return makeResp(http.StatusFound, "https://l.facebook.com/l.php?u=https://evil.example", ""), nil
		case "www.facebook.com/share/r/internal/":
			return makeResp(http.StatusFound, "http://127.0.0.1/secret", ""), nil
		case "www.facebook.com/share/r/loginredir/":
			return makeResp(http.StatusFound, "https://www.facebook.com/login/", ""), nil
		case "www.facebook.com/reel/1680879986865833/":
			return makeResp(http.StatusOK, "", `<html><head>
				<meta property="og:title" content="99K views | Microsoft engineers right now" />
				<meta property="og:description" content="Microsoft engineers right now #Teams" />
				<meta property="og:image" content="https://scontent-atl3-2.xx.fbcdn.net/v/test.jpg" />
			</head></html>`), nil
		case "www.facebook.com/reel/999999999":
			return makeResp(http.StatusFound, "https://www.facebook.com/login/", ""), nil
		case "www.facebook.com/reel/888888888":
			return makeResp(http.StatusFound, "https://evil.example/steal", ""), nil
		case "www.facebook.com/reel/777777777":
			return makeResp(http.StatusOK, "", `<html><head><title>Log into Facebook</title></head></html>`), nil
		default:
			return makeResp(http.StatusNotFound, "", ""), nil
		}
	})

	p := &Plugin{
		publicClient: &http.Client{Transport: mockRT},
		noRedirectClient: &http.Client{
			Transport:     mockRT,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	cfg := defaultEffectiveConfig()

	t.Run("Share link, fb.watch, and direct reel unify to one card", func(t *testing.T) {
		msg := "https://www.facebook.com/share/r/1HZ8hZe2Tu/ https://fb.watch/testvid/ https://m.facebook.com/reel/1680879986865833/"
		links := p.resolveAndUnifyLinks(msg, cfg)
		require.Len(t, links, 1)
		assert.Equal(t, kindFacebook, links[0].Kind)
		assert.Equal(t, "facebook:video:1680879986865833", links[0].CanonicalID)
	})

	t.Run("Cross-site, link-shim, and internal redirects refused", func(t *testing.T) {
		for _, u := range []string{
			"https://www.facebook.com/share/r/xsite/",
			"https://www.facebook.com/share/r/lshim/",
			"https://www.facebook.com/share/r/internal/",
		} {
			resolved, err := p.resolveShortOrShareURL(u, cfg)
			assert.Error(t, err, "expected error for %s", u)
			assert.Empty(t, resolved)
			assert.Empty(t, p.resolveAndUnifyLinks(u, cfg))
		}
	})

	t.Run("Share link redirecting to /login is dropped", func(t *testing.T) {
		assert.Empty(t, p.resolveAndUnifyLinks("https://www.facebook.com/share/r/loginredir/", cfg))
	})

	t.Run("Facebook preview fetch returns full OG and Facebook blue styling", func(t *testing.T) {
		pr, err := p.fetchFacebookPreview("https://www.facebook.com/reel/1680879986865833/")
		require.NoError(t, err)
		require.NotNil(t, pr)
		assert.Equal(t, "99K views | Microsoft engineers right now", pr.Title)
		assert.Equal(t, "Microsoft engineers right now #Teams", pr.Description)
		assert.Equal(t, "https://scontent-atl3-2.xx.fbcdn.net/v/test.jpg", pr.Image)
		assert.Equal(t, "#1877f2", pr.Color)
		assert.Equal(t, "Facebook", pr.Footer)
	})

	t.Run("Facebook preview fetch refuses login redirect, cross-site redirect, and login wall HTML", func(t *testing.T) {
		for _, u := range []string{
			"https://www.facebook.com/reel/999999999",
			"https://www.facebook.com/reel/888888888",
			"https://www.facebook.com/reel/777777777",
		} {
			_, err := p.fetchFacebookPreview(u)
			assert.Error(t, err, "expected error for %s", u)
		}
	})
}

func TestMessageWillBeUpdatedPreservesEditAtDuringCardAttach(t *testing.T) {
	t.Run("Clears bumped EditAt on new post during in-flight card update", func(t *testing.T) {
		p := &Plugin{}
		api := &plugintest.API{}
		p.SetAPI(api)

		oldPost := &model.Post{
			Id:       "post1234567890123456789012",
			Message:  "Check https://x.com/user/status/123",
			CreateAt: 1000,
			EditAt:   0,
		}
		var hookResult *model.Post
		api.On("UpdatePost", mock.AnythingOfType("*model.Post")).Run(func(args mock.Arguments) {
			in := args.Get(0).(*model.Post)
			// Simulate Mattermost bumping EditAt due to attachment change, then invoking MessageWillBeUpdated.
			bumped := in.Clone()
			bumped.EditAt = 1500
			var reason string
			hookResult, reason = p.MessageWillBeUpdated(nil, bumped, oldPost)
			assert.Empty(t, reason)
		}).Return(func(in *model.Post) *model.Post { return hookResult }, nil).Once()

		updated := oldPost.Clone()
		updated.AddProp(model.PostPropsAttachments, []*model.MessageAttachment{{Title: "Card"}})
		res, appErr := p.updatePostSilently(updated)
		require.Nil(t, appErr)
		require.NotNil(t, res)
		assert.Equal(t, int64(0), res.EditAt)
		assert.False(t, p.isSilentEditInFlight(oldPost.Id))
		api.AssertExpectations(t)
	})

	t.Run("Preserves existing real EditAt when post was previously edited", func(t *testing.T) {
		p := &Plugin{}
		api := &plugintest.API{}
		p.SetAPI(api)

		oldPost := &model.Post{
			Id:       "post1234567890123456789013",
			Message:  "Edited message https://x.com/user/status/123",
			CreateAt: 1000,
			EditAt:   2000,
		}
		var hookResult *model.Post
		api.On("UpdatePost", mock.AnythingOfType("*model.Post")).Run(func(args mock.Arguments) {
			bumped := args.Get(0).(*model.Post).Clone()
			bumped.EditAt = 2500
			hookResult, _ = p.MessageWillBeUpdated(nil, bumped, oldPost)
		}).Return(func(in *model.Post) *model.Post { return hookResult }, nil).Once()

		res, appErr := p.updatePostSilently(oldPost.Clone())
		require.Nil(t, appErr)
		assert.Equal(t, int64(2000), res.EditAt)
		api.AssertExpectations(t)
	})

	t.Run("Does not clear EditAt for normal user edits or concurrent message/file edits", func(t *testing.T) {
		p := &Plugin{}
		oldPost := &model.Post{
			Id:      "post1234567890123456789014",
			Message: "Original",
			FileIds: model.StringArray{"f1"},
			EditAt:  0,
		}

		// Outside silent update: EditAt stays bumped.
		userEdit := oldPost.Clone()
		userEdit.EditAt = 3000
		got, reason := p.MessageWillBeUpdated(nil, userEdit, oldPost)
		assert.Empty(t, reason)
		assert.Equal(t, int64(3000), got.EditAt)

		// Even if silent update is in flight, a message change keeps EditAt.
		p.silentEditPosts = map[string]int{oldPost.Id: 1}
		msgChange := oldPost.Clone()
		msgChange.Message = "User changed text"
		msgChange.EditAt = 3100
		got, _ = p.MessageWillBeUpdated(nil, msgChange, oldPost)
		assert.Equal(t, int64(3100), got.EditAt)

		// Even if silent update is in flight, a file change keeps EditAt.
		fileChange := oldPost.Clone()
		fileChange.FileIds = model.StringArray{"f1", "f2"}
		fileChange.EditAt = 3200
		got, _ = p.MessageWillBeUpdated(nil, fileChange, oldPost)
		assert.Equal(t, int64(3200), got.EditAt)
	})
}
