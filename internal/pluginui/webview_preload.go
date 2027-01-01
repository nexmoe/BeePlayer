package pluginui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// Auto-height clamp bounds for embedded WebView surfaces (in DIPs).
const (
	MinAutoHeight float32 = 48
	MaxAutoHeight float32 = 2400
)

// ClampAutoHeight clamps an embedded surface height into [48, 2400] DIPs.
func ClampAutoHeight(px float32) float32 {
	if px < MinAutoHeight {
		return MinAutoHeight
	}
	if px > MaxAutoHeight {
		return MaxAutoHeight
	}
	return px
}

// ThemeSnapshot holds the live design tokens and attributes synchronized to WebViews.
type ThemeSnapshot struct {
	ActiveThemeID    string            `json:"activeThemeId"`
	OverridesEnabled bool              `json:"overridesEnabled"`
	Layout           Layout            `json:"layout"`
	Theme            string            `json:"theme"`   // "dark" | "light"
	Surface          string            `json:"surface"` // "studio" | "cinema"
	Locale           string            `json:"locale"`
	Tokens           map[string]string `json:"tokens"`
}

// ColorToCSS converts a MyGo style.Color into a CSS hex or rgba() string.
func ColorToCSS(c s.Color) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %.3f)", c.R, c.G, c.B, float64(c.A)/255.0)
}

// CSSDesignTokens builds the canonical `--bp-*` CSS custom property map from BeePlayer's
// Kubai Studio or Dark Cinema palettes.
func CSSDesignTokens(visualStyle SurfaceVisualStyle, sc studio.Colors, pal theme.Palette, locale string) ThemeSnapshot {
	if locale == "" {
		locale = "en"
	}
	themeMode := "light"
	if sc.Dark {
		themeMode = "dark"
	}
	surfaceKind := "studio"
	tokens := map[string]string{
		"--bp-canvas":         ColorToCSS(sc.Canvas),
		"--bp-sidebar-bg":     ColorToCSS(sc.SidebarBg),
		"--bp-card-bg":        ColorToCSS(sc.CardBg),
		"--bp-card-border":    ColorToCSS(sc.CardBorder),
		"--bp-hairline":       ColorToCSS(sc.Hairline),
		"--bp-hover-bg":       ColorToCSS(sc.HoverBg),
		"--bp-muted-bg":       ColorToCSS(sc.MutedBg),
		"--bp-text-primary":   ColorToCSS(sc.TextPrimary),
		"--bp-text-secondary": ColorToCSS(sc.TextSecondary),
		"--bp-text-muted":     ColorToCSS(sc.TextMuted),
		"--bp-brand":          ColorToCSS(sc.Brand),
		"--bp-positive":       ColorToCSS(sc.Positive),
		"--bp-warning":        ColorToCSS(sc.Warning),
		"--bp-danger":         ColorToCSS(sc.Danger),
		"--bp-radius":         "12px",
		"--bp-font-sans":      `-apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", Roboto, sans-serif`,
		"--bp-font-mono":      `"SF Mono", ui-monospace, Menlo, Consolas, monospace`,
	}

	if visualStyle == SurfaceStyleCinema {
		surfaceKind = "cinema"
		if pal.WindowBg.R < 128 && pal.WindowBg.G < 128 && pal.WindowBg.B < 128 {
			themeMode = "dark"
		} else {
			themeMode = "light"
		}
		tokens["--bp-canvas"] = ColorToCSS(pal.WindowBg)
		tokens["--bp-sidebar-bg"] = ColorToCSS(pal.SidebarFallbackBg)
		tokens["--bp-card-bg"] = ColorToCSS(pal.SurfaceBg)
		tokens["--bp-card-border"] = ColorToCSS(pal.BorderSubtle)
		tokens["--bp-hairline"] = ColorToCSS(pal.BorderSubtle)
		tokens["--bp-hover-bg"] = ColorToCSS(pal.ControlHoverBg)
		tokens["--bp-muted-bg"] = ColorToCSS(pal.ControlBg)
		tokens["--bp-text-primary"] = ColorToCSS(pal.TextPrimary)
		tokens["--bp-text-secondary"] = ColorToCSS(pal.TextSecondary)
		tokens["--bp-text-muted"] = ColorToCSS(pal.TextMuted)
		tokens["--bp-brand"] = ColorToCSS(pal.Accent)
		tokens["--bp-danger"] = ColorToCSS(pal.Danger)
	}

	return ThemeSnapshot{
		OverridesEnabled: true,
		Theme:            themeMode,
		Surface:          surfaceKind,
		Locale:           locale,
		Tokens:           tokens,
	}
}

// The semantic keys and all values were checked before publication. Restrict
// CSS names to the known contract and give scalar dimensions their CSS units.
func (snap ThemeSnapshot) applyStyleTokens(styles map[string]string, style appearance.Style, tv bool) {
	css := snap.Tokens
	for k, v := range styles {
		if tv && (strings.HasPrefix(k, "font") || k == "density" || k == "spacingScale" || k == "iconScale" || strings.HasSuffix(k, ".padding")) {
			continue
		}
		switch k {
		case "fontFamily":
			css["--bp-font-sans"] = fmt.Sprintf("%q, %s", style.FontFamily, css["--bp-font-sans"])
		case "fontWeight":
			css["--bp-font-weight"] = map[string]string{"regular": "400", "medium": "500", "semibold": "600", "bold": "700"}[v]
		case "radiusScale":
			css["--bp-radius"] = fmt.Sprintf("%gpx", style.Radius("", 12))
			css["--bp-radius-scale"] = v
		case "fontSizeScale":
			css["--bp-font-size-scale"] = v
		case "motionScale":
			css["--bp-motion-scale"] = v
		case "spacingScale":
			css["--bp-spacing-scale"] = v
		case "iconScale":
			css["--bp-icon-scale"] = v
		case "iconStyle":
			css["--bp-icon-style"] = v
		case "density", "material":
			css["--bp-"+k] = v
		default:
			name, prop, ok := strings.Cut(k, ".")
			if !ok {
				continue
			}
			if prop == "radius" || prop == "padding" {
				v += "px"
			}
			css["--bp-"+name+"-"+prop] = v
		}
	}
}

// RenderCSSVariablesBlock renders a deterministic `:root { ... }` stylesheet block for HTML injection.
func RenderCSSVariablesBlock(snap ThemeSnapshot) string {
	keys := make([]string, 0, len(snap.Tokens))
	for k := range snap.Tokens {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var sb strings.Builder
	sb.WriteString(":root{")
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteByte(':')
		sb.WriteString(snap.Tokens[k])
		sb.WriteByte(';')
	}
	sb.WriteString("}")
	return sb.String()
}

// ThemeSyncScript returns a JavaScript snippet that updates CSS custom properties,
// `data-bp-theme`, `data-bp-surface`, `data-bp-locale`, and notifies `window.beeplayer.theme` listeners.
func ThemeSyncScript(snap ThemeSnapshot) string {
	b, _ := json.Marshal(snap)
	return fmt.Sprintf(`window.__beeplayerSyncTheme && window.__beeplayerSyncTheme(%s);`, string(b))
}

// BuildCSP builds a strict Content-Security-Policy header/meta string.
// When networkGranted is true, sanitized allowedDomains are permitted ONLY in img-src, media-src, and font-src.
func BuildCSP(allowedDomains []string, networkGranted bool) string {
	baseMedia := "'self' data: blob:"
	if networkGranted && len(allowedDomains) > 0 {
		extras := sanitizeCSPDomains(allowedDomains)
		if len(extras) > 0 {
			extraStr := strings.Join(extras, " ")
			return fmt.Sprintf(
				"default-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src %s %s; media-src %s %s; font-src %s %s; object-src 'none'; base-uri 'self'",
				baseMedia, extraStr,
				baseMedia, extraStr,
				baseMedia, extraStr,
			)
		}
	}
	return "default-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data: blob:; media-src 'self' data: blob:; font-src 'self' data: blob:; object-src 'none'; base-uri 'self'"
}

func sanitizeCSPDomains(domains []string) []string {
	seen := make(map[string]bool, len(domains))
	out := make([]string, 0, len(domains))
	for _, raw := range domains {
		d := strings.TrimSpace(raw)
		if d == "" || d == "*" {
			continue
		}
		// Reject any CSP directive injection characters.
		if strings.ContainsAny(d, " ;,\r\n'\"\\<>") {
			continue
		}
		d = strings.TrimPrefix(d, "https://")
		d = strings.TrimPrefix(d, "http://")
		d = strings.TrimSuffix(d, "/")
		if d == "" || strings.Contains(d, "/") {
			continue
		}
		origin := "https://" + d
		if !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	return out
}

// PreloadOptions configures the unified preload bridge injected into a sandboxed WebView surface.
type PreloadOptions struct {
	SurfaceID         string
	PluginID          string
	InitialTheme      ThemeSnapshot
	EnablePreferences bool
}

// BuildPreloadScript generates the unified JS preload exposing both backward-compatible
// `window.beeplayer` plus 50ms-batched console/error log forwarding.
func BuildPreloadScript(opts PreloadOptions) string {
	themeJSON, _ := json.Marshal(opts.InitialTheme)
	surfaceJSON, _ := json.Marshal(opts.SurfaceID)
	pluginJSON, _ := json.Marshal(opts.PluginID)
	enablePrefs := "false"
	if opts.EnablePreferences {
		enablePrefs = "true"
	}

	return fmt.Sprintf(`(() => {
  const SURFACE_ID = %s;
  const PLUGIN_ID = %s;
  const ENABLE_PREFS = %s;
  let currentTheme = %s;

  const msgListeners = new Map();
  const stateCache = Object.create(null);
  const stateListeners = new Map();
  const themeListeners = new Set();
  const prefCache = Object.create(null);
  let rpcSeq = 0;

  function applyTheme(snap) {
    if (!snap) return;
    const before = currentTheme;
    currentTheme = snap;
    const root = document.documentElement;
    if (root) {
      // Inline properties now supersede the initial document stylesheet.
      document.getElementById("bp-design-tokens")?.remove();
      for (const k of Object.keys(before?.tokens || {})) {
        if (!Object.prototype.hasOwnProperty.call(snap.tokens || {}, k)) root.style.removeProperty(k);
      }
      if (snap.theme) root.setAttribute("data-bp-theme", snap.theme);
      if (snap.surface) root.setAttribute("data-bp-surface", snap.surface);
      if (snap.locale) root.setAttribute("data-bp-locale", snap.locale);
      if (snap.tokens) {
        for (const [k, v] of Object.entries(snap.tokens)) {
          root.style.setProperty(k, String(v));
        }
      }
    }
    for (const fn of themeListeners) {
      try { fn(currentTheme); } catch (_) {}
    }
    window.dispatchEvent(new CustomEvent("beeplayer:theme-change", { detail: currentTheme }));
  }

  window.__beeplayerSyncTheme = applyTheme;
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", () => applyTheme(currentTheme), { once: true });
  } else {
    applyTheme(currentTheme);
  }

  function addListener(name, fn) {
    if (typeof fn !== "function") return () => {};
    let set = msgListeners.get(name);
    if (!set) { set = new Set(); msgListeners.set(name, set); }
    set.add(fn);
    return () => { set.delete(fn); };
  }

  function postHostMessage(name, data = null) {
    return fetch("/.beeplayer-message", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, data })
    });
  }

  function postSurfaceControl(action, payload) {
    return fetch("/.beeplayer-surface", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action, payload })
    });
  }

  // BeePlayer v2 bridge
  window.beeplayer = {
    surfaceId: SURFACE_ID,
    pluginId: PLUGIN_ID,
    onMessage(name, fn) { return addListener(name, fn); },
    postMessage(name, data = null) { return postHostMessage(name, data); },
    async invoke(method, params = null) {
      const traceId = "tr_wv_" + (++rpcSeq) + "_" + Date.now().toString(36);
      const res = await fetch("/.beeplayer-rpc", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ method, params, traceId })
      });
      const body = await res.json();
      if (!res.ok || body.error) {
        const err = new Error(body.error || ("RPC failed: " + res.status));
        err.traceId = body.traceId || traceId;
        throw err;
      }
      return body.result;
    },
    state: {
      get(key) { return stateCache[key]; },
      subscribe(key, fn) {
        if (typeof fn !== "function") return () => {};
        let set = stateListeners.get(key);
        if (!set) { set = new Set(); stateListeners.set(key, set); }
        set.add(fn);
        return () => { set.delete(fn); };
      }
    },
    theme: {
      get() { return currentTheme; },
      onChange(fn) {
        if (typeof fn !== "function") return () => {};
        themeListeners.add(fn);
        return () => { themeListeners.delete(fn); };
      }
    },
    locale: {
      get() { return (currentTheme && currentTheme.locale) || "en"; },
      t(key) { return window.beeplayer.invoke("i18n.t", { key: String(key) }); }
    },
    surface: {
      setAutoHeight(px) {
        const clamped = Math.max(48, Math.min(2400, Number(px) || 48));
        return postSurfaceControl("setAutoHeight", { height: clamped });
      },
      setClickable(clickable) {
        return postSurfaceControl("setClickable", { clickable: Boolean(clickable) });
      },
      setHitRegions(rects) {
        return postSurfaceControl("setHitRegions", { rects: Array.isArray(rects) ? rects : [] });
      },
      navigate(route) {
        return postSurfaceControl("navigate", { route: String(route || "") });
      },
      close() {
        return postSurfaceControl("close", {});
      }
    }
  };

  if (ENABLE_PREFS) {
    window.beeplayer.preferences = {
      get(key, cb) {
        const val = prefCache[key];
        if (typeof cb === "function") cb(val);
        return val;
      },
      set(key, value) {
        prefCache[key] = value;
        return postHostMessage("__bp_pref_set", { key, value });
      },
      sync() {
        return postHostMessage("__bp_pref_sync", {});
      }
    };
  }

  if (window.mygo && typeof window.mygo.on === "function") {
    window.mygo.on("beeplayer:pluginui-surface-message", ({ name, data }) => {
      if (name === "__bp_theme_sync") { applyTheme(data); return; }
      if (name === "__bp_state_update" && data && typeof data.key === "string") {
        stateCache[data.key] = data.value;
        const set = stateListeners.get(data.key);
        if (set) { for (const fn of set) { try { fn(data.value); } catch (_) {} } }
        return;
      }
      if (name === "__bp_prefs_hydrate" && data && typeof data === "object") {
        Object.assign(prefCache, data);
        return;
      }
      const set = msgListeners.get(name);
      if (set) { for (const fn of set) { try { fn(data); } catch (_) {} } }
      window.dispatchEvent(new CustomEvent("beeplayer:" + name, { detail: data }));
    });
  }

  // Automatic 50ms batched Console & Error forwarding to /.beeplayer-log
  const MAX_ENTRY_BYTES = 16384;
  const logQueue = [];
  let logTimer = null;

  function safeSerialize(val) {
    const seen = new WeakSet();
    try {
      const s = typeof val === "string" ? val : JSON.stringify(val, (k, v) => {
        if (typeof v === "object" && v !== null) {
          if (seen.has(v)) return "[Circular]";
          seen.add(v);
        }
        return v;
      });
      if (!s) return String(val);
      return s.length > MAX_ENTRY_BYTES ? s.slice(0, MAX_ENTRY_BYTES) + "...[truncated]" : s;
    } catch (_) {
      return String(val);
    }
  }

  function flushLogs() {
    logTimer = null;
    if (logQueue.length === 0) return;
    const batch = logQueue.splice(0, logQueue.length);
    try {
      fetch("/.beeplayer-log", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ entries: batch })
      }).catch(() => {});
    } catch (_) {}
  }

  function enqueueLog(entry) {
    logQueue.push(entry);
    if (!logTimer) {
      logTimer = setTimeout(flushLogs, 50);
    }
  }

  for (const level of ["debug", "log", "info", "warn", "error"]) {
    const orig = console[level];
    console[level] = function(...args) {
      try {
        const mapped = level === "log" ? "info" : level;
        enqueueLog({
          level: mapped,
          source: "webview.console",
          message: args.map(safeSerialize).join(" "),
          ts: Date.now()
        });
      } catch (_) {}
      if (typeof orig === "function") return orig.apply(this, args);
    };
  }

  window.addEventListener("error", (ev) => {
    enqueueLog({
      level: "error",
      source: "webview.error",
      message: ev.message || "Uncaught error",
      file: ev.filename || "",
      line: ev.lineno || 0,
      col: ev.colno || 0,
      stack: ev.error && ev.error.stack ? String(ev.error.stack) : "",
      ts: Date.now()
    });
  });

  window.addEventListener("unhandledrejection", (ev) => {
    const reason = ev.reason;
    enqueueLog({
      level: "error",
      source: "webview.error",
      message: "Unhandled promise rejection: " + safeSerialize(reason && reason.message ? reason.message : reason),
      stack: reason && reason.stack ? String(reason.stack) : "",
      ts: Date.now()
    });
  });
})();`, string(surfaceJSON), string(pluginJSON), enablePrefs, string(themeJSON))
}
