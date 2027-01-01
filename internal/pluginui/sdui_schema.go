package pluginui

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
)

// MaxSDUINodes is the default safety budget for active nodes per SDUI surface.
const MaxSDUINodes = 2000

// SDUIBatchInterval is the 60Hz (16ms) frame-batching window for rapid Render/Patch updates.
const SDUIBatchInterval = 16 * time.Millisecond

// Patch operation kinds for SDUIPatchOp.Op.
const (
	PatchReplaceNode = "replaceNode"
	PatchSetProps    = "setProps"
	PatchInsertChild = "insertChild"
	PatchRemoveChild = "removeChild"
)

// SDUINode represents a single declarative UI node emitted by a plugin.
type SDUINode struct {
	Type     string         `json:"type"`
	Key      string         `json:"key,omitempty"`
	Props    map[string]any `json:"props,omitempty"`
	Children []*SDUINode    `json:"children,omitempty"`
	Style    map[string]any `json:"style,omitempty"`
}

// Clone returns a deep copy of the node tree so caller mutations cannot race with rendering.
func (n *SDUINode) Clone() *SDUINode {
	if n == nil {
		return nil
	}
	cp := &SDUINode{
		Type: n.Type,
		Key:  n.Key,
	}
	if n.Props != nil {
		cp.Props = cloneMap(n.Props)
	}
	if n.Style != nil {
		cp.Style = cloneMap(n.Style)
	}
	if len(n.Children) > 0 {
		cp.Children = make([]*SDUINode, len(n.Children))
		for i, ch := range n.Children {
			cp.Children[i] = ch.Clone()
		}
	}
	return cp
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneValue(v)
	}
	return dst
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		cp := make([]any, len(x))
		for i, item := range x {
			cp[i] = cloneValue(item)
		}
		return cp
	case []string:
		return slices.Clone(x)
	case [][]string:
		cp := slices.Clone(x)
		for i, row := range cp {
			cp[i] = slices.Clone(row)
		}
		return cp
	case []map[string]any:
		cp := slices.Clone(x)
		for i, item := range cp {
			cp[i] = cloneMap(item)
		}
		return cp
	default:
		return v
	}
}

// SDUIPatchOp describes an incremental keyed mutation against an existing SDUI tree.
type SDUIPatchOp struct {
	Op        string         `json:"op"`                  // replaceNode | setProps | insertChild | removeChild
	TargetKey string         `json:"targetKey,omitempty"` // key of target node (replaceNode, setProps, removeChild)
	ParentKey string         `json:"parentKey,omitempty"` // key of parent container (insertChild, removeChild)
	Index     int            `json:"index,omitempty"`     // child insertion index (-1 appends)
	Node      *SDUINode      `json:"node,omitempty"`      // replacement or inserted node
	Props     map[string]any `json:"props,omitempty"`     // merged props for setProps
	Style     map[string]any `json:"style,omitempty"`     // optional merged style for setProps
}

// SDUIValidationError is a structured diagnostic returned when an SDUI tree or patch violates the schema.
type SDUIValidationError struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	NodeKey string `json:"nodeKey,omitempty"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

func (e *SDUIValidationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Hint != "" {
		return fmt.Sprintf("%s at %s: %s (%s)", e.Code, e.Path, e.Message, e.Hint)
	}
	return fmt.Sprintf("%s at %s: %s", e.Code, e.Path, e.Message)
}

// SDUIPropSpec documents one allowed property on an SDUI component.
type SDUIPropSpec struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"` // string | number | boolean | array | object | action | any
	Required    bool     `json:"required,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Description string   `json:"description,omitempty"`
}

// SDUIComponentSpec is the single-source-of-truth definition for a Native SDUI component.
type SDUIComponentSpec struct {
	Type           string         `json:"type"`
	Category       string         `json:"category"` // layout | typography | controls | media | data
	AllowsChildren bool           `json:"allowsChildren"`
	Description    string         `json:"description"`
	Props          []SDUIPropSpec `json:"props,omitempty"`
}

var (
	enumAlign     = []string{"start", "center", "end", "stretch"}
	enumJustify   = []string{"start", "center", "end", "between", "around", "evenly"}
	enumTone      = []string{"default", "primary", "secondary", "muted", "brand", "positive", "warning", "danger"}
	enumVariant   = []string{"primary", "secondary", "ghost", "danger", "pill"}
	enumDirection = []string{"horizontal", "vertical"}
)

var canonicalSDUIComponents = []SDUIComponentSpec{
	// Layout
	{
		Type: "row", Category: "layout", AllowsChildren: true,
		Description: "Horizontal flex container",
		Props: []SDUIPropSpec{
			{Name: "gap", Type: "number"},
			{Name: "align", Type: "string", Enum: enumAlign},
			{Name: "justify", Type: "string", Enum: enumJustify},
			{Name: "wrap", Type: "boolean"},
			{Name: "padding", Type: "number"},
		},
	},
	{
		Type: "column", Category: "layout", AllowsChildren: true,
		Description: "Vertical flex container",
		Props: []SDUIPropSpec{
			{Name: "gap", Type: "number"},
			{Name: "align", Type: "string", Enum: enumAlign},
			{Name: "justify", Type: "string", Enum: enumJustify},
			{Name: "padding", Type: "number"},
		},
	},
	{
		Type: "grid", Category: "layout", AllowsChildren: true,
		Description: "Responsive multi-column grid container",
		Props: []SDUIPropSpec{
			{Name: "columns", Type: "number"},
			{Name: "minColWidth", Type: "number"},
			{Name: "gap", Type: "number"},
		},
	},
	{
		Type: "card", Category: "layout", AllowsChildren: true,
		Description: "StudioCard (12px radius, 1 DIP border) or dark cinema frosted card",
		Props: []SDUIPropSpec{
			{Name: "title", Type: "string"},
			{Name: "subtitle", Type: "string"},
			{Name: "padding", Type: "number"},
			{Name: "clickable", Type: "boolean"},
			{Name: "onClick", Type: "action"},
		},
	},
	{
		Type: "section", Category: "layout", AllowsChildren: true,
		Description: "Titled content section with optional trailing header action",
		Props: []SDUIPropSpec{
			{Name: "title", Type: "string"},
			{Name: "subtitle", Type: "string"},
			{Name: "gap", Type: "number"},
		},
	},
	{
		Type: "scroll", Category: "layout", AllowsChildren: true,
		Description: "Scrollable container (vertical or horizontal)",
		Props: []SDUIPropSpec{
			{Name: "direction", Type: "string", Enum: enumDirection},
			{Name: "maxHeight", Type: "number"},
		},
	},
	{
		Type: "split", Category: "layout", AllowsChildren: true,
		Description: "Resizable two-pane split container",
		Props: []SDUIPropSpec{
			{Name: "direction", Type: "string", Enum: enumDirection},
			{Name: "size", Type: "number"},
		},
	},
	{
		Type: "tabs", Category: "layout", AllowsChildren: true,
		Description: "Tabbed panel switcher",
		Props: []SDUIPropSpec{
			{Name: "tabs", Type: "array"},
			{Name: "active", Type: "number"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "accordion", Category: "layout", AllowsChildren: true,
		Description: "Collapsible disclosure section",
		Props: []SDUIPropSpec{
			{Name: "title", Type: "string"},
			{Name: "open", Type: "boolean"},
			{Name: "onToggle", Type: "action"},
		},
	},
	{
		Type: "spacer", Category: "layout", AllowsChildren: false,
		Description: "Flexible or fixed-size empty spacer",
		Props: []SDUIPropSpec{
			{Name: "size", Type: "number"},
		},
	},
	{
		Type: "divider", Category: "layout", AllowsChildren: false,
		Description: "1 DIP hairline horizontal or vertical divider",
		Props: []SDUIPropSpec{
			{Name: "direction", Type: "string", Enum: enumDirection},
		},
	},
	{
		Type: "empty", Category: "layout", AllowsChildren: true,
		Description: "Calm empty state placeholder with icon, title, subtitle, and optional actions",
		Props: []SDUIPropSpec{
			{Name: "icon", Type: "string"},
			{Name: "title", Type: "string"},
			{Name: "subtitle", Type: "string"},
		},
	},

	// Typography & Media
	{
		Type: "text", Category: "typography", AllowsChildren: false,
		Description: "Body or secondary text label",
		Props: []SDUIPropSpec{
			{Name: "text", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "tone", Type: "string", Enum: enumTone},
			{Name: "size", Type: "number"},
			{Name: "weight", Type: "string", Enum: []string{"regular", "medium", "semibold", "bold"}},
			{Name: "singleLine", Type: "boolean"},
			{Name: "selectable", Type: "boolean"},
		},
	},
	{
		Type: "heading", Category: "typography", AllowsChildren: false,
		Description: "Semantic heading (level 1-4)",
		Props: []SDUIPropSpec{
			{Name: "text", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "level", Type: "number"},
			{Name: "tone", Type: "string", Enum: enumTone},
		},
	},
	{
		Type: "badge", Category: "typography", AllowsChildren: false,
		Description: "Rounded pill badge with semantic tone",
		Props: []SDUIPropSpec{
			{Name: "text", Type: "string"},
			{Name: "label", Type: "string"},
			{Name: "tone", Type: "string", Enum: enumTone},
		},
	},
	{
		Type: "tag", Category: "typography", AllowsChildren: false,
		Description: "Compact metadata chip or removable tag",
		Props: []SDUIPropSpec{
			{Name: "text", Type: "string"},
			{Name: "label", Type: "string"},
			{Name: "tone", Type: "string", Enum: enumTone},
			{Name: "onClick", Type: "action"},
		},
	},
	{
		Type: "icon", Category: "typography", AllowsChildren: false,
		Description: "Kubai Line vector icon resolved from BeePlayer icon registry",
		Props: []SDUIPropSpec{
			{Name: "name", Type: "string"},
			{Name: "size", Type: "number"},
			{Name: "tone", Type: "string", Enum: enumTone},
		},
	},
	{
		Type: "image", Category: "typography", AllowsChildren: false,
		Description: "Image view with fallback placeholder",
		Props: []SDUIPropSpec{
			{Name: "src", Type: "string"},
			{Name: "alt", Type: "string"},
			{Name: "width", Type: "number"},
			{Name: "height", Type: "number"},
			{Name: "radius", Type: "number"},
			{Name: "fit", Type: "string", Enum: []string{"contain", "cover", "fill"}},
		},
	},
	{
		Type: "avatar", Category: "typography", AllowsChildren: false,
		Description: "Circular user or creator avatar",
		Props: []SDUIPropSpec{
			{Name: "name", Type: "string"},
			{Name: "src", Type: "string"},
			{Name: "size", Type: "number"},
		},
	},
	{
		Type: "markdown", Category: "typography", AllowsChildren: false,
		Description: "Native CommonMark/GFM markdown renderer",
		Props: []SDUIPropSpec{
			{Name: "text", Type: "string"},
			{Name: "content", Type: "string"},
		},
	},
	{
		Type: "code", Category: "typography", AllowsChildren: false,
		Description: "Monospace inline or block code display",
		Props: []SDUIPropSpec{
			{Name: "text", Type: "string"},
			{Name: "code", Type: "string"},
			{Name: "language", Type: "string"},
			{Name: "inline", Type: "boolean"},
		},
	},
	{
		Type: "kv", Category: "typography", AllowsChildren: false,
		Description: "Key-value telemetry or metadata row",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "key", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "tone", Type: "string", Enum: enumTone},
		},
	},
	{
		Type: "stat", Category: "typography", AllowsChildren: false,
		Description: "KPI metric display with label, value, and optional delta",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "delta", Type: "string"},
			{Name: "tone", Type: "string", Enum: enumTone},
		},
	},

	// Controls & Forms
	{
		Type: "button", Category: "controls", AllowsChildren: false,
		Description: "Native action button (primary, secondary, ghost, danger, pill)",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "text", Type: "string"},
			{Name: "icon", Type: "string"},
			{Name: "variant", Type: "string", Enum: enumVariant},
			{Name: "disabled", Type: "boolean"},
			{Name: "tooltip", Type: "string"},
			{Name: "onClick", Type: "action"},
		},
	},
	{
		Type: "iconButton", Category: "controls", AllowsChildren: false,
		Description: "Compact icon-only button with tooltip",
		Props: []SDUIPropSpec{
			{Name: "icon", Type: "string"},
			{Name: "label", Type: "string"},
			{Name: "tooltip", Type: "string"},
			{Name: "active", Type: "boolean"},
			{Name: "disabled", Type: "boolean"},
			{Name: "size", Type: "number"},
			{Name: "onClick", Type: "action"},
		},
	},
	{
		Type: "toggle", Category: "controls", AllowsChildren: false,
		Description: "Native boolean switch control",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "checked", Type: "boolean"},
			{Name: "value", Type: "boolean"},
			{Name: "disabled", Type: "boolean"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "checkbox", Category: "controls", AllowsChildren: false,
		Description: "Native checkbox control",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "checked", Type: "boolean"},
			{Name: "value", Type: "boolean"},
			{Name: "disabled", Type: "boolean"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "radioGroup", Category: "controls", AllowsChildren: false,
		Description: "Mutually exclusive radio option list",
		Props: []SDUIPropSpec{
			{Name: "options", Type: "array"},
			{Name: "value", Type: "string"},
			{Name: "direction", Type: "string", Enum: enumDirection},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "select", Category: "controls", AllowsChildren: false,
		Description: "Native dropdown select control",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "options", Type: "array"},
			{Name: "value", Type: "string"},
			{Name: "disabled", Type: "boolean"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "segmented", Category: "controls", AllowsChildren: false,
		Description: "Segmented pill/tab selector",
		Props: []SDUIPropSpec{
			{Name: "options", Type: "array"},
			{Name: "value", Type: "any"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "input", Category: "controls", AllowsChildren: false,
		Description: "Single-line text input",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "placeholder", Type: "string"},
			{Name: "password", Type: "boolean"},
			{Name: "disabled", Type: "boolean"},
			{Name: "onChange", Type: "action"},
			{Name: "onSubmit", Type: "action"},
		},
	},
	{
		Type: "textarea", Category: "controls", AllowsChildren: false,
		Description: "Multi-line text area",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "placeholder", Type: "string"},
			{Name: "rows", Type: "number"},
			{Name: "disabled", Type: "boolean"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "slider", Category: "controls", AllowsChildren: false,
		Description: "Continuous or stepped range slider",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "value", Type: "number"},
			{Name: "min", Type: "number"},
			{Name: "max", Type: "number"},
			{Name: "step", Type: "number"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "numberInput", Category: "controls", AllowsChildren: false,
		Description: "Numeric input with stepper controls",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "value", Type: "number"},
			{Name: "min", Type: "number"},
			{Name: "max", Type: "number"},
			{Name: "step", Type: "number"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "searchInput", Category: "controls", AllowsChildren: false,
		Description: "Search text field with search icon and clear action",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "placeholder", Type: "string"},
			{Name: "onChange", Type: "action"},
			{Name: "onSubmit", Type: "action"},
		},
	},
	{
		Type: "colorPicker", Category: "controls", AllowsChildren: false,
		Description: "Native color swatch & picker control",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "filePicker", Category: "controls", AllowsChildren: false,
		Description: "File or directory chooser button with selected path display",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "value", Type: "string"},
			{Name: "placeholder", Type: "string"},
			{Name: "directory", Type: "boolean"},
			{Name: "multiple", Type: "boolean"},
			{Name: "onChange", Type: "action"},
		},
	},
	{
		Type: "form", Category: "controls", AllowsChildren: true,
		Description: "Form grouping container with submit action",
		Props: []SDUIPropSpec{
			{Name: "gap", Type: "number"},
			{Name: "onSubmit", Type: "action"},
		},
	},

	// Media-Specific
	{
		Type: "posterCard", Category: "media", AllowsChildren: false,
		Description: "2:3 media poster card matching WelcomeWindow library wall",
		Props: []SDUIPropSpec{
			{Name: "title", Type: "string"},
			{Name: "subtitle", Type: "string"},
			{Name: "image", Type: "string"},
			{Name: "badges", Type: "array"},
			{Name: "progress", Type: "number"},
			{Name: "onClick", Type: "action"},
		},
	},
	{
		Type: "wideCard", Category: "media", AllowsChildren: false,
		Description: "16:9 continue-watching wide media card",
		Props: []SDUIPropSpec{
			{Name: "title", Type: "string"},
			{Name: "subtitle", Type: "string"},
			{Name: "image", Type: "string"},
			{Name: "progress", Type: "number"},
			{Name: "durationText", Type: "string"},
			{Name: "onClick", Type: "action"},
		},
	},
	{
		Type: "episodeRow", Category: "media", AllowsChildren: false,
		Description: "Episode list item with index, title, duration, and watched indicator",
		Props: []SDUIPropSpec{
			{Name: "number", Type: "any"},
			{Name: "title", Type: "string"},
			{Name: "subtitle", Type: "string"},
			{Name: "duration", Type: "string"},
			{Name: "progress", Type: "number"},
			{Name: "active", Type: "boolean"},
			{Name: "onClick", Type: "action"},
		},
	},
	{
		Type: "mediaSpecs", Category: "media", AllowsChildren: false,
		Description: "Inline technical spec pills (4K, HDR, DV, Atmos, codec)",
		Props: []SDUIPropSpec{
			{Name: "specs", Type: "array"},
		},
	},
	{
		Type: "timePill", Category: "media", AllowsChildren: false,
		Description: "Clickable timestamp capsule pill (e.g., 01:23:45)",
		Props: []SDUIPropSpec{
			{Name: "time", Type: "number"},
			{Name: "label", Type: "string"},
			{Name: "onClick", Type: "action"},
		},
	},
	{
		Type: "progressBar", Category: "media", AllowsChildren: false,
		Description: "Media playback or task progress bar (0..1)",
		Props: []SDUIPropSpec{
			{Name: "value", Type: "number"},
			{Name: "tone", Type: "string", Enum: enumTone},
			{Name: "height", Type: "number"},
		},
	},
	{
		Type: "trackPicker", Category: "media", AllowsChildren: false,
		Description: "Audio/subtitle/danmaku track selector list",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "tracks", Type: "array"},
			{Name: "selected", Type: "string"},
			{Name: "onChange", Type: "action"},
		},
	},

	// Data & Feedback
	{
		Type: "list", Category: "data", AllowsChildren: true,
		Description: "Virtualized scrollable item list",
		Props: []SDUIPropSpec{
			{Name: "items", Type: "array"},
			{Name: "gap", Type: "number"},
			{Name: "maxHeight", Type: "number"},
			{Name: "onSelect", Type: "action"},
		},
	},
	{
		Type: "table", Category: "data", AllowsChildren: false,
		Description: "Structured tabular data display with columns and rows",
		Props: []SDUIPropSpec{
			{Name: "columns", Type: "array"},
			{Name: "rows", Type: "array"},
			{Name: "onRowClick", Type: "action"},
		},
	},
	{
		Type: "banner", Category: "data", AllowsChildren: true,
		Description: "Inline notification or alert banner",
		Props: []SDUIPropSpec{
			{Name: "title", Type: "string"},
			{Name: "message", Type: "string"},
			{Name: "tone", Type: "string", Enum: enumTone},
			{Name: "icon", Type: "string"},
		},
	},
	{
		Type: "progress", Category: "data", AllowsChildren: false,
		Description: "Determinate or indeterminate progress indicator",
		Props: []SDUIPropSpec{
			{Name: "value", Type: "number"},
			{Name: "label", Type: "string"},
			{Name: "indeterminate", Type: "boolean"},
		},
	},
	{
		Type: "skeleton", Category: "data", AllowsChildren: false,
		Description: "Calm loading placeholder block",
		Props: []SDUIPropSpec{
			{Name: "width", Type: "number"},
			{Name: "height", Type: "number"},
			{Name: "radius", Type: "number"},
		},
	},
	{
		Type: "popoverTrigger", Category: "data", AllowsChildren: true,
		Description: "Button/element that toggles an anchored popover containing its children",
		Props: []SDUIPropSpec{
			{Name: "label", Type: "string"},
			{Name: "icon", Type: "string"},
			{Name: "variant", Type: "string", Enum: enumVariant},
			{Name: "open", Type: "boolean"},
		},
	},
	{
		Type: "contextMenu", Category: "data", AllowsChildren: true,
		Description: "Wrapper attaching right-click context menu items to its child content",
		Props: []SDUIPropSpec{
			{Name: "items", Type: "array"},
			{Name: "onSelect", Type: "action"},
		},
	},
}

const (
	sduiPropAny uint8 = iota
	sduiPropString
	sduiPropNumber
	sduiPropBoolean
	sduiPropArray
	sduiPropObject
	sduiPropAction
)

type sduiPropRule struct {
	spec    SDUIPropSpec
	kind    uint8
	hasEnum bool
}

type sduiComponentRule struct {
	spec      SDUIComponentSpec
	props     map[string]*sduiPropRule
	propsList []sduiPropRule
	isHeading bool
}

func parseSDUIPropKind(t string) uint8 {
	switch t {
	case "string":
		return sduiPropString
	case "number":
		return sduiPropNumber
	case "boolean":
		return sduiPropBoolean
	case "array":
		return sduiPropArray
	case "object":
		return sduiPropObject
	case "action":
		return sduiPropAction
	default:
		return sduiPropAny
	}
}

// The schema is static. Build the property indexes once for all surfaces.
var canonicalSDUIComponentMap = func() map[string]*sduiComponentRule {
	m := make(map[string]*sduiComponentRule, len(canonicalSDUIComponents))
	for _, spec := range canonicalSDUIComponents {
		list := make([]sduiPropRule, len(spec.Props))
		props := make(map[string]*sduiPropRule, len(spec.Props))
		for i := range spec.Props {
			list[i] = sduiPropRule{
				spec:    spec.Props[i],
				kind:    parseSDUIPropKind(spec.Props[i].Type),
				hasEnum: len(spec.Props[i].Enum) > 0,
			}
			props[spec.Props[i].Name] = &list[i]
		}
		m[spec.Type] = &sduiComponentRule{
			spec:      spec,
			props:     props,
			propsList: list,
			isHeading: spec.Type == "heading",
		}
	}
	return m
}()

// AllSDUIComponents returns the sorted catalog of all supported Native SDUI components.
func AllSDUIComponents() []SDUIComponentSpec {
	out := make([]SDUIComponentSpec, len(canonicalSDUIComponents))
	for i, c := range canonicalSDUIComponents {
		cp := c
		if len(c.Props) > 0 {
			cp.Props = make([]SDUIPropSpec, len(c.Props))
			for j, p := range c.Props {
				pp := p
				if len(p.Enum) > 0 {
					pp.Enum = append([]string(nil), p.Enum...)
				}
				cp.Props[j] = pp
			}
		}
		out[i] = cp
	}
	slices.SortFunc(out, func(a, b SDUIComponentSpec) int {
		return strings.Compare(a.Type, b.Type)
	})
	return out
}

// LookupSDUIComponent returns the component spec for typeName.
func LookupSDUIComponent(typeName string) (SDUIComponentSpec, bool) {
	rule, ok := canonicalSDUIComponentMap[typeName]
	if !ok {
		return SDUIComponentSpec{}, false
	}
	return rule.spec, true
}

// ValidateSDUITree validates an entire SDUI tree against AllSDUIComponents() and enforces maxNodes.
func ValidateSDUITree(root *SDUINode, maxNodes int) error {
	_, err := validateSDUITree(root, maxNodes)
	return err
}

func validateSDUITree(root *SDUINode, maxNodes int) (int, error) {
	if maxNodes <= 0 {
		maxNodes = MaxSDUINodes
	}
	if root == nil {
		return 0, &SDUIValidationError{
			Code:    ErrCodeSDUISchema,
			Path:    "$",
			Message: "SDUI root node must not be nil",
			Hint:    "Pass a valid container node such as column, row, or card.",
		}
	}
	v := sduiValidator{limit: maxNodes}
	if err := v.walk(root); err != nil {
		// Only failed traversals record child indices, deepest first.
		var path strings.Builder
		path.WriteByte('$')
		for _, i := range slices.Backward(v.failedPath) {
			root = root.Children[i]
			path.WriteString(".children[")
			if root != nil && root.Key != "" {
				path.WriteString(strconv.Quote(root.Key))
			} else {
				path.WriteString(strconv.Itoa(i))
			}
			path.WriteByte(']')
		}
		path.WriteString(err.Path)
		err.Path = path.String()
		return v.count, err
	}
	return v.count, nil
}

type sduiValidator struct {
	limit, count int
	failedPath   []int
}

func (v *sduiValidator) walk(n *SDUINode) *SDUIValidationError {
	if n == nil {
		return &SDUIValidationError{
			Code:    ErrCodeSDUISchema,
			Message: "SDUI child node must not be nil",
			Hint:    "Remove nil entries from children array.",
		}
	}
	v.count++
	if v.count > v.limit {
		return &SDUIValidationError{
			Code:    ErrCodeSDUISchema,
			NodeKey: n.Key,
			Message: fmt.Sprintf("SDUI tree exceeds active node limit of %d", v.limit),
			Hint:    "Use the virtualized 'list' component for large datasets instead of rendering thousands of nodes directly.",
		}
	}
	rule, ok := canonicalSDUIComponentMap[n.Type]
	if !ok {
		return &SDUIValidationError{
			Code:    ErrCodeSDUISchema,
			NodeKey: n.Key,
			Message: fmt.Sprintf("unknown SDUI component type %q", n.Type),
			Hint:    suggestSDUIComponentHint(n.Type),
		}
	}
	if len(n.Children) > 0 && !rule.spec.AllowsChildren {
		return &SDUIValidationError{
			Code:    ErrCodeSDUISchema,
			NodeKey: n.Key,
			Message: fmt.Sprintf("component %q does not accept children", n.Type),
			Hint:    "Use a container component (row, column, card, section) to wrap child nodes.",
		}
	}
	if err := validateNodeProps(n, rule); err != nil {
		return err
	}
	for i, ch := range n.Children {
		if err := v.walk(ch); err != nil {
			v.failedPath = append(v.failedPath, i)
			return err
		}
	}
	return nil
}

func (r *sduiComponentRule) lookupProp(name string) *sduiPropRule {
	if len(r.propsList) <= 8 {
		for i := range r.propsList {
			if r.propsList[i].spec.Name == name {
				return &r.propsList[i]
			}
		}
		return nil
	}
	return r.props[name]
}

func validateNodeProps(n *SDUINode, rule *sduiComponentRule) *SDUIValidationError {
	if len(n.Props) == 0 {
		return nil
	}
	for k, v := range n.Props {
		if v == nil {
			continue
		}
		// Allow internal test/debug hook props prefixed with "__" (e.g., __panic for Error Boundary testing).
		if len(k) >= 2 && k[0] == '_' && k[1] == '_' {
			continue
		}
		pr := rule.lookupProp(k)
		if pr == nil {
			allowed := make([]string, len(rule.spec.Props))
			for i, p := range rule.spec.Props {
				allowed[i] = p.Name
			}
			return &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				Path:    ".props." + k,
				NodeKey: n.Key,
				Message: fmt.Sprintf("unknown prop %q on component %q", k, n.Type),
				Hint:    fmt.Sprintf("Allowed props for %q: %s", n.Type, strings.Join(allowed, ", ")),
			}
		}
		if err := validatePropValue(pr, v, n.Key); err != nil {
			err.Path = ".props." + k
			return err
		}
	}
	if rule.isHeading {
		if lv, ok := n.Props["level"]; ok && lv != nil {
			if f, ok := toFloat64(lv); !ok || f < 1 || f > 4 {
				return &SDUIValidationError{
					Code:    ErrCodeSDUISchema,
					Path:    ".props.level",
					NodeKey: n.Key,
					Message: fmt.Sprintf("heading level %v out of range [1, 4]", lv),
					Hint:    "Use an integer level between 1 and 4.",
				}
			}
		}
	}
	return nil
}

func validatePropValue(pr *sduiPropRule, v any, nodeKey string) *SDUIValidationError {
	switch pr.kind {
	case sduiPropString:
		sv, ok := v.(string)
		if !ok {
			return &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				NodeKey: nodeKey,
				Message: fmt.Sprintf("prop %q expects string, got %T", pr.spec.Name, v),
				Hint:    fmt.Sprintf("Pass a string for %q.", pr.spec.Name),
			}
		}
		if pr.hasEnum && sv != "" && !slices.Contains(pr.spec.Enum, sv) {
			return &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				NodeKey: nodeKey,
				Message: fmt.Sprintf("prop %q value %q is not valid", pr.spec.Name, sv),
				Hint:    fmt.Sprintf("Valid values: %s", strings.Join(pr.spec.Enum, ", ")),
			}
		}
	case sduiPropNumber:
		if _, ok := toFloat64(v); !ok {
			return &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				NodeKey: nodeKey,
				Message: fmt.Sprintf("prop %q expects number, got %T", pr.spec.Name, v),
				Hint:    fmt.Sprintf("Pass a numeric value for %q.", pr.spec.Name),
			}
		}
	case sduiPropBoolean:
		if _, ok := v.(bool); !ok {
			return &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				NodeKey: nodeKey,
				Message: fmt.Sprintf("prop %q expects boolean, got %T", pr.spec.Name, v),
				Hint:    fmt.Sprintf("Pass true or false for %q.", pr.spec.Name),
			}
		}
	case sduiPropArray:
		switch v.(type) {
		case []any, []string, [][]string, []map[string]any:
		default:
			return &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				NodeKey: nodeKey,
				Message: fmt.Sprintf("prop %q expects array, got %T", pr.spec.Name, v),
				Hint:    fmt.Sprintf("Pass a slice/array for %q.", pr.spec.Name),
			}
		}
	case sduiPropObject:
		if _, ok := v.(map[string]any); !ok {
			return &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				NodeKey: nodeKey,
				Message: fmt.Sprintf("prop %q expects object, got %T", pr.spec.Name, v),
				Hint:    fmt.Sprintf("Pass a JSON object map for %q.", pr.spec.Name),
			}
		}
	case sduiPropAction:
		switch v.(type) {
		case string, map[string]any:
		default:
			return &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				NodeKey: nodeKey,
				Message: fmt.Sprintf("action prop %q expects string or object, got %T", pr.spec.Name, v),
				Hint:    `Use an action name string (e.g. "refresh") or object (e.g. {"action":"open","id":1}).`,
			}
		}
	}
	return nil
}

func suggestSDUIComponentHint(unknown string) string {
	low := strings.ToLower(unknown)
	type scored struct {
		name string
		dist int
	}
	cands := make([]scored, 0, len(canonicalSDUIComponents))
	for _, c := range canonicalSDUIComponents {
		cands = append(cands, scored{name: c.Type, dist: levenshtein(low, strings.ToLower(c.Type))})
	}
	slices.SortFunc(cands, func(a, b scored) int {
		if a.dist != b.dist {
			return a.dist - b.dist
		}
		return strings.Compare(a.name, b.name)
	})
	top := make([]string, 0, 3)
	for i := 0; i < min(3, len(cands)); i++ {
		top = append(top, cands[i].name)
	}
	return "Did you mean: " + strings.Join(top, ", ")
}

// CountSDUINodes returns the total number of nodes in the tree.
func CountSDUINodes(root *SDUINode) int {
	if root == nil {
		return 0
	}
	n := 1
	for _, ch := range root.Children {
		n += CountSDUINodes(ch)
	}
	return n
}

// ApplySDUIPatches applies a sequence of keyed patch operations onto a cloned copy of root,
// validates the resulting tree, and returns the updated tree.
func ApplySDUIPatches(root *SDUINode, ops []SDUIPatchOp, maxNodes int) (*SDUINode, error) {
	if root == nil {
		return nil, &SDUIValidationError{
			Code:    ErrCodeSDUISchema,
			Path:    "$",
			Message: "cannot patch an empty SDUI surface; call Render first",
			Hint:    "Render an initial root tree before applying incremental patches.",
		}
	}
	next := root.Clone()
	for idx, op := range ops {
		switch op.Op {
		case PatchReplaceNode:
			if op.Node == nil {
				return nil, &SDUIValidationError{
					Code:    ErrCodeSDUISchema,
					Path:    fmt.Sprintf("ops[%d]", idx),
					NodeKey: op.TargetKey,
					Message: "replaceNode requires non-nil node",
				}
			}
			if op.TargetKey == "" || next.Key == op.TargetKey {
				next = op.Node.Clone()
				continue
			}
			if !replaceNodeByKey(next, op.TargetKey, op.Node.Clone()) {
				return nil, &SDUIValidationError{
					Code:    ErrCodeSDUISchema,
					Path:    fmt.Sprintf("ops[%d]", idx),
					NodeKey: op.TargetKey,
					Message: fmt.Sprintf("replaceNode target key %q not found", op.TargetKey),
					Hint:    "Ensure the target node has a stable 'key' in the current tree.",
				}
			}

		case PatchSetProps:
			target := findNodeByKey(next, op.TargetKey)
			if target == nil {
				return nil, missingPropsTarget(idx, op.TargetKey)
			}
			target.Props = mergeSDUIProps(target.Props, op.Props)
			target.Style = mergeSDUIProps(target.Style, op.Style)

		case PatchInsertChild:
			if op.Node == nil {
				return nil, &SDUIValidationError{
					Code:    ErrCodeSDUISchema,
					Path:    fmt.Sprintf("ops[%d]", idx),
					NodeKey: op.ParentKey,
					Message: "insertChild requires non-nil node",
				}
			}
			parent := next
			if op.ParentKey != "" {
				parent = findNodeByKey(next, op.ParentKey)
			}
			if parent == nil {
				return nil, &SDUIValidationError{
					Code:    ErrCodeSDUISchema,
					Path:    fmt.Sprintf("ops[%d]", idx),
					NodeKey: op.ParentKey,
					Message: fmt.Sprintf("insertChild parent key %q not found", op.ParentKey),
				}
			}
			child := op.Node.Clone()
			if op.Index < 0 || op.Index >= len(parent.Children) {
				parent.Children = append(parent.Children, child)
			} else {
				parent.Children = slices.Insert(parent.Children, op.Index, child)
			}

		case PatchRemoveChild:
			if !removeChildByKey(next, op.ParentKey, op.TargetKey) {
				return nil, &SDUIValidationError{
					Code:    ErrCodeSDUISchema,
					Path:    fmt.Sprintf("ops[%d]", idx),
					NodeKey: op.TargetKey,
					Message: fmt.Sprintf("removeChild target key %q not found", op.TargetKey),
				}
			}

		default:
			return nil, &SDUIValidationError{
				Code:    ErrCodeSDUISchema,
				Path:    fmt.Sprintf("ops[%d]", idx),
				Message: fmt.Sprintf("unknown patch op %q", op.Op),
				Hint:    "Valid patch ops: replaceNode, setProps, insertChild, removeChild.",
			}
		}
	}
	if err := ValidateSDUITree(next, maxNodes); err != nil {
		return nil, err
	}
	return next, nil
}

func missingPropsTarget(idx int, key string) error {
	return &SDUIValidationError{
		Code:    ErrCodeSDUISchema,
		Path:    fmt.Sprintf("ops[%d]", idx),
		NodeKey: key,
		Message: fmt.Sprintf("setProps target key %q not found", key),
		Hint:    "Ensure the target node has a stable 'key' in the current tree.",
	}
}

func mergeSDUIProps(dst, changes map[string]any) map[string]any {
	if changes == nil {
		return dst
	}
	if dst == nil {
		dst = make(map[string]any, len(changes))
	}
	for k, v := range changes {
		if v == nil {
			delete(dst, k)
		} else {
			dst[k] = cloneValue(v)
		}
	}
	return dst
}

func copySDUIBranch(node *SDUINode) *SDUINode {
	cp := *node
	cp.Children = slices.Clone(node.Children)
	return &cp
}

// copyPropsPath preserves first-match depth-first lookup. Since setProps
// cannot change the tree shape, matching pointers identify shared nodes.
// Copy each affected ancestor and child slice just once for the whole batch.
func copyPropsPath(current, base *SDUINode, key string) (next, target *SDUINode) {
	if key == "" || current.Key == key {
		if current == base {
			current = copySDUIBranch(current)
		}
		return current, current
	}
	for i, child := range current.Children {
		replacement, found := copyPropsPath(child, base.Children[i], key)
		if found == nil {
			continue
		}
		if current == base {
			current = copySDUIBranch(current)
		}
		current.Children[i] = replacement
		return current, found
	}
	return current, nil
}

// Only published, validated trees can share unchanged branches. Public
// ApplySDUIPatches still returns an independent, caller-mutable deep copy.
func (s *SDUISurface) patchLocked(ops []SDUIPatchOp, maxNodes int) (*SDUINode, int, error) {
	if s.tree == nil || s.nodeCount > maxNodes || slices.ContainsFunc(ops, func(op SDUIPatchOp) bool { return op.Op != PatchSetProps }) {
		next, err := ApplySDUIPatches(s.tree, ops, maxNodes)
		return next, CountSDUINodes(next), err
	}
	next := s.tree
	changed := make([]*SDUINode, 0, 16)
	for i, op := range ops {
		var target *SDUINode
		next, target = copyPropsPath(next, s.tree, op.TargetKey)
		if target == nil {
			return nil, 0, missingPropsTarget(i, op.TargetKey)
		}
		if op.Props != nil {
			target.Props = mergeSDUIProps(maps.Clone(target.Props), op.Props)
			changed = append(changed, target)
		}
		if op.Style != nil {
			target.Style = mergeSDUIProps(maps.Clone(target.Style), op.Style)
		}
	}
	// Validate final values only, as a later op may correct an earlier one.
	// Rewalk a failed batch for the same diagnostic order and exact paths.
	for _, target := range changed {
		if validateNodeProps(target, canonicalSDUIComponentMap[target.Type]) != nil {
			return nil, 0, ValidateSDUITree(next, maxNodes)
		}
	}
	return next, s.nodeCount, nil
}

func findNodeByKey(n *SDUINode, key string) *SDUINode {
	if n == nil {
		return nil
	}
	if key == "" || n.Key == key {
		return n
	}
	for _, ch := range n.Children {
		if found := findNodeByKey(ch, key); found != nil {
			return found
		}
	}
	return nil
}

func replaceNodeByKey(parent *SDUINode, key string, replacement *SDUINode) bool {
	if parent == nil {
		return false
	}
	for i, ch := range parent.Children {
		if ch != nil && ch.Key == key {
			parent.Children[i] = replacement
			return true
		}
		if replaceNodeByKey(ch, key, replacement) {
			return true
		}
	}
	return false
}

func removeChildByKey(root *SDUINode, parentKey, targetKey string) bool {
	if root == nil || targetKey == "" {
		return false
	}
	if parentKey != "" {
		parent := findNodeByKey(root, parentKey)
		if parent == nil {
			return false
		}
		for i, ch := range parent.Children {
			if ch != nil && ch.Key == targetKey {
				parent.Children = slices.Delete(parent.Children, i, i+1)
				return true
			}
		}
		return false
	}
	for i, ch := range root.Children {
		if ch != nil && ch.Key == targetKey {
			root.Children = slices.Delete(root.Children, i, i+1)
			return true
		}
		if removeChildByKey(ch, "", targetKey) {
			return true
		}
	}
	return false
}

// SDUISurfaceKey uniquely addresses an SDUI surface by plugin and surface ID.
type SDUISurfaceKey struct {
	PluginID  string
	SurfaceID string
}

// SDUISurfaceSnapshot is an immutable inspection snapshot for DevTool & CLI `ui --tree`.
type SDUISurfaceSnapshot struct {
	PluginID     string        `json:"pluginId"`
	SurfaceID    string        `json:"surfaceId"`
	Revision     uint64        `json:"revision"`
	NodeCount    int           `json:"nodeCount"`
	LastPatchDur time.Duration `json:"lastPatchDur"`
	LastError    string        `json:"lastError,omitempty"`
	Tree         *SDUINode     `json:"tree,omitempty"`
}

// SDUISurface holds the live validated tree and reactive version signal for one plugin surface.
type SDUISurface struct {
	PluginID  string
	SurfaceID string

	mu           sync.RWMutex
	tree         *SDUINode
	nodeCount    int
	revision     uint64
	lastPatchDur time.Duration
	lastError    string

	// version is bumped on the 16ms frame-batch cadence so MyGo views re-render cleanly.
	version *ui.Signal[uint64]
	// widgetState preserves interactive control signals keyed by node key across re-renders.
	stateMu     sync.Mutex
	widgetState map[string]any
}

func newSDUISurface(pluginID, surfaceID string) *SDUISurface {
	return &SDUISurface{
		PluginID:    pluginID,
		SurfaceID:   surfaceID,
		version:     ui.NewSignal[uint64](0),
		widgetState: make(map[string]any),
	}
}

// VersionSignal returns the reactive MyGo signal incremented whenever the surface commits a batch.
func (s *SDUISurface) VersionSignal() *ui.Signal[uint64] {
	return s.version
}

// renderTree returns an immutable snapshot for internal rendering. Writers
// publish a new root under the same lock and never mutate published nodes.
func (s *SDUISurface) renderTree() *SDUINode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tree
}

// Renderable reports whether a replacement can take over without copying
// the full diagnostic tree on the rendering thread.
func (s *SDUISurface) Renderable() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tree != nil && s.lastError == ""
}

// Tree returns a snapshot clone of the current validated tree.
func (s *SDUISurface) Tree() *SDUINode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tree.Clone()
}

// Snapshot returns an immutable diagnostic snapshot of this surface.
func (s *SDUISurface) Snapshot() SDUISurfaceSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return SDUISurfaceSnapshot{
		PluginID:     s.PluginID,
		SurfaceID:    s.SurfaceID,
		Revision:     s.revision,
		NodeCount:    s.nodeCount,
		LastPatchDur: s.lastPatchDur,
		LastError:    s.lastError,
		Tree:         s.tree.Clone(),
	}
}

// RecordError stores the most recent render/boundary error on the surface for DevTool inspection.
func (s *SDUISurface) RecordError(err error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if err == nil {
		s.lastError = ""
	} else {
		s.lastError = err.Error()
	}
	s.mu.Unlock()
}

func (s *SDUISurface) getOrCreateState(key string, init func() any) any {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if v, ok := s.widgetState[key]; ok {
		return v
	}
	v := init()
	s.widgetState[key] = v
	return v
}

// SDUISurfaceStore manages all Native SDUI surfaces with strict validation, 60Hz (16ms) batching,
// and clean plugin unload reclamation.
type SDUISurfaceStore struct {
	mu            sync.RWMutex
	surfaces      map[SDUISurfaceKey]*SDUISurface
	maxNodes      int
	batchInterval time.Duration

	batchMu     sync.Mutex
	pendingKeys map[SDUISurfaceKey]bool
	batchTimer  *time.Timer
	batchCount  atomic.Uint64

	subMu       sync.RWMutex
	subNext     uint64
	subscribers map[uint64]func(pluginID, surfaceID string)
}

// NewSDUISurfaceStore constructs a store with the default 2,000-node limit and 16ms (60Hz) batching.
func NewSDUISurfaceStore() *SDUISurfaceStore {
	return &SDUISurfaceStore{
		surfaces:      make(map[SDUISurfaceKey]*SDUISurface),
		maxNodes:      MaxSDUINodes,
		batchInterval: SDUIBatchInterval,
		pendingKeys:   make(map[SDUISurfaceKey]bool),
		subscribers:   make(map[uint64]func(pluginID, surfaceID string)),
	}
}

// SetBatchInterval configures the frame-batching window (0 disables timer delay for synchronous flush).
func (st *SDUISurfaceStore) SetBatchInterval(d time.Duration) {
	st.mu.Lock()
	st.batchInterval = d
	st.mu.Unlock()
}

// SetMaxNodes overrides the active node limit per surface (defaults to MaxSDUINodes = 2000).
func (st *SDUISurfaceStore) SetMaxNodes(n int) {
	if n <= 0 {
		n = MaxSDUINodes
	}
	st.mu.Lock()
	st.maxNodes = n
	st.mu.Unlock()
}

// BatchFlushes returns the number of committed frame batches (useful for 60Hz batching tests).
func (st *SDUISurfaceStore) BatchFlushes() uint64 {
	return st.batchCount.Load()
}

// Subscribe listens for batched surface commit notifications.
func (st *SDUISurfaceStore) Subscribe(fn func(pluginID, surfaceID string)) func() {
	if fn == nil {
		return func() {}
	}
	st.subMu.Lock()
	st.subNext++
	id := st.subNext
	st.subscribers[id] = fn
	st.subMu.Unlock()
	return func() {
		st.subMu.Lock()
		delete(st.subscribers, id)
		st.subMu.Unlock()
	}
}

// GetOrCreate returns the SDUISurface for (pluginID, surfaceID), creating it lazily if absent.
func (st *SDUISurfaceStore) GetOrCreate(pluginID, surfaceID string) *SDUISurface {
	key := SDUISurfaceKey{PluginID: pluginID, SurfaceID: surfaceID}
	st.mu.RLock()
	surf := st.surfaces[key]
	st.mu.RUnlock()
	if surf != nil {
		return surf
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if surf = st.surfaces[key]; surf != nil {
		return surf
	}
	surf = newSDUISurface(pluginID, surfaceID)
	st.surfaces[key] = surf
	return surf
}

// Get returns the SDUISurface if present.
func (st *SDUISurfaceStore) Get(pluginID, surfaceID string) (*SDUISurface, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	surf, ok := st.surfaces[SDUISurfaceKey{PluginID: pluginID, SurfaceID: surfaceID}]
	return surf, ok
}

// Render validates and replaces the full tree for (pluginID, surfaceID).
func (st *SDUISurfaceStore) Render(pluginID, surfaceID string, tree *SDUINode) error {
	start := time.Now()
	st.mu.RLock()
	maxNodes := st.maxNodes
	st.mu.RUnlock()

	cloned := tree.Clone()
	nc, err := validateSDUITree(cloned, maxNodes)
	if err != nil {
		surf := st.GetOrCreate(pluginID, surfaceID)
		surf.RecordError(err)
		return err
	}

	surf := st.GetOrCreate(pluginID, surfaceID)
	surf.mu.Lock()
	surf.tree = cloned
	surf.nodeCount = nc
	surf.revision++
	surf.lastPatchDur = time.Since(start)
	surf.lastError = ""
	surf.mu.Unlock()

	st.scheduleCommit(SDUISurfaceKey{PluginID: pluginID, SurfaceID: surfaceID})
	return nil
}

// Patch validates and applies incremental keyed patch operations onto (pluginID, surfaceID).
func (st *SDUISurfaceStore) Patch(pluginID, surfaceID string, ops []SDUIPatchOp) error {
	start := time.Now()
	st.mu.RLock()
	maxNodes := st.maxNodes
	st.mu.RUnlock()

	surf := st.GetOrCreate(pluginID, surfaceID)
	surf.mu.Lock()
	next, nc, err := surf.patchLocked(ops, maxNodes)
	if err != nil {
		surf.lastError = err.Error()
		surf.mu.Unlock()
		return err
	}
	surf.tree = next
	surf.nodeCount = nc
	surf.revision++
	surf.lastPatchDur = time.Since(start)
	surf.lastError = ""
	surf.mu.Unlock()

	st.scheduleCommit(SDUISurfaceKey{PluginID: pluginID, SurfaceID: surfaceID})
	return nil
}

func (st *SDUISurfaceStore) scheduleCommit(key SDUISurfaceKey) {
	st.mu.RLock()
	interval := st.batchInterval
	st.mu.RUnlock()

	if interval <= 0 {
		st.commitKeys([]SDUISurfaceKey{key})
		return
	}

	st.batchMu.Lock()
	st.pendingKeys[key] = true
	if st.batchTimer == nil {
		st.batchTimer = time.AfterFunc(interval, st.Flush)
	}
	st.batchMu.Unlock()
}

// Flush immediately commits any pending frame-batched surface updates to reactive signals and subscribers.
func (st *SDUISurfaceStore) Flush() {
	st.batchMu.Lock()
	if st.batchTimer != nil {
		st.batchTimer.Stop()
		st.batchTimer = nil
	}
	if len(st.pendingKeys) == 0 {
		st.batchMu.Unlock()
		return
	}
	keys := make([]SDUISurfaceKey, 0, len(st.pendingKeys))
	for k := range st.pendingKeys {
		keys = append(keys, k)
	}
	clear(st.pendingKeys)
	st.batchMu.Unlock()

	st.commitKeys(keys)
}

func (st *SDUISurfaceStore) commitKeys(keys []SDUISurfaceKey) {
	st.batchCount.Add(1)
	st.subMu.RLock()
	subs := make([]func(string, string), 0, len(st.subscribers))
	for _, fn := range st.subscribers {
		subs = append(subs, fn)
	}
	st.subMu.RUnlock()

	for _, key := range keys {
		st.mu.RLock()
		surf := st.surfaces[key]
		st.mu.RUnlock()
		if surf != nil {
			surf.mu.RLock()
			rev := surf.revision
			surf.mu.RUnlock()
			surf.version.Set(rev)
		}
		for _, fn := range subs {
			fn(key.PluginID, key.SurfaceID)
		}
	}
}

// PlayerSidebarID separates each player's tree and widget signals while
// leaving the manifest surface ID unchanged for callbacks.
func PlayerSidebarID(surfaceID, label string) string {
	return surfaceID + "@" + label
}

// UnregisterSurface removes one retired instance without invalidating sibling windows.
func (st *SDUISurfaceStore) UnregisterSurface(pluginID, surfaceID string) {
	key := SDUISurfaceKey{PluginID: pluginID, SurfaceID: surfaceID}
	st.mu.Lock()
	delete(st.surfaces, key)
	st.mu.Unlock()
	st.batchMu.Lock()
	delete(st.pendingKeys, key)
	st.batchMu.Unlock()
}

// UnregisterPlugin removes all surfaces belonging to pluginID.
func (st *SDUISurfaceStore) UnregisterPlugin(pluginID string) {
	st.mu.Lock()
	for k := range st.surfaces {
		if k.PluginID == pluginID {
			delete(st.surfaces, k)
		}
	}
	st.mu.Unlock()

	st.batchMu.Lock()
	for k := range st.pendingKeys {
		if k.PluginID == pluginID {
			delete(st.pendingKeys, k)
		}
	}
	st.batchMu.Unlock()
}

// Snapshot returns immutable snapshots of all active surfaces sorted deterministically.
func (st *SDUISurfaceStore) Snapshot() []SDUISurfaceSnapshot {
	st.mu.RLock()
	surfs := make([]*SDUISurface, 0, len(st.surfaces))
	for _, surf := range st.surfaces {
		surfs = append(surfs, surf)
	}
	st.mu.RUnlock()

	out := make([]SDUISurfaceSnapshot, 0, len(surfs))
	for _, surf := range surfs {
		snap := surf.Snapshot()
		if snap.Revision == 0 && snap.Tree == nil && snap.LastError == "" {
			continue
		}
		out = append(out, snap)
	}
	slices.SortFunc(out, func(a, b SDUISurfaceSnapshot) int {
		if c := strings.Compare(a.PluginID, b.PluginID); c != 0 {
			return c
		}
		return strings.Compare(a.SurfaceID, b.SurfaceID)
	})
	return out
}

// SurfaceSnapshot returns the snapshot for a single (pluginID, surfaceID).
func (st *SDUISurfaceStore) SurfaceSnapshot(pluginID, surfaceID string) (SDUISurfaceSnapshot, bool) {
	surf, ok := st.Get(pluginID, surfaceID)
	if !ok {
		return SDUISurfaceSnapshot{}, false
	}
	return surf.Snapshot(), true
}
