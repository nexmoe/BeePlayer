//go:build windows

package ipc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/profile"
	"golang.org/x/sys/windows"
)

type registration struct {
	Port  uint16 `json:"port"`
	Token string `json:"token"`
}

func DefaultEndpoint() (string, error) {
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		return "", errors.New("LOCALAPPDATA is not set")
	}
	return filepath.Join(dir, profile.DesktopName(), "ipc.json"), nil
}

func listen(endpoint string) (net.Listener, string, func(), error) {
	dir := filepath.Dir(endpoint)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, "", nil, err
	}
	lock, err := os.OpenFile(endpoint+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, "", nil, err
	}
	var offset windows.Overlapped
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	if err := windows.LockFileEx(windows.Handle(lock.Fd()), flags, 0, 1, 0, &offset); err != nil {
		lock.Close()
		return nil, "", nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		lock.Close()
		return nil, "", nil, err
	}
	var secret [32]byte
	rand.Read(secret[:])
	token := hex.EncodeToString(secret[:])
	entry := registration{Port: uint16(listener.Addr().(*net.TCPAddr).Port), Token: token}
	if err := publish(endpoint, entry); err != nil {
		listener.Close()
		lock.Close()
		return nil, "", nil, err
	}
	return listener, token, func() {
		os.Remove(endpoint)
		lock.Close()
	}, nil
}

func publish(endpoint string, entry registration) error {
	tmp, err := os.CreateTemp(filepath.Dir(endpoint), ".ipc-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	defer tmp.Close()

	// Restrict the file to the current account before writing the token.
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")(A;;GA;;;SY)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		return err
	}
	if err := json.NewEncoder(tmp).Encode(entry); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, endpoint)
}

func dial(ctx context.Context, endpoint string) (net.Conn, string, error) {
	f, err := os.Open(endpoint)
	if err != nil {
		return nil, "", endpointError(err)
	}
	defer f.Close()
	var entry registration
	if err := json.NewDecoder(io.LimitReader(f, 4096)).Decode(&entry); err != nil {
		return nil, "", fmt.Errorf("read IPC registration: %w", err)
	}
	if entry.Port == 0 || len(entry.Token) != 64 {
		return nil, "", errors.New("invalid IPC registration")
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(entry.Port)))
	conn, err := (&net.Dialer{Timeout: handshakeTimeout}).DialContext(ctx, "tcp4", address)
	if errors.Is(err, windows.WSAECONNREFUSED) {
		err = fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return conn, entry.Token, err
}
