# mpv patches

Both macOS LGPL variants apply `*.patch` files in lexical order with
`patch -p1` after extracting the pinned mpv archive and before compilation.
Only `*-macvk-*.patch` files require `BEEPLAYER_LGPL_VULKAN=1`.
`scripts/build_lgpl_macos.sh` aborts if the required CoreAudio patch is
missing or a patch fails. Each applied patch is copied to
`MediaNotices/mpv-patches/` and recorded with its SHA-256 and rebuild path
as an `mpv-patch:` row in `MediaNotices/SOURCES.tsv`. Release source bundles
include this directory at `build/mpv/patches/`.

`0002-coreaudio-hotplug-cleanup.patch` backports
[mpv #18383](https://github.com/mpv-player/mpv/pull/18383) to v0.41.0.
Playback registers device listeners only after AudioUnit setup succeeds.
Failed initialization releases partial resources. The backport also prevents
double disposal and rolls back partial listener registration for both playback
and device enumeration. The patch header identifies the upstream revisions,
license and local changes.

A macvk embedding patch must accept an application-owned `NSView *` through
mpv's `wid`, create and remove its rendering layer on the AppKit main thread,
and leave ownership of the host view with the application. Initialization,
VO switching and destruction must be callable from a background thread without
deadlocking AppKit. Resizing and teardown must not access a destroyed view.
The patch must preserve standalone mpv behavior and the existing libmpv CGL
render API. Pin its upstream source, license and revision in the patch header;
do not add a patch with an incompatible license.

`0001-macvk-embed-layer.patch` adds the application-owned layer path to
mpv v0.41.0. BeePlayer installs and sizes the CAMetalLayer on the AppKit
thread and holds the view until VO teardown completes. The patched backend
leaves the existing standalone macvk window path in place.

Build the Vulkan variant on Apple Silicon with
`BEEPLAYER_LGPL_VULKAN=1 bash scripts/build_lgpl_macos.sh`.
The default value `0` builds the existing CGL-compatible bundle. The Vulkan
variant ships a relative `MoltenVK_icd.json` beside the relocated dylibs,
and the application bundle copies that manifest into `Contents/Frameworks`.
