package docsgen

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

type object = map[string]any

var manifestType = reflect.TypeFor[plugin.Manifest]()
var required = map[string][]string{
	"Feature":  {"title", "requires"},
	"Manifest": {"name", "identifier", "author", "entry", "version", "beeplayerApiVersion"},
	"Author":   {"name"}, "RequiredExtension": {"id"}, "SurfaceSpec": {"mode"},
	"SettingsSchema": {"page", "sections"}, "SettingsPage": {"id", "title"},
	"SettingsSection": {"id", "items"}, "SettingsItem": {"type"},
}
var v2Fields = []string{"hostCapabilities", "features", "optionalPermissions", "minBeePlayerVersion", "screenshots", "changelog", "i18n", "dependencies", "requiredExtensions", "activationEvents", "contributes", "settingsSchema"}
var mutations = []string{"insert", "augment", "hide", "reorder", "replace"}
var settings = []string{"toggle", "select", "input", "textarea", "secret", "path", "button", "color", "number", "slider", "collection-list", "note"}

const identifier = `^[\w-]+(?:\.[\w-]+)+$`
const version = `^v?[0-9]+(?:\.[0-9]+){0,2}(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`

func fields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		k, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		out[k] = f.Type
	}
	return out
}

func permissions() []string {
	var names []string
	for _, p := range plugin.AllPermissions() {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	return names
}

func slotNames() []string {
	var names []string
	for _, s := range pluginui.AllSlotSpecs() {
		names = append(names, s.ID)
	}
	return names
}

func schemaFor(t reflect.Type, defs object) object {
	switch t.Kind() {
	case reflect.Pointer:
		return schemaFor(t.Elem(), defs)
	case reflect.Interface:
		return object{}
	case reflect.Bool:
		return object{"type": "boolean"}
	case reflect.String:
		return object{"type": "string"}
	case reflect.Int:
		return object{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return object{"type": "number"}
	case reflect.Map:
		return object{"type": "object", "additionalProperties": schemaFor(t.Elem(), defs)}
	case reflect.Slice:
		return object{"type": "array", "items": schemaFor(t.Elem(), defs)}
	}
	name := t.Name()
	if _, ok := defs[name]; !ok {
		props := object{}
		for k, v := range fields(t) {
			props[k] = schemaFor(v, defs)
		}
		s := object{"type": "object", "properties": props}
		if keys := required[name]; len(keys) > 0 {
			s["required"] = keys
			for _, k := range keys {
				if p := props[k].(object); p["type"] == "string" {
					p["minLength"] = 1
				}
			}
		}
		switch name {
		case "Manifest":
			props["identifier"].(object)["pattern"] = identifier
			props["screenshots"] = object{"type": "array", "maxItems": plugin.MaxScreenshots, "uniqueItems": true, "items": object{"type": "string", "not": object{"pattern": `(?:^|/)\.{1,2}(?:/|$)`}, "pattern": `^(?:[^/:\\]+/)*[^/:\\]*\.(?:[Pp][Nn][Gg]|[Jj][Pp][Ee]?[Gg])$`}}
			props["beeplayerApiVersion"] = object{"type": "integer", "enum": []int{0, 1, 2}}
			props["ghRepo"].(object)["pattern"] = `^[\w-]+/[\w-]+$`
		case "Feature", "CapabilityRequirements":
			for _, k := range []string{"requires", "required", "optional"} {
				if list, ok := props[k].(object); ok {
					list["items"] = object{"type": "string", "pattern": plugin.CapabilityPattern}
					list["uniqueItems"] = true
				}
			}
		case "Layout":
			s["additionalProperties"] = false
			props["navigation"].(object)["enum"] = []string{"auto", "left", "right", "bottom"}
			props["playerSidebar"].(object)["enum"] = []string{"auto", "left", "right"}
			for k, limits := range map[string][2]float64{"railWidth": {64, 112}, "pagePadding": {12, 48}, "shelfGap": {8, 48}} {
				props[k] = object{"type": "number", "minimum": limits[0], "maximum": limits[1]}
			}
		case "Contribution":
			props["base"].(object)["enum"] = []string{"dark", "light"}
			props["tokens"].(object)["propertyNames"] = object{"enum": themeKeys()}
			props["requiresCapability"].(object)["pattern"] = plugin.CapabilityPattern
			s["anyOf"] = []object{{"required": []string{"id"}}, {"required": []string{"name"}}}
			for _, k := range []string{"id", "name"} {
				props[k].(object)["minLength"] = 1
			}
			props["kind"].(object)["enum"] = mutations
			for _, k := range []string{"slot", "slotId"} {
				props[k] = object{"type": "string", "anyOf": []object{{"enum": slotNames()}, {"pattern": `^(settings\.page\.[^.]+\.sections|menu\.app\.\S+)$`}}}
			}
		case "SurfaceSpec":
			props["mode"].(object)["enum"] = []string{"sdui", "webview", "stage", "action", "augment"}
			s["if"] = object{"properties": object{"mode": object{"const": "webview"}}}
			s["then"] = object{"required": []string{"entry"}}
		case "Placement":
			props["position"].(object)["enum"] = []string{"first", "last", "before", "after"}
		case "RequiredExtension":
			props["id"].(object)["pattern"] = `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`
		case "SettingsItem":
			props["type"].(object)["enum"] = settings
			s["if"] = object{"properties": object{"type": object{"const": "note"}}}
			s["then"] = object{"required": []string{"title"}, "properties": object{"title": object{"pattern": `\S`}, "key": object{"const": ""}, "default": object{"type": "null"}}}
			s["else"] = object{"anyOf": []object{{"required": []string{"key"}}, {"properties": object{"type": object{"const": "button"}}}}}
		}
		defs[name] = s
	}
	return object{"$ref": "#/$defs/" + name}
}

func manifestSchema() object {
	defs := object{}
	schemaFor(manifestType, defs)
	s := defs["Manifest"].(object)
	delete(defs, "Manifest")
	props := s["properties"].(object)
	v2 := object{"version": object{"type": "string", "pattern": version}}
	for _, key := range v2Fields {
		v2[key] = props[key]
		delete(props, key)
	}
	v2["minBeePlayerVersion"].(object)["pattern"] = version
	v2["features"].(object)["propertyNames"] = object{"pattern": `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`}
	v2["optionalPermissions"] = object{"type": "array", "uniqueItems": true, "items": object{"type": "string", "enum": plugin.OptionalPermissions()}}
	v2["dependencies"].(object)["propertyNames"] = object{"pattern": identifier}
	v2["activationEvents"].(object)["items"] = object{"type": "string", "pattern": `^on.*[^:]$`}
	// V1 bundles can use unrelated shapes for the extension keys.
	props["beeplayerApiVersion"].(object)["enum"] = []int{1, 2}
	props["permissions"].(object)["items"] = object{"type": "string", "enum": permissions()}
	s["if"] = object{"required": []string{"beeplayerApiVersion"}, "properties": object{"beeplayerApiVersion": object{"const": 2}}}
	s["then"] = object{"properties": v2}
	s["$defs"] = defs
	s["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	s["title"] = "BeePlayer Info.json"
	return s
}

func GenerateManifestSchema() ([]byte, error) {
	b, err := json.MarshalIndent(manifestSchema(), "", "  ")
	return append(b, '\n'), err
}

// ValidateManifestJSON applies the same structural constraints emitted for
// editors. ParseManifest handles semantic rules (ranges, paths, duplicate keys).
func ValidateManifestJSON(data []byte) error {
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	schema := manifestSchema()
	return validate(doc, schema, schema["$defs"].(object), "$")
}

func validate(v any, s, defs object, path string) error {
	if ref, ok := s["$ref"].(string); ok {
		return validate(v, defs[strings.TrimPrefix(ref, "#/$defs/")].(object), defs, path)
	}
	if len(s) == 0 {
		return nil
	}
	if c, ok := s["const"]; ok && fmt.Sprint(v) != fmt.Sprint(c) {
		return fmt.Errorf("%s: expected %v", path, c)
	}
	kind := ""
	switch x := v.(type) {
	case string:
		kind = "string"
		if x == "" && s["minLength"] != nil {
			return fmt.Errorf("%s: empty string", path)
		}
		if p, ok := s["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(x) {
			return fmt.Errorf("%s: expected %s", path, p)
		}
		if e, ok := s["enum"].([]string); ok && !slices.Contains(e, x) {
			return fmt.Errorf("%s: invalid value %q, expected one of %v", path, x, e)
		}
	case bool:
		kind = "boolean"
	case float64:
		kind = "number"
		if lo, ok := s["minimum"].(float64); ok && x < lo {
			return fmt.Errorf("%s: below minimum %g", path, lo)
		}
		if hi, ok := s["maximum"].(float64); ok && x > hi {
			return fmt.Errorf("%s: above maximum %g", path, hi)
		}
		if s["type"] == "integer" && float64(int(x)) == x {
			kind = "integer"
		}
		if e, ok := s["enum"].([]int); ok && !slices.Contains(e, int(x)) {
			return fmt.Errorf("%s: expected one of %v", path, e)
		}
	case []any:
		kind = "array"
		if limit, ok := s["maxItems"].(int); ok && len(x) > limit {
			return fmt.Errorf("%s: at most %d items", path, limit)
		}
		if s["uniqueItems"] == true {
			seen := map[string]bool{}
			for i, item := range x {
				if value, ok := item.(string); ok {
					if seen[value] {
						return fmt.Errorf("%s[%d]: duplicate %q", path, i, value)
					}
					seen[value] = true
				}
			}
		}
		if item, ok := s["items"].(object); ok {
			for i, el := range x {
				if err := validate(el, item, defs, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case object:
		kind = "object"
		keys, _ := s["required"].([]string)
		for _, k := range keys {
			if _, ok := x[k]; !ok {
				return fmt.Errorf("%s.%s: required", path, k)
			}
		}
		props, _ := s["properties"].(object)
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if names, ok := s["propertyNames"].(object); ok {
				if err := validate(k, names, defs, path+"."+k); err != nil {
					return err
				}
			}
			field, ok := props[k].(object)
			if !ok {
				if s["additionalProperties"] == false {
					return fmt.Errorf("%s.%s: unknown field", path, k)
				}
				field, _ = s["additionalProperties"].(object)
			}
			if err := validate(x[k], field, defs, path+"."+k); err != nil {
				return err
			}
		}
	}
	if want, ok := s["type"].(string); ok && want != kind {
		return fmt.Errorf("%s: expected %s", path, want)
	}
	if cond, ok := s["if"].(object); ok && validate(v, cond, defs, path) == nil {
		return validate(v, s["then"].(object), defs, path)
	}
	if cases, ok := s["anyOf"].([]object); ok {
		var reasons []string
		for _, c := range cases {
			err := validate(v, c, defs, path)
			if err == nil {
				return nil
			}
			reasons = append(reasons, err.Error())
		}
		return fmt.Errorf("%s", strings.Join(reasons, " or "))
	}
	return nil
}
