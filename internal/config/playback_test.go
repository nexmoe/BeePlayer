package config

import "testing"

func TestPlaybackPreferenceDefaults(t *testing.T) {
	cfg, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[Key]bool{
		KeyResizeWindowOnceOnVideo: false, KeyCenterWindowOnStart: false,
		KeySpeedAudioPitchCorrection: true, KeyVideoShuffle: false, KeyAudioShuffle: false,
		KeyAudioAutoLoadExternal: false, KeyAutoRotateVideo: true, KeyUseMediaTitle: true,
		KeyShowTimeMilliseconds: false, KeyResumeAudioPosition: false, KeyPreventScreenSaver: true,
		KeyHideCursorDuringPlayback: true, KeyTrashFileOnFinish: false,
		KeyThumbnailShowChapterTitle: true, KeyThumbnailShowTimestamp: true, KeySliderShowHoverTime: true,
		KeyPauseWhileSeeking: false, KeySeekUseKeyframes: true, KeyArrowHoldSpeedEnabled: true,
	} {
		var got bool
		if err := cfg.JSON(key, &got); err != nil || got != want {
			t.Errorf("%s = %t, %v, want %t", key, got, err, want)
		}
	}
	for key, want := range map[Key]float64{
		KeySpeedStep: .1, KeyArrowHoldSpeedForward: 2, KeyArrowHoldSpeedBackward: .5,
		KeySeekStepNormal: 5, KeySeekStepMedium: 30, KeySeekStepLarge: 60, KeySeekStepExtraLarge: 300,
	} {
		if got := cfg.Float(key); got != want {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	for key, want := range map[Key]string{
		KeyOnPlaybackError: "show-error", KeyVideoRepeatMode: "none", KeyAudioRepeatMode: "none",
	} {
		if got := cfg.String(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	for input, want := range map[float64]float64{-1: .01, .25: .25, 8: 2} {
		if err := cfg.Set(KeySpeedStep, input); err != nil {
			t.Fatal(err)
		}
		if got := SpeedStep(cfg); got != want {
			t.Errorf("speed step for %v = %v, want %v", input, got, want)
		}
	}
	for input, want := range map[float64]float64{-1: 2, 0: 2, 0.5: 1, 3: 3, 99: 16} {
		if err := cfg.Set(KeyArrowHoldSpeedForward, input); err != nil {
			t.Fatal(err)
		}
		if got := ArrowHoldSpeedForward(cfg); got != want {
			t.Errorf("arrow hold forward speed for %v = %v, want %v", input, got, want)
		}
	}
	for input, want := range map[float64]float64{-1: 0.5, 0: 0.5, 0.02: 0.1, 0.25: 0.25, 4: 1} {
		if err := cfg.Set(KeyArrowHoldSpeedBackward, input); err != nil {
			t.Fatal(err)
		}
		if got := ArrowHoldSpeedBackward(cfg); got != want {
			t.Errorf("arrow hold backward speed for %v = %v, want %v", input, got, want)
		}
	}
}
