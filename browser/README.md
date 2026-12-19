# Open in BeePlayer

Install BeePlayer so the operating system can open `beeplayer://` links.

- **Chrome** — Open `chrome://extensions`, enable Developer mode, and load the `chrome/` directory as an unpacked extension.
- **Firefox** — Open `about:debugging#/runtime/this-firefox` and load `firefox/manifest.json` as a temporary add-on. The manifest uses MV2. The scripts also support MV3 when the manifest uses `action`, the `scripting` permission, and a scripts-based background with `persistent: false`.
- **Safari** — Add a macOS Safari Web Extension target in Xcode and include the manifest, script and icon from `safari/` as its resources. Compile the Swift handler in the target and set `NSExtensionPrincipalClass` to `$(PRODUCT_MODULE_NAME).SafariExtensionHandler`. Run the containing app and enable the extension in Safari Settings.

Click the toolbar button to open the current page. The context menu also opens links and media sources. In Chrome and Firefox, extension settings control the URL scheme, default playback options, and whether the toolbar shows a menu of choices.
