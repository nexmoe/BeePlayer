package testharness

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

type mockPlayer struct {
	mu       sync.Mutex
	props    map[string]any
	playlist []map[string]any
	pos      int
}

func newPlayer() *mockPlayer {
	return &mockPlayer{props: map[string]any{"speed": 1.0, "pause": false, "time-pos": 0.0, "mpv-version": "headless", "label": "player-1"}}
}

func (p *mockPlayer) snapshot() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.props)
}

func (p *mockPlayer) Playback(_ context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	switch c.Method {
	case "player.list", "player.listPlayers":
		return plugin.HostResult{Value: []any{p.snapshot()}}, nil
	case "player.pause":
		p.Pause()
	case "player.resume", "player.play":
		p.Resume()
	case "player.stop":
		p.Stop()
	case "player.open":
		p.Open(str(c.Args, 0))
	case "player.seek", "player.seekTo", "player.setSpeed":
		var value float64
		if len(c.Args) == 0 || convert(c.Args[len(c.Args)-1], &value) != nil {
			return plugin.HostResult{}, fmt.Errorf("expected numeric value")
		}
		switch c.Method {
		case "player.seek":
			p.Seek(value, false)
		case "player.seekTo":
			p.SeekTo(value)
		default:
			p.SetSpeed(value)
		}
	case "player.snapshot", "player.getSnapshot":
		return plugin.HostResult{Value: p.snapshot()}, nil
	}
	return plugin.HostResult{}, nil
}

func (p *mockPlayer) Label() string { return "player-1" }

func (p *mockPlayer) Open(path string) error { return p.Set("path", path) }

func (p *mockPlayer) OSD(msg string) error { return p.Set("osd", msg) }

func (p *mockPlayer) Pause() error { return p.Set("pause", true) }

func (p *mockPlayer) Resume() error { return p.Set("pause", false) }

func (p *mockPlayer) Stop() error { return p.Set("path", "") }

func (p *mockPlayer) Seek(n float64, _ bool) error {
	v, _ := p.GetNumber("time-pos")
	return p.SeekTo(v + n)
}

func (p *mockPlayer) SeekTo(n float64) error { return p.Set("time-pos", n) }

func (p *mockPlayer) SetSpeed(n float64) error { return p.Set("speed", n) }

func (p *mockPlayer) Chapters() ([]map[string]any, error) { return []map[string]any{}, nil }

func (p *mockPlayer) PlayChapter(i int) error { return p.Set("chapter", i) }

func (p *mockPlayer) SetUIVisibility(v bool) error { return p.Set("ui-visible", v) }

func (p *mockPlayer) History() (any, error) { return p.PlaylistList() }

func (p *mockPlayer) PlaylistList() ([]map[string]any, error) { return slices.Clone(p.playlist), nil }

func (p *mockPlayer) PlaylistAdd(path string) error {
	p.playlist = append(p.playlist, map[string]any{"filename": path})
	return nil
}

func (p *mockPlayer) valid(i int) bool { return i >= 0 && i < len(p.playlist) }

func (p *mockPlayer) PlaylistRemove(i int) error {
	if !p.valid(i) {
		return fmt.Errorf("invalid playlist index %d", i)
	}
	p.playlist = slices.Delete(p.playlist, i, i+1)
	return nil
}

func (p *mockPlayer) PlaylistMove(from, to int) error {
	if !p.valid(from) || !p.valid(to) {
		return fmt.Errorf("invalid playlist index")
	}
	row := p.playlist[from]
	p.PlaylistRemove(from)
	p.playlist = slices.Insert(p.playlist, to, row)
	return nil
}

func (p *mockPlayer) PlaylistPlay(i int) error {
	if !p.valid(i) {
		return fmt.Errorf("invalid playlist index %d", i)
	}
	p.pos = i
	return p.Open(p.playlist[i]["filename"].(string))
}

func (p *mockPlayer) PlaylistNext() error { return p.PlaylistPlay(p.pos + 1) }

func (p *mockPlayer) PlaylistPrevious() error { return p.PlaylistPlay(p.pos - 1) }

func (p *mockPlayer) GetFlag(k string) (bool, error) { v, _ := p.snapshot()[k].(bool); return v, nil }

func (p *mockPlayer) GetNumber(k string) (float64, error) {
	var v float64
	err := convert(p.snapshot()[k], &v)
	return v, err
}

func (p *mockPlayer) GetString(k string) (string, error) {
	v, _ := p.snapshot()[k].(string)
	return v, nil
}

func (p *mockPlayer) GetNative(k string) (any, error) { return p.snapshot()[k], nil }

func (p *mockPlayer) Set(k string, v any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.props[k] = v
	return nil
}

func (p *mockPlayer) Command(cmd string, args []string) error {
	return p.Set("last-command", append([]string{cmd}, args...))
}

func (p *mockPlayer) AddHook(string, int, func(func())) (func(), error) { return func() {}, nil }

func (p *mockPlayer) RemoveHooks() {}

func (p *mockPlayer) Subscribe(func(string, ...any)) func() { return func() {} }

type mockView struct {
	open   bool
	values map[string]any
}

func (v *mockView) SetProperty(k string, x any) error {
	if v.values == nil {
		v.values = map[string]any{}
	}
	v.values[k] = x
	return nil
}

func (v *mockView) LoadFile(f string) error { return v.SetProperty("file", f) }

func (v *mockView) Show() error { v.open = true; return nil }

func (v *mockView) Open(map[string]any) error { return v.Show() }

func (v *mockView) Hide() error { v.open = false; return nil }

func (v *mockView) Close() error { return v.Hide() }

func (v *mockView) IsOpen() bool { return v.open }

func (v *mockView) SetOpacity(x float64) error { return v.SetProperty("opacity", x) }

func (v *mockView) SimpleMode() error { return v.SetProperty("simple", true) }

func (v *mockView) SetStyle(x string) error { return v.SetProperty("style", x) }

func (v *mockView) SetContent(x string) error { return v.SetProperty("content", x) }

func (v *mockView) SetClickable(x bool) error { return v.SetProperty("clickable", x) }

func (v *mockView) SetFrame(x, y, w, h float64) error {
	return v.SetProperty("frame", []float64{x, y, w, h})
}

func (v *mockView) PostMessage(k string, x any) error { return v.SetProperty("message:"+k, x) }

func (v *mockView) OnMessage(func(string, any)) func() { return func() {} }

type mockMenu struct{ items []plugin.MenuItem }

func (m *mockMenu) AddItem(x plugin.MenuItem) error { m.items = append(m.items, x); return nil }

func (m *mockMenu) RemoveAt(i int) error {
	if i < 0 || i >= len(m.items) {
		return fmt.Errorf("invalid menu index")
	}
	m.items = slices.Delete(m.items, i, i+1)
	return nil
}

func (m *mockMenu) RemoveAllItems() error { m.items = nil; return nil }

func (m *mockMenu) ForceUpdate() error { return nil }

func (m *mockMenu) Items() []plugin.MenuItem { return slices.Clone(m.items) }
