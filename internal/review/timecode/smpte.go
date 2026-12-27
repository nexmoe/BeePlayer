// Package timecode converts between SMPTE labels and elapsed frames.
// Labels repeat every 24 hours. Elapsed frame counts and seconds do not.
package timecode

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// Rate stores the actual frame rate separately from the label convention.
type Rate struct {
	Num, Den  int
	DropFrame bool
}

var rates = [...]Rate{
	{24000, 1001, false}, {24, 1, false}, {25, 1, false}, {30000, 1001, false},
	{30, 1, false}, {50, 1, false}, {60000, 1001, false}, {60, 1, false},
}

// RateFromFPS accepts exact quotients and common three-decimal probe values.
func RateFromFPS(fps float64, drop bool) (Rate, error) {
	for _, r := range rates {
		if math.Abs(fps-float64(r.Num)/float64(r.Den)) <= 0.0005 {
			r.DropFrame = drop
			return r, r.Validate()
		}
	}
	return Rate{}, fmt.Errorf("unsupported frame rate %g", fps)
}

func (r Rate) Validate() error {
	for _, v := range rates {
		if r.Num == v.Num && r.Den == v.Den && (!r.DropFrame || r.Num == 30000 || r.Num == 60000) {
			return nil
		}
	}
	return fmt.Errorf("unsupported rate %d/%d (drop-frame %t)", r.Num, r.Den, r.DropFrame)
}

func (r Rate) nominal() int { return (r.Num + r.Den/2) / r.Den }

// FrameTime returns exact rational seconds for interchange, including
// for frame counts too large for a player clock's float64.
func (r Rate) FrameTime(frame int64) (*big.Rat, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return new(big.Rat).Mul(big.NewRat(frame, 1), big.NewRat(int64(r.Den), int64(r.Num))), nil
}

// FrameAt rounds rational seconds to the nearest frame, ties away from zero.
// It never mutates the caller's timestamp.
func (r Rate) FrameAt(seconds *big.Rat) (int64, error) {
	if err := r.Validate(); err != nil {
		return 0, err
	}
	if seconds == nil {
		return 0, fmt.Errorf("missing timestamp")
	}
	frames := new(big.Rat).Mul(seconds, big.NewRat(int64(r.Num), int64(r.Den)))
	frames.Add(frames, big.NewRat(int64(frames.Sign()), 2))
	n := new(big.Int).Quo(frames.Num(), frames.Denom())
	if !n.IsInt64() {
		return 0, fmt.Errorf("frame number overflow")
	}
	return n.Int64(), nil
}

// SecondsToFrames rounds to the nearest frame, with ties away from zero.
func (r Rate) SecondsToFrames(seconds float64) (int64, error) {
	if err := r.Validate(); err != nil {
		return 0, err
	}
	n := math.Round(seconds * float64(r.Num) / float64(r.Den))
	if math.IsNaN(n) || n >= 1<<63 || n < -1<<63 {
		return 0, fmt.Errorf("invalid time %g", seconds)
	}
	return int64(n), nil
}

// FramesToSeconds converts a frame index to a floating-point playback position.
func (r Rate) FramesToSeconds(frames int64) (float64, error) {
	if err := r.Validate(); err != nil {
		return 0, err
	}
	return float64(frames) * float64(r.Den) / float64(r.Num), nil
}

type Timecode struct {
	Hours, Minutes, Seconds, Frames int
	Rate                            Rate
}

func (tc Timecode) String() string {
	sep := ":"
	if tc.Rate.DropFrame {
		sep = ";"
	}
	return fmt.Sprintf("%02d:%02d:%02d%s%02d", tc.Hours, tc.Minutes, tc.Seconds, sep, tc.Frames)
}

// FrameNumber returns a zero-based position since midnight.
func (tc Timecode) FrameNumber() (int64, error) {
	if err := tc.Rate.Validate(); err != nil {
		return 0, err
	}
	fps := tc.Rate.nominal()
	if tc.Hours < 0 || tc.Hours >= 24 || tc.Minutes < 0 || tc.Minutes >= 60 || tc.Seconds < 0 || tc.Seconds >= 60 || tc.Frames < 0 || tc.Frames >= fps {
		return 0, fmt.Errorf("invalid timecode %s", tc)
	}
	minutes := tc.Hours*60 + tc.Minutes
	n := (minutes*60+tc.Seconds)*fps + tc.Frames
	if tc.Rate.DropFrame {
		drop := fps / 15
		if minutes%10 != 0 && tc.Seconds == 0 && tc.Frames < drop {
			return 0, fmt.Errorf("skipped drop-frame label %s", tc)
		}
		n -= drop * (minutes - minutes/10)
	}
	return int64(n), nil
}

// FromFrames wraps signed frame counts onto the 24-hour clock.
func FromFrames(frame int64, r Rate) (Timecode, error) {
	if err := r.Validate(); err != nil {
		return Timecode{}, err
	}
	fps := r.nominal()
	drop := 0
	if r.DropFrame {
		drop = fps / 15
	}
	block := fps*600 - 9*drop
	day := int64(144 * block)
	n := int((frame%day + day) % day)
	// A ten-minute block starts with one full minute. Each following
	// minute is shorter by the number of skipped labels (2 or 4).
	within := n % block
	skipped := n / block * 9 * drop
	if within >= fps*60 {
		skipped += drop * (1 + (within-fps*60)/(fps*60-drop))
	}
	n += skipped
	return Timecode{n / (3600 * fps), n / (60 * fps) % 60, n / fps % 60, n % fps, r}, nil
}

// Parse reads a full label. An explicit separator selects DF (;) or NDF (:).
func Parse(s string, r Rate) (Timecode, error) {
	s = strings.TrimSpace(s)
	if len(s) != 11 || s[2] != ':' || s[5] != ':' || (s[8] != ':' && s[8] != ';') {
		return Timecode{}, fmt.Errorf("invalid SMPTE label %q", s)
	}
	r.DropFrame = s[8] == ';'
	return parseDigits(s[:2]+s[3:5]+s[6:8]+s[9:], r)
}

func parseDigits(s string, r Rate) (Timecode, error) {
	var value int
	for _, c := range s {
		if c < '0' || c > '9' {
			return Timecode{}, fmt.Errorf("invalid timecode digits %q", s)
		}
		value = value*10 + int(c-'0')
	}
	tc := Timecode{value / 1000000, value / 10000 % 100, value / 100 % 100, value % 100, r}
	if _, err := tc.FrameNumber(); err != nil {
		return Timecode{}, err
	}
	return tc, nil
}

type Jump struct {
	Timecode Timecode
	Relative bool
	Offset   int64
}

// ParseJump right-aligns one to eight digits as HHMMSSFF. A leading sign
// denotes a relative frame count, even for +0 and -0.
func ParseJump(input string, r Rate) (Jump, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return Jump{}, fmt.Errorf("empty timecode")
	}
	if s[0] == '+' || s[0] == '-' {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return Jump{}, err
		}
		return Jump{Relative: true, Offset: n}, nil
	}
	if len(s) <= 8 {
		tc, err := parseDigits(s, r)
		return Jump{Timecode: tc}, err
	}
	tc, err := Parse(s, r)
	return Jump{Timecode: tc}, err
}
