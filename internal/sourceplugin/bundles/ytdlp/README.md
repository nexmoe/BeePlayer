# yt-dlp Resolver

1. Install and enable the plugin. In **Plugins → Installed**, select the gear on **yt-dlp Resolver**.
2. Choose **Download yt-dlp** or enter the path to your executable. Select **Check** to see its version.
3. Open a web video link in BeePlayer. You can change the format with **Extra yt-dlp options**, for example `format=best`.

A custom path takes priority over the downloaded copy. Updates check the release checksum and version before replacing the downloaded file. On builds without mpv’s ytdl hook, the plugin can play a single HTTP or HTTPS stream after a direct open fails.
