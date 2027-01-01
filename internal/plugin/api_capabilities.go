package plugin

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/MoeForge/moejs"
)

type userGestureKey struct{}

// WithUserGesture is for native input dispatch only. Never derive it from
// plugin payload fields, command names, background tasks or remote requests.
func WithUserGesture(ctx context.Context) context.Context {
	return context.WithValue(ctx, userGestureKey{}, new(atomic.Bool))
}

func consumeUserGesture(ctx context.Context) bool {
	consumed, _ := ctx.Value(userGestureKey{}).(*atomic.Bool)
	return consumed != nil && consumed.CompareAndSwap(false, true)
}

// A gesture is scoped to a single synchronous invocation, never a timer,
// Promise continuation or another callback on the same JS loop.
func (i *PluginInstance) invokeCallback(trusted bool, fn, receiver moejs.Value, args ...moejs.Value) (moejs.Value, error) {
	previous := i.userGesture
	i.userGesture = trusted
	defer func() { i.userGesture = previous }()
	return i.rt.CallFunction(fn, receiver, args...)
}

func (i *PluginInstance) capabilityStatus(key string) string {
	v := i.opts.Manifest
	if !slices.Contains(v.HostCapabilities.Required, key) && !slices.Contains(v.HostCapabilities.Optional, key) {
		return "unknown"
	}
	spec, ok := capabilityRegistry[key]
	if !ok || !spec.present(i.opts) {
		return "unsupported"
	}
	if spec.permission == "" || v.HasPermission(spec.permission) {
		return "available"
	}
	if !slices.Contains(v.OptionalPermissions, spec.permission) {
		return "denied"
	}
	granted, decided := i.optionalDecision(spec.permission)
	if granted {
		return "available"
	}
	if decided {
		return "denied"
	}
	return "needsConsent"
}

func (i *PluginInstance) capabilitiesAPI() map[string]any {
	return map[string]any{
		"status": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			return moejs.String(i.capabilityStatus(moejs.Arg(args, 0).String())), nil
		}),
		"has": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			return moejs.Bool(i.capabilityStatus(moejs.Arg(args, 0).String()) == "available"), nil
		}),
		"request": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			key := moejs.Arg(args, 0).String()
			status := i.capabilityStatus(key)
			if status != "needsConsent" || !i.userGesture {
				return i.async(func() (any, error) { return status == "available", nil }), nil
			}
			i.userGesture = false
			return i.async(func() (any, error) { return i.requestOptionalPermission(capabilityRegistry[key].permission) }), nil
		}),
	}
}
