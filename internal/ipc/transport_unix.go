//go:build darwin || linux

package ipc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nexmoe/BeePlayer/internal/profile"
	"golang.org/x/sys/unix"
)

func DefaultEndpoint() (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		var err error
		dir, err = os.UserCacheDir()
		if err != nil {
			return "", err
		}
	}
	slug := strings.ReplaceAll(strings.ToLower(profile.DesktopName()), " ", "-")
	return filepath.Join(dir, slug, "beeplayer.sock"), nil
}

func listen(endpoint string) (net.Listener, string, func(), error) {
	dir := filepath.Dir(endpoint)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, "", nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, "", nil, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || int(stat.Uid) != os.Geteuid() {
		return nil, "", nil, fmt.Errorf("IPC directory %s must be private and owned by this user", dir)
	}

	// Holding the lock through socket cleanup prevents overlapping startups
	// from unlinking a live socket. The OS releases the lock after a crash.
	lock, err := os.OpenFile(endpoint+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, "", nil, err
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, "", nil, fmt.Errorf("lock IPC endpoint: %w", err)
	}
	socket, err := os.Lstat(endpoint)
	switch {
	case err == nil && socket.Mode()&os.ModeSocket != 0:
		err = os.Remove(endpoint)
	case err == nil:
		err = fmt.Errorf("IPC endpoint %s is not a socket", endpoint)
	case errors.Is(err, os.ErrNotExist):
		err = nil
	}
	if err == nil {
		var listener net.Listener
		listener, err = net.Listen("unix", endpoint)
		if err == nil {
			return listener, "", func() { lock.Close() }, nil
		}
	}
	lock.Close()
	return nil, "", nil, err
}

func dial(ctx context.Context, endpoint string) (net.Conn, string, error) {
	conn, err := (&net.Dialer{Timeout: handshakeTimeout}).DialContext(ctx, "unix", endpoint)
	if errors.Is(err, unix.ECONNREFUSED) {
		err = fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return conn, "", endpointError(err)
}
