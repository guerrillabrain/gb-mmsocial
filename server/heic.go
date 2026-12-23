package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/gen2brain/heic"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	maxHEICInputBytes = 25 << 20 // 25 MB safety cap
	heicDecodeTimeout = 15 * time.Second
	heicJPEGQuality   = 100
)

func isHEICFileInfo(fi *model.FileInfo) bool {
	if fi == nil {
		return false
	}
	ext := strings.ToLower(strings.TrimPrefix(fi.Extension, "."))
	if ext == "heic" || ext == "heif" {
		return true
	}
	mime := strings.ToLower(strings.TrimSpace(fi.MimeType))
	if mime == "image/heic" || mime == "image/heif" || mime == "image/heic-sequence" || mime == "image/heif-sequence" {
		return true
	}
	nameExt := strings.ToLower(filepath.Ext(fi.Name))
	return nameExt == ".heic" || nameExt == ".heif"
}

// isJPEGBytes detects JPEG files by magic bytes (SOI marker FF D8 FF), used when iOS saves a JPEG with a .heic name.
func isJPEGBytes(data []byte) bool {
	return len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF
}

func jpegFilenameFor(orig string) string {
	ext := filepath.Ext(orig)
	if ext != "" {
		return strings.TrimSuffix(orig, ext) + ".jpg"
	}
	if orig == "" {
		return "image.jpg"
	}
	return orig + ".jpg"
}

// ConvertHEICBytesToJPEG decodes HEIC/HEIF bytes using pure-Go WASM libheif (applying EXIF orientation
// to pixels) and encodes a fresh JPEG at quality 100 with no EXIF/GPS metadata carried over.
func ConvertHEICBytesToJPEG(ctx context.Context, data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty HEIC input")
	}
	if len(data) > maxHEICInputBytes {
		return nil, fmt.Errorf("file exceeds %d MB limit", maxHEICInputBytes>>20)
	}
	type result struct {
		out []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- result{err: fmt.Errorf("HEIC decode panic: %v", r)}
			}
		}()
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			ch <- result{err: fmt.Errorf("HEIC decode failed: %w", err)}
			return
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: heicJPEGQuality}); err != nil {
			ch <- result{err: fmt.Errorf("JPEG encode failed: %w", err)}
			return
		}
		ch <- result{out: buf.Bytes()}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		return res.out, res.err
	}
}

func (p *Plugin) isGrokBotAnnounce(channelID string) bool {
	if strings.EqualFold(channelID, grokBotAnnounceChannelID) {
		return true
	}
	if p.API == nil {
		return false
	}
	ch, err := p.API.GetChannel(channelID)
	if err != nil || ch == nil {
		return false
	}
	return strings.EqualFold(ch.Name, grokBotAnnounceName)
}

func (p *Plugin) convertPostHEICFiles(post *model.Post) *model.Post {
	if post == nil || len(post.FileIds) == 0 || p.API == nil {
		return post
	}
	cfg := p.getConfig()
	if !cfg.ConvertHEICToJPEG {
		return post
	}

	type candidate struct {
		idx int
		fid string
		fi  *model.FileInfo
	}
	var candidates []candidate
	for i, fid := range post.FileIds {
		fi, appErr := p.API.GetFileInfo(fid)
		if appErr != nil || !isHEICFileInfo(fi) {
			continue
		}
		// Only convert the poster's own uploads.
		if post.UserId != "" && fi.CreatorId != "" && fi.CreatorId != post.UserId {
			continue
		}
		candidates = append(candidates, candidate{idx: i, fid: fid, fi: fi})
	}
	if len(candidates) == 0 {
		return post
	}

	// Send private ephemeral status message to the poster (never in Grok Bot Announce).
	var ephPost *model.Post
	if post.UserId != "" && !p.isGrokBotAnnounce(post.ChannelId) {
		ephPost = p.API.SendEphemeralPost(post.UserId, &model.Post{
			ChannelId: post.ChannelId,
			RootId:    post.RootId,
			Message:   "Converting HEIC image..., please wait",
		})
	}

	changed := false
	newFileIDs := make([]string, len(post.FileIds))
	copy(newFileIDs, post.FileIds)
	var statusLines []string
	var convertedIDs []string

	for _, c := range candidates {
		newName := jpegFilenameFor(c.fi.Name)
		if c.fi.Size > maxHEICInputBytes {
			msg := fmt.Sprintf("Skipped %s: file exceeds %d MB limit (original HEIC left attached).", c.fi.Name, maxHEICInputBytes>>20)
			statusLines = append(statusLines, msg)
			p.API.LogWarn("Skipping HEIC conversion: file exceeds size limit", "file_id", c.fid, "size", c.fi.Size)
			continue
		}
		raw, appErr := p.API.GetFile(c.fid)
		if appErr != nil || len(raw) == 0 {
			statusLines = append(statusLines, fmt.Sprintf("Failed to read %s (original HEIC left attached).", c.fi.Name))
			p.API.LogWarn("Skipping HEIC conversion: could not read file", "file_id", c.fid)
			continue
		}

		// iOS sometimes saves JPEGs under a .heic name; detect by content and rename without re-encoding.
		if isJPEGBytes(raw) {
			uploaded, appErr := p.API.UploadFile(raw, post.ChannelId, newName)
			if appErr != nil || uploaded == nil {
				statusLines = append(statusLines, fmt.Sprintf("Failed to rename %s to %s (original file left attached).", c.fi.Name, newName))
				continue
			}
			newFileIDs[c.idx] = uploaded.Id
			convertedIDs = append(convertedIDs, uploaded.Id)
			changed = true
			statusLines = append(statusLines, fmt.Sprintf("Renamed %s → %s (already JPEG, no re-encoding).", c.fi.Name, newName))
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), heicDecodeTimeout)
		jpgBytes, err := ConvertHEICBytesToJPEG(ctx, raw)
		cancel()
		if err != nil {
			statusLines = append(statusLines, fmt.Sprintf("Could not convert %s: %s (original HEIC left attached).", c.fi.Name, err.Error()))
			p.API.LogWarn("HEIC conversion failed; keeping original file", "file_id", c.fid, "error", err.Error())
			continue
		}
		uploaded, appErr := p.API.UploadFile(jpgBytes, post.ChannelId, newName)
		if appErr != nil || uploaded == nil {
			statusLines = append(statusLines, fmt.Sprintf("Failed to upload converted %s (original HEIC left attached).", newName))
			p.API.LogWarn("HEIC JPEG upload failed; keeping original file", "file_id", c.fid)
			continue
		}
		newFileIDs[c.idx] = uploaded.Id
		convertedIDs = append(convertedIDs, uploaded.Id)
		changed = true
		statusLines = append(statusLines, fmt.Sprintf("Converted %s → %s (JPEG quality %d, EXIF/GPS stripped).", c.fi.Name, newName, heicJPEGQuality))
	}

	if ephPost != nil && len(statusLines) > 0 {
		updatedEph := ephPost.Clone()
		updatedEph.Message = strings.Join(statusLines, "\n")
		p.API.UpdateEphemeralPost(post.UserId, updatedEph)
	}

	if !changed {
		return post
	}

	// Mark converted file IDs so MessageHasBeenPosted can re-save the post unchanged ~2s later
	// so the poster's client swaps its local .heic for the converted .jpg without marking the post edited.
	p.mu.Lock()
	if p.heicRefreshFiles == nil {
		p.heicRefreshFiles = map[string]time.Time{}
	}
	now := time.Now()
	for _, id := range convertedIDs {
		p.heicRefreshFiles[id] = now
	}
	p.mu.Unlock()

	out := post.Clone()
	out.FileIds = newFileIDs
	return out
}
