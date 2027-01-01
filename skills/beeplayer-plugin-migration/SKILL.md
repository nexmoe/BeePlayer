---
name: beeplayer-plugin-migration
description: Migrate an existing plugin project to the BeePlayer plugin API.
---

# Migrate to BeePlayer

Start from the source project. Set `beeplayerApiVersion` to 2 in Info.json, declare the required BeePlayer permissions, and use `globalEntry` for global providers. Replace plugin and WebView calls with the matching BeePlayer APIs. Consult the generated SDK and check API signatures before migrating player callbacks.

Run `beeplayer-plugin check .` and `beeplayer-plugin test .`. Package the migrated project as a `.beeplugin` archive.
