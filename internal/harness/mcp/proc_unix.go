// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

//go:build !windows

package mcp

import (
	"os/exec"
	"syscall"
	"time"
)

func startGroup(cmd *exec.Cmd) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }, nil
}

// Give the agent a chance to flush persistent session state. The Wait
// goroutine also calls force after the leader exits, covering any descendants
// that ignore SIGTERM or hold on to the inherited pipes.
func stopGroup(cmd *exec.Cmd, done <-chan struct{}, force func()) {
	select {
	case <-done:
		return
	default:
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		force()
		<-done
	}
}
