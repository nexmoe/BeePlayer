package nfs3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	portmapProgram = 100000
	mountProgram   = 100005
	nfsProgram     = 100003
	typeFile       = 1
	typeDirectory  = 2
)

type Config struct {
	Host, Export                       string
	PortmapperPort, MountPort, NFSPort uint16
	MachineName                        string
	UID, GID                           uint32
	Groups                             []uint32
}

type Client struct {
	rpc  *rpcClient
	root []byte
	auth authSys
}

type Info struct {
	Name                string
	Size                int64
	IsDir, IsRegular    bool
	ModTime, ChangeTime time.Time
}

type node struct {
	handle []byte
	info   Info
}

func Dial(ctx context.Context, cfg Config) (*Client, error) {
	if cfg.Host == "" || !strings.HasPrefix(cfg.Export, "/") || len(cfg.Export) > 1024 ||
		strings.ContainsRune(cfg.Export, 0) || len(cfg.MachineName) > 255 || len(cfg.Groups) > 16 {
		return nil, fs.ErrInvalid
	}
	if cfg.MachineName == "" {
		cfg.MachineName = "BeePlayer"
	}
	if cfg.PortmapperPort == 0 {
		cfg.PortmapperPort = 111
	}
	if cfg.NFSPort == 0 {
		cfg.NFSPort = 2049
	}
	address := func(port uint16) string {
		return net.JoinHostPort(strings.Trim(cfg.Host, "[]"), strconv.Itoa(int(port)))
	}
	if cfg.MountPort == 0 {
		rpc := newRPC(address(cfg.PortmapperPort))
		var args encoder
		for _, v := range []uint32{mountProgram, 3, 6, 0} {
			args.u32(v)
		}
		reply, err := rpc.call(ctx, portmapProgram, 2, 3, nil, args)
		rpc.Close()
		if err != nil {
			return nil, err
		}
		port := reply.u32()
		if reply.err != nil || port == 0 || port > 65535 {
			return nil, errors.New("NFSv3 TCP mount service unavailable")
		}
		cfg.MountPort = uint16(port)
	}
	auth := authSys{cfg.MachineName, cfg.UID, cfg.GID, append([]uint32(nil), cfg.Groups...)}
	mount := newRPC(address(cfg.MountPort))
	var args encoder
	args.text(cfg.Export)
	reply, err := mount.call(ctx, mountProgram, 3, 1, &auth, args)
	mount.Close()
	if err != nil {
		return nil, err
	}
	if err := nfsStatus(reply); err != nil {
		return nil, err
	}
	handle := reply.opaque(64)
	count := reply.u32()
	if len(handle) == 0 || count > 64 {
		return nil, errXDR
	}
	var sys bool
	for i := uint32(0); i < count; i++ {
		sys = reply.u32() == 1 || sys
	}
	if reply.err != nil {
		return nil, reply.err
	}
	if !sys {
		return nil, errors.New("NFS export does not accept AUTH_SYS")
	}
	return &Client{newRPC(address(cfg.NFSPort)), handle, auth}, nil
}

func (c *Client) Close() error { return c.rpc.Close() }

func nfsStatus(x *decoder) error {
	status := x.u32()
	if x.err != nil {
		return x.err
	}
	switch status {
	case 0:
		return nil
	case 1, 13:
		return fs.ErrPermission
	case 2, 70:
		return fs.ErrNotExist
	case 17:
		return fs.ErrExist
	case 20, 21, 22, 63:
		return fs.ErrInvalid
	default:
		return fmt.Errorf("NFSv3 status %d", status)
	}
}

func (c *Client) call(ctx context.Context, proc uint32, args encoder) (*decoder, error) {
	x, err := c.rpc.call(ctx, nfsProgram, 3, proc, &c.auth, args)
	if err != nil {
		return nil, err
	}
	if err := nfsStatus(x); err != nil {
		return nil, err
	}
	return x, nil
}

func attrs(x *decoder) Info {
	kind := x.u32()
	for range 4 {
		x.u32()
	} // mode, nlink, uid, gid
	size := x.u64()
	x.take(32) // used, specdata, fsid, fileid
	x.take(8)  // atime
	modified := nfsTime(x)
	changed := nfsTime(x)
	if size > math.MaxInt64 {
		x.err = errXDR
	}
	return Info{Size: int64(size), IsDir: kind == typeDirectory, IsRegular: kind == typeFile, ModTime: modified, ChangeTime: changed}
}

func nfsTime(x *decoder) time.Time {
	sec, nsec := x.u32(), x.u32()
	if nsec >= 1e9 {
		x.err = errXDR
	}
	return time.Unix(int64(sec), int64(nsec)).UTC()
}

func postAttrs(x *decoder) (Info, bool) {
	if !x.boolean() {
		return Info{}, false
	}
	return attrs(x), true
}

func (c *Client) getattr(ctx context.Context, handle []byte) (Info, error) {
	var args encoder
	args.opaque(handle)
	x, err := c.call(ctx, 1, args)
	if err != nil {
		return Info{}, err
	}
	info := attrs(x)
	return info, x.err
}

func validComponent(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 && !strings.ContainsAny(name, "/\\\x00")
}

func (c *Client) lookup(ctx context.Context, dir []byte, name string) (node, error) {
	var args encoder
	args.opaque(dir)
	args.text(name)
	x, err := c.call(ctx, 3, args)
	if err != nil {
		return node{}, err
	}
	handle := x.opaque(64)
	info, present := postAttrs(x)
	postAttrs(x)
	if x.err != nil || len(handle) == 0 {
		return node{}, errXDR
	}
	if !present {
		info, err = c.getattr(ctx, handle)
	}
	info.Name = name
	return node{handle, info}, err
}

func (c *Client) resolve(ctx context.Context, name string) (node, error) {
	if name == "" {
		info, err := c.getattr(ctx, c.root)
		return node{c.root, info}, err
	}
	current := node{handle: c.root}
	var err error
	for part := range strings.SplitSeq(name, "/") {
		if !validComponent(part) {
			return node{}, fs.ErrInvalid
		}
		current, err = c.lookup(ctx, current.handle, part)
		if err != nil {
			return node{}, err
		}
	}
	return current, nil
}

func (c *Client) Stat(ctx context.Context, name string) (Info, error) {
	target, err := c.resolve(ctx, name)
	return target.info, err
}

func (c *Client) List(ctx context.Context, name string) ([]Info, error) {
	dir, err := c.resolve(ctx, name)
	if err != nil {
		return nil, err
	}
	if !dir.info.IsDir {
		return nil, fs.ErrInvalid
	}
	var out []Info
	var cookie uint64
	var verifier [8]byte
	visited := make(map[uint64]bool)
	for {
		var args encoder
		args.opaque(dir.handle)
		args.u64(cookie)
		args.fixed(verifier[:])
		args.u32(32768)  // directory data
		args.u32(131072) // complete response cap requested from server
		x, err := c.call(ctx, 17, args)
		if err != nil {
			return nil, err
		}
		postAttrs(x)
		nextVerifier := x.fixed(8)
		if cookie != 0 && !bytes.Equal(nextVerifier, verifier[:]) {
			return nil, errors.New("NFS directory changed during listing")
		}
		copy(verifier[:], nextVerifier)
		for x.boolean() {
			x.u64() // fileid
			child := x.text(255)
			cookie = x.u64()
			info, present := postAttrs(x)
			if x.boolean() {
				x.opaque(64)
			}
			if x.err != nil {
				return nil, x.err
			}
			if !validComponent(child) {
				continue
			}
			if !present {
				n, err := c.lookup(ctx, dir.handle, child)
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if err != nil {
					return nil, err
				}
				info = n.info
			}
			if info.IsDir || info.IsRegular {
				info.Name = child
				out = append(out, info)
			}
		}
		eof := x.boolean()
		if x.err != nil {
			return nil, x.err
		}
		if eof {
			return out, nil
		}
		if cookie == 0 || visited[cookie] {
			return nil, errors.New("NFS directory cookie did not advance")
		}
		visited[cookie] = true
	}
}

type File struct {
	ctx    context.Context
	client *Client
	node   node
}

func (c *Client) Open(ctx context.Context, name string) (*File, Info, error) {
	n, err := c.resolve(ctx, name)
	if err != nil {
		return nil, Info{}, err
	}
	if !n.info.IsRegular {
		return nil, Info{}, fs.ErrInvalid
	}
	n.info.Name = path.Base(name)
	return &File{ctx, c, n}, n.info, nil
}

func (f *File) Close() error { return nil }

func (f *File) ReadAt(b []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, fs.ErrInvalid
	}
	var done int
	for len(b) > 0 {
		var args encoder
		args.opaque(f.node.handle)
		args.u64(uint64(offset))
		count := min(len(b), 128<<10)
		args.u32(uint32(count))
		x, err := f.client.call(f.ctx, 6, args)
		if err != nil {
			return done, err
		}
		postAttrs(x)
		n := x.u32()
		eof := x.boolean()
		data := x.opaque(uint32(count))
		if x.err != nil || int(n) != len(data) {
			return done, errXDR
		}
		copy(b, data)
		b = b[len(data):]
		done += len(data)
		offset += int64(len(data))
		if len(b) == 0 {
			return done, nil
		}
		if eof {
			return done, io.EOF
		}
		if n == 0 {
			return done, io.ErrNoProgress
		}
	}
	return done, nil
}
