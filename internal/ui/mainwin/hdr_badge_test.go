package mainwin

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestFormatHDRBadge(t *testing.T) {
	cases := []struct {
		name string
		snap player.Snapshot
		want string
	}{
		{
			name: "dolby_vision_p7_fel",
			snap: player.Snapshot{HDRFormat: "Dolby Vision", DoviProfile: 7, DoviEL: "FEL"},
			want: "DV P7 FEL",
		},
		{
			name: "dolby_vision_p7_mel",
			snap: player.Snapshot{HDRFormat: "Dolby Vision", DoviProfile: 7, DoviEL: "mel"},
			want: "DV P7 MEL",
		},
		{
			name: "dolby_vision_p8",
			snap: player.Snapshot{HDRFormat: "Dolby Vision", DoviProfile: 8},
			want: "DV P8",
		},
		{
			name: "dolby_vision_p5",
			snap: player.Snapshot{DoviProfile: 5},
			want: "DV P5",
		},
		{
			name: "hdr10_plus",
			snap: player.Snapshot{HDRFormat: "HDR10+"},
			want: "HDR10+",
		},
		{
			name: "hdr10_explicit",
			snap: player.Snapshot{HDRFormat: "HDR10"},
			want: "HDR10",
		},
		{
			name: "hdr10_from_pq",
			snap: player.Snapshot{HDRFormat: "PQ"},
			want: "HDR10",
		},
		{
			name: "hlg",
			snap: player.Snapshot{HDRFormat: "HLG"},
			want: "HLG",
		},
		{
			name: "sdr_empty",
			snap: player.Snapshot{HDRFormat: "SDR"},
			want: "",
		},
		{
			name: "none",
			snap: player.Snapshot{},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatHDRBadge(tc.snap); got != tc.want {
				t.Errorf("FormatHDRBadge(%+v) = %q, want %q", tc.snap, got, tc.want)
			}
		})
	}
}

func TestMainWindowHDRBadgeDisplayAndPrefToggle(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyShowHdrBadge, true); err != nil {
		t.Fatal(err)
	}

	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	t.Cleanup(func() { core.Shutdown() })

	mw := New(core, cfg, nil, appuib.AppActions{})
	t.Cleanup(mw.Close)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Initially idle: no HDR badge should be shown.
	if _, ok := tt.Find("HDR Format Badge"); ok {
		t.Fatal("HDR Format Badge should not be visible while idle")
	}

	// Start playing a Dolby Vision Profile 7 FEL video -> badge appears with "DV P7 FEL".
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/movies/dune-dv.mkv"
		s.HDRFormat = "Dolby Vision"
		s.DoviProfile = 7
		s.DoviEL = "FEL"
		s.VideoHDR = true
	})
	tt.Frame()

	if _, ok := tt.Find("HDR Format Badge"); !ok {
		t.Fatal("expected HDR Format Badge to be visible when DV P7 FEL playback starts")
	}
	if !tt.HasText("DV P7 FEL") {
		t.Fatal("expected HDR Format Badge to display 'DV P7 FEL'")
	}

	// Disabling KeyShowHdrBadge immediately hides the badge.
	if err := cfg.Set(config.KeyShowHdrBadge, false); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("HDR Format Badge"); ok {
		t.Fatal("expected HDR Format Badge hidden when KeyShowHdrBadge is false")
	}

	// Re-enabling and starting an HLG file displays "HLG".
	if err := cfg.Set(config.KeyShowHdrBadge, true); err != nil {
		t.Fatal(err)
	}
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/movies/nature-hlg.mkv"
		s.HDRFormat = "HLG"
		s.DoviProfile = 0
		s.DoviEL = ""
		s.VideoHDR = true
	})
	tt.Frame()
	if !tt.HasText("HLG") {
		t.Fatal("expected HDR Format Badge to display 'HLG'")
	}
}
