# BeePlayer for tvOS (Apple TV)

Native SwiftUI for tvOS (17.0+) Cinema app matching BeePlayer's PC/TV 10-foot Cinema UI 1:1, powered by a self-contained LGPL `libmpv` + `MoltenVK` XCFramework, native `AVDisplayCriteria` dynamic range/frame-rate matching, and BeePlayer Sync v2 through the user's iCloud Private Database.

## Architecture

- **`scripts/build_tvos_libmpv.sh`** — Builds `appletvos` (arm64) and `appletvsimulator` (arm64) LGPL dynamic `libmpv.framework` bundles from pinned LGPL-2.1 upstream sources and packages `deps/tvos/libmpv.xcframework`.
- **`tvos/Package.swift` (`BeePlayerCore`)** — Pure-Swift domain models, Sync v2 envelopes, encrypted backups, a persistent outbox, and a native CloudKit transport, Jellyfin/Emby/Plex/WebDAV/S3(SigV4)/HTTP direct clients, and testable TV remote seek/focus/rollback state machines.
- **`tvos/Sources/BeePlayerTV/`** — SwiftUI tvOS App Shell (`#0B0C10` canvas, `#5393FF` BeePlayer accent):
  - `CinemaRailView`: 108pt translucent left icon rail expanding smoothly to 296pt with 20pt labels on focus and 5% overscan safe margins.
  - `HomeCinemaView`: Full-bleed cross-fading backdrop, Continue Watching first (2 clicks to resume), expandable Spotlight cards, sliding pill tab bar, and 4–5 card shelves with 1.07x focus spring & focus memory.
  - `MediaDetailView`, `LibraryView`, `SourcesView` (with manual source setup), and `SettingsView` (with 10s auto-rollback confirmation on high-risk HDR/passthrough switches).
  - `MPVMetalVideoView` (`CAMetalLayer`, `vo=gpu-next`, `gpu-context=moltenvk`, `hwdec=videotoolbox`, EDR, synchronous background `vo=null` teardown), `DisplayCriteriaManager` (`AVDisplayCriteria` + HDMI handshake delay), and `CinemaPlayerView` (progressive seek, minimal bottom adjustment bar, temporary 2x hold, Skip Intro, 30s Next Episode countdown, double-Back exit guard, OLED burn-in dimmer).
- **`tvos/Sources/BeePlayerTopShelf/`** — `TVTopShelfContentProvider` surfacing Continue Watching on the Apple TV Home Screen with `beeplayer://play/...` deep links.

## Build & Run

### 1. Validate Toolchain & Build tvOS `libmpv.xcframework`
```bash
# Fast host/SDK validation (no network download)
scripts/build_tvos_libmpv.sh --check-only

# Build both appletvos + appletvsimulator slices and package deps/tvos/libmpv.xcframework
scripts/build_tvos_libmpv.sh all
```

### 2. Run SwiftPM Core Tests
```bash
cd tvos
swift test
```

### 3. Generate & Build the Xcode tvOS Project
```bash
cd tvos
xcodegen generate
xcodebuild -project BeePlayerTV.xcodeproj -scheme BeePlayerTV -sdk appletvsimulator -destination 'generic/platform=tvOS Simulator' build
```

Open `tvos/BeePlayerTV.xcodeproj` in Xcode to run on Apple TV Simulator or sign and deploy to an Apple TV 4K device.


## iCloud Sync

Set `BEEPLAYER_ICLOUD_CONTAINER` to the provisioned container shared with the desktop app. The default is `iCloud.com.beeplayer`. Enable CloudKit and Push Notifications for the signing profile and deploy the `SyncVaultMeta`, `SyncDevice`, `SyncBatch`, and `SyncCheckpoint` record types. The first device creates the private `BeePlayerSyncZone` and registers the `BeePlayerSyncV2` database subscription.

Settings → Cloud Sync has one switch for all five sync domains, live status, and a device list. Sync uses end-to-end encryption with the vault key stored in Keychain. Apple TV can sync with an encrypted vault when the matching key is already on the device. tvOS does not share app Keychain items through iCloud, so Apple TV cannot bootstrap a new shared vault through iCloud Keychain. [Apple documentation](https://developer.apple.com/documentation/security/ksecattrsynchronizable)
