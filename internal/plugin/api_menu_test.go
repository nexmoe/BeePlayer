package plugin

import "testing"

// This stateful UI boundary adapter needs a shared contract test once the real UI exists.
type testMenu struct{ items []MenuItem }

func (m *testMenu) AddItem(v MenuItem) error { m.items = append(m.items, v); return nil }
func (m *testMenu) RemoveAt(n int) error     { m.items = append(m.items[:n], m.items[n+1:]...); return nil }
func (m *testMenu) RemoveAllItems() error    { m.items = nil; return nil }
func (*testMenu) ForceUpdate() error         { return nil }
func (m *testMenu) Items() []MenuItem        { return append([]MenuItem(nil), m.items...) }
func TestMenuAPI(t *testing.T) {
	t.Run("user plugin adds and handles a menu item", func(t *testing.T) {
		// Given a plugin and a menu host.
		host := &testMenu{}
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Menu: host})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		// When a script adds an item and the host activates it.
		_, e = i.Eval(`globalThis.clicked=''; beeplayer.menu.addItem(beeplayer.menu.item('Open',()=>clicked='yes'));`)
		if e != nil {
			t.Fatal(e)
		}
		if len(host.Items()) != 1 || host.Items()[0].Title != "Open" {
			t.Fatalf("menu %#v", host.Items())
		}
		host.Items()[0].Action()
		// Then the JavaScript callback runs on the plugin loop.
		v, e := i.Eval(`clicked`)
		if e != nil || v != "yes" {
			t.Fatalf("menu action %v %v", v, e)
		}
	})
}
