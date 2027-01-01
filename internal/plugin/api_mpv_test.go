package plugin

import (
	"sync"
	"testing"
	"time"
)

// A boundary adapter is needed because the player implementation is not part of
// this worktree. Its full host contract has not yet been checked against mpv.
type hookTestPlayer struct {
	PlayerHost
	mu    sync.Mutex
	hooks map[string]func(func())
}

func (*hookTestPlayer) Label() string                         { return "p1" }
func (*hookTestPlayer) Subscribe(func(string, ...any)) func() { return func() {} }
func (p *hookTestPlayer) AddHook(name string, _ int, f func(func())) (func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hooks[name] = f
	return func() { p.mu.Lock(); delete(p.hooks, name); p.mu.Unlock() }, nil
}
func (p *hookTestPlayer) RemoveHooks() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hooks = map[string]func(func()){}
}
func (p *hookTestPlayer) fire(name string) <-chan struct{} {
	p.mu.Lock()
	f := p.hooks[name]
	p.mu.Unlock()
	done := make(chan struct{})
	f(func() { close(done) })
	return done
}
func TestMPVHooks(t *testing.T) {
	t.Run("user plugin continues sync and async playback hooks", func(t *testing.T) {
		// Given a plugin with a player host and two JavaScript hooks.
		p := &hookTestPlayer{hooks: map[string]func(func()){}}
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Player: p})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		_, e = i.Eval(`beeplayer.mpv.addHook('sync',0,()=>{}); beeplayer.mpv.addHook('async',0,async next=>{await new Promise(resolve=>setTimeout(resolve,0));next()})`)
		if e != nil {
			t.Fatal(e)
		}
		// When mpv triggers each hook, then playback resumes for each one.
		for _, name := range []string{"sync", "async"} {
			select {
			case <-p.fire(name):
			case <-time.After(5 * time.Second):
				t.Fatalf("%s hook did not continue", name)
			}
		}
	})
}

func TestClosePendingHook(t *testing.T) {
	t.Run("user can close a plugin while an async playback hook is pending", func(t *testing.T) {
		// Given a playback hook that waits indefinitely after it starts.
		p := &hookTestPlayer{hooks: map[string]func(func()){}}
		i, err := NewInstance(InstanceOptions{Root: t.TempDir(), Player: p})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = i.Eval(`beeplayer.mpv.addHook('pending',0,async next=>{await new Promise(()=>{})})`); err != nil {
			t.Fatal(err)
		}
		// When the host fires the hook and the plugin closes.
		done := p.fire("pending")
		if _, err = i.Eval(`true`); err != nil {
			t.Fatal(err)
		}
		if err = i.Close(); err != nil {
			t.Fatal(err)
		}
		// Then the playback continuation is released.
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("hook continuation not released")
		}
	})
}
