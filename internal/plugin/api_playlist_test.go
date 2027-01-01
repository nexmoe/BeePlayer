package plugin

import "testing"

// Playback host adapter is exercised through real JS; the eventual player
// adapter is not yet available for a shared contract test.
type playlistTestHost struct {
	*hookTestPlayer
	items []string
}

func (p *playlistTestHost) PlaylistList() ([]map[string]any, error) {
	out := make([]map[string]any, len(p.items))
	for n, s := range p.items {
		out[n] = map[string]any{"filename": s}
	}
	return out, nil
}
func (p *playlistTestHost) PlaylistAdd(s string) error { p.items = append(p.items, s); return nil }
func (p *playlistTestHost) PlaylistRemove(n int) error {
	p.items = append(p.items[:n], p.items[n+1:]...)
	return nil
}
func (p *playlistTestHost) PlaylistMove(a, b int) error {
	x := p.items[a]
	p.items = append(p.items[:a], p.items[a+1:]...)
	p.items = append(p.items, "")
	copy(p.items[b+1:], p.items[b:])
	p.items[b] = x
	return nil
}
func TestPlaylistAPI(t *testing.T) {
	t.Run("user plugin adds reorders and removes playlist entries", func(t *testing.T) {
		// Given a player and a plugin with file permission.
		p := &playlistTestHost{hookTestPlayer: &hookTestPlayer{hooks: map[string]func(func()){}}}
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Player: p, Manifest: Manifest{Permissions: []string{PermissionFileSystem}}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		// When the plugin adds and reorders media, then removes one item.
		v, e := i.Eval(`beeplayer.playlist.add('one');beeplayer.playlist.add('two');beeplayer.playlist.move(1,0);beeplayer.playlist.remove(1);JSON.stringify([beeplayer.playlist.count(),beeplayer.playlist.list()[0].filename])`)
		// Then the remaining playlist is observable through the same API.
		if e != nil || v != `[1,"two"]` {
			t.Fatalf("playlist %v %v", v, e)
		}
	})
}
