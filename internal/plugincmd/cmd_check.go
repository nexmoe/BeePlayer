package plugincmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/plugin/docsgen"
	"github.com/nexmoe/BeePlayer/internal/plugin/testharness"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

type diagnostic struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Hint     string `json:"hint"`
}

type checkResult struct {
	Target        *plugin.HostProfile         `json:"target,omitempty"`
	Compatibility *plugin.CompatibilityReport `json:"compatibility,omitempty"`
	OK            bool                        `json:"ok"`
	Diagnostics   []diagnostic                `json:"diagnostics"`
}

func (r checkResult) String() string {
	if r.OK && r.Target == nil {
		return "Plugin check passed (static checks only, target device unverified)"
	}
	var lines []string
	if r.Compatibility != nil {
		lines = append(lines, "Host compatibility: "+r.Compatibility.Status)
	}
	for _, d := range r.Diagnostics {
		lines = append(lines, fmt.Sprintf("%s:%d %s %s\n  %s", d.File, d.Line, d.Code, d.Message, d.Hint))
	}
	return strings.Join(lines, "\n")
}

type audit struct {
	checkResult
	m      plugin.Manifest
	root   *os.Root
	file   string
	source string
	perms  map[string]string
}

func (a *audit) issue(line int, code, msg, hint string) {
	if hint == "" {
		hint = plugin.Hint(code)
	}
	d := diagnostic{a.file, line, code, "error", msg, hint}
	if !slices.Contains(a.Diagnostics, d) {
		a.Diagnostics = append(a.Diagnostics, d)
	}
	a.OK = false
}

func (a *audit) line(s string) int {
	i := strings.Index(a.source, s)
	return 1 + strings.Count(a.source[:max(0, i)], "\n")
}

func (a *audit) permission(line int, p, usage string) {
	if p != "" && !a.m.DeclaresPermission(p) {
		spec, _ := plugin.LookupPermission(p)
		for _, d := range a.Diagnostics {
			if d.File == a.file && d.Line == line && d.Code == plugin.ERR_PERMISSION_MISSING && strings.HasSuffix(d.Message, " requires "+p) {
				return
			}
		}
		a.issue(line, plugin.ERR_PERMISSION_MISSING, usage+" requires "+p, fmt.Sprintf("Declare %q (L%d) in Info.json permissions.", p, spec.Level))
	}
}

func (a *audit) asset(line int, name string) {
	if name == "" {
		return
	}
	st, err := a.root.Stat(strings.TrimPrefix(name, "@plugin/"))
	if err != nil || !st.Mode().IsRegular() {
		a.issue(line, plugin.ERR_MANIFEST_INVALID, "missing or unsafe plugin file "+name, "Use a regular file inside the plugin bundle.")
	}
}

func check(dir string) checkResult { return checkAgainst(dir, nil) }

func (c *cli) checkTarget(dir, target string) checkResult {
	if target == "" {
		return check(dir)
	}
	data, err := os.ReadFile(localPath(c.cwd, target))
	var profile plugin.HostProfile
	if err == nil {
		err = json.Unmarshal(data, &profile)
	}
	if err != nil {
		return checkResult{Diagnostics: []diagnostic{{target, 1, "ERR_TARGET_INVALID", "error", err.Error(), "Export a snapshot with beeplayer-plugin host --json."}}}
	}
	return checkAgainst(dir, &profile)
}

func checkAgainst(dir string, profile *plugin.HostProfile) checkResult {
	a := &audit{checkResult: checkResult{OK: true, Diagnostics: []diagnostic{}, Target: profile}, file: "Info.json", perms: docsgen.APIPermissions()}
	invalid := func(err error) checkResult {
		a.issue(1, plugin.ERR_MANIFEST_INVALID, err.Error(), "")
		return a.checkResult
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return invalid(err)
	}
	defer root.Close()
	a.root = root
	data, err := root.ReadFile("Info.json")
	if err != nil {
		return invalid(err)
	}
	a.source = string(data)
	m, err := plugin.ParseManifest(bytes.NewReader(data))
	shape := docsgen.ValidateManifestJSON(data)
	if err != nil {
		if shape != nil {
			return invalid(shape)
		}
		return invalid(err)
	}
	a.m = m
	if profile != nil {
		r := plugin.EvaluateTarget(m, *profile)
		a.Compatibility = &r
		if r.Status == "blocked" || r.Status == "unknown" {
			a.OK = false
		}
		for _, issue := range r.Issues {
			level := "error"
			if strings.HasPrefix(issue.Code, "WARN_") || r.Status == "degraded" {
				level = "warning"
			}
			field, _, _ := strings.Cut(issue.Path, "[")
			if issue.Capability != "" && strings.Contains(a.source, issue.Capability) {
				field = issue.Capability
			} else if strings.HasPrefix(issue.Code, "ERR_DEPENDENCY_") {
				field = issue.Required
			}
			parts := []string{issue.Path}
			if issue.Capability != "" {
				parts = append(parts, issue.Capability)
			}
			if issue.Required != "" {
				parts = append(parts, "requires", issue.Required)
			}
			if issue.Actual != "" {
				parts = append(parts, "found", issue.Actual)
			}
			a.Diagnostics = append(a.Diagnostics, diagnostic{a.file, a.line(field), issue.Code, level, strings.Join(parts, " "), issue.Action})
		}
	}
	if shape != nil {
		a.issue(1, plugin.ERR_MANIFEST_INVALID, shape.Error(), "")
	}
	for _, name := range []string{m.Entry, m.GlobalEntry, m.PreferencesPage, m.HelpPage, m.Icon} {
		if name == m.HelpPage && strings.HasPrefix(name, "https://") {
			continue
		}
		a.asset(a.line(name), name)
	}
	for _, name := range m.Screenshots {
		if err := plugin.CheckScreenshot(root.FS(), name); err != nil {
			a.issue(a.line(name), plugin.ERR_MANIFEST_INVALID, err.Error(), "Use a PNG or JPEG inside the plugin bundle.")
		}
	}
	if m.I18n.Dir != "" {
		if st, e := root.Stat(m.I18n.Dir); e != nil || !st.IsDir() {
			a.issue(a.line(m.I18n.Dir), plugin.ERR_MANIFEST_INVALID, "missing locale directory "+m.I18n.Dir, "")
		}
	}
	for _, d := range m.AllowedDomains {
		if d == "" || strings.ContainsAny(d, " /\\:@?#") || strings.Contains(strings.TrimPrefix(d, "*."), "*") && d != "*" {
			a.issue(a.line(d), plugin.ERR_DOMAIN_NOT_ALLOWED, "invalid allowedDomains entry "+d, "Use a hostname or *.example.org.")
		}
	}
	c := m.Contributes
	for _, group := range [][]plugin.Contribution{c.WelcomeNav, c.WelcomeHomeSections, c.MainSidebarTabs, c.OSCControls, c.Commands, c.Themes, c.AgentSkills, c.SettingsPages, c.SlotMutations} {
		for _, item := range group {
			for _, name := range []string{item.Path, item.File, item.Surface.Entry} {
				a.asset(a.line(name), name)
			}
		}
	}
	if len(c.Commands) > 0 {
		a.permission(a.line("commands"), plugin.PermissionCommands, "commands")
	}
	if len(c.Themes) > 0 {
		a.permission(a.line("themes"), plugin.PermissionThemeOverride, "themes")
		for _, item := range c.Themes {
			if item.Layout != (pluginui.Layout{}) {
				a.permission(a.line("layout"), plugin.PermissionUIModify, "themes.layout")
				if err := item.Layout.Validate(); err != nil {
					a.issue(a.line("layout"), plugin.ERR_MANIFEST_INVALID, err.Error(), "Use valid layout values from manifest.schema.json.")
				}
			}
			if item.File != "" {
				file := strings.TrimPrefix(item.File, "@plugin/")
				if data, err := root.ReadFile(file); err == nil {
					if _, err := pluginui.DecodeThemeTokens(data, item.Tokens); err != nil {
						prevFile, prevSource := a.file, a.source
						a.file, a.source = file, string(data)
						line := 1
						if _, rest, ok := strings.Cut(err.Error(), "\""); ok {
							if k, _, ok := strings.Cut(rest, "\""); ok && k != "" {
								line = a.line(k)
							}
						}
						a.issue(line, plugin.ERR_MANIFEST_INVALID, err.Error(), "Use valid hex colors and supported appearance tokens.")
						a.file, a.source = prevFile, prevSource
					}
				}
			} else if len(item.Tokens) > 0 {
				if err := pluginui.ValidateTokens(item.Tokens); err != nil {
					a.issue(a.line("tokens"), plugin.ERR_MANIFEST_INVALID, err.Error(), "Use valid hex colors and supported appearance tokens.")
				}
			}
		}
	}
	if len(c.AgentSkills) > 0 {
		a.permission(a.line("agentSkills"), plugin.PermissionAgentExtend, "agentSkills")
	}
	for _, v := range testharness.StaticMutations(m) {
		a.mutation(a.line(v.SlotID), v)
	}
	err = fs.WalkDir(root.FS(), ".", func(file string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			if slices.Contains([]string{"tests", "node_modules", ".git", ".cache"}, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !(strings.HasSuffix(file, ".js") || strings.HasSuffix(file, ".mjs") || strings.HasSuffix(file, ".cjs")) || strings.HasSuffix(file, ".test.js") {
			return nil
		}
		b, e := root.ReadFile(file)
		if e != nil {
			return e
		}
		a.file = file
		a.source = string(b)
		a.javascript()
		return nil
	})
	if err != nil {
		return invalid(err)
	}
	return a.checkResult
}

func (a *audit) network(line int, raw string) {
	if raw == "" || a.m.AllowsNetwork(raw) {
		return
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" {
		return
	}
	a.issue(line, plugin.ERR_DOMAIN_NOT_ALLOWED, "network target "+u.Hostname()+" is blocked", fmt.Sprintf("Review %q and redirects against allowedDomains %v.", u.Hostname(), a.m.AllowedDomains))
}

func (a *audit) mutation(line int, v pluginui.SlotMutation) {
	p := plugin.PermissionUISlots
	switch v.Kind {
	case "hide", "reorder", "replace":
		p = plugin.PermissionUIModify
	}
	a.permission(line, p, v.SlotID)
	err := pluginui.NewSlotRegistry().RegisterMutation(v)
	var se *pluginui.SlotError
	if errors.As(err, &se) {
		code := se.Code
		if pluginui.IsProtectedAnchor(v.SlotID) {
			code = plugin.ERR_SLOT_PROTECTED
		}
		a.issue(line, code, se.Message, se.Hint)
		return
	}
	sp, _ := pluginui.LookupSlotSpec(v.SlotID)
	for _, name := range []string{v.TargetAnchor, v.Placement.Anchor} {
		name = strings.TrimPrefix(strings.TrimPrefix(name, "before:"), "after:")
		if !strings.HasPrefix(name, "builtin:") || slices.Contains(sp.BuiltinAnchors, name) {
			continue
		}
		names := slices.Clone(sp.BuiltinAnchors)
		if len(names) == 0 {
			for _, s := range pluginui.AllSlotSpecs() {
				names = append(names, s.BuiltinAnchors...)
			}
		}
		slices.SortStableFunc(names, func(x, y string) int { return distance(x, name) - distance(y, name) })
		a.issue(line, plugin.ERR_SLOT_UNKNOWN, "unknown anchor "+name+" for "+v.SlotID, "Check the slot catalog. Closest anchors: "+strings.Join(names[:min(3, len(names))], ", "))
	}
}

func distance(x, y string) int {
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i := 0; i < len(x); i++ {
		prev := row[0]
		row[0]++
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i] == y[j-1] {
				cost = 0
			}
			prev, row[j] = row[j], min(prev+cost, row[j]+1, row[j-1]+1)
		}
	}
	return row[len(y)]
}

func (a *audit) module(line int, s string) {
	if s == "beeplayer/ui" {
		return
	}
	if s != "" {
		a.asset(line, path.Join(path.Dir(a.file), s))
	}
}

// releaseInfo extracts the normalized manifest and checksum from the actual
// distributable. This command neither fetches the URL nor publishes anything.
func (c *cli) releaseInfo(pos []string, f flags) (plugin.StoreRelease, error) {
	var release plugin.StoreRelease
	if len(pos) != 1 {
		return release, errors.New("release-info requires one package")
	}
	u, err := url.Parse(f["url"])
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return release, errors.New("supply an HTTPS archive URL with --url")
	}
	preview, err := plugin.InspectPackage(localPath(c.cwd, pos[0]))
	if err != nil {
		return release, err
	}
	release = plugin.StoreRelease{Version: preview.Manifest.Version, URL: u.String(), Channel: f.get("channel", "stable"), SHA256: preview.SHA256, Manifest: &preview.Manifest}
	if err := addReleasePresentation(&release, preview); err != nil {
		return plugin.StoreRelease{}, err
	}
	return release, nil
}
