package vfs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/hirochachacha/go-smb2"
	"github.com/nexmoe/BeePlayer/internal/netutil"
)

type SMBConfig struct {
	ID, Address, Share, Root   string
	Username, Password, Domain string
	Guest                      bool
	IdleConnections            int
}

type SMB struct {
	cfg    SMBConfig
	mu     sync.Mutex
	idle   []*smbConnection
	live   map[*smbConnection]bool
	closed bool
}

type smbConnection struct {
	conn    net.Conn
	session *smb2.Session
	shares  map[string]*smb2.Share
}

func protocolAddress(address, port string) (string, error) {
	if address == "" || strings.ContainsAny(address, "/\\\r\n\x00@") {
		return "", fs.ErrInvalid
	}
	if host, p, err := net.SplitHostPort(address); err == nil && host != "" && p != "" {
		return address, nil
	}
	host := strings.Trim(address, "[]")
	if strings.Contains(host, ":") {
		if _, err := netip.ParseAddr(host); err != nil {
			return "", fs.ErrInvalid
		}
	}
	return net.JoinHostPort(host, port), nil
}

func NewSMB(cfg SMBConfig) (*SMB, error) {
	var err error
	cfg.Address, err = protocolAddress(cfg.Address, "445")
	if err != nil {
		return nil, err
	}
	cfg.Root, err = CleanPath(cfg.Root)
	if err != nil || strings.ContainsAny(cfg.Share, "/\\\x00:") {
		return nil, fs.ErrInvalid
	}
	if cfg.Guest && cfg.Username == "" {
		cfg.Username = "guest"
	}
	if cfg.IdleConnections <= 0 {
		cfg.IdleConnections = 4
	}
	return &SMB{cfg: cfg, live: make(map[*smbConnection]bool)}, nil
}

func (s *SMB) ID() string       { return s.cfg.ID }
func (s *SMB) Kind() SourceKind { return SourceSMB }

func (s *SMB) acquire(ctx context.Context) (*smbConnection, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, fs.ErrClosed
	}
	if n := len(s.idle); n > 0 {
		c := s.idle[n-1]
		s.idle = s.idle[:n-1]
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := netutil.DirectDialer().DialContext(ctx, "tcp", s.cfg.Address)
	if err != nil {
		return nil, err
	}
	dialer := smb2.Dialer{Initiator: &smb2.NTLMInitiator{User: s.cfg.Username, Password: s.cfg.Password, Domain: s.cfg.Domain}}
	session, err := dialer.DialContext(ctx, conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	c := &smbConnection{conn, session, make(map[string]*smb2.Share)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		conn.Close()
		return nil, fs.ErrClosed
	}
	s.live[c] = true
	return c, nil
}

func (s *SMB) release(c *smbConnection, discard bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.live[c] {
		return nil
	}
	if s.closed || discard || len(s.idle) >= s.cfg.IdleConnections {
		delete(s.live, c)
		return c.conn.Close()
	}
	s.idle = append(s.idle, c)
	return nil
}

func (s *SMB) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	var err error
	for c := range s.live {
		err = errors.Join(err, c.conn.Close())
	}
	clear(s.live)
	s.idle = nil
	return err
}

func smbDisconnected(err error) bool {
	var transport *smb2.TransportError
	var response *smb2.ResponseError
	return errors.As(err, &transport) || errors.Is(err, io.EOF) ||
		errors.As(err, &response) && (response.Code == 0xC0000203 || response.Code == 0xC00000c9 || response.Code == 0xC000035c)
}

func smbCall[T any](ctx context.Context, s *SMB, run func(*smbConnection) (T, bool, error)) (T, error) {
	var zero T
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		c, err := s.acquire(ctx)
		if err != nil {
			return zero, err
		}
		value, stream, err := run(c)
		retry := smbDisconnected(err)
		if !stream {
			s.release(c, retry || ctx.Err() != nil)
		}
		if !retry || attempt != 0 {
			return value, err
		}
	}
}

func (s *SMB) location(name string) (share, filename string, err error) {
	name, err = CleanPath(name)
	if err != nil {
		return
	}
	share = s.cfg.Share
	if share == "" {
		share, name, _ = strings.Cut(name, "/")
	}
	if share == "" {
		return share, "", nil
	}
	if strings.Contains(share, ":") {
		return "", "", fs.ErrInvalid
	}
	filename = path.Join(s.cfg.Root, name)
	if filename == "." {
		filename = ""
	}
	if strings.Contains(filename, ":") {
		return "", "", fs.ErrInvalid
	}
	return share, strings.ReplaceAll(filename, "/", "\\"), nil
}

func (c *smbConnection) mount(ctx context.Context, name string) (*smb2.Share, error) {
	share := c.shares[name]
	if share == nil {
		var err error
		share, err = c.session.WithContext(ctx).Mount(name)
		if err != nil {
			return nil, err
		}
		share = share.WithContext(context.Background())
		c.shares[name] = share
	}
	return share.WithContext(ctx), nil
}

func (s *SMB) List(ctx context.Context, name string) ([]Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return nil, err
	}
	share, filename, err := s.location(name)
	if err != nil {
		return nil, err
	}
	return smbCall(ctx, s, func(c *smbConnection) ([]Entry, bool, error) {
		if share == "" {
			names, err := c.session.WithContext(ctx).ListSharenames()
			out := make([]Entry, 0, len(names))
			for _, n := range names {
				out = append(out, entry(s.ID(), n, true, 0, time.Time{}, ""))
			}
			return out, false, err
		}
		mounted, err := c.mount(ctx, share)
		if err != nil {
			return nil, false, err
		}
		rows, err := mounted.ReadDir(filename)
		if err != nil {
			return nil, false, err
		}
		out := make([]Entry, 0, len(rows))
		for _, row := range rows {
			out = append(out, fileEntry(s.ID(), path.Join(name, row.Name()), row))
		}
		return out, false, nil
	})
}

func (s *SMB) Stat(ctx context.Context, name string) (Entry, error) {
	name, err := CleanPath(name)
	if err != nil {
		return Entry{}, err
	}
	share, filename, err := s.location(name)
	if err != nil {
		return Entry{}, err
	}
	if share == "" {
		return entry(s.ID(), name, true, 0, time.Time{}, ""), nil
	}
	return smbCall(ctx, s, func(c *smbConnection) (Entry, bool, error) {
		mounted, err := c.mount(ctx, share)
		if err != nil {
			return Entry{}, false, err
		}
		if filename == "" {
			return entry(s.ID(), name, true, 0, time.Time{}, ""), false, nil
		}
		info, err := mounted.Stat(filename)
		if err != nil {
			return Entry{}, false, err
		}
		return fileEntry(s.ID(), name, info), false, nil
	})
}

type smbRange struct {
	*smb2.File
	release func(bool) error
}

func (r *smbRange) Close() error {
	err := r.File.Close()
	return errors.Join(err, r.release(smbDisconnected(err)))
}

func (s *SMB) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	share, filename, err := s.location(name)
	if err != nil || share == "" || filename == "" {
		return nil, 0, fs.ErrInvalid
	}
	type result struct {
		reader ReadSeekCloser
		size   int64
	}
	r, err := smbCall(ctx, s, func(c *smbConnection) (result, bool, error) {
		mounted, err := c.mount(ctx, share)
		if err != nil {
			return result{}, false, err
		}
		f, err := mounted.Open(filename)
		if err != nil {
			return result{}, false, err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return result{}, false, err
		}
		if !info.Mode().IsRegular() {
			f.Close()
			return result{}, false, os.ErrInvalid
		}
		n, err := rangeLength(info.Size(), offset, length)
		if err != nil {
			f.Close()
			return result{}, false, err
		}
		var once sync.Once
		stream := &smbRange{f, func(discard bool) (err error) {
			once.Do(func() { err = s.release(c, discard || ctx.Err() != nil) })
			return
		}}
		return result{&section{io.NewSectionReader(stream, offset, n), stream, offset, n}, info.Size()}, true, nil
	})
	return r.reader, r.size, err
}
