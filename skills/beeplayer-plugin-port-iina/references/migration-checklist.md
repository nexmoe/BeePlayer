# Migration checklist

- Preserve the identifier, preference keys, entry, globalEntry and sidebarTab. Check file case and bundle-relative paths for preferencesPage, helpPage and overlay assets.
- Replace osascript, hardcoded PATH and absolute home directories with host features. Use @plugin/ for reads and @data/ or @tmp/ for sandboxed writes. Review exec, secrets and file-system permission changes separately.
- Test network-request with exact allowedDomains, subdomains and redirects. Keep credentials out of URLs and logs.
- Keep playlist.registerMenuItemBuilder fast and index-aware. Verify on a second player and after a playlist reorder.
- Check overlay opacity and setClickable(false) over the video. Confirm preferences.get, set and sync survive restart.
- Avoid an eager import of beeplayer/ui and assumptions about the IINA version string. A v2 entry without globalEntry loads globally. Split out player-specific work where needed.
- Confirm the legacy menu still works after the native control is added. Test disable, re-enable and removal for duplicate subscriptions.
