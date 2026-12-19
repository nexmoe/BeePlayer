package app

import (
	"path/filepath"
	"testing"
)

func TestArguments(t *testing.T) {
	// Given command line media and playback options, when a user starts BeePlayer,
	// then relative paths and options are routed in the IPC request.
	dir := t.TempDir()
	opts, err := parseArguments([]string{"--mpv-volume=20", "-w", "--music-mode", "video.mp4", "--", "--no-resume-playback"}, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(opts.Files) != 1 || opts.Files[0] != filepath.Join(dir, "video.mp4") || opts.MPVOptions["volume"] != "20" || opts.MPVOptions["resume-playback"] != "no" || !opts.SeparateWindows || !opts.MusicMode {
		t.Fatalf("unexpected request: %+v", opts)
	}
}
func TestArgumentsRejectConflictingModes(t *testing.T) {
	// Given incompatible presentation modes, when supplied together, then the request fails.
	if _, err := parseArguments([]string{"--pip", "--music-mode"}, "/media", false); err == nil {
		t.Fatal("accepted conflicting modes")
	}
}

func TestUserLaunchIsNotDeliveredTwice(t *testing.T) {
	// Given an already handled launch file and deep link, when MyGo delivers the
	// same arguments as native open events, then each duplicate is consumed once.
	a := &Application{}
	path := filepath.Join(t.TempDir(), "movie.mp4")
	link := "beeplayer://open?url=https%3A%2F%2Fexample.org"
	a.suppressLaunch([]string{path, link})
	if !a.consumeLaunch(path) || !a.consumeLaunch(link) {
		t.Fatal("launch event was not recognized")
	}
	if a.consumeLaunch(path) || a.consumeLaunch(link) {
		t.Fatal("later open was suppressed")
	}
}
