---
name: beeplayer-plugin-debug
description: Diagnose BeePlayer plugin failures, reloads, permissions, slot conflicts, SDUI actions, WebView errors, and HDR overlay artifacts using authenticated Dev IPC or offline logs.
---

# Trace a plugin failure

Use the identifier from Info.json. Run `beeplayer-plugin check . --json` and `beeplayer-plugin test . --json` before reproducing in the app. Look up the first code in [error codes](references/error-codes.md).

- Run `beeplayer-plugin ps --json`. Exit 3 means live inspection is unavailable. Read `beeplayer-plugin logs ID --since=5m --level=warn --json` from disk when the app is closed. Never print the IPC token.
- Run `beeplayer-plugin dev .` to link and watch the project. Save JS for a soft reload. Correct invalid Info.json changes before retrying a cold reload. Check activation events if a linked plugin is idle.
- Reproduce with `open welcome:/discover`, then inspect `slots --window=welcome --plugin=ID --json` and `ui ID welcome.page:discover --tree --state --json`. Check replacement winners in Settings → Plugins.
- For a development link, run `dispatch ID welcome.page:discover --action=refresh --json`. Follow the returned trace with `logs ID --trace=TRACE --json`. Narrow by `--source=webview.error` or use `--follow`. Inspect the correct global or player instance with a read-only `eval` expression.
- Verify `screenshot --plugin=ID --window=welcome --out=welcome.png` in light and dark modes and player controls at 360 and 1280 DIP. For black rectangles or glass artifacts read [HDR underlay pitfalls](references/hdr-underlay-pitfalls.md).

The MCP equivalents use the plugin_ prefix. Use plugin_navigate_and_capture for combined page and image verification. Report which checks used live IPC and which ran headlessly.
