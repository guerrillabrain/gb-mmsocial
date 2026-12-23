# GB.mmsocial

GB.mmsocial is a Mattermost plugin that adds full-content link previews for X (posts and profiles), Reddit (full images), Instagram, Facebook, Babylon Bee, Not the Bee, optional YouTube, and a smart fallback for other public websites. It can also convert newly uploaded iPhone HEIC/HEIF photos to full-resolution JPEG.

Preview cards get a "Header Ribbon" frame drawn by the plugin's webapp bundle. The plugin avoids marking posts as edited when it only attaches or removes its own preview card.

## Requirements

- Mattermost Server 7.8.0 or later
- Go 1.27 or later to build the server component (the build is pure Go, `CGO_ENABLED=0`)

## Build

```sh
cd server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/plugin-linux-amd64 .
cd ..
mkdir -p bundle/io.gb.mmsocial/server/dist bundle/io.gb.mmsocial/webapp/dist
cp plugin.json bundle/io.gb.mmsocial/
cp server/dist/plugin-linux-amd64 bundle/io.gb.mmsocial/server/dist/
cp webapp/dist/main.js bundle/io.gb.mmsocial/webapp/dist/
tar -czf io.gb.mmsocial-$(python3 -c "import json;print(json.load(open('plugin.json'))['version'])").tar.gz -C bundle io.gb.mmsocial
```

The webapp bundle in `webapp/dist/main.js` is plain JavaScript and needs no build step. Keep it identical to `webapp/src/index.js`.

Run the tests with `cd server && go test ./...`. Tests that reach the network are skipped unless `GB_LIVE_TESTS=1` is set.

## Install

Upload the bundle in System Console > Plugins, or place it in the plugin file store and restart Mattermost.

## Settings

- **Excluded Channels**: channel IDs or channel names where previews are disabled.
- **Blocked Domains**: domains whose links are never previewed.
- **Enable Fallback Website Previews**: add OpenGraph fallback cards for other public websites only when Mattermost's built-in preview fails. Internal hosts are never fetched.
- **Allow noembed.com Last-Resort Fallback**: query noembed.com when a public page has no OpenGraph tags.
- **Enable YouTube Preview Cards**: off by default, because Mattermost embeds YouTube itself.
- **Convert HEIC Images to JPEG**: convert new .heic/.heif uploads to JPEG (quality 100, EXIF/GPS removed, orientation applied). Existing posts are never modified.

## Slash command

`/gb-mmsocial [off|on|status]` turns previews off or on for the current channel, or shows their status.

## Layout

- `plugin.json`: plugin manifest and settings schema
- `server/`: Go server plugin
- `webapp/src/index.js`: webapp source that draws the Header Ribbon
- `webapp/dist/main.js`: webapp bundle packaged with the plugin
