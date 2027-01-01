package clicmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	i18n "github.com/nexmoe/BeePlayer/internal/i18n/cli"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/profile"
)

var Version = "1.0.0"

type options struct {
	request ipc.OpenRequest
	help    bool
	version bool
}

var urlScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

func parseArgs(args []string, cwd string, piped bool) (options, error) {
	opts := options{request: ipc.OpenRequest{CWD: cwd, Stdin: piped}}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--help" || arg == "-h" {
			opts.help = true
		}
		if arg == "--version" {
			opts.version = true
		}
	}
	if opts.help || opts.version {
		return opts, nil
	}

	req := &opts.request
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
				return opts, errors.New(i18n.In(i18n.TerminalLocale(), "cli.missingMPVOption", map[string]any{"arg": strconv.Quote(arg)}))
			}
			if req.MPVOptions == nil {
				req.MPVOptions = make(map[string]string)
			}
			req.MPVOptions[name] = value
			continue
		}
		if raw {
			req.Files = append(req.Files, resolveMedia(cwd, arg))
			continue
		}

		switch arg {
		case "--":
			raw = true
		case "--separate-windows", "-w":
			req.SeparateWindows = true
		case "--stdin":
			req.Stdin = true
		case "--no-stdin":
			req.Stdin = false
		case "--keep-running":
			req.KeepRunning = true
		case "--tv", "--big-screen":
			req.BigScreen = true
		case "--music-mode":
			req.MusicMode = true
		case "--pip":
			req.PIP = true
		default:
			if arg != "-" && strings.HasPrefix(arg, "-") {
				return opts, errors.New(i18n.In(i18n.TerminalLocale(), "cli.unknownArgument", map[string]any{"arg": strconv.Quote(arg)}))
			}
			req.Files = append(req.Files, resolveMedia(cwd, arg))
		}
	}
	if req.MusicMode && req.PIP {
		return opts, errors.New(i18n.In(i18n.TerminalLocale(), "cli.conflictingModes"))
	}
	return opts, nil
}

func resolveMedia(cwd, name string) string {
	if name == "-" || filepath.IsAbs(name) {
		return name
	}
	if filepath.VolumeName(name) == "" && urlScheme.MatchString(name) {
		return name
	}
	if filepath.VolumeName(name) != "" {
		// Windows drive-relative paths use the working directory of that drive.
		if abs, err := filepath.Abs(name); err == nil {
			return abs
		}
	}
	return filepath.Join(cwd, name)
}

func siblingApp(executable string) (string, error) {
	path, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return "", err
	}
	// A bundled CLI resolves to the GUI itself. Launch it with its real
	// basename so argv[0] selects the desktop entry point.
	if strings.TrimSuffix(strings.ToLower(filepath.Base(path)), ".exe") == "beeplayer" {
		return path, nil
	}
	dir := filepath.Dir(path)
	names := []string{"beeplayer", "BeePlayer"}
	if runtime.GOOS == "windows" {
		names = []string{"BeePlayer.exe", "beeplayer.exe"}
	}
	dirs := []string{dir}
	// MyGo may install the CLI as a helper inside the app's resources.
	dirs = append(dirs, filepath.Join(dir, ".."), filepath.Join(dir, "..", "MacOS"), filepath.Join(dir, "..", "..", "MacOS"))
	for _, folder := range dirs {
		for _, name := range names {
			candidate := filepath.Join(folder, name)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() &&
				(runtime.GOOS == "windows" || info.Mode().Perm()&0111 != 0) {
				return candidate, nil
			}
		}
	}
	return "", errors.New(i18n.In(i18n.TerminalLocale(), "cli.appNotFound", map[string]any{"path": path}))
}

func open(ctx context.Context, req ipc.OpenRequest, stdin io.Reader) error {
	client := ipc.Client{}
	if _, err := client.Open(ctx, req, stdin); !errors.Is(err, ipc.ErrUnavailable) {
		return err
	} else if profile.IsDevelopment() {
		return fmt.Errorf("start the development app with mygo dev first: %w", err)
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err := siblingApp(path)
	if err != nil {
		return err
	}
	app := exec.Command(exe)
	if err := app.Start(); err != nil {
		return fmt.Errorf("%s: %w", i18n.In(i18n.TerminalLocale(), "cli.launchFailed"), err)
	}
	exited := make(chan error, 1)
	go func() { exited <- app.Wait() }()

	ticker := time.NewTicker(60 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New(i18n.In(i18n.TerminalLocale(), "cli.ipcTimeout"))
		case err := <-exited:
			exited = nil
			if err != nil {
				return fmt.Errorf("%s: %w", i18n.In(i18n.TerminalLocale(), "cli.startupFailed"), err)
			}
		case <-ticker.C:
			// Only retry when dialing failed, so an open is never sent twice.
			if _, err := client.Open(ctx, req, stdin); !errors.Is(err, ipc.ErrUnavailable) {
				return err
			}
		}
	}
}

func Run(ctx context.Context, args []string, cwd string, stdin io.Reader, piped bool, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "--mcp-proxy" {
		return runMCPProxy(ctx, args[1:], stdin, stdout, stderr)
	}
	opts, err := parseArgs(args, cwd, piped)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 64
	}
	switch {
	case opts.help:
		fmt.Fprint(stdout, i18n.In(i18n.TerminalLocale(), "cli.usage"))
	case opts.version:
		fmt.Fprintln(stdout, "beeplayer-cli", Version)
	default:
		// Keep the transport open while the app is consuming streamed media.
		opts.request.KeepRunning = opts.request.KeepRunning || opts.request.Stdin
		if err := open(ctx, opts.request, stdin); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	return 0
}

func Main(args []string) {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	info, _ := os.Stdin.Stat()
	piped := info != nil && (info.Mode().IsRegular() || info.Mode()&os.ModeNamedPipe != 0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := Run(ctx, args, cwd, os.Stdin, piped, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
