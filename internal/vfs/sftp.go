package vfs

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type SFTPConfig struct {
	ID, Address, Root, Username, Password, Passphrase string
	PrivateKey                                        []byte
	HostKey                                           ssh.PublicKey
	KnownHosts                                        []string
	HostKeyCallback                                   ssh.HostKeyCallback
}

type SFTP struct {
	id, address, root string
	ssh               *ssh.ClientConfig
	mu                sync.Mutex
	live              map[net.Conn]bool
	closed            bool
}

func NewSFTP(cfg SFTPConfig) (*SFTP, error) {
	address, err := protocolAddress(cfg.Address, "22")
	if err != nil {
		return nil, err
	}
	if _, err := CleanPath(cfg.Root); err != nil {
		return nil, err
	}
	keyCheck := cfg.HostKeyCallback
	switch {
	case keyCheck != nil:
	case cfg.HostKey != nil:
		keyCheck = ssh.FixedHostKey(cfg.HostKey)
	case len(cfg.KnownHosts) > 0:
		keyCheck, err = knownhosts.New(cfg.KnownHosts...)
		if err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("SFTP requires a known-hosts file or a pinned host key")
	}
	var auth []ssh.AuthMethod
	if len(cfg.PrivateKey) > 0 {
		var signer ssh.Signer
		if cfg.Passphrase == "" {
			signer, err = ssh.ParsePrivateKey(cfg.PrivateKey)
		} else {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(cfg.PrivateKey, []byte(cfg.Passphrase))
		}
		if err != nil {
			return nil, err
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if cfg.Password != "" {
		auth = append(auth, ssh.Password(cfg.Password))
	}
	return &SFTP{id: cfg.ID, address: address, root: cfg.Root, ssh: &ssh.ClientConfig{
		User: cfg.Username, Auth: auth, HostKeyCallback: keyCheck,
	}, live: make(map[net.Conn]bool)}, nil
}

func (s *SFTP) ID() string       { return s.id }
func (s *SFTP) Kind() SourceKind { return SourceSFTP }
func (s *SFTP) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	var err error
	for conn := range s.live {
		err = errors.Join(err, conn.Close())
	}
	clear(s.live)
	return err
}

func (s *SFTP) connect(ctx context.Context) (*sftp.Client, closeFunc, error) {
	conn, err := netutil.DirectDialer().DialContext(ctx, "tcp", s.address)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		conn.Close()
		return nil, nil, fs.ErrClosed
	}
	s.live[conn] = true
	s.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	cleanup := func() error {
		stop()
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.live[conn] {
			return nil
		}
		delete(s.live, conn)
		return conn.Close()
	}
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	c, chans, reqs, err := ssh.NewClientConn(conn, s.address, s.ssh)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	sshClient := ssh.NewClient(c, chans, reqs)
	client, err := sftp.NewClient(sshClient)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	conn.SetDeadline(time.Time{})
	return client, cleanup, nil
}

func (s *SFTP) location(name string) (string, string, error) {
	clean, err := CleanPath(name)
	return clean, path.Join(s.root, clean), err
}

func (s *SFTP) List(ctx context.Context, name string) ([]Entry, error) {
	clean, remote, err := s.location(name)
	if err != nil {
		return nil, err
	}
	if remote == "" {
		remote = "."
	}
	client, close, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer close()
	rows, err := client.ReadDirContext(ctx, remote)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows))
	for _, row := range rows {
		out = append(out, fileEntry(s.ID(), path.Join(clean, row.Name()), row))
	}
	return out, nil
}

func (s *SFTP) Stat(ctx context.Context, name string) (Entry, error) {
	clean, remote, err := s.location(name)
	if err != nil {
		return Entry{}, err
	}
	if remote == "" {
		remote = "."
	}
	client, close, err := s.connect(ctx)
	if err != nil {
		return Entry{}, err
	}
	defer close()
	info, err := client.Stat(remote)
	if err != nil {
		return Entry{}, err
	}
	return fileEntry(s.ID(), clean, info), nil
}

type sftpRange struct {
	*sftp.File
	close closeFunc
}

func (r *sftpRange) Close() error { return errors.Join(r.File.Close(), r.close()) }

func (s *SFTP) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	clean, remote, err := s.location(name)
	if err != nil || clean == "" {
		return nil, 0, fs.ErrInvalid
	}
	client, close, err := s.connect(ctx)
	if err != nil {
		return nil, 0, err
	}
	f, err := client.Open(remote)
	if err != nil {
		close()
		return nil, 0, err
	}
	stream := &sftpRange{f, close}
	info, err := f.Stat()
	if err != nil {
		stream.Close()
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		stream.Close()
		return nil, 0, os.ErrInvalid
	}
	return fileRange(stream, info.Size(), offset, length)
}
