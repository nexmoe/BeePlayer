package plugin

import (
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"

	"github.com/MoeForge/moejs"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

var localeTag = regexp.MustCompile(`^[A-Za-z0-9]+(?:-[A-Za-z0-9]+)*$`)

type Localizer struct {
	config I18n
	read   func(string) ([]byte, error)
	mu     sync.Mutex
	cache  map[string]map[string]string
}

func NewLocalizer(config I18n, read func(string) ([]byte, error)) *Localizer {
	return &Localizer{config: config, read: read, cache: make(map[string]map[string]string)}
}

func bundleLocalizer(config I18n, dir string) *Localizer {
	return NewLocalizer(config, func(name string) ([]byte, error) {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		file, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
			return nil, os.ErrInvalid
		}
		const limit = 1 << 20
		data, err := io.ReadAll(io.LimitReader(file, limit+1))
		if len(data) > limit {
			return nil, os.ErrInvalid
		}
		return data, err
	})
}

// Text resolves a $t:key label in an active locale, its parent locales, and the default locale.
func (l *Localizer) Text(locale, label string) string {
	key, ok := strings.CutPrefix(label, "$t:")
	if !ok {
		return label
	}
	if l == nil {
		return key
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if localeTag.MatchString(locale) {
		for tag := locale; tag != ""; {
			if val, ok := l.messages(tag)[key]; ok {
				return val
			}
			index := strings.LastIndexByte(tag, '-')
			if index < 0 {
				break
			}
			tag = tag[:index]
		}
	}
	if tag := cmp.Or(l.config.DefaultLocale, "en"); localeTag.MatchString(tag) {
		if val, ok := l.messages(tag)[key]; ok {
			return val
		}
	}
	return key
}

func (l *Localizer) messages(locale string) map[string]string {
	if messages, ok := l.cache[locale]; ok {
		return messages
	}
	var messages map[string]string
	if data, err := l.read(path.Join(cmp.Or(l.config.Dir, "locales"), locale+".json")); err == nil {
		if json.Unmarshal(data, &messages) != nil {
			messages = nil
		}
	}
	l.cache[locale] = messages
	return messages
}

func (p *ManagedPlugin) Text(locale, label string) string {
	if p.nativeBuiltin() {
		if key, ok := strings.CutPrefix(label, "$t:"); ok {
			return i18n.In(locale, key)
		}
	}
	return p.localizer.Text(locale, label)
}

func (i *PluginInstance) i18nAPI() map[string]any {
	loc := bundleLocalizer(i.opts.Manifest.I18n, i.opts.Root)
	if p := i.opts.permissionOwner; p != nil && p.assets != nil {
		loc = p.localizer
	}
	getLocale := func() string {
		if utility := i.opts.Utility; utility != nil {
			if preferred := utility.PreferredLocalizations(); len(preferred) > 0 {
				return strings.ReplaceAll(preferred[0], "_", "-")
			}
		}
		return i18n.Locale()
	}
	return map[string]any{
		"getLocale": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return i.rt.FromGo(getLocale())
		}),
		"t": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			return i.rt.FromGo(loc.Text(getLocale(), "$t:"+moejs.Arg(args, 0).String()))
		}),
	}
}
