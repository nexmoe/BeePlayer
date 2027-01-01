//go:build darwin && !ios

package syncv2

import (
	"encoding/hex"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// DNSServiceRefs are opaque C pointers. Only the session's event loop touches
// them, including updates and deallocation. Callbacks run synchronously inside
// DNSServiceProcessResult. Never pass a retained Go pointer to DNS-SD.
type dnsSD struct {
	register                     func(*uintptr, uint32, uint32, string, string, string, string, uint16, uint16, *byte, uintptr, uintptr) int32
	update                       func(uintptr, uintptr, uint32, uint16, *byte, uint32) int32
	browse                       func(*uintptr, uint32, uint32, string, string, uintptr, uintptr) int32
	resolve                      func(*uintptr, uint32, uint32, string, string, string, uintptr, uintptr) int32
	query                        func(*uintptr, uint32, uint32, string, uint16, uint16, uintptr, uintptr) int32
	process                      func(uintptr) int32
	fd                           func(uintptr) int32
	free                         func(uintptr)
	onBrowse, onResolve, onQuery uintptr
}

// purego callback slots are process-lifetime resources. Allocate just three,
// shared by all engines and all foreground sessions.
var loadDNS = sync.OnceValue(func() (api *dnsSD) {
	defer func() {
		if recover() != nil {
			api = nil
		}
	}()
	h, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	defer purego.Dlclose(h) // libSystem is always loaded by the process.
	a := new(dnsSD)
	for name, dst := range map[string]any{
		"DNSServiceRegister":      &a.register,
		"DNSServiceUpdateRecord":  &a.update,
		"DNSServiceBrowse":        &a.browse,
		"DNSServiceResolve":       &a.resolve,
		"DNSServiceQueryRecord":   &a.query,
		"DNSServiceProcessResult": &a.process,
		"DNSServiceRefSockFD":     &a.fd,
		"DNSServiceRefDeallocate": &a.free,
	} {
		ptr, err := purego.Dlsym(h, name)
		if err != nil {
			return nil
		}
		purego.RegisterFunc(dst, ptr)
	}
	a.onBrowse = purego.NewCallback(browseReply)
	a.onResolve = purego.NewCallback(resolveReply)
	a.onQuery = purego.NewCallback(queryReply)
	return a
})

type bonjourWakeup struct {
	mu      sync.Mutex
	session *bonjourSession
	iface   uint32 // zero browses all interfaces
}

func NewPlatformLANWakeupBackend() LANWakeupBackend { return &bonjourWakeup{} }

type serviceKey struct {
	iface              uint32
	name, kind, domain string
}

type bonjourSession struct {
	*dnsSD
	filter   *LANWakeupFilter
	notify   func()
	peers    map[serviceKey]uintptr
	sequence int64
	// Callback results, consumed after DNSServiceProcessResult returns.
	resolved string
	failed   bool
	nudged   bool
	pipe     [2]int
	writeMu  sync.Mutex
	done     chan struct{}
}

func validTag(s string, size int) bool {
	if len(s) != size || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (b *bonjourWakeup) Start(v, d string, notify func()) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopLocked()
	if !validTag(v, 32) || !validTag(d, 16) || notify == nil {
		return ErrInvalidRecord
	}
	api := loadDNS()
	if api == nil {
		return nil
	}
	s := &bonjourSession{
		dnsSD: api, filter: NewLANWakeupFilter(v, d), notify: notify,
		peers: make(map[serviceKey]uintptr), sequence: time.Now().UnixNano(),
		done: make(chan struct{}),
	}
	if unix.Pipe(s.pipe[:]) != nil {
		return nil
	}
	for _, fd := range s.pipe {
		unix.CloseOnExec(fd)
	}
	if unix.SetNonblock(s.pipe[1], true) != nil {
		unix.Close(s.pipe[0])
		unix.Close(s.pipe[1])
		return nil
	}
	b.session = s
	go s.run(b.iface)
	return nil
}

func (b *bonjourWakeup) Nudge() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.session; s != nil {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		if s.pipe[1] >= 0 {
			// A full pipe already has a pending nudge.
			for {
				_, err := unix.Write(s.pipe[1], []byte{1})
				if err != unix.EINTR {
					break
				}
			}
		}
	}
	return nil
}

func (b *bonjourWakeup) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopLocked()
}

func (b *bonjourWakeup) stopLocked() {
	if s := b.session; s != nil {
		b.session = nil
		s.closeWriter() // POLLHUP wakes even an idle poll immediately.
		select {
		case <-s.done:
		case <-time.After(time.Second): // Don't block the app on a stuck daemon.
		}
	}
}

func (s *bonjourSession) closeWriter() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.pipe[1] >= 0 {
		unix.Close(s.pipe[1])
		s.pipe[1] = -1
	}
}

func (s *bonjourSession) txt() []byte {
	s.sequence++
	return wakeupTXT(s.filter.vault, s.filter.self, strconv.FormatInt(s.sequence, 10))
}

func (s *bonjourSession) run(iface uint32) {
	defer close(s.done)
	defer unix.Close(s.pipe[0])
	defer s.closeWriter()
	var reg, browse uintptr
	txt := s.txt()
	// A zero port creates an invisible placeholder. Use the discard port
	// in network byte order and an opaque SRV target, never the Mac's name.
	const port = 9 << 8
	d := s.filter.self
	if s.register(&reg, 0, iface, d, BonjourWakeupServiceType, "local.", d+".local.", port, uint16(len(txt)), &txt[0], 0, 0) != 0 {
		return
	}
	defer s.free(reg)
	if s.browse(&browse, 0, iface, BonjourWakeupServiceType, "local.", s.onBrowse, 0) != 0 {
		return
	}
	defer s.free(browse)
	defer func() {
		for _, ref := range s.peers {
			s.free(ref)
		}
	}()
	s.listen(reg, browse)
}

// Each event may change the set of live refs. Rebuild the small poll set after
// processing one result to avoid using a stale descriptor after a removal.
func (s *bonjourSession) listen(reg, browse uintptr) {
	var fds []unix.PollFd
	var keys []serviceKey
	for {
		fds = append(fds[:0], unix.PollFd{Fd: int32(s.pipe[0]), Events: unix.POLLIN},
			unix.PollFd{Fd: s.fd(reg), Events: unix.POLLIN}, unix.PollFd{Fd: s.fd(browse), Events: unix.POLLIN})
		if fds[1].Fd < 0 || fds[2].Fd < 0 {
			return
		}
		keys = keys[:0]
		for key, ref := range s.peers {
			fd := s.fd(ref)
			if fd < 0 {
				s.remove(key)
				continue
			}
			keys = append(keys, key)
			fds = append(fds, unix.PollFd{Fd: fd, Events: unix.POLLIN})
		}
		_, err := unix.Poll(fds, -1)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return
		}
		for i, fd := range fds {
			if fd.Revents == 0 {
				continue
			}
			ready := fd.Revents == unix.POLLIN
			switch i {
			case 0:
				var buf [256]byte
				if !ready {
					return
				}
				if n, _ := unix.Read(s.pipe[0], buf[:]); n <= 0 {
					return
				}
				txt := s.txt()
				if s.update(reg, 0, 0, uint16(len(txt)), &txt[0], 0) != 0 {
					return
				}
			case 1:
				if !ready || s.process(reg) != 0 {
					return
				}
			case 2:
				if !ready || !s.dispatch(browse) {
					return
				}
			default:
				s.processPeer(keys[i-3], ready)
			}
			break
		}
	}
}

func (s *bonjourSession) processPeer(key serviceKey, ready bool) {
	if !ready || !s.dispatch(s.peers[key]) {
		s.remove(key)
		return
	}
	if s.resolved != "" {
		// Resolve is one-shot. Watch the TXT record for subsequent updates,
		// which do not generate new browse callbacks.
		s.remove(key)
		var ref uintptr
		const rrTXT, classIN = 16, 1
		if s.query(&ref, 0, key.iface, s.resolved, rrTXT, classIN, s.onQuery, 0) == 0 {
			s.peers[key] = ref
		}
	}
	if s.nudged {
		s.notify()
	}
}

func (s *bonjourSession) remove(key serviceKey) {
	if ref, ok := s.peers[key]; ok {
		s.free(ref)
		delete(s.peers, key)
	}
}

var processingDNS sync.Map // DNSServiceRef -> *bonjourSession during process only

func (s *bonjourSession) dispatch(ref uintptr) bool {
	s.failed, s.nudged, s.resolved = false, false, ""
	processingDNS.Store(ref, s)
	defer processingDNS.Delete(ref)
	return s.process(ref) == 0 && !s.failed
}

// DNS-SD can report an asynchronous error solely via the callback. In
// that case none of the remaining reply arguments may be dereferenced.
func replySession(ref uintptr, code int32) *bonjourSession {
	value, ok := processingDNS.Load(ref)
	if !ok {
		return nil
	}
	s := value.(*bonjourSession)
	if code != 0 {
		s.failed = true
		return nil
	}
	return s
}

const dnsAdd = 2

func browseReply(ref uintptr, flags, iface uint32, code int32, name, kind, domain *byte, _ uintptr) {
	s := replySession(ref, code)
	if s == nil {
		return
	}
	key := serviceKey{iface, unix.BytePtrToString(name), unix.BytePtrToString(kind), unix.BytePtrToString(domain)}
	if flags&dnsAdd == 0 {
		s.remove(key)
		return
	}
	if _, exists := s.peers[key]; exists || len(s.peers) >= 64 || key.name == s.filter.self {
		return
	}
	var peer uintptr
	if s.resolve(&peer, 0, iface, key.name, key.kind, key.domain, s.onResolve, 0) == 0 {
		s.peers[key] = peer
	}
}

func resolveReply(ref uintptr, _, _ uint32, code int32, full, _ *byte, _, size uint16, data *byte, _ uintptr) {
	if s := replySession(ref, code); s != nil {
		s.resolved = unix.BytePtrToString(full)
		s.receive(data, size)
	}
}

func queryReply(ref uintptr, flags, _ uint32, code int32, _ *byte, _, _, size uint16, data *byte, _ uint32, _ uintptr) {
	if s := replySession(ref, code); s != nil && flags&dnsAdd != 0 {
		s.receive(data, size)
	}
}

func (s *bonjourSession) receive(data *byte, size uint16) {
	if data != nil && s.filter.AcceptTXT(unsafe.Slice(data, int(size))) {
		s.nudged = true
	}
}
