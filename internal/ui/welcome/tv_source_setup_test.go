// Surface: TV source selection, editing, setup and deletion dialogs.
package welcome

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cloud"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestTVSourceSetup(t *testing.T) {
	const (
		down  = gamepad.ActionDown
		up    = gamepad.ActionUp
		left  = gamepad.ActionLeft
		right = gamepad.ActionRight
		ok    = gamepad.ActionConfirm
		back  = gamepad.ActionBack
	)
	for _, tc := range []struct {
		name   string
		width  float32
		device gamepad.InputDeviceKind
	}{
		{"keyboard at 720p", 1280, gamepad.DeviceKeyboard}, {"remote at 4K", 3840, gamepad.DeviceRemote},
	} {
		t.Run("user adds, edits and removes a folder with "+tc.name, func(t *testing.T) {
			// Given the actual source picker and an empty in-memory source provider.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			cfg, _, lib, _, _ := makeFullFixture(t)
			sources := &stubSources{}
			w := New(WelcomeDeps{Config: cfg, Library: lib, Sources: sources, BuiltinSourceKinds: func() []SourceKind { return []SourceKind{SourceLocal, SourceWebDAV, SourceS3} }})
			t.Cleanup(w.Close)
			tt := ui.NewTester(w.View(), tc.width, tc.width*9/16)
			t.Cleanup(tt.Close)
			tt.Advance(time.Second)
			focus := func(want string) {
				t.Helper()
				for _, e := range tt.AccessAll() {
					if e.Focused {
						if e.Name != want || e.Offscreen || e.Bounds.H+1 < e.UnclippedBounds.H || e.Bounds.W+1 < e.UnclippedBounds.W {
							t.Fatalf("expected visible focus on %q, got %q at %v", want, e.Name, e.Bounds)
						}
						return
					}
				}
				t.Fatalf("lost focus, expected %q", want)
			}
			send := func(a gamepad.Action) {
				t.Helper()
				if tc.device == gamepad.DeviceKeyboard {
					tt.Key(0, tvDetailKeys[a])
				} else {
					w.HandleGamepadAction(gamepad.Event{Device: tc.device, Action: a, Pressed: true})
					w.HandleGamepadAction(gamepad.Event{Device: tc.device, Action: a})
				}
			}
			press := func(a gamepad.Action, want string) {
				t.Helper()
				send(a)
				tt.Advance(time.Second)
				focus(want)
			}
			local := "Quick Connect " + string(SourceLocal)
			focus("Continue Severance")
			press(back, "Home")
			press(down, "Library")
			press(down, "Sources")
			press(ok, "Add Source")
			press(ok, local)
			press(right, "Quick Connect "+string(SourceWebDAV))
			press(ok, "Display Name")
			press(back, "Quick Connect "+string(SourceWebDAV))
			press(down, "Quick Connect s3")
			press(ok, "Display Name")
			press(down, "Endpoint URL")
			press(down, "Bucket")
			press(right, "Region")
			press(down, "Prefix (optional)")
			press(down, "Access Key ID")
			press(down, "Secret Access Key")
			press(down, "Public Base URL (optional)")
			press(down, "Use path-style URLs (recommended for R2 / MinIO)")
			press(down, "Save Source")
			press(left, "Cancel")
			press(ok, "Quick Connect s3")
			press(up, local)
			// When submitting the folder, enter the values via the focused text inputs.
			press(ok, "Display Name")
			tt.Type("Movies")
			press(down, "Folder Path")
			tt.Type("/archive")
			press(down, "Cancel")
			press(right, "Save Source")
			press(ok, "Dune: Part Two")
			if got := w.CurrentNav(); got != NavAllMedia {
				t.Fatalf("navigation after creating a source = %q, want %q", got, NavAllMedia)
			}
			items := sources.ListSources()
			if len(items) != 1 || items[0].Name != "Movies" || items[0].Config.LocalPath != "/archive" {
				t.Fatalf("unexpected saved source: %v", items)
			}
			press(back, "Library")
			press(down, "Sources")
			press(ok, local)
			press(up, "Movies")
			press(right, "More Actions Movies")
			press(ok, "Refresh Scan")
			press(down, "Edit")
			press(ok, "Display Name")
			tt.Key(0, ui.KeyEnd)
			tt.Type(" HD")
			press(down, "Folder Path")
			press(down, "Cancel")
			press(right, "Save Source")
			press(ok, "More Actions Movies HD")
			if saved := sources.ListSources(); len(saved) != 1 || saved[0].Name != "Movies HD" {
				t.Fatalf("edit was not saved: %v", saved)
			}
			press(ok, "Refresh Scan")
			press(down, "Edit")
			press(ok, "Display Name")
			press(down, "Folder Path")
			press(down, "Cancel")
			press(left, "Modal Remove Source")
			press(ok, "Cancel")
			press(back, "More Actions Movies HD")
			if len(sources.ListSources()) != 1 {
				t.Fatal("Back removed the source")
			}
			// Then only an explicit confirmation may remove it.
			press(ok, "Refresh Scan")
			press(down, "Edit")
			press(down, "Remove")
			press(ok, "Cancel")
			press(right, "Confirm Remove Source")
			send(ok)
			waitUntilWelcome(t, tt, func() bool { return len(sources.ListSources()) == 0 && tt.Focused("Add Source") }, "source removal")
			tt.Advance(time.Second)
			focus("Add Source")
			assertReactiveClean(t, tt)
		})
	}
}

func TestTVSourceSetupRetry(t *testing.T) {
	t.Run("user retries source preparation and can back out of an in-flight retry", func(t *testing.T) {
		// Given a source whose provider fails to prepare the first time.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, _, lib, _, _ := makeFullFixture(t)
		src := SourceItem{ID: "missing", Kind: SourceWebDAV, Name: "Archive", Status: SourceMissingPlugin}
		calls := make(chan context.Context, 2)
		results := make(chan error, 1)
		results <- errors.New("provider unavailable")
		w := New(WelcomeDeps{Config: cfg, Library: lib, Sources: &stubSources{sources: []SourceItem{src}}, PrepareExistingSource: func(ctx context.Context, id string) error {
			calls <- ctx
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-results:
				return err
			}
		}})
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		w.openEditSourceModal(src)
		waitUntilWelcome(t, tt, func() bool { return tt.HasText("provider unavailable") }, "preparation error")
		tt.Advance(time.Second)
		if !tt.Focused("Retry") {
			t.Fatalf("Retry not focused, got %q", w.tvFocused(w.tvScope()).key)
		}
		// When retrying from the remote, the dialog remains on screen.
		w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: gamepad.ActionConfirm, Pressed: true})
		waitUntilWelcome(t, tt, func() bool { return len(calls) == 2 }, "second attempt")
		<-calls
		retry := <-calls
		// Then Back cancels the request and restores the original card.
		w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: gamepad.ActionBack, Pressed: true})
		tt.Advance(time.Second)
		if retry.Err() != context.Canceled || !tt.Focused("Continue Severance") {
			t.Fatalf("Back after Retry lost focus or left the request running: %v, %s", retry.Err(), w.tvFocused(w.tvScope()).key)
		}
		assertReactiveClean(t, tt)
	})
}

func TestTVCloudDrive(t *testing.T) {
	t.Run("user opens the guide and chooses the European region without sending credentials", func(t *testing.T) {
		// Given the pCloud form and a local handler for external links.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		cfg, _, lib, _, _ := makeFullFixture(t)
		var guide string
		sources := &stubSources{}
		w := New(WelcomeDeps{Config: cfg, Library: lib, Sources: sources, Actions: WelcomeActions{OpenExternalURL: func(url string) { guide = url }}})
		t.Cleanup(w.Close)
		tt := ui.NewTester(w.View(), 1280, 720)
		t.Cleanup(tt.Close)
		tt.Advance(time.Second)
		w.openAddSourceModalForKind("pcloud")
		tt.Advance(time.Second)
		press := func(a gamepad.Action, want string) {
			t.Helper()
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: a, Pressed: true})
			tt.Advance(time.Second)
			if !tt.Focused(want) {
				t.Fatalf("expected %q, focused %q", want, w.tvFocused(w.tvScope()).key)
			}
		}
		// When visiting the help link and selecting a server with the remote.
		press(gamepad.ActionDown, "Setup guide ↗")
		press(gamepad.ActionConfirm, "Setup guide ↗")
		d, _ := cloud.Lookup("pcloud")
		if guide == "" || guide != d.Help() {
			t.Fatalf("unexpected help URL %q", guide)
		}
		press(gamepad.ActionDown, "Europe")
		press(gamepad.ActionConfirm, "Europe")
		if got := w.sourceForm.toConfig(nil).URL; got != cloud.PCloudEU {
			t.Fatalf("European region chose the wrong endpoint %q", got)
		}
		press(gamepad.ActionDown, "Username")
		press(gamepad.ActionDown, "Password")
		press(gamepad.ActionDown, "Media folder (optional)")
		press(gamepad.ActionDown, "Connect and choose a folder")
		// Then a missing credential keeps the form open and nothing is saved.
		press(gamepad.ActionConfirm, "Connect and choose a folder")
		if !tt.HasText(i18n.T("welcome.sourceForm.driveCredentialsRequired")) || len(sources.ListSources()) != 0 {
			t.Fatal("missing credentials should leave the form open")
		}
		press(gamepad.ActionBack, "Continue Severance")
		assertReactiveClean(t, tt)
	})
	t.Run("user moves through a long virtual folder list and selects a nested directory", func(t *testing.T) {
		// Given real directory entries in a temporary local VFS root.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		root := t.TempDir()
		for i := 1; i <= 12; i++ {
			if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("Season %02d", i), "Episodes"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		provider, err := vfs.NewLocal("local", root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = provider.Close() })
		w := New(WelcomeDeps{})
		t.Cleanup(w.Close)
		w.openAddSourceModalForKind("nextcloud")
		w.sourceForm.driveChoosing.Set(true)
		tt := ui.NewTester(func() { w.renderDriveFolders(provider, func() studio.Colors { return studio.LightColors }) }, 560, 500)
		t.Cleanup(tt.Close)
		expect := func(label string) {
			t.Helper()
			waitUntilWelcome(t, tt, func() bool { return tt.Focused(label) }, label)
		}
		press := func(a gamepad.Action) {
			t.Helper()
			w.HandleGamepadAction(gamepad.Event{Device: gamepad.DeviceRemote, Action: a, Pressed: true})
			tt.Advance(500 * time.Millisecond)
		}
		// When entering a folder, Back should stop at the parent.
		expect("Season 01")
		press(gamepad.ActionConfirm)
		expect("Episodes")
		press(gamepad.ActionBack)
		expect("Season 01")
		press(gamepad.ActionConfirm)
		expect("Episodes")
		press(gamepad.ActionUp)
		expect("Go up")
		press(gamepad.ActionConfirm)
		expect("Season 01")
		for i := 2; i <= 12; i++ {
			press(gamepad.ActionDown)
			if !tt.Focused(fmt.Sprintf("Season %02d", i)) {
				t.Fatalf("season %d unreachable", i)
			}
		}
		press(gamepad.ActionConfirm)
		expect("Episodes")
		press(gamepad.ActionConfirm)
		expect("Use this folder")
		// Then only the confirmed directory reaches the form.
		press(gamepad.ActionConfirm)
		if w.sourceForm.driveChoosing.Peek() || w.sourceForm.exportPath.Peek() != "Season 12/Episodes" || !w.sourceModalOpen.Peek() {
			t.Fatal("selected folder did not return to the form")
		}
		assertReactiveClean(t, tt)
	})
}
