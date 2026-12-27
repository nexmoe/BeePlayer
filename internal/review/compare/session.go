// Package compare builds frame-aligned review sessions for gpu-next.
package compare

import (
	"fmt"

	"github.com/nexmoe/BeePlayer/internal/review/timecode"
)

type Mode string

const (
	ModeWipe       Mode = "wipe"
	ModeSideBySide Mode = "side-by-side"
	ModeDifference Mode = "difference"
	ModeToggle     Mode = "toggle"
)

// Orientation describes the divider, so Vertical places A on the left.
type Orientation string

const (
	Horizontal Orientation = "horizontal"
	Vertical   Orientation = "vertical"
)

type Alignment string

const (
	AlignTimecode   Alignment = "timecode"
	AlignFirstFrame Alignment = "first-frame"
)

type Session struct {
	Mode        Mode
	Orientation Orientation
	SplitPos    float64
	DiffGain    int
	ShowB       bool
	Alignment   Alignment
	// B is sampled at A's frame index plus FrameOffset, after conversion
	// to A's frame rate. Positive offsets advance B.
	FrameOffset        int64
	LUTPathA, LUTPathB string
}

func NewSession() Session {
	return Session{Mode: ModeWipe, Orientation: Vertical, SplitPos: .5, DiffGain: 1, Alignment: AlignFirstFrame}
}

// AutoAlign returns the signed difference between same-day start labels in
// A's time base. Only the final difference is rounded (ties away from zero).
// All products fit int64 for supported rates and 24-hour SMPTE labels.
func AutoAlign(tcA, tcB timecode.Timecode) (int64, error) {
	a, err := tcA.FrameNumber()
	if err != nil {
		return 0, fmt.Errorf("source A: %w", err)
	}
	b, err := tcB.FrameNumber()
	if err != nil {
		return 0, fmt.Errorf("source B: %w", err)
	}
	den := int64(tcA.Rate.Den) * int64(tcB.Rate.Num)
	delta := a*den - b*int64(tcA.Rate.Num)*int64(tcB.Rate.Den)
	if delta < 0 {
		return (delta - den/2) / den, nil
	}
	return (delta + den/2) / den, nil
}

// AutoAlign resets to first-frame alignment if either label is unavailable.
// Pass a zero Timecode for a source without a tag.
func (s *Session) AutoAlign(tcA, tcB timecode.Timecode) error {
	offset, err := AutoAlign(tcA, tcB)
	s.FrameOffset = offset
	s.Alignment = AlignTimecode
	if err != nil {
		s.Alignment = AlignFirstFrame
	}
	return err
}

// AlignSources uses first-frame alignment when either clip lacks a tag.
// An explicit midnight timecode is still a valid source position.
func (s *Session) AlignSources(a, b timecode.Source) error {
	if !a.HasTimecode || !b.HasTimecode {
		s.Alignment, s.FrameOffset = AlignFirstFrame, 0
		return nil
	}
	return s.AutoAlign(a.Timecode, b.Timecode)
}
