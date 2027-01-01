package plugin

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/MoeForge/moejs"
)

type exportedAPI struct {
	version string
	object  *extensionObject
}

// Record the public interface a consumer has already imported. Version
// ranges refer to exported APIs, which can differ from a package version.
type apiBinding struct {
	consumer          *PluginInstance
	provider, version string
	methods           []string
}

func (m *Manager) rememberBinding(i *PluginInstance, id, rng string, api *exportedAPI) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := i.opts.permissionOwner
	if p == nil || !p.Available() {
		return
	}
	for _, b := range p.bindings {
		if b.consumer == i && b.provider == id && b.version == rng {
			return
		}
	}
	p.bindings = append(p.bindings, apiBinding{i, id, rng, slices.Sorted(maps.Keys(api.object.methods))})
}

func (m *Manager) checkBindingsLocked(next *ManagedPlugin) error {
	id := next.Manifest.Identifier
	var api *exportedAPI
	if next.global != nil {
		api = next.global.apiExports.Load()
	}
	for client, p := range m.plugins {
		if client == id || !p.Available() {
			continue
		}
		for _, b := range p.bindings {
			if b.provider != id || b.consumer.ctx.Err() != nil {
				continue
			}
			if api == nil || !versionMatches(api.version, b.version) {
				return fmt.Errorf("ERR_DEPENDENT_IN_USE: %s requires %s API %s", client, id, b.version)
			}
			for _, method := range b.methods {
				if _, ok := api.object.methods[method]; !ok {
					return fmt.Errorf("ERR_DEPENDENT_IN_USE: %s requires %s.%s", client, id, method)
				}
			}
		}
	}
	return nil
}

func (i *PluginInstance) extensionAPI() map[string]any {
	return map[string]any{
		"publish": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if i.opts.Label != "" {
				return moejs.Undefined(), errors.New("only a global instance can export an API")
			}
			version := moejs.Arg(a, 0).String()
			if !versionPattern.MatchString(version) {
				return moejs.Undefined(), errors.New("invalid API version")
			}
			obj, e := i.readCallbacks(a)
			if e != nil {
				return moejs.Undefined(), e
			}
			i.callbackID++
			i.callbacks[i.callbackID] = obj
			i.apiExports.Store(&exportedAPI{version, obj})
			return moejs.Undefined(), nil
		}),
		"lookup": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			id, rng := moejs.Arg(a, 0).String(), moejs.Arg(a, 1).String()
			m := i.opts.manager
			if m == nil {
				return moejs.Undefined(), errors.New("extension manager unavailable")
			}
			provider := m.GlobalInstance(id)
			if provider == nil {
				return moejs.Undefined(), fmt.Errorf("extension %s unavailable", id)
			}
			remote := provider.apiExports.Load()
			if remote == nil || !versionMatches(remote.version, rng) {
				return moejs.Undefined(), fmt.Errorf("no compatible API for %s %s", id, rng)
			}
			m.rememberBinding(i, id, rng, remote)
			methods := map[string]any{}
			for key := range remote.object.methods {
				methods[key] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
					raw, e := i.rt.ToGo(moejs.Arg(args, 0))
					if e != nil {
						return moejs.Undefined(), e
					}
					input, e := jsonCopy(raw)
					if e != nil {
						return moejs.Undefined(), e
					}
					return i.async(func() (any, error) {
						active := m.GlobalInstance(id)
						if active == nil {
							return nil, errors.New("extension disabled")
						}
						api := active.apiExports.Load()
						if api == nil || !versionMatches(api.version, rng) {
							return nil, errors.New("API changed")
						}
						var result any
						e := api.object.call(i.ctx, key, input, &result)
						return result, e
					}), nil
				})
			}
			return i.rt.FromGo(methods)
		}),
	}
}

var versionPattern = regexp.MustCompile(`^v?[0-9]+(?:\.[0-9]+){0,2}(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

func versionParts(v string) (parts [3]int) {
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "-")
	v, _, _ = strings.Cut(v, "+")
	for n, s := range strings.Split(v, ".") {
		if n < 3 {
			parts[n], _ = strconv.Atoi(s)
		}
	}
	return
}

func prerelease(version string) string {
	version, _, _ = strings.Cut(version, "+")
	_, pre, _ := strings.Cut(version, "-")
	return pre
}

// A release sorts after prereleases. Numeric identifiers sort before text.
func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for n := range min(len(left), len(right)) {
		x, y := left[n], right[n]
		if x == y {
			continue
		}
		a, ea := strconv.ParseUint(x, 10, 64)
		b, eb := strconv.ParseUint(y, 10, 64)
		switch {
		case ea == nil && eb == nil:
			return cmp.Compare(a, b)
		case ea == nil:
			return -1
		case eb == nil:
			return 1
		default:
			return strings.Compare(x, y)
		}
	}
	return cmp.Compare(len(left), len(right))
}

func splitRange(s string) (string, string) {
	for _, op := range []string{"^", "~", ">=", "<=", ">", "<", "="} {
		if v, ok := strings.CutPrefix(s, op); ok {
			return op, v
		}
	}
	return "", s
}

func validRange(s string) bool {
	if s == "*" {
		return true
	}
	if len(strings.Fields(s)) == 0 {
		return false
	}
	for _, x := range strings.Fields(s) {
		_, v := splitRange(x)
		if !versionPattern.MatchString(v) {
			return false
		}
	}
	return true
}

func versionMatches(version, rng string) bool {
	if rng == "*" {
		return true
	}
	if !validRange(rng) || !versionPattern.MatchString(version) {
		return false
	}
	current := versionParts(version)
	for _, term := range strings.Fields(rng) {
		op, v := splitRange(term)
		base := versionParts(v)
		cmp := 0
		for j := range base {
			if current[j] < base[j] {
				cmp = -1
				break
			}
			if current[j] > base[j] {
				cmp = 1
				break
			}
		}
		if cmp == 0 {
			cmp = comparePrerelease(prerelease(version), prerelease(v))
		}
		switch op {
		case "^":
			if cmp < 0 || current[0] != base[0] || base[0] == 0 && (current[1] != base[1] || base[1] == 0 && current[2] != base[2]) {
				return false
			}
		case "~":
			if cmp < 0 || current[0] != base[0] || current[1] != base[1] {
				return false
			}
		case ">=":
			if cmp < 0 {
				return false
			}
		case "<=":
			if cmp > 0 {
				return false
			}
		case ">":
			if cmp <= 0 {
				return false
			}
		case "<":
			if cmp >= 0 {
				return false
			}
		default:
			if cmp != 0 {
				return false
			}
		}
	}
	return true
}

// IsNewerVersion reports whether candidate is a newer semantic plugin version.
func IsNewerVersion(candidate, installed string) bool {
	return versionPattern.MatchString(candidate) && versionMatches(candidate, ">"+installed)
}
