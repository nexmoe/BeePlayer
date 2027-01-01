package player

import (
	"context"
	"strings"
)

// A scriptless libmpv can still ask the active resolver for an HTTP stream.
// Direct media opens get the first attempt. Never forward library credentials,
// local filenames or a stream that another hook has already redirected.
func (c *Core) bindStreamResolver() {
	if c.manager == nil || c.manager.Deps.Resolver == nil {
		return
	}
	if _, err := c.MPV.GetString("option-info/ytdl/type"); err == nil {
		return
	}
	resolver := c.manager.Deps.Resolver
	c.MPV.AddHook("stream-resolver", "on_unload", 0, func(done func()) {
		c.resolvedMetadata.Store(nil)
		done()
	})
	c.MPV.AddHook("stream-resolver", "on_load_fail", 50, func(done func()) {
		if !resolver.Options().Enabled || c.hasTrackedPlaylist() {
			done()
			return
		}
		c.pendingMediaMu.Lock()
		tracked := c.pendingMedia != nil
		c.pendingMediaMu.Unlock()
		raw, _ := c.MPV.GetString("path")
		stream, _ := c.MPV.GetString("stream-open-filename")
		if tracked || (stream != "" && stream != raw) || (!strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://")) {
			done()
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-c.playbackHooksDone:
				cancel()
			case <-ctx.Done():
			}
		}()
		defer done()
		defer cancel()
		media, err := resolver.Resolve(ctx, raw)
		if err != nil || ctx.Err() != nil || media.URL == "" || media.URL == raw || !resolver.Options().Enabled {
			return
		}
		for key, value := range map[string]string{"user-agent": media.UserAgent, "referrer": media.Referrer, "force-media-title": media.Title} {
			if value != "" {
				_ = c.MPV.SetString("file-local-options/"+key, value)
			}
		}
		if c.MPV.SetString("stream-open-filename", media.URL) == nil {
			c.resolvedMetadata.Store(&mediaMetadata{
				Title: media.Title, Artist: media.Artist, ThumbnailURL: normalizeArtworkURL(media.Thumbnail),
			})
		}
	})
}
