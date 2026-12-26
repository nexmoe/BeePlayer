package vfs

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/textproto"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/netutil"
)

type FTPConfig struct {
	ID, Address, Root, Username, Password string
	ExplicitTLS                           bool
	TLSConfig                             *tls.Config
}

type FTP struct {
	cfg    FTPConfig
	mu     sync.Mutex
	live   map[net.Conn]bool
	closed bool
}

func NewFTP(cfg FTPConfig) (*FTP, error) {
	var err error
	cfg.Address, err = protocolAddress(cfg.Address, "21")
	if err != nil {
		return nil, err
	}
	if _, err := CleanPath(cfg.Root); err != nil {
		return nil, err
	}
	if strings.ContainsAny(cfg.Root+cfg.Username+cfg.Password, "\r\n\x00") {
		return nil, fs.ErrInvalid
	}
	if cfg.Username == "" {
		cfg.Username = "anonymous"
	}
	if cfg.ExplicitTLS {
		if cfg.TLSConfig == nil {
			cfg.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		} else {
			cfg.TLSConfig = cfg.TLSConfig.Clone()
		}
		if cfg.TLSConfig.ServerName == "" {
			cfg.TLSConfig.ServerName, _, _ = net.SplitHostPort(cfg.Address)
		}
	}
	return &FTP{cfg: cfg, live: make(map[net.Conn]bool)}, nil
}

func (f *FTP) ID() string       { return f.cfg.ID }
func (f *FTP) Kind() SourceKind { return SourceFTP }

func (f *FTP) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	var err error
	for conn := range f.live {
		err = errors.Join(err, conn.Close())
	}
	clear(f.live)
	return err
}

type idleDeadlineConn struct{ net.Conn }

func (c idleDeadlineConn) Read(p []byte) (int, error) {
	c.SetReadDeadline(time.Now().Add(30 * time.Second))
	return c.Conn.Read(p)
}

func (c idleDeadlineConn) Write(p []byte) (int, error) {
	c.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return c.Conn.Write(p)
}

type ftpClient struct {
	provider *FTP
	ctx      context.Context
	control  *textproto.Conn
	peer     string
	cleanup  func()
}

type ftpSocket struct {
	net.Conn
	release func() error
}

func (c ftpSocket) Close() error { return c.release() }

func (f *FTP) dial(ctx context.Context, address string) (net.Conn, error) {
	conn, err := netutil.DirectDialer().DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		conn.Close()
		return nil, fs.ErrClosed
	}
	f.live[conn] = true
	f.mu.Unlock()
	var once sync.Once
	release := func() error {
		var err error
		once.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.live[conn] {
				delete(f.live, conn)
				err = conn.Close()
			}
		})
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = release() })
	return ftpSocket{idleDeadlineConn{conn}, func() error { stop(); return release() }}, nil
}

func (f *FTP) connect(ctx context.Context) (*ftpClient, error) {
	socket, err := f.dial(ctx, f.cfg.Address)
	if err != nil {
		return nil, err
	}
	peer, _, _ := net.SplitHostPort(socket.RemoteAddr().String())
	c := &ftpClient{provider: f, ctx: ctx, peer: peer, control: textproto.NewConn(socket), cleanup: func() { _ = socket.Close() }}
	fail := func(err error) (*ftpClient, error) { c.cleanup(); return nil, err }
	if _, err = c.expect(220); err != nil {
		return fail(err)
	}
	if f.cfg.ExplicitTLS {
		if _, err = c.command(234, "AUTH TLS"); err != nil {
			return fail(err)
		}
		secured := tls.Client(socket, f.cfg.TLSConfig)
		if err := secured.HandshakeContext(ctx); err != nil {
			return fail(err)
		}
		c.control = textproto.NewConn(secured)
	}
	if err = c.control.PrintfLine("USER %s", f.cfg.Username); err != nil {
		return fail(err)
	}
	code, _, err := c.response()
	if err != nil {
		return fail(err)
	}
	switch code {
	case 230:
	case 331:
		if _, err = c.command(230, "PASS "+f.cfg.Password); err != nil {
			return fail(err)
		}
	default:
		return fail(ftpStatus(code))
	}
	if f.cfg.ExplicitTLS {
		if _, err = c.command(200, "PBSZ 0"); err != nil {
			return fail(err)
		}
		if _, err = c.command(200, "PROT P"); err != nil {
			return fail(err)
		}
	}
	if _, err = c.command(200, "TYPE I"); err != nil {
		return fail(err)
	}
	// UTF-8 is also the default on modern servers that do not implement OPTS.
	if err := c.control.PrintfLine("OPTS UTF8 ON"); err != nil {
		return fail(err)
	}
	if _, _, err := c.response(); err != nil {
		return fail(err)
	}
	return c, nil
}

type ftpStatus int

func (s ftpStatus) Error() string { return fmt.Sprintf("FTP status %d", int(s)) }

func (c *ftpClient) response() (int, string, error) {
	code, message, err := c.control.ReadResponse(0)
	if err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) {
			return 0, "", ftpStatus(reply.Code)
		}
		var protocol textproto.ProtocolError
		if errors.As(err, &protocol) {
			return 0, "", errors.New("invalid FTP response")
		}
		return 0, "", err
	}
	return code, message, nil
}

func (c *ftpClient) expect(wanted ...int) (string, error) {
	code, message, err := c.response()
	if err != nil {
		return "", err
	}
	for _, k := range wanted {
		if k == code {
			return message, nil
		}
	}
	return "", ftpStatus(code)
}

func (c *ftpClient) command(code int, command string) (string, error) {
	if err := c.control.PrintfLine("%s", command); err != nil {
		return "", err
	}
	return c.expect(code)
}

var (
	pasvNumbers    = regexp.MustCompile(`\(([0-9]{1,3}(?:,[0-9]{1,3}){5})\)`)
	unixFTPListing = regexp.MustCompile(`^([d-])[rwxstST-]{9}[+@.]?\s+\d+\s+\S+\s+\S+\s+(\d+)\s+([A-Za-z]{3})\s+(\d{1,2})\s+([0-9:]+)\s+(.*)$`)
	dosFTPListing  = regexp.MustCompile(`(?i)^(\d{2}-\d{2}-\d{2,4})\s+(\d{2}:\d{2}[AP]M)\s+(<DIR>|\d+)\s+(.*)$`)
)

func (c *ftpClient) data(command string, offset int64) (net.Conn, error) {
	reply, err := c.command(227, "PASV")
	if err != nil {
		return nil, err
	}
	found := pasvNumbers.FindStringSubmatch(reply)
	if len(found) != 2 {
		return nil, errors.New("invalid FTP PASV response")
	}
	var tuple [6]int
	for i, piece := range strings.Split(found[1], ",") {
		value, err := strconv.Atoi(piece)
		if err != nil || value > 255 {
			return nil, errors.New("invalid FTP PASV port")
		}
		tuple[i] = value
	}
	port := tuple[4]*256 + tuple[5]
	if port == 0 {
		return nil, errors.New("invalid FTP PASV port")
	}
	// Pin data connections to the control peer to prevent FTP bounce.
	data, err := c.provider.dial(c.ctx, net.JoinHostPort(c.peer, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	fail := func(err error) (net.Conn, error) { data.Close(); return nil, err }
	if offset > 0 {
		if _, err := c.command(350, "REST "+strconv.FormatInt(offset, 10)); err != nil {
			return fail(err)
		}
	}
	if err := c.control.PrintfLine("%s", command); err != nil {
		return fail(err)
	}
	if _, err := c.expect(125, 150); err != nil {
		return fail(err)
	}
	if c.provider.cfg.ExplicitTLS {
		return tls.Client(data, c.provider.cfg.TLSConfig), nil
	}
	return data, nil
}

func (c *ftpClient) dataDone() error {
	_, err := c.expect(226, 250)
	return err
}

type ftpInfo struct {
	name     string
	size     int64
	modified time.Time
	dir      bool
}

func ftpTime(raw string) time.Time {
	modified, _ := time.Parse("20060102150405", strings.TrimSpace(raw))
	return modified
}

func ftpFacts(line string) (ftpInfo, bool) {
	facts, name, ok := strings.Cut(strings.TrimLeft(line, " \t"), " ")
	if !ok || name == "" {
		return ftpInfo{}, false
	}
	info := ftpInfo{name: name, size: -1}
	kind := ""
	for fact := range strings.SplitSeq(facts, ";") {
		key, value, _ := strings.Cut(fact, "=")
		switch strings.ToLower(key) {
		case "type":
			kind = strings.ToLower(value)
		case "size":
			if size, err := strconv.ParseInt(value, 10, 64); err == nil && size >= 0 {
				info.size = size
			}
		case "modify":
			info.modified = ftpTime(value)
		}
	}
	info.dir = kind == "dir"
	if info.dir {
		info.size = 0
	}
	return info, kind == "dir" || kind == "file"
}

func ftpListLine(line string, now time.Time) (ftpInfo, bool) {
	if row := unixFTPListing.FindStringSubmatch(line); row != nil {
		size, _ := strconv.ParseInt(row[2], 10, 64)
		date := row[3] + " " + row[4] + " "
		var modified time.Time
		if strings.Contains(row[5], ":") {
			modified, _ = time.Parse("Jan 2 2006 15:04", date+strconv.Itoa(now.Year())+" "+row[5])
			if modified.After(now.Add(24 * time.Hour)) {
				modified = modified.AddDate(-1, 0, 0)
			}
		} else {
			modified, _ = time.Parse("Jan 2 2006", date+row[5])
		}
		return ftpInfo{row[6], size, modified, row[1] == "d"}, true
	}
	if row := dosFTPListing.FindStringSubmatch(line); row != nil {
		dateFormat := "01-02-06 03:04PM"
		if len(row[1]) == 10 {
			dateFormat = "01-02-2006 03:04PM"
		}
		modified, _ := time.Parse(dateFormat, row[1]+" "+strings.ToUpper(row[2]))
		size, _ := strconv.ParseInt(row[3], 10, 64)
		return ftpInfo{row[4], size, modified, strings.EqualFold(row[3], "<DIR>")}, true
	}
	return ftpInfo{}, false
}

func ftpChild(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\r\n\x00")
}

func (c *ftpClient) list(remote string) ([]ftpInfo, error) {
	data, err := c.data(ftpPathCommand("MLSD", remote), 0)
	machine := err == nil
	if err != nil {
		var status ftpStatus
		if !errors.As(err, &status) || status < 400 {
			return nil, err
		}
		data, err = c.data(ftpPathCommand("LIST", remote), 0)
		if err != nil {
			return nil, err
		}
	}
	defer data.Close()
	var rows []ftpInfo
	scanner := bufio.NewScanner(data)
	now := time.Now().UTC()
	for scanner.Scan() {
		var row ftpInfo
		var ok bool
		if machine {
			row, ok = ftpFacts(scanner.Text())
		} else {
			row, ok = ftpListLine(scanner.Text(), now)
		}
		if ok && ftpChild(row.name) {
			rows = append(rows, row)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	data.Close()
	return rows, c.dataDone()
}

func ftpPathCommand(method, name string) string {
	if name == "" || name == "." {
		return method
	}
	return method + " " + name
}

func (f *FTP) location(name string) (string, string, error) {
	clean, err := CleanPath(name)
	if err != nil || strings.ContainsAny(clean, "\r\n") {
		return "", "", fs.ErrInvalid
	}
	return clean, path.Join(f.cfg.Root, clean), nil
}

func (f *FTP) entry(name string, row ftpInfo) Entry {
	tag := ""
	if !row.modified.IsZero() {
		tag = fmt.Sprintf("stat:%d:%d", row.size, row.modified.UnixNano())
	}
	return entry(f.ID(), name, row.dir, row.size, row.modified, tag)
}

func (f *FTP) List(ctx context.Context, name string) ([]Entry, error) {
	clean, remote, err := f.location(name)
	if err != nil {
		return nil, err
	}
	client, err := f.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer client.cleanup()
	rows, err := client.list(remote)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows))
	for _, row := range rows {
		out = append(out, f.entry(path.Join(clean, row.name), row))
	}
	return out, nil
}

func (f *FTP) stat(client *ftpClient, clean, remote string) (Entry, error) {
	if clean == "" {
		return entry(f.ID(), "", true, 0, time.Time{}, ""), nil
	}
	message, err := client.command(250, "MLST "+remote)
	if err == nil {
		for line := range strings.SplitSeq(message, "\n") {
			if row, ok := ftpFacts(line); ok {
				return f.entry(clean, row), nil
			}
		}
	}
	if size, err := client.command(213, "SIZE "+remote); err == nil {
		if length, err := strconv.ParseInt(strings.TrimSpace(size), 10, 64); err == nil && length >= 0 {
			modified, _ := client.command(213, "MDTM "+remote)
			return f.entry(clean, ftpInfo{size: length, modified: ftpTime(modified)}), nil
		}
	}
	rows, err := client.list(path.Dir(remote))
	if err != nil {
		return Entry{}, err
	}
	for _, row := range rows {
		if row.name == path.Base(clean) {
			return f.entry(clean, row), nil
		}
	}
	return Entry{}, fs.ErrNotExist
}

func (f *FTP) Stat(ctx context.Context, name string) (Entry, error) {
	clean, remote, err := f.location(name)
	if err != nil {
		return Entry{}, err
	}
	client, err := f.connect(ctx)
	if err != nil {
		return Entry{}, err
	}
	defer client.cleanup()
	return f.stat(client, clean, remote)
}

type ftpBody struct {
	net.Conn
	client  *ftpClient
	partial bool
}

func (b *ftpBody) Close() error {
	defer b.client.cleanup()
	err := b.Conn.Close()
	if b.partial {
		return err
	}
	return errors.Join(err, b.client.dataDone())
}

func (f *FTP) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	clean, remote, err := f.location(name)
	if err != nil || clean == "" {
		return nil, 0, fs.ErrInvalid
	}
	return newRangeStream(offset, length, func(start, count int64) (io.ReadCloser, int64, int64, error) {
		client, err := f.connect(ctx)
		if err != nil {
			return nil, 0, 0, err
		}
		fail := func(err error) (io.ReadCloser, int64, int64, error) { client.cleanup(); return nil, 0, 0, err }
		info, err := f.stat(client, clean, remote)
		if err != nil {
			return fail(err)
		}
		if info.IsDir {
			return fail(fs.ErrInvalid)
		}
		if info.Size >= 0 {
			count, err = rangeLength(info.Size, start, count)
			if err != nil {
				return fail(err)
			}
		}
		if count == 0 {
			client.cleanup()
			return io.NopCloser(strings.NewReader("")), info.Size, 0, nil
		}
		data, err := client.data("RETR "+remote, start)
		if err != nil {
			return fail(err)
		}
		partial := count >= 0 && (info.Size < 0 || count < info.Size-start)
		return &ftpBody{data, client, partial}, info.Size, count, nil
	})
}
