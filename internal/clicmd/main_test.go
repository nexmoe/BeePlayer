package clicmd

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestCommandLine(t *testing.T) {
	t.Run("user enters Big Screen through the CLI with or without media", func(t *testing.T) {
		// Given either spelling of the desktop flag.
		for _, flag := range []string{"--tv", "--big-screen"} {
			// When launching the library or sending an explicit mpv option.
			opts, err := parseArgs([]string{flag}, t.TempDir(), false)
			raw, rawErr := parseArgs([]string{"movie.mp4", "--", flag}, t.TempDir(), false)
			// Then the separator keeps app options out of the raw mpv arguments.
			if err != nil || !opts.request.BigScreen || rawErr != nil || raw.request.BigScreen || raw.request.MPVOptions[flag[2:]] != "yes" {
				t.Fatalf("%s: %+v, %v; raw: %+v, %v", flag, opts.request, err, raw.request, rawErr)
			}
		}
	})
	t.Run("user opens local media and URLs with playback options", func(t *testing.T) {
		// Given a working directory and mixed CLI and raw mpv flags.
		cwd := t.TempDir()
		args := []string{"-w", "--keep-running", "--music-mode", "--stdin", "--no-stdin",
			"--mpv-volume=20", "folder/song.mp3", "https://example.org/watch?q=a%20b",
			"--", "--volume=40", "--no-resume-playback", "--pip", "--title=a=b", "other.mp4"}
		// When the CLI parses the request.
		options, err := parseArgs(args, cwd, true)
		// Then paths are absolute, URLs are unchanged, and the raw flags belong to mpv.
		if err != nil {
			t.Fatal(err)
		}
		req := options.request
		if !req.SeparateWindows || !req.KeepRunning || !req.MusicMode || req.PIP || req.Stdin || req.CWD != cwd {
			t.Fatalf("request = %+v", req)
		}
		files := []string{filepath.Join(cwd, "folder", "song.mp3"), args[7], filepath.Join(cwd, "other.mp4")}
		mpv := map[string]string{"volume": "40", "resume-playback": "no", "pip": "yes", "title": "a=b"}
		if !reflect.DeepEqual(req.Files, files) || !reflect.DeepEqual(req.MPVOptions, mpv) {
			t.Fatalf("request = %+v", req)
		}
	})

}

func TestSiblingApp(t *testing.T) {
	t.Run("user launches the GUI through the bundled CLI or an external link", func(t *testing.T) {
		// Given a bundle and an external link to its multi-call CLI.
		root := t.TempDir()
		bin := filepath.Join(root, "BeePlayer.app", "Contents", "MacOS")
		if err := os.MkdirAll(bin, 0755); err != nil {
			t.Fatal(err)
		}
		suffix := ""
		if runtime.GOOS == "windows" {
			suffix = ".exe"
		}
		gui := filepath.Join(bin, "BeePlayer"+suffix)
		if err := os.WriteFile(gui, nil, 0755); err != nil {
			t.Fatal(err)
		}
		cli := filepath.Join(bin, "beeplayer-cli"+suffix)
		external := filepath.Join(root, filepath.Base(cli))
		if err := os.Symlink(filepath.Base(gui), cli); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(cli, external); err != nil {
			t.Fatal(err)
		}
		// When os.Executable reports either link or the resolved binary.
		want, err := filepath.EvalSymlinks(gui)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{gui, cli, external} {
			got, err := siblingApp(path)
			// Then launch the GUI by its real name, avoiding CLI recursion.
			if err != nil || got != want {
				t.Errorf("launch from %q = %q, %v, want %q", path, got, err, want)
			}
		}
	})
}
