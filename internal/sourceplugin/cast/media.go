package cast

import (
	"crypto/rand"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Only local, playable files and direct network URLs qualify. A receiver
// cannot access BeePlayer's private loopback streams or the user's credentials.
func mediaLocation(raw string) (file string, remote *url.URL, err error) {
	if filepath.IsAbs(raw) {
		return raw, nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return "", nil, fs.ErrInvalid
	}
	switch u.Scheme {
	case "file":
		if u.Host != "" && u.Host != "localhost" {
			return "", nil, fs.ErrInvalid
		}
		file := u.Path
		if runtime.GOOS == "windows" {
			file = strings.TrimPrefix(file, "/")
		}
		return file, nil, nil
	case "http", "https":
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		ip, _ := netip.ParseAddr(host)
		if host != "" && host != "localhost" && !strings.HasSuffix(host, ".localhost") && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsLinkLocalUnicast() {
			return "", u, nil
		}
	}
	return "", nil, fs.ErrInvalid
}

func prepare(m Media, receiver netip.Addr) (Media, func(), error) {
	file, remote, err := mediaLocation(m.URL)
	if err != nil {
		return Media{}, nil, err
	}
	if remote != nil {
		m.MIME = mediaType(remote.Path)
		if strings.EqualFold(filepath.Ext(remote.Path), ".m3u8") {
			m.MIME = "application/vnd.apple.mpegurl"
		}
		if m.MIME == "" {
			m.MIME = "video/mp4"
		}
		return m, func() {}, nil
	}
	if !filepath.IsAbs(file) || strings.HasPrefix(filepath.ToSlash(file), "//") {
		return Media{}, nil, fs.ErrInvalid
	}
	m.MIME = mediaType(file)
	if m.MIME == "" {
		return Media{}, nil, fs.ErrInvalid
	}
	before, err := os.Lstat(file)
	if err != nil || !before.Mode().IsRegular() {
		return Media{}, nil, fs.ErrInvalid
	}
	f, err := os.Open(file)
	if err != nil {
		return Media{}, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) {
		f.Close()
		return Media{}, nil, fs.ErrInvalid
	}
	local, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(receiver, 9)))
	if err != nil {
		f.Close()
		return Media{}, nil, err
	}
	ip := local.LocalAddr().(*net.UDPAddr).IP
	local.Close()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip})
	if err != nil {
		f.Close()
		return Media{}, nil, err
	}
	path := "/" + rand.Text() + filepath.Ext(file)
	m.URL = (&url.URL{Scheme: "http", Host: ln.Addr().String(), Path: path}).String()
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 32 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			remote, err := netip.ParseAddrPort(r.RemoteAddr)
			if err != nil || remote.Addr().Unmap() != receiver.Unmap() || r.URL.Path != path || (r.Method != "GET" && r.Method != "HEAD") {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", m.MIME)
			w.Header().Set("transferMode.dlna.org", "Streaming")
			w.Header().Set("contentFeatures.dlna.org", "DLNA.ORG_OP=01;DLNA.ORG_CI=0")
			// Each request gets its own seek cursor. A replaced path cannot
			// switch playback to a second file while the URL is live.
			http.ServeContent(w, r, "media", info.ModTime(), io.NewSectionReader(f, 0, info.Size()))
		}),
	}
	go server.Serve(ln)
	return m, func() { _ = server.Close(); _ = f.Close() }, nil
}

func mediaType(file string) string {
	ext := strings.ToLower(filepath.Ext(file))
	switch ext {
	case ".m3u", ".m3u8", ".pls":
		return ""
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mkv":
		return "video/x-matroska"
	case ".ts", ".m2ts":
		return "video/mp2t"
	case ".mov":
		return "video/quicktime"
	case ".avi":
		return "video/x-msvideo"
	case ".mp3":
		return "audio/mpeg"
	case ".flac":
		return "audio/flac"
	case ".m4a":
		return "audio/mp4"
	}
	typ, _, _ := strings.Cut(mime.TypeByExtension(ext), ";")
	if strings.HasPrefix(typ, "audio/") || strings.HasPrefix(typ, "video/") {
		return typ
	}
	return ""
}
