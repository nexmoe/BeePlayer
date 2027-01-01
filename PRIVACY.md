# BeePlayer Privacy Policy

**Last updated:** January 2, 2027

BeePlayer is an open-source, local-first media player published by **Nexmoe** (`https://github.com/nexmoe/BeePlayer`). This Privacy Policy explains how BeePlayer handles your data across Windows, macOS, Linux, iOS, iPadOS, Android, and TV platforms.

## 1. Summary

- **No account required & no telemetry:** BeePlayer does not require a developer account, does not collect analytics or advertising telemetry, and does not sell or share personal information.
- **Local-first by default:** Your media files, playback history, SQLite library catalog, subtitles, settings, and cached artwork stay on your device.
- **Credentials stay in your OS keychain:** Passwords, tokens, and API keys you enter for NAS, cloud drives, media servers, or AI providers are stored locally using your operating system's credential manager (Windows Credential Manager / macOS Keychain / Linux Secret Service / Android Keystore) and are never sent to the BeePlayer developer.

## 2. Data Stored Locally on Your Device

BeePlayer stores the following data solely on your local device so the player and media library work:

- Playback progress, watch history, playlists, and player preferences.
- Media library metadata, poster/thumbnail caches, and full-text search indexes.
- Source configurations you add (local folders, SMB, WebDAV, NFS, SFTP, FTP/FTPS, S3/R2, or media server plugins).
- Installed plugins and plugin settings.
- Optional AI chat conversations and local skills/MCP configurations.

You can clear caches, remove sources, or delete local application data at any time through **Settings** or by uninstalling the application.

## 3. Optional Network Features Initiated by You

BeePlayer only makes outbound network connections when you explicitly configure or invoke an online feature. Those requests go directly from your device to the third-party service you choose, subject to that service's own privacy policy:

- **Network media sources & streaming:** Connecting to your own SMB/WebDAV/NFS/SFTP/FTP/S3 servers, NAS devices, Emby/Jellyfin/Plex servers, or streaming URLs.
- **Metadata & subtitle scrapers:** Looking up media info, artwork, or subtitles from services such as TMDB, OMDb, Douban, Bangumi, OpenSubtitles, Assrt, or Shooter.
- **AI Video Assistant (optional):** Sending prompts, subtitles, or frames to a local model (Ollama, LM Studio, local coding CLIs) or a third-party AI provider you configure with your own API key (e.g., OpenAI, Anthropic, Google, DeepSeek, OpenRouter, Azure). BeePlayer has no intermediate relay server.
- **Casting & local network discovery:** Discovering DLNA, Chromecast, AirPlay, or BeePlayer Sync devices on your local network.
- **Cross-device sync (optional):**
  - On Apple platforms, optional iCloud CloudKit sync stores your library metadata and progress inside your own private Apple iCloud container.
  - Across platforms, `.beebackup` archives are encrypted locally with your passphrase before export.
- **Update checks (non-Store builds):** Direct builds downloaded outside an app store may query GitHub Releases (`github.com/nexmoe/BeePlayer`) to check for newer versions. Microsoft Store installations receive updates through the Microsoft Store.

## 4. Children's Privacy

BeePlayer is a general-audience media player and does not knowingly collect personal information from children or any other users.

## 5. Changes to This Policy

We may update this Privacy Policy as BeePlayer evolves. Updates will be published in this document at `https://github.com/nexmoe/BeePlayer/blob/main/PRIVACY.md` with an updated date.

## 6. Contact

If you have any questions about this Privacy Policy or BeePlayer's data practices, please contact:

- **Publisher:** Nexmoe
- **Email:** [team@vidbee.org](mailto:team@vidbee.org)
- **Support & Issues:** [https://github.com/nexmoe/BeePlayer/issues](https://github.com/nexmoe/BeePlayer/issues)
