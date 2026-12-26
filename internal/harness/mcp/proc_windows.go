// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package mcp

import (
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Start suspended so even a wrapper that immediately spawns its child
// cannot escape the job between CreateProcess and AssignProcessToJobObject.
func startGroup(cmd *exec.Cmd) (func(), error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	closeJob := func() { _ = windows.CloseHandle(job) }
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		closeJob()
		return nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED}
	if err = cmd.Start(); err != nil {
		closeJob()
		return nil, err
	}
	pid := uint32(cmd.Process.Pid)
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err == nil {
		err = windows.AssignProcessToJobObject(job, p)
		windows.CloseHandle(p)
	}
	if err == nil {
		err = resumeProcess(pid)
	}
	if err != nil {
		_ = cmd.Process.Kill()
		closeJob()
		_ = cmd.Wait()
		return nil, err
	}
	return closeJob, nil
}

func resumeProcess(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	var t windows.ThreadEntry32
	t.Size = uint32(unsafe.Sizeof(t))
	for err = windows.Thread32First(snap, &t); err == nil; err = windows.Thread32Next(snap, &t) {
		if t.OwnerProcessID != pid {
			continue
		}
		h, e := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, t.ThreadID)
		if e != nil {
			return e
		}
		defer windows.CloseHandle(h)
		_, e = windows.ResumeThread(h)
		return e
	}
	return err
}

func stopGroup(_ *exec.Cmd, done <-chan struct{}, force func()) {
	force()
	<-done
}
