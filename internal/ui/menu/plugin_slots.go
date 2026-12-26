package menu

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

func (mc *MenuController) menuEvalContext(snap player.Snapshot, hasCore bool) map[string]any {
	return map[string]any{
		"window": map[string]any{
			"kind":       "main",
			"fullscreen": snap.IsFullScreen,
			"onTop":      snap.IsOnTop,
		},
		"playback": map[string]any{
			"hasCore":  hasCore,
			"playing":  snap.State == model.StatePlaying,
			"paused":   snap.State == model.StatePaused,
			"hasVideo": hasCore && snap.IsAudioOnly != model.MediaIsAudio,
		},
	}
}

func (mc *MenuController) pluginSlotMenuItems(slotID string, evalCtx map[string]any) []*mygo.MenuItem {
	if mc.deps.PluginUI == nil {
		return nil
	}
	resolved := mc.deps.PluginUI.ResolveSlot(slotID, nil, evalCtx)
	if len(resolved.Items) == 0 {
		return nil
	}
	var out []*mygo.MenuItem
	for _, it := range resolved.Items {
		if it.IsBuiltin() || it.Mutation == nil {
			continue
		}
		if mi := mc.mutationToMenuItem(slotID, *it.Mutation); mi != nil {
			out = append(out, mi)
		}
	}
	return out
}

func (mc *MenuController) mutationToMenuItem(slotID string, mut pluginui.SlotMutation) *mygo.MenuItem {
	if mut.Surface.Meta != nil {
		if sep, ok := mut.Surface.Meta["separator"].(bool); ok && sep {
			return mygo.Separator()
		}
	}
	label := strings.TrimSpace(mut.Surface.Title)
	if label == "" {
		label = mut.ID
	}
	id := fmt.Sprintf("pluginui.%s.%s.%s", slotID, mut.PluginID, mut.ID)
	mi := &mygo.MenuItem{
		ID:    id,
		Label: label,
	}
	if mut.Surface.Meta != nil {
		if acc, ok := mut.Surface.Meta["accelerator"].(string); ok && acc != "" {
			mi.Accelerator = acc
		}
		if dis, ok := mut.Surface.Meta["disabled"].(bool); ok {
			mi.Disabled = dis
		}
		if chk, ok := mut.Surface.Meta["checked"].(bool); ok {
			mi.Type = mygo.MenuItemCheckbox
			mi.Checked = chk
		}
		if rawSub, ok := mut.Surface.Meta["items"].([]any); ok && len(rawSub) > 0 {
			mi.Type = mygo.MenuItemSubmenu
			mi.Submenu = mc.parseSlotSubmenuItems(id, slotID, mut.PluginID, mut.Surface.SurfaceID, rawSub)
		}
	}
	if len(mi.Submenu) == 0 {
		cm := mut
		mi.Click = func(*mygo.MenuItem, *mygo.Window) {
			if mc.deps.OnPluginAction == nil {
				return
			}
			act := cm.Surface.Action
			if act == "" {
				act = cm.ID
			}
			mc.deps.OnPluginAction(pluginui.ActionEvent{
				PluginID:  cm.PluginID,
				SurfaceID: cm.Surface.SurfaceID,
				Action:    act,
				Payload: map[string]any{
					"slot":       slotID,
					"mutationId": cm.ID,
				},
			})
		}
	}
	return mi
}

func (mc *MenuController) parseSlotSubmenuItems(prefix, slotID, pluginID, surfaceID string, rawItems []any) []*mygo.MenuItem {
	out := make([]*mygo.MenuItem, 0, len(rawItems))
	for i, raw := range rawItems {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if sep, ok := m["separator"].(bool); ok && sep {
			out = append(out, mygo.Separator())
			continue
		}
		title, _ := m["title"].(string)
		if strings.TrimSpace(title) == "" {
			title, _ = m["label"].(string)
		}
		if strings.TrimSpace(title) == "" {
			continue
		}
		itemID := fmt.Sprintf("%s.%d", prefix, i)
		subItem := &mygo.MenuItem{
			ID:    itemID,
			Label: title,
		}
		if acc, ok := m["accelerator"].(string); ok {
			subItem.Accelerator = acc
		}
		if dis, ok := m["disabled"].(bool); ok {
			subItem.Disabled = dis
		}
		if chk, ok := m["checked"].(bool); ok {
			subItem.Type = mygo.MenuItemCheckbox
			subItem.Checked = chk
		}
		if children, ok := m["items"].([]any); ok && len(children) > 0 {
			subItem.Type = mygo.MenuItemSubmenu
			subItem.Submenu = mc.parseSlotSubmenuItems(itemID, slotID, pluginID, surfaceID, children)
		} else {
			act, _ := m["action"].(string)
			if act == "" {
				act = title
			}
			actCopy := act
			titleCopy := title
			subItem.Click = func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnPluginAction != nil {
					mc.deps.OnPluginAction(pluginui.ActionEvent{
						PluginID:  pluginID,
						SurfaceID: surfaceID,
						Action:    actCopy,
						Payload: map[string]any{
							"slot":  slotID,
							"title": titleCopy,
						},
					})
				}
			}
		}
		out = append(out, subItem)
	}
	return out
}

func (mc *MenuController) appendPluginSlotItems(submenu []*mygo.MenuItem, slotID string, evalCtx map[string]any) []*mygo.MenuItem {
	extra := mc.pluginSlotMenuItems(slotID, evalCtx)
	if len(extra) == 0 {
		return submenu
	}
	if len(submenu) > 0 {
		submenu = append(submenu, mygo.Separator())
	}
	return append(submenu, extra...)
}

// customAppMenuGroups returns any extra top-level menu.app.<group> slot groups
// beyond the standard 8 built-in menu groups, sorted deterministically.
func (mc *MenuController) customAppMenuGroups(evalCtx map[string]any) []*mygo.MenuItem {
	if mc.deps.PluginUI == nil {
		return nil
	}
	known := map[string]bool{
		"menu.app":           true,
		"menu.app.file":      true,
		"menu.app.playback":  true,
		"menu.app.video":     true,
		"menu.app.audio":     true,
		"menu.app.subtitles": true,
		"menu.app.plugin":    true,
		"menu.app.window":    true,
		"menu.app.help":      true,
	}
	snap := mc.deps.PluginUI.Snapshot()
	var customSlots []string
	for _, m := range snap.Mutations {
		if strings.HasPrefix(m.SlotID, "menu.app.") && !known[m.SlotID] && !slices.Contains(customSlots, m.SlotID) {
			customSlots = append(customSlots, m.SlotID)
		}
	}
	slices.Sort(customSlots)
	var out []*mygo.MenuItem
	for _, slotID := range customSlots {
		items := mc.pluginSlotMenuItems(slotID, evalCtx)
		if len(items) == 0 {
			continue
		}
		group := strings.TrimPrefix(slotID, "menu.app.")
		label := strings.ToUpper(group[:1]) + group[1:]
		out = append(out, &mygo.MenuItem{
			ID:      slotID,
			Label:   label,
			Submenu: items,
		})
	}
	return out
}
