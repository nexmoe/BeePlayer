package tvcontrol

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"errors"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	pairLifetime = 5 * time.Minute
	pairPrefix   = "/pair/"
	maxFormBytes = 16 << 10
)

type SourceProtocol string

const (
	SourceSMB      SourceProtocol = "smb"
	SourceWebDAV   SourceProtocol = "webdav"
	SourceS3       SourceProtocol = "s3"
	SourceEmby     SourceProtocol = "emby"
	SourceJellyfin SourceProtocol = "jellyfin"
	SourcePlex     SourceProtocol = "plex"
)

// MediaSource is the submitted source configuration. S3 uses Username and
// Password for the access key ID and secret, and Token for an optional session token.
type MediaSource struct {
	Protocol SourceProtocol
	Name     string
	URL      string
	Username string
	Password string
	Token    string
	Bucket   string
	Region   string
}

// LANPairCallbacks connect the companion page to the TV app. Callbacks may run
// concurrently. DiagnosticLogs returns a reader the server closes after use.
type LANPairCallbacks struct {
	AddSource      func(context.Context, MediaSource) error
	Cast           func(context.Context, string) error
	DiagnosticLogs func(context.Context) (io.ReadCloser, error)
}

// PairingInfo is a session snapshot for the modal. QR is indexed by row then
// column, with dark modules set to true and a four-module quiet zone included.
type PairingInfo struct {
	URL       string
	QR        [][]bool
	ExpiresAt time.Time
}

type lanPairSession struct {
	info     PairingInfo
	token    string
	listener net.Listener
	server   *http.Server
	cancel   context.CancelFunc
}

type LANPairServer struct {
	mu        sync.Mutex
	callbacks LANPairCallbacks
	session   *lanPairSession
	now       func() time.Time
	address   func() (netip.Addr, error)
}

func NewLANPairServer(callbacks LANPairCallbacks) *LANPairServer {
	return &LANPairServer{callbacks: callbacks, now: time.Now, address: bestLANIPv4}
}

// Start opens an ephemeral IPv4 listener. While a session is valid, repeated
// calls return its pairing info. Starting again after expiry creates a new session.
func (s *LANPairServer) Start() (PairingInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.session != nil {
		if s.now().Before(s.session.info.ExpiresAt) {
			return s.session.info.clone(), nil
		}
		_ = s.closeSession()
	}
	address, err := s.address()
	if err != nil {
		return PairingInfo{}, err
	}
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		return PairingInfo{}, err
	}
	var secret [16]byte
	if _, err := rand.Read(secret[:]); err != nil {
		_ = listener.Close()
		return PairingInfo{}, err
	}
	token := hex.EncodeToString(secret[:])
	host := net.JoinHostPort(address.String(), strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
	pairURL := "http://" + host + pairPrefix + token + "/"
	qr, err := pairingQR(pairURL)
	if err != nil {
		_ = listener.Close()
		return PairingInfo{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	session := &lanPairSession{
		info:     PairingInfo{URL: pairURL, QR: qr, ExpiresAt: s.now().Add(pairLifetime)},
		token:    token,
		listener: listener,
		cancel:   cancel,
	}
	session.server = &http.Server{
		Handler:           http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.serve(session, w, r) }),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	s.session = session
	go func() {
		_ = session.server.Serve(listener)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.session == session {
			_ = s.closeSession()
		}
	}()
	return session.info.clone(), nil
}

// Close stops serving the pairing URL and cancels any active request contexts.
func (s *LANPairServer) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeSession()
}

func (s *LANPairServer) closeSession() error {
	session := s.session
	if session == nil {
		return nil
	}
	s.session = nil
	session.cancel()
	err := session.server.Close()
	_ = session.listener.Close()
	return err
}

func (p PairingInfo) clone() PairingInfo {
	p.QR = slices.Clone(p.QR)
	for row := range p.QR {
		p.QR[row] = slices.Clone(p.QR[row])
	}
	return p
}

func bestLANIPv4() (netip.Addr, error) {
	// A UDP connect selects a routing-table source address without sending packets.
	var routeIP netip.Addr
	probe, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 9})
	if err == nil {
		routeIP = probe.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
		_ = probe.Close()
	}

	interfaces, err := net.Interfaces()
	var best netip.Addr
	var bestScore int
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, address := range addresses {
			prefix, parseErr := netip.ParsePrefix(address.String())
			if parseErr != nil {
				continue
			}
			ip := prefix.Addr().Unmap()
			if !usableLANIPv4(ip) {
				continue
			}
			score := 1
			if ip.IsPrivate() {
				score += 4
			}
			if iface.Flags&net.FlagBroadcast != 0 {
				score += 2
			}
			if ip == routeIP {
				score += 8
			}
			if ip.IsLinkLocalUnicast() {
				score = 1
			}
			if score > bestScore {
				best, bestScore = ip, score
			}
		}
	}
	if best.IsValid() {
		return best, nil
	}
	if usableLANIPv4(routeIP) {
		return routeIP, nil
	}
	if err != nil {
		return netip.Addr{}, err
	}
	return netip.Addr{}, errors.New("no LAN IPv4 address found")
}

func usableLANIPv4(ip netip.Addr) bool {
	return ip.Is4() && !ip.IsLoopback() && (ip.IsGlobalUnicast() || ip.IsLinkLocalUnicast())
}

//go:embed lan_pair.html
var pairHTML string

var pairPage = template.Must(template.New("pair").Parse(pairHTML))

func (s *LANPairServer) serve(session *lanPairSession, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")

	path, ok := strings.CutPrefix(r.URL.Path, pairPrefix)
	if !ok {
		http.NotFound(w, r)
		return
	}
	token, endpoint, ok := strings.Cut(path, "/")
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(session.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	if !s.now().Before(session.info.ExpiresAt) || r.Context().Err() != nil {
		http.Error(w, "This pairing session has ended.", http.StatusGone)
		return
	}
	switch endpoint {
	case "":
		if allowMethod(w, r, http.MethodGet) {
			renderPairPage(w, http.StatusOK, "")
		}
	case "source", "cast":
		if !allowMethod(w, r, http.MethodPost) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		if err := r.ParseForm(); err != nil {
			status := http.StatusBadRequest
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				status = http.StatusRequestEntityTooLarge
			}
			renderPairPage(w, status, "The form could not be read.")
			return
		}
		if !s.now().Before(session.info.ExpiresAt) || r.Context().Err() != nil {
			http.Error(w, "This pairing session has ended.", http.StatusGone)
			return
		}
		if endpoint == "source" {
			s.addSource(w, r)
		} else {
			s.cast(w, r)
		}
	case "logs":
		if allowMethod(w, r, http.MethodGet) {
			s.downloadLogs(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

func allowMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
	return false
}

func renderPairPage(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = pairPage.Execute(w, struct{ Message string }{message})
}

func (s *LANPairServer) addSource(w http.ResponseWriter, r *http.Request) {
	if s.callbacks.AddSource == nil {
		renderPairPage(w, http.StatusServiceUnavailable, "Adding sources is unavailable.")
		return
	}
	form := r.PostForm
	source := MediaSource{
		Protocol: SourceProtocol(form.Get("protocol")),
		Name:     strings.TrimSpace(form.Get("name")),
		URL:      strings.TrimSpace(form.Get("url")),
		Username: form.Get("username"),
		Password: form.Get("password"),
		Token:    form.Get("token"),
		Bucket:   strings.TrimSpace(form.Get("bucket")),
		Region:   strings.TrimSpace(form.Get("region")),
	}
	var valid bool
	switch source.Protocol {
	case SourceSMB:
		valid = validURL(source.URL, "smb")
	case SourceS3:
		valid = source.Bucket != "" && validURL(source.URL, "http", "https")
	case SourceWebDAV, SourceEmby, SourceJellyfin, SourcePlex:
		valid = validURL(source.URL, "http", "https")
	}
	if !valid {
		renderPairPage(w, http.StatusBadRequest, "Enter a valid source URL and required connection details.")
		return
	}
	if err := s.callbacks.AddSource(r.Context(), source); err != nil {
		renderPairPage(w, http.StatusBadGateway, "The TV could not add the source.")
		return
	}
	renderPairPage(w, http.StatusOK, "Source added.")
}

func (s *LANPairServer) cast(w http.ResponseWriter, r *http.Request) {
	if s.callbacks.Cast == nil {
		renderPairPage(w, http.StatusServiceUnavailable, "Casting is unavailable.")
		return
	}
	address := strings.TrimSpace(r.PostForm.Get("url"))
	if !validURL(address, "http", "https", "rtsp", "rtsps", "rtmp", "rtmps") {
		renderPairPage(w, http.StatusBadRequest, "Enter a valid network playback URL.")
		return
	}
	if err := s.callbacks.Cast(r.Context(), address); err != nil {
		renderPairPage(w, http.StatusBadGateway, "The TV could not play this URL.")
		return
	}
	renderPairPage(w, http.StatusOK, "Playback URL sent to the TV.")
}

func validURL(value string, schemes ...string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Hostname() != "" && slices.Contains(schemes, parsed.Scheme)
}

func (s *LANPairServer) downloadLogs(w http.ResponseWriter, r *http.Request) {
	if s.callbacks.DiagnosticLogs == nil {
		renderPairPage(w, http.StatusServiceUnavailable, "Diagnostic logs are unavailable.")
		return
	}
	logs, err := s.callbacks.DiagnosticLogs(r.Context())
	if logs != nil {
		defer logs.Close()
	}
	if err != nil || logs == nil {
		renderPairPage(w, http.StatusBadGateway, "The TV could not export logs.")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="beeplayer-diagnostics.log"`)
	_, _ = io.Copy(w, logs)
}
