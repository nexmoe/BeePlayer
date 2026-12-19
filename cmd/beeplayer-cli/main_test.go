package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ipc"
)

func TestCommandLine(t *testing.T) {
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

	t.Run("user gets a usage error for music mode with picture in picture", func(t *testing.T) {
		// Given incompatible playback modes.
		var out, stderr bytes.Buffer
		// When the user invokes the CLI.
		code := run(t.Context(), []string{"--music-mode", "--pip"}, t.TempDir(), strings.NewReader(""), false, &out, &stderr)
		// Then the command exits with EX_USAGE and explains the conflict.
		if code != 64 || !strings.Contains(stderr.String(), "Cannot specify both --music-mode and --pip") {
			t.Fatalf("exit %d, stderr %q", code, &stderr)
		}
	})

	t.Run("user can request help and version without the app running", func(t *testing.T) {
		// Given a CLI invocation with no media or app dependencies.
		for flag, expected := range map[string]string{"-h": "Usage: beeplayer-cli", "--version": "beeplayer-cli "} {
			var out, stderr bytes.Buffer
			// When the user asks for help or version.
			code := run(t.Context(), []string{flag}, t.TempDir(), nil, false, &out, &stderr)
			// Then the requested text prints and the command succeeds.
			if code != 0 || !strings.Contains(out.String(), expected) {
				t.Fatalf("%s: exit %d, output %q, stderr %q", flag, code, &out, &stderr)
			}
		}
	})
}

func TestOpenMedia(t *testing.T) {
	t.Run("user opens media through the running app's default IPC endpoint", func(t *testing.T) {
		// Given a running app with an isolated runtime directory.
		dir := t.TempDir()
		if runtime.GOOS == "windows" {
			t.Setenv("LOCALAPPDATA", dir)
		} else {
			short, err := os.MkdirTemp("/tmp", "bee-cli-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(short) })
			t.Setenv("XDG_RUNTIME_DIR", short)
		}
		app, err := ipc.Listen("", func(_ context.Context, req ipc.OpenRequest, stdin io.Reader) (ipc.Session, error) {
			if stdin != nil || req.Stdin || !req.PIP || req.CWD != dir ||
				!reflect.DeepEqual(req.Files, []string{filepath.Join(dir, "sample.mp4")}) ||
				req.MPVOptions["loop-file"] != "no" {
				return ipc.Session{}, fmt.Errorf("unexpected open request %+v", req)
			}
			return ipc.Session{ID: "opened"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer app.Close()
		// When the CLI opens a relative file with playback options.
		var stdout, stderr bytes.Buffer
		code := run(t.Context(), []string{"--pip", "sample.mp4", "--", "--no-loop-file"}, dir, nil, false, &stdout, &stderr)
		// Then the app accepts the normalized request and the CLI succeeds.
		if code != 0 || stderr.Len() != 0 {
			t.Fatalf("exit %d, stderr %q", code, &stderr)
		}
	})
}
