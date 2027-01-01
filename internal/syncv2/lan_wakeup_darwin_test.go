//go:build darwin && !ios

package syncv2

import (
	"net"
	"sync"
	"testing"
	"time"
)

func TestBonjourLoopback(t *testing.T) {
	if loadDNS() == nil {
		t.Fatal("DNS-SD symbols unavailable")
	}
	// Use loopback to exercise multicast TXT updates without advertising on the LAN.
	it, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Skip(err)
	}
	localOnly := uint32(it.Index)
	v, err := randomID("")
	if err != nil {
		t.Fatal(err)
	}
	sender := &bonjourWakeup{iface: localOnly}
	receiver := &bonjourWakeup{iface: localOnly}
	nudged := make(chan struct{}, 4)
	if err := receiver.Start(v, v[:16], func() { nudged <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	if err := sender.Start(v, v[16:], func() {}); err != nil {
		t.Fatal(err)
	}
	defer sender.Stop()
	if receiver.session == nil || sender.session == nil {
		t.Skip("Bonjour control pipe unavailable")
	}
	select {
	case <-nudged:
	case <-sender.session.done:
		t.Skip("local Bonjour registration unavailable")
	case <-receiver.session.done:
		t.Skip("local Bonjour browsing unavailable")
	case <-time.After(4 * time.Second):
		t.Fatal("no initial TXT record")
	}
	time.Sleep(550 * time.Millisecond)
	if err := sender.Nudge(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-nudged:
	case <-time.After(4 * time.Second):
		t.Fatal("no TXT update")
	}
	done := sender.session.done
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _ = sender.Nudge(); sender.Stop() })
	}
	wg.Wait()
	select {
	case <-done:
	default:
		t.Fatal("session failed to stop")
	}
}

func TestBonjourFailedPeer(t *testing.T) {
	// Both direct socket failures and asynchronous DNS-SD errors must
	// release the peer exactly once, without following invalid TXT pointers.
	for _, async := range []bool{false, true} {
		var released []uintptr
		api := &dnsSD{
			process: func(ref uintptr) int32 {
				if !async {
					return -1
				}
				resolveReply(ref, 0, 0, -1, nil, nil, 0, 42, nil, 0)
				return 0
			},
			free: func(ref uintptr) { released = append(released, ref) },
		}
		key := serviceKey{name: "peer"}
		s := &bonjourSession{dnsSD: api, peers: map[serviceKey]uintptr{key: 1}}
		s.processPeer(key, true)
		if _, ok := processingDNS.Load(uintptr(1)); ok || len(s.peers) != 0 || len(released) != 1 || released[0] != 1 {
			t.Fatal("leaked DNS-SD reference", async, released)
		}
	}
}
