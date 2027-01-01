package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ipc"
)

var mediaScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// Safe mode is a launch option. It never travels to an existing process
// in an IPC media request, or consumes raw mpv options after "--".
func safeModeRequested(args []string) bool {
	if os.Getenv("BEEPLAYER_SAFE_MODE") == "1" {
		return true
	}
	for _, arg := range args {
		switch arg {
		case "--":
			return false
		case "--safe-mode":
			return true
		}
	}
	return false
}

// parseArguments follows beeplayer-cli's option and path resolution rules.
func parseArguments(args []string, cwd string, piped bool) (ipc.OpenRequest, error) {
	req := ipc.OpenRequest{CWD: cwd, Stdin: piped}
	raw := false
	for _, arg := range args {
		if raw && strings.HasPrefix(arg, "--") || !raw && strings.HasPrefix(arg, "--mpv-") {
			option := strings.TrimPrefix(arg, "--mpv-")
			if raw {
				option = strings.TrimPrefix(arg, "--")
			}
			name, value, assigned := strings.Cut(option, "=")
			if !assigned {
				value = "yes"
			}
			if raw && strings.HasPrefix(name, "no-") {
				name, value = strings.TrimPrefix(name, "no-"), "no"
			}
			if name == "" {
				return req, fmt.Errorf("missing mpv option name in %q", arg)
			}
			if req.MPVOptions == nil {
				req.MPVOptions = make(map[string]string)
			}
			req.MPVOptions[name] = value
			continue
		}
		if !raw {
			switch arg {
			case "--":
				raw = true
				continue
			case "--separate-windows", "-w":
				req.SeparateWindows = true
				continue
			case "--safe-mode":
				continue
			case "--stdin":
				req.Stdin = true
				continue
			case "--no-stdin":
				req.Stdin = false
				continue
			case "--keep-running":
				req.KeepRunning = true
				continue
			case "--tv", "--big-screen":
				req.BigScreen = true
				continue
			case "--music-mode":
				req.MusicMode = true
				continue
			case "--pip":
				req.PIP = true
				continue
			}
			if arg != "-" && strings.HasPrefix(arg, "-") {
				return req, fmt.Errorf("unknown argument %q", arg)
			}
		}
		if arg != "-" && !filepath.IsAbs(arg) && !(filepath.VolumeName(arg) == "" && mediaScheme.MatchString(arg)) {
			if filepath.VolumeName(arg) != "" {
				if abs, err := filepath.Abs(arg); err == nil {
					arg = abs
				}
			} else {
				arg = filepath.Join(cwd, arg)
			}
		}
		req.Files = append(req.Files, arg)
	}
	if req.MusicMode && req.PIP {
		return req, errors.New("cannot specify both --music-mode and --pip")
	}
	return req, nil
}
