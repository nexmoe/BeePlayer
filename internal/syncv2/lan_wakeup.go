package syncv2

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

const BonjourWakeupServiceType = "_beeplayer-sync._udp"

// LANWakeupBackend advertises and listens for hints to pull from CloudKit.
// No application data is transferred via Bonjour.
type LANWakeupBackend interface {
	Start(vaultTag, senderTag string, onNudge func()) error
	Nudge() error
	Stop()
}

// LANWakeupTags derives the shared vault identifier and pseudonymous sender.
// The tags are visible to peers. A hint alone never authorizes a data change.
func LANWakeupTags(keys *KeySet, vaultID, deviceID string) (vaultTag, senderTag string, ok bool) {
	if keys == nil || len(keys.MetaKey) != 32 || !validPart(vaultID) || !validPart(deviceID) {
		return "", "", false
	}
	mac := hmac.New(sha256.New, keys.MetaKey)
	mac.Write([]byte("beeplayer-lan-wakeup-v2:" + vaultID))
	sender := sha256.Sum256([]byte(deviceID))
	return hex.EncodeToString(mac.Sum(nil)[:16]), hex.EncodeToString(sender[:8]), true
}

type wakeupID struct{ sender, seq string }

// LANWakeupFilter is shared across all interfaces and peers of a listener.
type LANWakeupFilter struct {
	mu          sync.Mutex
	vault, self string
	seen        map[wakeupID]struct{}
	recent      [256]wakeupID
	next        int
	last        time.Time
}

func NewLANWakeupFilter(vaultTag, senderTag string) *LANWakeupFilter {
	return &LANWakeupFilter{vault: vaultTag, self: senderTag, seen: make(map[wakeupID]struct{})}
}

// Accept reports whether the TXT values warrant a callback. Remember even
// throttled hints so a delayed duplicate cannot trigger another pull.
func (f *LANWakeupFilter) Accept(v, d, s string) bool {
	if f.vault == "" || v != f.vault || d == "" || d == f.self || s == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id := wakeupID{d, s}
	if _, ok := f.seen[id]; ok {
		return false
	}
	delete(f.seen, f.recent[f.next])
	f.recent[f.next] = id
	f.next = (f.next + 1) % len(f.recent)
	f.seen[id] = struct{}{}
	now := time.Now()
	if !f.last.IsZero() && now.Sub(f.last) < 500*time.Millisecond {
		return false
	}
	f.last = now
	return true
}

// AcceptTXT parses a DNS-SD TXT record before applying Accept.
func (f *LANWakeupFilter) AcceptTXT(txt []byte) bool {
	var v, d, s string
	for len(txt) > 0 {
		n := int(txt[0])
		txt = txt[1:]
		if n > len(txt) {
			return false
		}
		k, value, ok := strings.Cut(string(txt[:n]), "=")
		txt = txt[n:]
		if !ok {
			continue
		}
		switch k {
		case "v":
			v = value
		case "d":
			d = value
		case "s":
			s = value
		}
	}
	return f.Accept(v, d, s)
}

func wakeupTXT(v, d, s string) []byte {
	var txt []byte
	for _, field := range []string{"v=" + v, "d=" + d, "s=" + s} {
		txt = append(txt, byte(len(field)))
		txt = append(txt, field...)
	}
	return txt
}

type noopLANWakeup struct{}

func (noopLANWakeup) Start(string, string, func()) error { return nil }
func (noopLANWakeup) Nudge() error                       { return nil }
func (noopLANWakeup) Stop()                              {}
