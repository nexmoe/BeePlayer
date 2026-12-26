---
name: beeplayer-plugin-port-iina
description: Port an existing IINA plugin or .iinaplgz to BeePlayer while preserving legacy behavior and adding optional v2 features.
---

# Port an IINA plugin

Start with unchanged IINA entries and record the expected menu, playlist, preferences, playback and overlay behavior. Run `beeplayer-plugin check . --iina-compat --json` and work through [the migration checklist](references/migration-checklist.md).

Keep IINA logic reachable on hosts without BeePlayer. Add beeplayerApiVersion 2 only for enhancements. Put the virtual UI import inside the feature check.

```js
if (typeof beeplayer !== "undefined" && beeplayer.apiVersion >= 2) {
  const { text } = require("beeplayer/ui");
  beeplayer.ui.mount("main.osc.right", "status", () => text("Live"));
} else {
  iina.playlist.registerMenuItemBuilder(() => [{title: "Live"}]);
}
```

Enable ui-slots for this example. Run two cases with `beeplayer-plugin test . --json`. In one, call `ctx.iinaOnlyMode()` before `await ctx.activate("onPlayerOpen")`. In the other, inspect the enhanced slot. Verify the packaged .iinaplgz on both real hosts before claiming compatibility.
