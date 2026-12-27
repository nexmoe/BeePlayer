package timecode

import (
	"math"
	"math/big"
	"testing"
)

func TestTimecode(t *testing.T) {
	t.Run("user steps across dropped labels and midnight in either direction", func(t *testing.T) {
		// Given known frame counts at minute, tenth-minute and hour boundaries.
		for _, tt := range []struct {
			fps   float64
			frame int64
			label string
		}{
			{29.97, 1799, "00:00:59;29"}, {29.97, 1800, "00:01:00;02"}, {29.97, 3598, "00:02:00;02"},
			{29.97, 17981, "00:09:59;29"}, {29.97, 17982, "00:10:00;00"}, {29.97, 19782, "00:11:00;02"},
			{29.97, 107892, "01:00:00;00"}, {29.97, 2589407, "23:59:59;29"},
			{59.94, 3599, "00:00:59;59"}, {59.94, 3600, "00:01:00;04"}, {59.94, 7196, "00:02:00;04"},
			{59.94, 35963, "00:09:59;59"}, {59.94, 35964, "00:10:00;00"}, {59.94, 215784, "01:00:00;00"},
			{59.94, 5178815, "23:59:59;59"},
		} {
			// When seeking by frame or by the written label.
			r, err := RateFromFPS(tt.fps, true)
			if err != nil {
				t.Fatal(err)
			}
			tc, err := FromFrames(tt.frame, r)
			// Then both directions select the exact same picture.
			if err != nil || tc.String() != tt.label {
				t.Errorf("%v frame %d: %s, %v, want %s", tt.fps, tt.frame, tc, err, tt.label)
			}
			parsed, err := Parse(tt.label, r)
			f, e := parsed.FrameNumber()
			if err != nil || e != nil || f != tt.frame {
				t.Errorf("%s: frame %d, %v %v", tt.label, f, err, e)
			}
		}
	})
	t.Run("user can step through every legal drop-frame label in a day", func(t *testing.T) {
		// Given a clock counting legal labels in display order, independently
		// of the conversion's ten-minute block arithmetic.
		for _, r := range []Rate{{30000, 1001, true}, {60000, 1001, true}} {
			fps := r.Num / 1000
			var frame int64
			for minute := range 24 * 60 {
				for second := range 60 {
					first := 0
					if minute%10 != 0 && second == 0 {
						first = fps / 15
					}
					for f := first; f < fps; f++ {
						// When stepping by one actual frame, then the next legal label
						// is selected and provides an exact inverse.
						want := Timecode{minute / 60, minute % 60, second, f, r}
						tc, err := FromFrames(frame, r)
						if err != nil || tc != want {
							t.Fatalf("%d: got %v, want %v (%v)", frame, tc, want, err)
						}
						if got, e := tc.FrameNumber(); e != nil || got != frame {
							t.Fatalf("%v: got %d, want %d (%v)", tc, got, frame, e)
						}
						frame++
					}
				}
			}
		}
	})
	t.Run("user seeks at the actual rational frame rate throughout a full day", func(t *testing.T) {
		// Given the advertised broadcast rates, including both counting conventions.
		for _, v := range []struct {
			fps      float64
			num, den int
			df       bool
		}{
			{23.976, 24000, 1001, false},
			{24, 24, 1, false},
			{25, 25, 1, false},
			{29.97, 30000, 1001, false},
			{30000.0 / 1001, 30000, 1001, true},
			{30, 30, 1, false},
			{50, 50, 1, false},
			{59.94, 60000, 1001, false},
			{59.94, 60000, 1001, true},
			{60, 60, 1, false},
		} {
			r, err := RateFromFPS(v.fps, v.df)
			if err != nil || r != (Rate{v.num, v.den, v.df}) {
				t.Fatalf("%v: %v, %v", v, r, err)
			}
			// When jumping by seconds, stepping backward, or crossing the 24 hour boundary.
			sec, err := r.FramesToSeconds(int64(v.num))
			if err != nil || sec != float64(v.den) {
				t.Fatal(sec, err)
			}
			f, err := r.SecondsToFrames(-sec)
			if err != nil || f != -int64(v.num) {
				t.Fatal(f, err)
			}
			day := int64(math.Round(v.fps)) * 86400
			if v.df {
				day = 2589408 * int64(v.num/30000)
			}
			for _, n := range []int64{-1, day, day + 1, 100, 1800, 35964} {
				tc, err := FromFrames(n, r)
				back, e := tc.FrameNumber()
				// Then labels wrap at midnight and never introduce time drift.
				if err != nil || e != nil || back != (n+day)%day {
					t.Fatalf("%v %d: %v %d (%v %v)", r, n, tc, back, err, e)
				}
			}
		}
	})
	t.Run("user keeps exact fractional seconds through interchange and half-frame seeks", func(t *testing.T) {
		// Given a 23.976 clip and frame numbers beyond float64 precision.
		r := Rate{24000, 1001, false}
		for _, n := range []int64{0, -1, 24000, math.MaxInt64, math.MinInt64} {
			// When exporting and reading a rational time, then every frame survives.
			seconds, err := r.FrameTime(n)
			if err != nil {
				t.Fatal(err)
			}
			if n == -1 && seconds.RatString() != "-1001/24000" {
				t.Fatal(seconds)
			}
			before := seconds.RatString()
			got, err := r.FrameAt(seconds)
			if err != nil || got != n || seconds.RatString() != before {
				t.Fatal(n, got, err)
			}
		}
		for _, sign := range []int64{-1, 1} {
			got, err := r.FrameAt(big.NewRat(sign*1001, 48000))
			if err != nil || got != sign {
				t.Fatal(got, err)
			}
		}
		if _, err := r.FrameAt(big.NewRat(math.MaxInt64, 1)); err == nil {
			t.Fatal("frame number overflow")
		}
	})
	t.Run("user enters absolute timecodes and signed frame nudges", func(t *testing.T) {
		// Given a 29.97 timeline.
		r := Rate{30000, 1001, false}
		for in, want := range map[string]string{
			"01142512": "01:14:25:12", "142512": "00:14:25:12", "01:14:25;12": "01:14:25;12",
			" 12 ": "00:00:00:12", "01:14:25:12": "01:14:25:12",
		} {
			// When entering shorthand or a full label.
			j, e := ParseJump(in, r)
			// Then the units and separator survive.
			if e != nil || j.Relative || j.Timecode.String() != want {
				t.Errorf("%q: %+v %v", in, j, e)
			}
		}
		for in, n := range map[string]int64{"+10": 10, "-24": -24, "+0": 0} {
			j, e := ParseJump(in, r)
			if e != nil || !j.Relative || j.Offset != n {
				t.Fatal(in, j, e)
			}
		}
		r.DropFrame = true
		j, e := ParseJump("010002", r)
		if e != nil || j.Timecode.String() != "00:01:00;02" {
			t.Fatal(j, e)
		}
	})
	t.Run("user cannot jump to skipped or malformed labels", func(t *testing.T) {
		// Given invalid labels or rates, when parsed, then no valid position is returned.
		for _, s := range []string{
			"", "00:01:00;00", "00:09:00;01",
			"24:00:00:00", "00:60:00:00", "00:00:60:00",
			"00:00:00:30", "123456789", "01:0:0:01",
			"00;01:00:12", "++1", "+",
			"-1.5", "-9223372036854775809", "123x",
		} {
			if _, err := ParseJump(s, Rate{30000, 1001, false}); err == nil {
				t.Error(s)
			}
		}
		for _, s := range []string{"00:01:00;02", "00:01:00;03"} {
			if _, err := Parse(s, Rate{60000, 1001, true}); err == nil {
				t.Error(s)
			}
		}
		for _, fps := range []float64{0, 23.976, 24, 30, 60, 18, math.NaN()} {
			if _, err := RateFromFPS(fps, true); err == nil {
				t.Error(fps)
			}
		}
		if _, err := (Rate{}).FrameTime(1); err == nil {
			t.Fatal("missing frame rate")
		}
		if _, err := (Rate{}).FrameAt(big.NewRat(1, 1)); err == nil {
			t.Fatal("missing frame rate")
		}
		if _, err := (Rate{25, 1, false}).FrameAt(nil); err == nil {
			t.Fatal("missing time")
		}
		if _, err := (Rate{}).SecondsToFrames(1); err == nil {
			t.Fatal("missing frame rate")
		}
		if _, err := (Rate{}).FramesToSeconds(1); err == nil {
			t.Fatal("missing frame rate")
		}
		if _, err := FromFrames(1, Rate{}); err == nil {
			t.Fatal("accepted zero rate")
		}
		if _, err := Parse("00:10:00;00", Rate{30, 1, false}); err == nil {
			t.Fatal("accepted 30 DF")
		}
		for _, sec := range []float64{math.NaN(), math.Inf(1), 1e30} {
			if _, err := (Rate{25, 1, false}).SecondsToFrames(sec); err == nil {
				t.Error(sec)
			}
		}
	})
	t.Run("user opens camera clips with mixed stream and container metadata", func(t *testing.T) {
		// Given malformed container tags and a valid tmcd track.
		r := Rate{30000, 1001, false}
		src := Extract(r, "clip.mov", map[string]string{"TimeCode": "?", "com.apple.quicktime.reel": " CAM A "}, map[string]string{"TIMECODE": "01:02:03;04"})
		// When opening the clip, then a valid stream timecode and independent reel are used.
		if !src.HasTimecode || src.Timecode.String() != "01:02:03;04" || src.ReelName != "CAM A" {
			t.Fatal(src)
		}
		src = Extract(r, "clip.mxf", map[string]string{"material_package_timecode": "00:00:00:00", "source_timecode": "02:00:00:00", "source_package_name": "R02"})
		if !src.HasTimecode || src.Timecode.String() != "00:00:00:00" || src.ReelName != "R02" {
			t.Fatal(src)
		}
		src = Extract(r, "clip.mxf", map[string]string{"material_package_name": "clip"}, map[string]string{"reel_name": "CAM B", "mxf_source_package_timecode": "01:00:00:01"})
		if src.ReelName != "CAM B" || src.Timecode.String() != "01:00:00:01" {
			t.Fatal(src)
		}
		src = Extract(r, `D:\card\A004.MOV`, nil)
		if src.HasTimecode || src.ReelName != "A004" || src.Timecode.String() != "00:00:00:00" {
			t.Fatal(src)
		}
	})
}
