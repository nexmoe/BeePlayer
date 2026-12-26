package player

import (
	"errors"

	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
)

type TrackedSubtitle struct {
	URL, Title, Language string
	Default              bool
}

// TrackedMedia associates a transient playback URL with an application-owned
// progress sink. Callbacks run on the player event path and must return promptly.
type TrackedMedia struct {
	URL         string
	Loopback    bool
	OfflineCopy bool
	Resume      float64
	Subtitles   []TrackedSubtitle
	Segments    []model.MediaSegment
	// LoadSegments runs once in the background after the file has loaded.
	LoadSegments func() []model.MediaSegment
	Progress     func(TrackedProgress)
	Release      func()
}

type TrackedProgress struct {
	Position, Duration     float64
	Paused, Watched, Final bool
}

func (m *TrackedMedia) Close() {
	if m.Release != nil {
		m.Release()
	}
}

// OpenTrackedMedia transfers ownership of the media only on success.
func (c *Core) OpenTrackedMedia(media TrackedMedia) error {
	if err := c.Start(); err != nil {
		return err
	}
	if c.openURLs([]string{media.URL}, &media) != 1 {
		return errors.New("could not open library media")
	}
	return nil
}

func (c *Core) attachTrackedMedia(media *TrackedMedia) {
	if media.Resume > 0 {
		if err := c.SeekAbsolute(media.Resume, true); err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "resume library media: %v", err)
		}
	}
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()
	for n, sub := range media.Subtitles {
		flags := "auto"
		if sub.Default || n == 0 {
			flags = "select"
		}
		if err := c.loadExternalSubtitle(sub.URL, flags, sub.Title, sub.Language); err != nil {
			logger.Default().Logf(logger.General, logger.LevelWarning, "attach library subtitle: %v", err)
		}
	}
}
