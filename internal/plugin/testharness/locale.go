package testharness

import (
	"context"
	"fmt"
	"io/fs"
	"runtime"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/buildversion"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// Each case owns its locale so switching languages never changes the desktop
// or another suite. Listeners run on their owning plugin loops.
type localeHost struct {
	mu        sync.Mutex
	tag       string
	listeners map[*plugin.HostCallback]struct{}
}

func (h *localeHost) PreferredLocalizations() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return []string{h.tag}
}

func (h *localeHost) App(_ context.Context, call plugin.HostCall) (plugin.HostResult, error) {
	switch call.Method {
	case "app.getVersion":
		return plugin.HostResult{Value: buildversion.Default}, nil
	case "app.getPlatform":
		return plugin.HostResult{Value: runtime.GOOS}, nil
	case "app.getLocale":
		return plugin.HostResult{Value: h.PreferredLocalizations()[0]}, nil
	case "app.onLocaleChanged", "app.on":
		fn := call.Callbacks["0"]
		if call.Method == "app.on" {
			if event := str(call.Args, 0); event != "localeChanged" && event != "locale-changed" {
				return plugin.HostResult{}, fmt.Errorf("unsupported event %q", event)
			}
			fn = call.Callbacks["1"]
		}
		if fn == nil {
			return plugin.HostResult{}, fs.ErrInvalid
		}
		h.mu.Lock()
		h.listeners[&fn] = struct{}{}
		h.mu.Unlock()
		return plugin.HostResult{Release: func() {
			h.mu.Lock()
			delete(h.listeners, &fn)
			h.mu.Unlock()
		}}, nil
	}
	return plugin.HostResult{}, fmt.Errorf("%s host unavailable", call.Method)
}

func (h *localeHost) change(tag string) error {
	tag = i18n.Match(tag)
	h.mu.Lock()
	if h.tag == tag {
		h.mu.Unlock()
		return nil
	}
	h.tag = tag
	var listeners []plugin.HostCallback
	for fn := range h.listeners {
		listeners = append(listeners, *fn)
	}
	h.mu.Unlock()
	for _, fn := range listeners {
		if _, err := fn(context.Background(), map[string]any{"locale": tag}); err != nil {
			return err
		}
	}
	return nil
}

// Only locale access is available from the desktop utility interface.
func (*localeHost) Ask(string, string) (bool, error)      { return false, fs.ErrPermission }
func (*localeHost) Prompt(string, string) (string, error) { return "", fs.ErrPermission }
func (*localeHost) ChooseFile(context.Context, map[string]any) ([]string, error) {
	return nil, fs.ErrPermission
}
func (*localeHost) ShowInFinder(string) error           { return fs.ErrPermission }
func (*localeHost) OpenExternal(string) error           { return fs.ErrPermission }
func (*localeHost) KeychainRead(string) (string, error) { return "", fs.ErrPermission }
func (*localeHost) KeychainWrite(string, string) error  { return fs.ErrPermission }
func (*localeHost) TrashFile(string) error              { return fs.ErrPermission }
