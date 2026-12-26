// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package mcp

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai/acp"
)

// SpawnStdio implements acp.SpawnFunc. Both MCP servers and ACP agents own
// their entire process tree. A launcher exiting also releases its descendants.
func SpawnStdio(command string, args []string, cwd string, env []string, stderr io.Writer) (*acp.AgentProcess, error) {
	command, args, err := Spawnable(command, args, env)
	if err != nil {
		return nil, err
	}
	path, err := acp.LookPath(command, env)
	if err != nil {
		return nil, err
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer inR.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		inW.Close()
		return nil, err
	}
	defer outW.Close()
	cmd := &exec.Cmd{Path: path, Args: append([]string{path}, args...), Dir: cwd, Env: env, Stdin: inR, Stdout: outW, Stderr: stderr, WaitDelay: time.Second}
	terminate, err := startGroup(cmd)
	if err != nil {
		inW.Close()
		outR.Close()
		return nil, err
	}
	kill := sync.OnceFunc(terminate)
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		kill()
		close(done)
	}()
	return &acp.AgentProcess{
		Stdin: inW, Stdout: outR, PID: cmd.Process.Pid, Exited: done,
		ExitStatus: func() (int, string) { <-done; return cmd.ProcessState.ExitCode(), "" },
		Kill:       func() error { stopGroup(cmd, done, kill); return nil },
	}, nil
}

func stdioEnv(extra map[string]string) []string {
	var base []string
	for _, kv := range os.Environ() {
		key, v, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(key) {
		case "APPDATA", "LOCALAPPDATA", "SYSTEMROOT", "SYSTEMDRIVE", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "PROGRAMFILES", "COMSPEC", "PATHEXT", "TEMP", "TMP", "TMPDIR", "USERNAME", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "TERM", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
			if !strings.HasPrefix(v, "()") {
				base = append(base, kv)
			}
		}
	}
	home, _ := os.UserHomeDir()
	dirs := filepath.SplitList(os.Getenv("PATH"))
	for _, rel := range []string{".local/bin", "bin", ".bun/bin", ".cargo/bin", ".npm-global/bin"} {
		dirs = append(dirs, filepath.Join(home, rel))
	}
	if runtime.GOOS == "windows" {
		dirs = append(dirs, filepath.Join(os.Getenv("APPDATA"), "npm"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "nodejs"))
	} else {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	// Empty PATH elements would otherwise search the app working directory.
	dirs = slices.DeleteFunc(dirs, func(dir string) bool { return !filepath.IsAbs(dir) })
	return acp.MergeEnv(append(base, "PATH="+strings.Join(dirs, string(os.PathListSeparator))), extra)
}

func (c *connection) stdio(cfg ServerConfig) error {
	proc, err := SpawnStdio(cfg.Command, cfg.Args, cfg.Cwd, stdioEnv(cfg.Env), nil)
	if err != nil {
		return err
	}
	c.shutdown = func() {
		_ = proc.Kill()
		proc.Stdin.Close()
		proc.Stdout.Close()
	}
	c.work.Go(func() {
		defer c.cancel()
		s := bufio.NewScanner(proc.Stdout)
		s.Buffer(nil, maxMessage)
		for s.Scan() {
			c.receive(s.Bytes())
		}
	})
	// A blocked stdin write must still respect a request deadline.
	writes := make(chan []byte)
	c.work.Go(func() {
		defer c.cancel()
		for {
			select {
			case <-c.ctx.Done():
				return
			case b := <-writes:
				if _, err := proc.Stdin.Write(append(b, '\n')); err != nil {
					return
				}
			}
		}
	})
	c.send = func(ctx context.Context, id int64, b []byte) error {
		select {
		case writes <- b:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// ExecProbe runs a bounded CLI version or login probe in its own process
// group. Codex reports login status on stderr even on success.
func ExecProbe(ctx context.Context, command string, args, env []string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	command, args, err := Spawnable(command, args, env)
	if err != nil {
		return nil, err
	}
	var buf probeOutput
	cmd := &exec.Cmd{Path: command, Args: append([]string{command}, args...), Env: env, Stdout: &buf, Stderr: &buf, WaitDelay: time.Second}
	terminate, err := startGroup(cmd)
	if err != nil {
		return nil, err
	}
	stop := sync.OnceFunc(terminate)
	cancel := context.AfterFunc(ctx, stop)
	defer cancel()
	err = cmd.Wait()
	stop()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return buf, err
}

type probeOutput []byte

func (p *probeOutput) Write(b []byte) (int, error) {
	*p = append(*p, b[:min(len(b), (64<<10)-len(*p))]...)
	return len(b), nil
}

// Spawnable resolves npm's Windows .cmd shims without interpolating user
// arguments into a shell. A native executable or node receives argv directly.
func Spawnable(command string, args, env []string) (string, []string, error) {
	if runtime.GOOS != "windows" {
		return command, args, nil
	}
	path, err := acp.LookPath(command, env)
	if err != nil {
		path, err = acp.LookPath(command+".cmd", env)
	}
	if err != nil {
		return "", nil, err
	}
	if !strings.EqualFold(filepath.Ext(path), ".cmd") {
		return path, args, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	re := regexp.MustCompile(`(?i)%~?dp0%?[\\/]([^"\r\n]+?\.(?:exe|js|mjs|cjs))"`)
	for _, m := range slices.Backward(re.FindAllStringSubmatch(string(b), -1)) {
		file := filepath.Join(filepath.Dir(path), m[1])
		if strings.EqualFold(filepath.Base(file), "node.exe") {
			continue
		}
		if _, e := os.Stat(file); e != nil {
			continue
		}
		if strings.EqualFold(filepath.Ext(file), ".exe") {
			return file, args, nil
		}
		node := filepath.Join(filepath.Dir(path), "node.exe")
		if _, e := os.Stat(node); e != nil {
			node, err = acp.LookPath("node", env)
		}
		return node, append([]string{file}, args...), err
	}
	return "", nil, exec.ErrNotFound
}
