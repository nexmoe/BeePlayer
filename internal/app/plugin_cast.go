package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cast"
)

// A matching ID alone must not let an imported script send media to a TV.
// Compare the exact script and manifest, including the requested permissions.
func officialCast(p *plugin.ManagedPlugin) bool {
	if p == nil || p.EffectiveOrigin() != plugin.OriginStore || p.Manifest.Identifier != cast.ID || !p.Available() {
		return false
	}
	data, err := fs.ReadFile(sourceplugin.Store().BundledPackages, "cast.beeplugin")
	if err != nil {
		return false
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return false
	}
	defer root.Close()
	current := true
	var installed [2]string
	for i, name := range []string{"Info.json", "main.js"} {
		expected, err := fs.ReadFile(archive, name)
		if err != nil {
			return false
		}
		f, err := root.Open(name)
		if err != nil {
			return false
		}
		actual, err := io.ReadAll(io.LimitReader(f, int64(max(len(expected), 64<<10))+1))
		f.Close()
		if err != nil {
			return false
		}
		current = current && bytes.Equal(expected, actual)
		installed[i] = fmt.Sprintf("%x", sha256.Sum256(actual))
	}
	// Installed versions remain usable until upgraded. Each pair identifies
	// the manifest and script shipped together in a single version.
	return current || installed == [2]string{
		"14094067b42670b4e38235168b34458a32d73e3cf04ea43d2e9d8da81735370a",
		"8957f8a2da494e608a82a2267db65722ece37a9a28a9babbd08c0a5fa799e126",
	} || installed == [2]string{
		"742a9d613740539f206ae9fa82b3901466ac0aa578d2a87333ba115d9cab9a73",
		"031b9b1cf2a5cc64d321c05cc25c8ad144db3f9c884fa0339fac28f532c6020f",
	} || installed == [2]string{
		"8989566d7d86fcc6def405ce70258b58c53154758bf02786da276b871dbc190c",
		"4fbba5eb0fb4948df785645854c2e7f2106d3e18cc40b51326ccc10de5d7b31b",
	} || installed == [2]string{
		"c233cda7c472b274199987f3389b99775becd2099fb6f0a806a5f762e9c708e1",
		"8c6ad5f4232f0f559bd1183b9b52323b33ada0db498423933ed9510a18a9b1fb",
	}
}

type castOwner struct {
	mu         sync.Mutex
	ctx        context.Context
	session    *cast.Session
	core       *player.Core
	url        string
	generation uint64
	monitor    context.CancelFunc
	remote     *player.RemotePlayback
	latest     cast.View
}

type castCommand struct {
	action  string
	seconds float64
}

// Let the slider replace unsent seek targets without blocking on receiver I/O.
type castCommandQueue struct {
	mu      sync.Mutex
	pending []castCommand
	wake    chan struct{}
}

func (q *castCommandQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *castCommandQueue) push(ctx context.Context, action string, seconds float64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	last := len(q.pending) - 1
	if last >= 0 && action == "seek" && q.pending[last].action == "seek" {
		q.pending[last].seconds = seconds
	} else if last >= 0 && action == "seek-relative" && q.pending[last].action == action {
		q.pending[last].seconds += seconds
	} else {
		if len(q.pending) >= 32 {
			return errors.New("too many pending cast commands")
		}
		q.pending = append(q.pending, castCommand{action, seconds})
	}
	if last < 0 {
		q.signal()
	}
	return nil
}

func (q *castCommandQueue) pop() castCommand {
	q.mu.Lock()
	defer q.mu.Unlock()
	command := q.pending[0]
	q.pending = q.pending[1:]
	if len(q.pending) > 0 {
		q.signal()
	}
	return command
}

// Keep each session scoped to the exact running plugin generation. Uninstall,
// reload and shutdown cancel its network calls and revoke any open file URL.
func (h *pluginHostsV2) cast(ctx context.Context, c plugin.HostCall) (plugin.HostResult, error) {
	active := h.a.Plugins.GlobalInstance(cast.ID)
	if c.PluginID != cast.ID || active == nil || active.Context() != ctx || ctx.Err() != nil || !h.a.Plugins.Active(cast.ID) {
		return result(nil, fs.ErrPermission)
	}
	action := str(arg(c, 0))
	var n int
	if err := decode(arg(c, 1), &n); err != nil {
		return result(nil, err)
	}
	view, err := h.castAction(ctx, c, action, n)
	return result(view, err)
}

func (h *pluginHostsV2) castAction(ctx context.Context, c plugin.HostCall, action string, n int) (cast.View, error) {
	var owner *castOwner
	h.mu.Lock()
	for _, b := range h.bindings {
		if b.kind == "cast" && b.data.(*castOwner).ctx == ctx {
			owner = b.data.(*castOwner)
			break
		}
	}
	if owner == nil && (action == "discover" || action == "airplay") {
		owner = &castOwner{ctx: ctx, session: cast.New(ctx)}
		b := &pluginBinding{kind: "cast", call: c, data: owner, onRemove: func() {
			owner.mu.Lock()
			defer owner.mu.Unlock()
			owner.session.Close()
			owner.clearPlayback(!h.a.closing.Load())
		}}
		h.bindings = append(h.bindings, b)
		context.AfterFunc(ctx, func() { h.remove(b) })
	}
	h.mu.Unlock()
	if owner == nil {
		if action == "status" {
			return cast.View{Status: cast.Status{State: "stopped"}}, nil
		}
		return cast.View{}, fs.ErrPermission
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if action == "status" && owner.monitor != nil {
		return owner.latest, nil
	}
	return h.castActionLocked(owner, c, action, n)
}

func (h *pluginHostsV2) castActionLocked(owner *castOwner, c plugin.HostCall, action string, n int) (cast.View, error) {
	starting := action == "start" || action == "airplay"
	if (action == "discover" || starting) && !officialCast(h.a.Plugins.Plugin(cast.ID)) {
		return cast.View{}, fs.ErrPermission
	}
	if action == "airplay" && !h.nativeReady.Load() {
		return cast.View{Error: "airPlayFailed"}, nil
	}
	var media cast.Media
	var core *player.Core
	var snap player.Snapshot
	if starting {
		core = h.player(c)
		if core != nil {
			snap = core.Info.Snapshot()
			if snap.State == model.StatePlaying || snap.State == model.StatePaused {
				media = cast.Media{URL: snap.CurrentURL, Title: snap.DisplayTitle(false), Position: max(0, int(snap.Position)), Duration: max(0, int(snap.Duration))}
				if action == "airplay" {
					media.AirPlayAnchor = func() (uintptr, float64, float64) {
						if session := h.a.Sessions[core.ID]; session != nil && session.Main != nil {
							return session.Main.AirPlayAnchor()
						}
						return 0, 0, 0
					}
				}
			}
		}
	}
	if owner.core != nil && (!owner.matches(owner.core.Info.Snapshot()) || h.player(plugin.HostCall{Instance: owner.core.Label()}) != owner.core) {
		owner.latest = owner.session.Do("stop", 0, cast.Media{})
		owner.clearPlayback(false)
	}
	view := owner.session.Do(action, n, media)
	if view.Error == "" && starting && core != nil {
		owner.core = core
		owner.url, owner.generation = media.URL, snap.PlaybackGeneration
		view = h.startCastMonitor(owner, c, view, action == "airplay")
	}
	owner.publish(view)
	return view, nil
}

func (owner *castOwner) matches(snap player.Snapshot) bool {
	return snap.CurrentURL == owner.url && snap.PlaybackGeneration == owner.generation &&
		(snap.State == model.StatePlaying || snap.State == model.StatePaused)
}

func (owner *castOwner) publish(view cast.View) {
	owner.latest = view
	if view.State == "stopped" {
		owner.clearPlayback(true)
	} else if owner.remote != nil && view.Error == "" {
		owner.remote.Update(remoteStatus(view))
	}
}

func remoteStatus(view cast.View) player.RemoteStatus {
	return player.RemoteStatus{Position: float64(view.Position), Duration: float64(view.Duration), Paused: view.State == "paused"}
}

func (h *pluginHostsV2) startCastMonitor(owner *castOwner, c plugin.HostCall, view cast.View, airPlay bool) cast.View {
	life, cancel := context.WithCancel(owner.ctx)
	owner.monitor = cancel
	queue := &castCommandQueue{wake: make(chan struct{}, 1)}
	control := func(action string, seconds float64) error { return queue.push(life, action, seconds) }
	interval := 1500 * time.Millisecond
	if airPlay {
		interval = 500 * time.Millisecond
	} else {
		view = owner.handoff(view, control, false)
	}
	go func() {
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			command := castCommand{action: "status"}
			select {
			case <-life.Done():
				return
			case <-queue.wake:
				command = queue.pop()
			case <-tick.C:
			}
			owner.mu.Lock()
			if life.Err() == nil {
				action, seconds := owner.resolveCommand(command)
				view, _ := h.castActionLocked(owner, c, action, seconds)
				if airPlay && owner.core != nil && owner.remote == nil && view.Error == "" && view.State == "paused" {
					owner.publish(owner.handoff(view, control, true))
				}
			}
			owner.mu.Unlock()
		}
	}()
	return view
}

func (owner *castOwner) resolveCommand(command castCommand) (string, int) {
	switch command.action {
	case "toggle":
		if owner.latest.State == "paused" {
			return "resume", 0
		}
		return "pause", 0
	case "seek-relative":
		command.seconds += float64(owner.latest.Position)
		fallthrough
	case "seek":
		limit := float64(7 * 24 * 3600)
		if owner.latest.Duration > 0 {
			limit = min(limit, float64(owner.latest.Duration))
		}
		return "seek", int(math.Round(max(0, min(command.seconds, limit))))
	default:
		return command.action, 0
	}
}

func (owner *castOwner) handoff(view cast.View, control func(string, float64) error, airPlay bool) cast.View {
	snap := owner.core.Info.Snapshot()
	if owner.matches(snap) {
		position := max(0, int(snap.Position))
		if view.Duration > 0 {
			position = min(position, view.Duration)
		}
		if airPlay || snap.CanSeek() && max(position-view.Position, view.Position-position) > 1 {
			// The source can advance while the receiver loads or the user pairs it.
			seek := owner.session.Do("seek", position, cast.Media{})
			if airPlay || seek.Error == "" {
				view = seek
			}
		}
		if view.Error == "" && view.State != "stopped" {
			if view.State == "playing" && snap.State == model.StatePaused {
				view = owner.session.Do("pause", 0, cast.Media{})
			} else if view.State == "paused" && snap.State == model.StatePlaying {
				view = owner.session.Do("resume", 0, cast.Media{})
			}
		}
		if view.Error == "" && view.State != "stopped" {
			owner.remote = owner.core.AttachRemotePlayback(owner.url, owner.generation, remoteStatus(view), control)
			if owner.remote != nil {
				return view
			}
		}
	}
	stopped := owner.session.Do("stop", 0, cast.Media{})
	stopped.Error = view.Error
	return stopped
}

func (owner *castOwner) clearPlayback(continueLocally bool) {
	owner.core = nil
	owner.url = ""
	if owner.monitor != nil {
		owner.monitor()
		owner.monitor = nil
	}
	if owner.remote != nil {
		owner.remote.Detach(continueLocally)
		owner.remote = nil
	}
}

func (a *Application) desktopCast(method, action, playerLabel string, index, seconds *int) (any, error) {
	switch method {
	case "cast_devices":
		action = "discover"
	case "cast_status":
		action = "status"
	}
	n := 0
	switch action {
	case "start":
		if index == nil || *index < 0 {
			return nil, fs.ErrInvalid
		}
		n = *index
	case "seek":
		if seconds == nil || *seconds < 0 {
			return nil, fs.ErrInvalid
		}
		n = *seconds
	case "discover", "status", "pause", "resume", "stop":
	default:
		return nil, fs.ErrInvalid
	}
	if action == "status" && !a.Plugins.Active(cast.ID) {
		return cast.View{Status: cast.Status{State: "stopped"}}, nil
	}
	if !officialCast(a.Plugins.Plugin(cast.ID)) {
		return nil, errors.New("ERR_UNSUPPORTED: install the official Cast plugin")
	}
	if !a.Plugins.Active(cast.ID) && action == "discover" {
		if err := a.Plugins.ActivateOnDemand(cast.ID); err != nil {
			return nil, err
		}
	}
	active := a.Plugins.GlobalInstance(cast.ID)
	if active == nil || !a.Plugins.Active(cast.ID) || active.Context().Err() != nil {
		return nil, errors.New("ERR_NOT_FOUND: discover Cast devices first")
	}
	view, err := a.pluginHosts.castAction(active.Context(), plugin.HostCall{PluginID: cast.ID, Instance: playerLabel}, action, n)
	if errors.Is(err, fs.ErrPermission) {
		return nil, errors.New("ERR_NOT_FOUND: discover Cast devices first")
	}
	return view, err
}
