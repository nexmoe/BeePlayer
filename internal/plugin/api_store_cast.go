package plugin

import (
	"io/fs"

	"github.com/MoeForge/moejs"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cast"
)

// The native companion is private to the store's global Cast instance. The
// application also checks the installed bundle against the embedded archive.
func (i *PluginInstance) bindStoreCast(b bridge) {
	if i.opts.Manifest.Identifier != cast.ID || i.opts.Label != "" || i.opts.Player != nil || i.opts.Playback == nil || i.opts.permissionOwner == nil {
		return
	}
	b["player"]["cast"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		for _, perm := range []string{PermissionPlaybackRead, PermissionPlaybackControl, PermissionNetwork} {
			if err := i.checkPermission(perm); err != nil {
				return moejs.Undefined(), err
			}
		}
		raw, err := i.rt.ToGo(moejs.Arg(args, 0))
		input, _ := raw.([]any)
		if err != nil || len(input) != 3 {
			return moejs.Undefined(), fs.ErrInvalid
		}
		action, _ := input[0].(string)
		if action != "status" {
			if !i.userGesture {
				return moejs.Undefined(), fs.ErrPermission
			}
			i.userGesture = false
		}
		// Keep the originating window even if focus changes before the
		// asynchronous network operation gets a chance to run.
		label, _ := input[2].(string)
		if (action == "start" || action == "airplay") && (label == "" || label == "global") {
			return moejs.Undefined(), fs.ErrPermission
		}
		c := HostCall{Method: "player.cast", PluginID: cast.ID, Instance: label, Args: input[:2]}
		return i.async(func() (any, error) {
			r, err := i.opts.Playback.Playback(i.ctx, c)
			return r.Value, err
		}), nil
	})
}
