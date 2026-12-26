# mpv patches

The Vulkan variant of the macOS LGPL build applies `*.patch` files in this directory in lexical
order with `patch -p1`, against the exact mpv version pinned by
`scripts/build_lgpl_macos.sh`. A patch that does not apply cleanly aborts the
build. The build records each patch's SHA-256 and copies it into MediaNotices.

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

Build this variant on Apple Silicon with
`BEEPLAYER_LGPL_VULKAN=1 bash scripts/build_lgpl_macos.sh`.
The default value `0` builds the existing CGL-compatible bundle. The Vulkan
variant ships a relative `MoltenVK_icd.json` beside the relocated dylibs,
and the application bundle copies that manifest into `Contents/Frameworks`.
