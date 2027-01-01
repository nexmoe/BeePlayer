// The global instance owns link resolution. Player instances share its settings.
if (!beeplayer.global.getLabel()) {
  beeplayer.extensions.exportAPI("1.0.0", {
    // Keep mpv's fallback names when a custom executable is configured.
    searchPath(executable, separator) {
      return executable ? [executable, "yt-dlp", "yt-dlp_x86", "youtube-dl"].join(separator) : "";
    },

    // Use a single combined stream when libmpv has no Lua hook. The native
    // companion appends the URL as a positional argument without a shell.
    arguments(rawOptions) {
      const args = ["--ignore-config", "--no-playlist", "--no-warnings", "--dump-single-json"];
      let format = false;
      for (const option of rawOptions.split(",")) {
        const pair = option.trim();
        const index = pair.indexOf("=");
        const key = index < 0 ? pair : pair.slice(0, index);
        if (!key) continue;
        if (key === "format") format = true;
        args.push("--" + key);
        if (index >= 0 && index + 1 < pair.length) args.push(pair.slice(index + 1));
      }
      if (!format) args.push("--format", "best");
      return args;
    },

    stream(stdout) {
      const info = JSON.parse(stdout);
      if (!info || !/^https?:\/\//i.test(info.url || "")) return null;
      const headers = info.http_headers || {};
      return {
        url: info.url,
        title: info.track || info.title || "",
        artist: info.artist || info.creator || info.channel || info.uploader || "",
        thumbnail: info.thumbnail || "",
        userAgent: headers["User-Agent"] || "",
        referrer: headers.Referer || ""
      };
    }
  });
}
