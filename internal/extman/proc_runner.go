package extman

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const driveIdleTimeout = 10 * time.Minute

type ProcessOptions struct {
	Executable                  string
	Args, Environment           []string
	Loopback                    bool
	IdleTimeout, StartupTimeout time.Duration
}

// ProcessRunner owns one independent process. Loopback extensions receive
// the chosen address in BEEPLAYER_LISTEN or through {listen}, {host}, {port}
// arguments. The executable must bind only to that address.
type ProcessRunner struct {
	opts    ProcessOptions
	mu      sync.Mutex
	current *process
	closed  bool
	stopped chan struct{}
}

type process struct {
	cmd      *exec.Cmd
	address  string
	done     chan struct{}
	leases   int
	idle     *time.Timer
	stopping bool
}

type ProcessLease struct {
	Address string
	runner  *ProcessRunner
	proc    *process
	once    sync.Once
}

func NewProcessRunner(opts ProcessOptions) (*ProcessRunner, error) {
	if !filepath.IsAbs(opts.Executable) {
		return nil, fs.ErrInvalid
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = driveIdleTimeout
	}
	if opts.StartupTimeout <= 0 {
		opts.StartupTimeout = 10 * time.Second
	}
	opts.Args = append([]string(nil), opts.Args...)
	opts.Environment = append([]string(nil), opts.Environment...)
	return &ProcessRunner{opts: opts, stopped: make(chan struct{})}, nil
}

func NewDriveRunner(opts ProcessOptions) (*ProcessRunner, error) {
	opts.Loopback = true
	return NewProcessRunner(opts)
}

func (r *ProcessRunner) Acquire(ctx context.Context) (*ProcessLease, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, fs.ErrClosed
		}
		p := r.current
		if p != nil && p.stopping {
			r.mu.Unlock()
			select {
			case <-p.done:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if p == nil {
			var err error
			p, err = r.start(ctx)
			if err != nil {
				r.mu.Unlock()
				return nil, err
			}
		}
		if p.idle != nil {
			p.idle.Stop()
			p.idle = nil
		}
		p.leases++
		r.mu.Unlock()
		return &ProcessLease{Address: p.address, runner: r, proc: p}, nil
	}
}

func (r *ProcessRunner) start(ctx context.Context) (*process, error) {
	info, err := os.Lstat(r.opts.Executable)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	var address string
	if r.opts.Loopback {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		address = listener.Addr().String()
		listener.Close()
	}
	_, port, _ := net.SplitHostPort(address)
	rewrite := strings.NewReplacer("{listen}", address, "{host}", "127.0.0.1", "{port}", port)
	args := make([]string, len(r.opts.Args))
	for i, arg := range r.opts.Args {
		args[i] = rewrite.Replace(arg)
	}
	cmd := exec.Command(r.opts.Executable, args...)
	cmd.Dir = filepath.Dir(r.opts.Executable)
	cmd.Env = append(os.Environ(), r.opts.Environment...)
	if address != "" {
		cmd.Env = append(cmd.Env, "BEEPLAYER_LISTEN="+address, "BEEPLAYER_PORT="+port)
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, address: address, done: make(chan struct{})}
	r.current = p
	go func() {
		_ = cmd.Wait()
		close(p.done)
		r.mu.Lock()
		defer r.mu.Unlock()
		if p.idle != nil {
			p.idle.Stop()
		}
		if r.current == p {
			r.current = nil
		}
	}()
	if address != "" {
		if err = waitForLoopback(ctx, address, p.done, r.opts.StartupTimeout); err != nil {
			r.stopLocked(p)
			return nil, err
		}
	}
	return p, nil
}

func waitForLoopback(ctx context.Context, address string, done <-chan struct{}, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return errors.New("extension process exited before opening its loopback port")
		case <-ticker.C:
			probe, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
			conn, err := netutil.DirectDialer().DialContext(probe, "tcp4", address)
			cancel()
			if err == nil {
				conn.Close()
				return nil
			}
		}
	}
}

func (r *ProcessRunner) stopLocked(p *process) {
	if p.stopping {
		return
	}
	p.stopping = true
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	_ = p.cmd.Process.Kill()
}

func (l *ProcessLease) Close() error {
	l.once.Do(func() {
		r, p := l.runner, l.proc
		r.mu.Lock()
		defer r.mu.Unlock()
		p.leases--
		if p.leases == 0 && r.current == p && !p.stopping {
			var idle *time.Timer
			idle = time.AfterFunc(r.opts.IdleTimeout, func() {
				r.mu.Lock()
				defer r.mu.Unlock()
				if r.current == p && p.leases == 0 && p.idle == idle {
					r.stopLocked(p)
				}
			})
			p.idle = idle
		}
	})
	return nil
}

func (r *ProcessRunner) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		<-r.stopped
		return nil
	}
	r.closed = true
	p := r.current
	if p != nil {
		r.stopLocked(p)
	}
	r.mu.Unlock()
	if p != nil {
		<-p.done
	}
	close(r.stopped)
	return nil
}

type driveMount struct {
	runner *ProcessRunner
	cfg    vfs.WebDAVConfig
	root   string
}

func MountWebDAV(runner *ProcessRunner, cfg vfs.WebDAVConfig, root string) (vfs.Provider, error) {
	if runner == nil || !runner.opts.Loopback || cfg.URL != "" {
		return nil, fs.ErrInvalid
	}
	clean, err := vfs.CleanPath(root)
	if err != nil {
		return nil, err
	}
	return &driveMount{runner, cfg, clean}, nil
}

func (d *driveMount) ID() string           { return d.cfg.ID }
func (d *driveMount) Kind() vfs.SourceKind { return vfs.SourcePlugin }

// The runner can be shared by more than one mount. Its owner closes it.
func (d *driveMount) Close() error { return nil }

func (d *driveMount) connect(ctx context.Context) (*vfs.WebDAV, *ProcessLease, error) {
	lease, err := d.runner.Acquire(ctx)
	if err != nil {
		return nil, nil, err
	}
	host, port, err := net.SplitHostPort(lease.Address)
	if portNumber, e := strconv.Atoi(port); err != nil || e != nil || portNumber <= 0 || host != "127.0.0.1" {
		lease.Close()
		return nil, nil, fs.ErrInvalid
	}
	cfg := d.cfg
	u := url.URL{Scheme: "http", Host: lease.Address}
	if d.root != "" {
		u.Path = "/" + d.root
	}
	cfg.URL = u.String()
	provider, err := vfs.NewWebDAV(cfg)
	if err != nil {
		lease.Close()
		return nil, nil, err
	}
	return provider, lease, nil
}

func (d *driveMount) List(ctx context.Context, name string) ([]vfs.Entry, error) {
	provider, lease, err := d.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer lease.Close()
	defer provider.Close()
	return provider.List(ctx, name)
}

func (d *driveMount) Stat(ctx context.Context, name string) (vfs.Entry, error) {
	provider, lease, err := d.connect(ctx)
	if err != nil {
		return vfs.Entry{}, err
	}
	defer lease.Close()
	defer provider.Close()
	return provider.Stat(ctx, name)
}

type mountStream struct {
	vfs.ReadSeekCloser
	provider *vfs.WebDAV
	lease    *ProcessLease
}

func (s *mountStream) Close() error {
	return errors.Join(s.ReadSeekCloser.Close(), s.provider.Close(), s.lease.Close())
}

func (d *driveMount) OpenRange(ctx context.Context, name string, offset, length int64) (vfs.ReadSeekCloser, int64, error) {
	provider, lease, err := d.connect(ctx)
	if err != nil {
		return nil, 0, err
	}
	stream, size, err := provider.OpenRange(ctx, name, offset, length)
	if err != nil {
		provider.Close()
		lease.Close()
		return nil, size, err
	}
	return &mountStream{stream, provider, lease}, size, nil
}
