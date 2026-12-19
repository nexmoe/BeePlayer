package settings

import (
	"runtime"

	"github.com/nexmoe/BeePlayer/internal/config"
)

func (w *SettingsWindow) buildPageControl() *Page {
	cfg := w.deps.Config

	trackpadItems := []*Item{
		SelectRow(cfg, config.KeyPinchAction,
			"Pinch gesture",
			"Action performed when pinching with two fingers on a trackpad.",
			[]SelectOption{
				IntOpt(config.PinchActionWindowSize, config.PinchActionWindowSize.Label()),
				IntOpt(config.PinchActionFullscreen, config.PinchActionFullscreen.Label()),
				IntOpt(config.PinchActionNone, config.PinchActionNone.Label()),
			},
			"trackpad", "pinch", "gesture",
		),
	}
	if runtime.GOOS == "darwin" || (w.deps.Extras != nil && w.deps.Extras.SupportsForceTouch()) {
		trackpadItems = append(trackpadItems, SelectRow(cfg, config.KeyForceTouchAction,
			"Force Touch",
			"Action performed on a Force Touch deep click (macOS).",
			[]SelectOption{
				IntOpt(config.MouseClickActionNone, config.MouseClickActionNone.Label()),
				IntOpt(config.MouseClickActionFullscreen, config.MouseClickActionFullscreen.Label()),
				IntOpt(config.MouseClickActionPause, config.MouseClickActionPause.Label()),
				IntOpt(config.MouseClickActionHideOSC, config.MouseClickActionHideOSC.Label()),
			},
			"trackpad", "force touch", "macos",
		))
	}

	allMouseActions := []SelectOption{
		IntOpt(config.MouseClickActionNone, config.MouseClickActionNone.Label()),
		IntOpt(config.MouseClickActionFullscreen, config.MouseClickActionFullscreen.Label()),
		IntOpt(config.MouseClickActionPause, config.MouseClickActionPause.Label()),
		IntOpt(config.MouseClickActionHideOSC, config.MouseClickActionHideOSC.Label()),
		IntOpt(config.MouseClickActionTogglePIP, config.MouseClickActionTogglePIP.Label()),
		IntOpt(config.MouseClickActionAbLoop, config.MouseClickActionAbLoop.Label()),
		IntOpt(config.MouseClickActionResetSpeed, config.MouseClickActionResetSpeed.Label()),
	}
	scrollActions := []SelectOption{
		IntOpt(config.ScrollActionVolume, config.ScrollActionVolume.Label()),
		IntOpt(config.ScrollActionSeek, config.ScrollActionSeek.Label()),
		IntOpt(config.ScrollActionPlaybackSpeed, config.ScrollActionPlaybackSpeed.Label()),
		IntOpt(config.ScrollActionNone, config.ScrollActionNone.Label()),
	}

	return &Page{
		ID:              PageControl,
		Title:           "Control",
		Icon:            "control",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageControl, "Trackpad"),
				Title: "Trackpad",
				Items: trackpadItems,
			},
			{
				ID:    sectionID(PageControl, "Mouse"),
				Title: "Mouse",
				Items: []*Item{
					SelectRow(cfg, config.KeySingleClickAction,
						"Single click",
						"",
						[]SelectOption{
							IntOpt(config.MouseClickActionNone, config.MouseClickActionNone.Label()),
							IntOpt(config.MouseClickActionPause, config.MouseClickActionPause.Label()),
							IntOpt(config.MouseClickActionHideOSC, config.MouseClickActionHideOSC.Label()),
						},
						"mouse", "single click",
					),
					SelectRow(cfg, config.KeyDoubleClickAction,
						"Double click",
						"",
						[]SelectOption{
							IntOpt(config.MouseClickActionNone, config.MouseClickActionNone.Label()),
							IntOpt(config.MouseClickActionFullscreen, config.MouseClickActionFullscreen.Label()),
							IntOpt(config.MouseClickActionPause, config.MouseClickActionPause.Label()),
							IntOpt(config.MouseClickActionTogglePIP, config.MouseClickActionTogglePIP.Label()),
							IntOpt(config.MouseClickActionAbLoop, config.MouseClickActionAbLoop.Label()),
							IntOpt(config.MouseClickActionResetSpeed, config.MouseClickActionResetSpeed.Label()),
						},
						"mouse", "double click",
					),
					SelectRow(cfg, config.KeyRightClickAction,
						"Right click",
						"",
						[]SelectOption{
							IntOpt(config.MouseClickActionNone, config.MouseClickActionNone.Label()),
							IntOpt(config.MouseClickActionPause, config.MouseClickActionPause.Label()),
							IntOpt(config.MouseClickActionHideOSC, config.MouseClickActionHideOSC.Label()),
							IntOpt(config.MouseClickActionTogglePIP, config.MouseClickActionTogglePIP.Label()),
							IntOpt(config.MouseClickActionAbLoop, config.MouseClickActionAbLoop.Label()),
							IntOpt(config.MouseClickActionResetSpeed, config.MouseClickActionResetSpeed.Label()),
						},
						"mouse", "right click",
					),
					SelectRow(cfg, config.KeyMiddleClickAction,
						"Middle click",
						"",
						allMouseActions,
						"mouse", "middle click",
					),
					SwitchRow(cfg, config.KeyVideoViewAcceptsFirstMouse,
						"Accepts first mouse click when window is inactive",
						"Trigger click action immediately without requiring a separate focus click.",
						"mouse", "first mouse", "focus",
					),
				},
			},
			{
				ID:    sectionID(PageControl, "Scroll"),
				Title: "Scroll",
				Items: []*Item{
					SelectRow(cfg, config.KeyVerticalScrollAction,
						"Vertical scroll",
						"Action when scrolling up or down on the video area.",
						scrollActions,
						"scroll", "vertical", "wheel",
					),
					SelectRow(cfg, config.KeyHorizontalScrollAction,
						"Horizontal scroll",
						"Action when scrolling left or right on the video area.",
						scrollActions,
						"scroll", "horizontal", "wheel",
					),
				},
			},
			{
				ID:    sectionID(PageControl, "Seek & Sensitivity"),
				Title: "Seek & Sensitivity",
				Items: []*Item{
					SelectRow(cfg, config.KeyUseExactSeek,
						"Exact seek",
						"Choose between fast keyframe seeking, frame-accurate exact seeking, or automatic.",
						[]SelectOption{
							IntOpt(config.SeekOptionRelative, config.SeekOptionRelative.Label()),
							IntOpt(config.SeekOptionExact, config.SeekOptionExact.Label()),
							IntOpt(config.SeekOptionAuto, config.SeekOptionAuto.Label()),
						},
						"seek", "exact", "keyframe",
					),
					SwitchRow(cfg, config.KeyFollowGlobalSeekTypeWhenAdjustSlider,
						"Use global seek mode when dragging progress slider",
						"",
						"seek", "slider",
					),
					SliderRow(cfg, config.KeyRelativeSeekAmount,
						"Seek sensitivity",
						"4-level sensitivity for scroll-to-seek (1 = gentle, 4 = fast).",
						1, 4, 1,
						"sensitivity", "seek", "scroll",
					),
					SliderRow(cfg, config.KeyPlaybackSpeedScrollAmount,
						"Playback speed sensitivity",
						"4-level sensitivity for scroll-to-change playback speed.",
						1, 4, 1,
						"sensitivity", "speed", "scroll",
					),
					SliderRow(cfg, config.KeyVolumeScrollAmount,
						"Volume sensitivity",
						"4-level sensitivity for scroll-to-change volume.",
						1, 4, 1,
						"sensitivity", "volume", "scroll",
					),
				},
			},
		},
	}
}
