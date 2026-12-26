package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/MoeForge/moejs/webapi"
)

type InstanceOptions struct {
	Root            string
	PreferencesPath string
	DataDir         string
	TempDir         string
	Manifest        Manifest
	Player          PlayerHost
	Input           InputHost
	Menu            MenuHost
	Subtitle        SubtitleHost
	Scraper         ScraperHost
	Source          SourceHost
	Danmaku         DanmakuHost
	Library         LibraryHost
	Utility         UIUtilityHost
	Global          GlobalHost
	Overlay         OverlayHost
	Sidebar         SidebarHost
	Window          StandaloneWindowHost
	// HostFactory provides independent UI hosts for each plugin and player.
	// An empty player label denotes the global plugin instance.
	HostFactory     func(manifest Manifest, root, playerLabel string) (OverlayHost, SidebarHost, StandaloneWindowHost, MenuHost)
	Hub             *MessageHub
	Label           string
	MutableBuiltins bool
	MemoryLimit     int64
	TaskTimeout     time.Duration
}

// Instance is a running plugin script context.
type Instance = PluginInstance

type PluginInstance struct {
	opts               InstanceOptions
	root               *os.Root
	rt                 *moejs.Runtime
	loop               *eventloop.Loop
	web                *webapi.API
	httpClient         *http.Client
	release            func(func(*moejs.Runtime))
	cancel             context.CancelFunc
	ctx                context.Context
	closed             chan struct{}
	closeOnce          sync.Once
	modules            map[string]moejs.Value
	esm                map[string]*moejs.Module
	stack              []string
	label              string
	messages           map[string]moejs.Value
	events             map[string]map[string]moejs.Value
	inputMu            sync.RWMutex
	inputs             map[string][]inputListener
	playlistBuilder    moejs.Value
	menuEntries        map[uint64]*pluginMenuItem
	menuItems          []*pluginMenuItem
	menuNext           uint64
	subtitleProviders  map[string]moejs.Value
	subtitleRegistered []string
	execHooks          map[uint64][]moejs.Value
	execNext           uint64
	wsServer           *pluginWSServer
	wsHandlers         map[string]moejs.Value
	preferences        map[string]any
	sandbox            *Sandbox
	files              map[*os.File]struct{}
	eventCounter       uint64
	viewMessages       map[string]map[string]moejs.Value
	viewCancels        []func()
	hookValues         []moejs.Value
	hookCancels        []func()
	hookMu             sync.Mutex
	hookClosed         bool
	hookPending        map[*hookContinuation]struct{}
	logMu              sync.Mutex
	logs               []LogEntry
	logSubscribers     map[uint64]func(LogEntry)
	nextLogSubscriber  uint64
	unsubscribe        func()
	workers            sync.WaitGroup
	extensions         []*extensionObject
	extensionTimeout   time.Duration
}

func NewInstance(opts InstanceOptions) (*PluginInstance, error) {
	root, err := os.OpenRoot(opts.Root)
	if err != nil {
		return nil, err
	}
	i := &PluginInstance{opts: opts, root: root, closed: make(chan struct{}), modules: map[string]moejs.Value{}, esm: map[string]*moejs.Module{}, messages: map[string]moejs.Value{}, events: map[string]map[string]moejs.Value{}, inputs: map[string][]inputListener{}, menuEntries: map[uint64]*pluginMenuItem{}, subtitleProviders: map[string]moejs.Value{}, execHooks: map[uint64][]moejs.Value{}, wsHandlers: map[string]moejs.Value{}, files: map[*os.File]struct{}{}, hookPending: map[*hookContinuation]struct{}{}, viewMessages: map[string]map[string]moejs.Value{"overlay": {}, "sidebar": {}, "window": {}}}
	if err = i.loadPreferences(); err != nil {
		root.Close()
		return nil, err
	}
	if opts.Manifest.HasPermission(PermissionFileSystem) && opts.DataDir != "" && opts.TempDir != "" {
		i.sandbox, err = NewSandbox(opts.Manifest, opts.DataDir, opts.TempDir, opts.Root)
		if err != nil {
			root.Close()
			return nil, err
		}
	}
	initialized := false
	defer func() {
		if !initialized && i.sandbox != nil {
			_ = i.sandbox.Close()
		}
	}()
	if opts.MemoryLimit <= 0 {
		opts.MemoryLimit = 64 << 20
	}
	if opts.TaskTimeout <= 0 {
		opts.TaskTimeout = 10 * time.Second
	}
	i.extensionTimeout = opts.TaskTimeout
	rt := moejs.NewRuntime(moejs.Options{MutableIntrinsics: opts.MutableBuiltins, MemoryLimit: opts.MemoryLimit, Importer: &moejs.Importer{Resolve: i.resolveESM}})
	i.rt = rt
	loop, err := eventloop.New(rt, eventloop.Options{TaskTimeout: opts.TaskTimeout, OnError: func(err error) { i.log("error", err.Error()) }})
	if err != nil {
		root.Close()
		return nil, err
	}
	i.loop = loop
	ctx, cancel := context.WithCancel(context.Background())
	i.cancel = cancel
	i.ctx = ctx
	i.httpClient = i.newHTTPClient()
	// fetch remains disabled; IINA's HTTP bridge applies plugin permission checks.
	i.web, err = webapi.Install(loop, webapi.Options{Context: ctx, Client: (*http.Client)(nil)})
	if err != nil {
		cancel()
		loop.Terminate()
		root.Close()
		return nil, err
	}
	console := i.consoleAPI()
	if err = rt.SetGlobal("console", console); err != nil {
		cancel()
		i.web.Close()
		loop.Terminate()
		root.Close()
		return nil, err
	}
	if err = rt.SetGlobal("iina", map[string]any{"http": i.httpAPI(), "global": i.globalAPI(), "event": i.eventAPI(), "console": console, "core": i.coreAPI(), "preferences": i.preferencesAPI(), "file": i.fileAPI(), "mpv": i.mpvAPI(), "input": i.inputAPI(), "playlist": i.playlistAPI(), "menu": i.menuAPI(), "subtitle": i.subtitleAPI(), "utils": i.utilsAPI(), "ws": i.wsAPI(), "overlay": i.webViewAPI("overlay", opts.Overlay, PermissionVideoOverlay), "sidebar": i.webViewAPI("sidebar", opts.Sidebar, ""), "standaloneWindow": i.windowAPI()}); err != nil {
		cancel()
		i.web.Close()
		loop.Terminate()
		root.Close()
		return nil, err
	}
	if opts.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersion {
		if err = rt.SetGlobal("beeplayer", i.beePlayerAPI()); err != nil {
			cancel()
			i.web.Close()
			loop.Terminate()
			root.Close()
			return nil, err
		}
	}
	if err = rt.SetGlobal("require", moejs.NativeFunc(i.require)); err != nil {
		cancel()
		i.web.Close()
		loop.Terminate()
		root.Close()
		return nil, err
	}
	rt.AddLiveRoots(func(add func(moejs.Value)) {
		for _, extension := range i.extensions {
			add(extension.object)
			for _, callback := range extension.methods {
				add(callback)
			}
		}
		for _, v := range i.messages {
			add(v)
		}
		for _, callbacks := range i.viewMessages {
			for _, v := range callbacks {
				add(v)
			}
		}
		for _, v := range i.hookValues {
			add(v)
		}
		for _, v := range i.wsHandlers {
			add(v)
		}
		for _, hooks := range i.execHooks {
			for _, v := range hooks {
				add(v)
			}
		}
		for _, v := range i.subtitleProviders {
			add(v)
		}
		for _, v := range i.menuEntries {
			add(v.object)
			add(v.action)
		}
		add(i.playlistBuilder)
		for _, listeners := range i.inputs {
			for _, v := range listeners {
				add(v.callback)
			}
		}
		for _, callbacks := range i.events {
			for _, v := range callbacks {
				add(v)
			}
		}
		for _, v := range i.modules {
			add(v)
		}
	})
	if err = rt.SetGlobal("global", engine.ObjectValue(rt.Realm().Global)); err != nil {
		cancel()
		i.web.Close()
		loop.Terminate()
		root.Close()
		return nil, err
	}
	if opts.Hub != nil {
		if err = opts.Hub.attach(i); err != nil {
			cancel()
			i.web.Close()
			loop.Terminate()
			root.Close()
			return nil, err
		}
	}
	i.release = loop.Hold()
	if err = loop.Start(); err != nil {
		if opts.Hub != nil {
			opts.Hub.detach(i)
		}
		cancel()
		i.web.Close()
		loop.Terminate()
		root.Close()
		return nil, err
	}
	i.attachView("overlay", opts.Overlay)
	i.attachView("sidebar", opts.Sidebar)
	i.attachView("window", opts.Window)
	if opts.Player != nil {
		i.unsubscribe = opts.Player.Subscribe(i.EmitEvent)
	}
	initialized = true
	return i, nil
}

// Eval executes a classic script on the instance's event loop and returns a Go value.
func (i *PluginInstance) Eval(source string) (any, error) {
	script, err := moejs.CompileScript("<eval>", source)
	if err != nil {
		return nil, err
	}
	type result struct {
		v   any
		err error
	}
	ch := make(chan result, 1)
	if !i.loop.RunOnLoop(func(rt *moejs.Runtime) {
		v, e := rt.RunScript(script)
		if e != nil {
			ch <- result{err: e}
			return
		}
		out, e := rt.ToGo(v)
		ch <- result{out, e}
	}) {
		return nil, errors.New("plugin closed")
	}
	select {
	case r := <-ch:
		return r.v, r.err
	case <-i.closed:
		return nil, errors.New("plugin closed")
	}
}
func (i *PluginInstance) Close() error {
	var err error
	i.closeOnce.Do(func() {
		close(i.closed)
		i.cancel()
		i.cancelHookContinuations()
		for _, cancel := range i.viewCancels {
			if cancel != nil {
				cancel()
			}
		}
		if i.unsubscribe != nil {
			i.unsubscribe()
		}
		if i.opts.Hub != nil {
			i.opts.Hub.detach(i)
		}
		i.web.Close()
		i.release(nil)
		i.loop.Terminate()
		for _, extension := range i.extensions {
			err = errors.Join(err, extension.unregister())
		}
		if i.wsServer != nil {
			i.wsServer.stop()
		}
		if i.opts.Subtitle != nil {
			for _, id := range i.subtitleRegistered {
				_ = i.opts.Subtitle.UnregisterProvider(id)
			}
		}
		for _, cancel := range i.hookCancels {
			if cancel != nil {
				cancel()
			}
		}
		i.workers.Wait()
		i.httpClient.CloseIdleConnections()
		if i.opts.Menu != nil {
			err = errors.Join(err, i.opts.Menu.RemoveAllItems())
		}
		for _, view := range []WebViewHost{i.opts.Overlay, i.opts.Sidebar, i.opts.Window} {
			if view == nil {
				continue
			}
			if host, ok := view.(interface{ Dispose() error }); ok {
				err = errors.Join(err, host.Dispose())
			} else {
				err = errors.Join(err, view.Close())
			}
		}
		for f := range i.files {
			_ = f.Close()
		}
		if i.sandbox != nil {
			_ = i.sandbox.Close()
		}
		err = errors.Join(err, i.root.Close())
	})
	return err
}
func (i *PluginInstance) RunEntry(entry string) error {
	done := make(chan error, 1)
	if !i.loop.RunOnLoop(func(*moejs.Runtime) { _, err := i.loadModule("", entry); done <- err }) {
		return fmt.Errorf("plugin closed")
	}
	select {
	case err := <-done:
		return err
	case <-i.closed:
		return errors.New("plugin closed")
	}
}

func (i *PluginInstance) EmitEvent(name string, args ...any) { i.Emit(name, args...) }
