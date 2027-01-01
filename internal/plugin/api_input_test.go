package plugin

import "testing"

func TestInputDispatch(t *testing.T) {
	t.Run("user plugin receives a normalized keyboard event", func(t *testing.T) {
		// Given a plugin listening for a keyboard shortcut.
		i, e := NewInstance(InstanceOptions{Root: t.TempDir()})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		_, e = i.Eval(`globalThis.pressed=''; beeplayer.input.onKeyDown('meta+shift+k',()=>{pressed='yes';return true})`)
		if e != nil {
			t.Fatal(e)
		}
		// When the host dispatches the equivalent key.
		handled, e := i.DispatchInput("keyDown", "Meta+K")
		if e != nil {
			t.Fatal(e)
		}
		// Then the listener runs and reports the event handled.
		v, e := i.Eval(`pressed`)
		if e != nil || v != "yes" || !handled {
			t.Fatalf("input %v %v %v", v, handled, e)
		}
	})
}
