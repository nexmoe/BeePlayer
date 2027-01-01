import { existsSync, readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

const media = (ext: string[], name: string, mimeType: string) => ({
  ext,
  name,
  mimeType,
  role: "Viewer" as const,
});

const importedType = (
  id: string,
  description: string,
  conformsTo: string[],
  extensions: string[],
) => ({
  UTTypeIdentifier: id,
  UTTypeDescription: description,
  UTTypeConformsTo: conformsTo,
  UTTypeTagSpecification: {
    "public.filename-extension": extensions,
  },
});

// Concrete UTIs for formats without built-in macOS CoreTypes declarations so
// Launch Services does not synthesize dyn.* UTIs (which fail with status -50).
const importedTypes = [
  importedType("org.matroska.mkv", "Matroska Video", ["public.movie"], ["mkv"]),
  importedType("org.matroska.mk3d", "Matroska 3D Video", ["public.movie"], ["mk3d"]),
  importedType("io.beeplayer.moov", "QuickTime Video", ["public.movie", "com.apple.quicktime-movie"], ["moov"]),
  importedType("io.beeplayer.divx", "DivX Video", ["public.movie"], ["divx"]),
  importedType("io.beeplayer.xvid", "Xvid Video", ["public.movie"], ["xvid"]),
  importedType("io.beeplayer.mpeg-stream", "MPEG Transport Stream", ["public.movie"], ["m2p", "mt2s"]),
  importedType("io.beeplayer.wtv", "Windows Recorded TV", ["public.movie"], ["wtv"]),
  importedType("io.beeplayer.swf", "Shockwave Flash", ["public.movie"], ["swf"]),
  importedType("io.beeplayer.mpeg-video", "MPEG Video", ["public.movie", "public.mpeg"], ["mpeg1", "mpeg2", "m1v", "mpv"]),
  importedType("io.beeplayer.mpeg4-video", "MPEG-4 Video Stream", ["public.movie", "public.mpeg-4"], ["mpeg4"]),
  importedType("io.beeplayer.h264", "H.264 Video Stream", ["public.movie"], ["h264"]),
  importedType("io.beeplayer.hevc", "HEVC Video Stream", ["public.movie"], ["h265", "hevc"]),
  importedType("io.beeplayer.av1", "AV1 Video Stream", ["public.movie"], ["av1"]),
  importedType("io.beeplayer.vob", "DVD Video", ["public.movie"], ["vob"]),
  importedType("io.beeplayer.vcd", "Video CD Media", ["public.movie"], ["dat"]),
  importedType("io.beeplayer.amv", "AMV Video", ["public.movie"], ["amv"]),
  importedType("io.beeplayer.mcf", "Multimedia Container Video", ["public.movie"], ["mcf"]),
  importedType("io.beeplayer.yuv", "Raw YUV Video", ["public.movie"], ["yuv"]),
  importedType("io.beeplayer.apng", "Animated PNG", ["public.image"], ["apng"]),
  importedType("org.xiph.ogv", "Ogg Video", ["public.movie"], ["ogv", "ogm"]),
  importedType("io.beeplayer.mpg3", "MP3 Audio", ["public.audio", "public.mp3"], ["mpg3"]),
  importedType("io.beeplayer.mpeg-audio", "MPEG Audio", ["public.audio"], ["mp1", "mpa", "m2a"]),
  importedType("org.matroska.mka", "Matroska Audio", ["public.audio"], ["mka"]),
  importedType("io.beeplayer.dts", "DTS Audio", ["public.audio"], ["dts"]),
  importedType("io.beeplayer.dtshd", "DTS-HD Audio", ["public.audio"], ["dtshd"]),
  importedType("io.beeplayer.dff", "DSDIFF Audio", ["public.audio"], ["dff"]),
  importedType("io.beeplayer.dsf", "DSD Stream File", ["public.audio"], ["dsf"]),
  importedType("io.beeplayer.mogg", "Multitrack Ogg Audio", ["public.audio"], ["mogg"]),
  importedType("io.beeplayer.alac", "Apple Lossless Audio", ["public.audio"], ["alac"]),
  importedType("io.beeplayer.a52", "Dolby Digital Audio", ["public.audio", "public.ac3-audio"], ["a52"]),
  importedType("io.beeplayer.thd", "Dolby TrueHD Audio", ["public.audio"], ["thd"]),
  importedType("io.beeplayer.wv", "WavPack Audio", ["public.audio"], ["wv"]),
  importedType("io.beeplayer.aa3", "ATRAC Audio", ["public.audio"], ["aa3"]),
  importedType("io.beeplayer.acm", "Interplay ACM Audio", ["public.audio"], ["acm"]),
  importedType("io.beeplayer.pcm", "Raw PCM Audio", ["public.audio"], ["pcm"]),
  importedType("io.beeplayer.vox", "Dialogic VOX Audio", ["public.audio"], ["vox"]),
  importedType("io.beeplayer.ape", "Monkey's Audio", ["public.audio"], ["ape"]),
  importedType("io.beeplayer.tta", "True Audio", ["public.audio"], ["tta"]),
  importedType("io.beeplayer.tak", "TAK Audio", ["public.audio"], ["tak"]),
  importedType("io.beeplayer.xm", "FastTracker Module", ["public.audio"], ["xm"]),
  importedType("io.beeplayer.cue", "Cue Sheet", ["public.plain-text"], ["cue"]),
  importedType("org.matroska.mks", "Matroska Subtitles", ["public.data"], ["mks"]),
  importedType("io.beeplayer.srt", "SubRip Subtitle", ["public.plain-text"], ["srt"]),
  importedType("io.beeplayer.ass", "SubStation Alpha Subtitle", ["public.plain-text"], ["ass", "ssa"]),
  importedType("io.beeplayer.sub", "Subtitle File", ["public.data"], ["sub"]),
  importedType("io.beeplayer.idx", "VobSub Index", ["public.plain-text"], ["idx"]),
  importedType("io.beeplayer.smi", "SAMI Subtitle", ["public.plain-text"], ["smi"]),
  importedType("io.beeplayer.aqt", "AQTitle Subtitle", ["public.plain-text"], ["aqt"]),
  importedType("io.beeplayer.jss", "JACOSub Subtitle", ["public.plain-text"], ["jss"]),
  importedType("io.beeplayer.lrc", "LRC Lyrics", ["public.plain-text"], ["lrc"]),
  importedType("io.beeplayer.mpl", "MPL2 Subtitle", ["public.plain-text"], ["mpl"]),
  importedType("io.beeplayer.rt", "RealText Subtitle", ["public.plain-text"], ["rt"]),
  importedType("io.beeplayer.sup", "PGS Subtitle", ["public.data"], ["sup"]),
  importedType("io.beeplayer.utf-subtitle", "UTF Subtitle", ["public.plain-text"], ["utf", "utf-8", "utf8"]),
];

// Exported UTIs owned by BeePlayer so both iOS (Files / AirDrop / Share Sheet)
// and macOS recognize .beeplugin packages even on devices without a prior macOS
// Launch Services registration.
const exportedTypes = [
  {
    UTTypeIdentifier: "io.beeplayer.plugin",
    UTTypeDescription: "BeePlayer Plugin Package",
    UTTypeConformsTo: ["public.data", "public.content", "com.pkware.zip-archive"],
    UTTypeTagSpecification: {
      "public.filename-extension": ["beeplugin"],
      "public.mime-type": ["application/x-beeplugin"],
    },
  },
];

const publicKey = process.env.BEEPLAYER_UPDATE_PUBLIC_KEY?.trim();
const pqPublicKey = process.env.BEEPLAYER_UPDATE_PQ_PUBLIC_KEY?.trim();
const signingIdentity = process.env.BEEPLAYER_MACOS_SIGNING_IDENTITY?.trim();
const macProfile = process.env.BEEPLAYER_MACOS_PROVISIONING_PROFILE?.trim();
const macEntitlements = process.env.BEEPLAYER_MACOS_ENTITLEMENTS?.trim();
const notaryProfile = process.env.BEEPLAYER_MACOS_NOTARY_PROFILE?.trim();
const windowsMedia = process.env.BEEPLAYER_WINDOWS_MEDIA_DIR;
const macMedia = process.env.BEEPLAYER_MACOS_LGPL_MEDIA === "1";
const macMediaArch = process.env.BEEPLAYER_MACOS_MEDIA_ARCH === "amd64" ? "amd64" : "arm64";
const iosTeam = process.env.BEEPLAYER_IOS_TEAM?.trim() || "H594PP82TQ";
const iosDistribution = process.env.BEEPLAYER_IOS_DISTRIBUTION?.trim() || "development";
const iosProfile = process.env.BEEPLAYER_IOS_PROVISIONING_PROFILE?.trim();
const androidKeystore = process.env.BEEPLAYER_ANDROID_KEYSTORE?.trim();
const androidKeyAlias = process.env.BEEPLAYER_ANDROID_KEY_ALIAS?.trim();
const buildPlatform = process.env.PLATFORM?.trim().toLowerCase() || "";
const useRoundedDesktopIcon =
  buildPlatform.startsWith("windows") ||
  buildPlatform.startsWith("linux") ||
  Boolean(windowsMedia);
const version = process.env.BEEPLAYER_VERSION || readFileSync("internal/buildversion/VERSION", "utf8").trim();
const bundleVersion = version.split(/[-+]/, 1)[0];
const appleLocalizations = ["en", "zh-Hans", "ja", "ko"];
const resources = ["LICENSE", "THIRD_PARTY_LICENSES.md"];
if (!buildPlatform || /^(darwin|mac|ios)/.test(buildPlatform)) {
  resources.push(...appleLocalizations.map((tag) => `assets/apple/${tag}.lproj`));
}

if (macMedia) {
  resources.push(`deps/darwin-${macMediaArch}/MediaNotices`);
}
if (/^ios/.test(buildPlatform) && existsSync("deps/ios-arm64/MediaNotices")) {
  resources.push("deps/ios-arm64/MediaNotices");
}
if (/^android/.test(buildPlatform) && existsSync("deps/android-arm64/MediaNotices")) {
  resources.push("deps/android-arm64/MediaNotices");
}
if (windowsMedia) {
  resources.push(join(windowsMedia, "MediaNotices"));
  for (const entry of readdirSync(windowsMedia, { withFileTypes: true })) {
    if (entry.isFile() && entry.name.toLowerCase().endsWith(".dll")) {
      resources.push(join(windowsMedia, entry.name));
    }
  }
}

export default {
  main: "./cmd/beeplayer",
  name: "BeePlayer",
  slug: "beeplayer",
  identifier: "io.beeplayer.app",
  version,
  publisher: "BeePlayer",
  license: "MPL-2.0",
  // iOS/mobile icons require a full-bleed opaque square (mygo flattens alpha onto white);
  // macOS overrides with AppIcon.icon, while Windows/Linux keep the rounded PNG.
  icon: useRoundedDesktopIcon
    ? "internal/app/assets/beeplayer.png"
    : "assets/brand/source-tile.png",
  resources,
  out: "build",
  urlSchemes: ["beeplayer"],
  // Packaging metadata for the format catalog in internal/model/formats.go.
  fileAssociations: [
    media(["mp4", "m4v"], "MPEG-4 Video", "video/mp4"),
    media(["mkv", "mk3d"], "Matroska Video", "video/x-matroska"),
    media(["mov", "qt", "moov"], "QuickTime Video", "video/quicktime"),
    media(["avi", "divx", "xvid"], "AVI Video", "video/x-msvideo"),
    media(["3gp", "3gpp"], "3GPP Video", "video/3gpp"),
    media(["3g2", "3gp2"], "3GPP2 Video", "video/3gpp2"),
    media(["ts", "mts", "m2ts", "mt2s"], "MPEG Transport Stream", "video/mp2t"),
    media(["wmv"], "Windows Media Video", "video/x-ms-wmv"),
    media(["wtv"], "Windows Recorded TV", "video/x-ms-wtv"),
    media(["asf"], "ASF Video", "video/x-ms-asf"),
    media(["flv", "f4v", "f4p"], "Flash Video", "video/x-flv"),
    media(["swf"], "Shockwave Flash", "application/x-shockwave-flash"),
    media(["webm"], "WebM Video", "video/webm"),
    media(["rm", "rmvb"], "RealMedia Video", "application/vnd.rn-realmedia"),
    media(["dv"], "DV Video", "video/dv"),
    media(["mpg", "mpeg", "mpeg1", "mpeg2", "m1v", "m2v", "mpv", "m2p", "ps"], "MPEG Video", "video/mpeg"),
    media(["mpeg4"], "MPEG-4 Video Stream", "video/mp4"),
    media(["h264"], "H.264 Video Stream", "video/h264"),
    media(["h265", "hevc"], "HEVC Video Stream", "video/h265"),
    media(["av1"], "AV1 Video Stream", "video/av1"),
    media(["mxf"], "MXF Video", "application/mxf"),
    media(["vob"], "DVD Video", "video/x-ms-vob"),
    media(["dat"], "Video CD Media", "video/x-vcd"),
    media(["amv"], "AMV Video", "video/x-amv"),
    media(["mcf"], "Multimedia Container Video", "video/x-mcf"),
    media(["yuv"], "Raw YUV Video", "video/x-raw-yuv"),
    media(["gif"], "GIF Animation", "image/gif"),
    media(["apng"], "Animated PNG", "image/apng"),
    media(["webp"], "WebP Image", "image/webp"),
    media(["ogv"], "Ogg Video", "video/ogg"),
    media(["ogm"], "Ogg Media Video", "video/x-ogm+ogg"),
    media(["mp3", "mpg3"], "MP3 Audio", "audio/mpeg"),
    media(["mp1", "mp2", "mpa", "m2a"], "MPEG Audio", "audio/mpeg"),
    media(["aac"], "AAC Audio", "audio/aac"),
    media(["mka"], "Matroska Audio", "audio/x-matroska"),
    media(["dts"], "DTS Audio", "audio/vnd.dts"),
    media(["dtshd"], "DTS-HD Audio", "audio/vnd.dts.hd"),
    media(["dff"], "DSDIFF Audio", "audio/x-dff"),
    media(["dsf"], "DSD Stream File", "audio/x-dsf"),
    media(["flac"], "FLAC Audio", "audio/flac"),
    media(["ogg", "oga", "mogg"], "Ogg Audio", "audio/ogg"),
    media(["m4a", "m4b", "f4a", "f4b"], "MPEG-4 Audio", "audio/mp4"),
    media(["alac"], "Apple Lossless Audio", "audio/alac"),
    media(["ra", "ram"], "RealAudio", "audio/vnd.rn-realaudio"),
    media(["wma"], "Windows Media Audio", "audio/x-ms-wma"),
    media(["ac3", "a52"], "Dolby Digital Audio", "audio/ac3"),
    media(["eac3"], "Dolby Digital Plus Audio", "audio/eac3"),
    media(["thd"], "Dolby TrueHD Audio", "audio/true-hd"),
    media(["opus"], "Opus Audio", "audio/opus"),
    media(["wav"], "WAVE Audio", "audio/x-wav"),
    media(["wv"], "WavPack Audio", "audio/x-wavpack"),
    media(["aiff", "aif"], "AIFF Audio", "audio/x-aiff"),
    media(["aa3"], "ATRAC Audio", "audio/x-oma"),
    media(["acm"], "Interplay ACM Audio", "audio/x-acm"),
    media(["caf"], "Core Audio File", "audio/x-caf"),
    media(["pcm"], "Raw PCM Audio", "audio/x-pcm"),
    media(["vox"], "Dialogic VOX Audio", "audio/x-vox"),
    media(["ape"], "Monkey's Audio", "audio/x-ape"),
    media(["tta"], "True Audio", "audio/x-tta"),
    media(["tak"], "TAK Audio", "audio/x-tak"),
    media(["xm"], "FastTracker Module", "audio/x-xm"),
    media(["cue"], "Cue Sheet", "application/x-cue"),
    media(["m3u", "m3u8"], "M3U Playlist", "audio/x-mpegurl"),
    media(["pls"], "PLS Playlist", "audio/x-scpls"),
    media(["mks"], "Matroska Subtitles", "application/x-matroska"),
    media(["beeplugin"], "BeePlayer Plugin Package", "application/x-beeplugin"),
  ],
  ...(publicKey && {
    updates: {
      publicKey,
      ...(pqPublicKey && { publicKeys: { "ml-dsa-65": pqPublicKey } }),
      github: "nexmoe/BeePlayer",
      tagPrefix: "v",
      changelog: "CHANGELOG.md",
      deltas: 3,
    },
  }),
  macos: {
    icon: "assets/brand/AppIcon.icon",
    signingIdentity: signingIdentity || "-",
    ...(macProfile && { provisioningProfile: macProfile }),
    ...(macEntitlements && { entitlements: macEntitlements }),
    infoPlist: {
      NSLocalNetworkUsageDescription:
        "BeePlayer connects to media servers, finds nearby TVs for casting, and discovers devices for iCloud sync.",
      NSBonjourServices: ["_beeplayer-sync._udp", "_googlecast._tcp", "_airplay._tcp"],
      CFBundleDevelopmentRegion: "en",
      CFBundleLocalizations: appleLocalizations,
      UTExportedTypeDeclarations: exportedTypes,
      UTImportedTypeDeclarations: importedTypes,
      ...(bundleVersion !== version && {
        CFBundleShortVersionString: bundleVersion,
        CFBundleVersion: bundleVersion,
      }),
    },
    ...(macMedia && { signCommand: `bash scripts/sign_macos_release.sh %1 ${macMediaArch}` }),
    ...(signingIdentity && signingIdentity !== "-" && notaryProfile && {
      notarize: {
        keychainProfile: notaryProfile,
        keychain: process.env.NOTARY_KEYCHAIN || undefined,
      },
    }),
  },
  windows: {
    certificate: process.env.WINDOWS_CERTIFICATE_FILE || undefined,
    installerInclude: "scripts/windows_installer.nsh",
  },
  linux: {
    comment: "Play video and audio",
    categories: ["AudioVideo", "Player"],
    command: "beeplayer",
    depends: { deb: ["libmpv2", "ffmpeg"], rpm: ["mpv-libs", "ffmpeg"] },
    formats: ["appimage", "deb", "rpm"],
  },
  ios: {
    minimumSystemVersion: "17.0",
    team: iosTeam,
    distribution: iosDistribution,
    ...(iosProfile && { provisioningProfile: iosProfile }),
    multipleWindows: true,
    orientations: ["portrait", "landscape"],
    backgroundModes: ["audio"],
    launchScreen: {
      background: "#0B0C10",
    },
    infoPlist: {
      CFBundleDevelopmentRegion: "en",
      CFBundleLocalizations: appleLocalizations,
      UTExportedTypeDeclarations: exportedTypes,
      UTImportedTypeDeclarations: importedTypes,
      UIFileSharingEnabled: true,
      LSSupportsOpeningDocumentsInPlace: true,
      NSLocalNetworkUsageDescription:
        "BeePlayer connects to local media servers (SMB, WebDAV, Jellyfin, Emby, Plex) and discovers nearby devices to speed up iCloud sync.",
      NSBonjourServices: ["_smb._tcp", "_webdav._tcp", "_http._tcp", "_beeplayer-sync._udp"],
      NSAppTransportSecurity: {
        NSAllowsArbitraryLoads: true,
        NSAllowsLocalNetworking: true,
      },
    },
  },
  android: {
    minSdk: 26,
    abis: ["arm64"],
    tvBanner: "assets/brand/tv-banner.png",
    adaptiveIcon: { foreground: "assets/brand/logo.png", background: "#0B0C10" },
    // The Leanback module supplies the LAN policy for MyGo’s generated XML reference.
    cleartextLocalhost: true,
    receiveSharedText: true,
    disableNavigationBarContrast: true,
    splash: "#0B0C10",
    splashDark: "#0B0C10",
    permissions: [
      "INTERNET",
      "ACCESS_NETWORK_STATE",
      "FOREGROUND_SERVICE",
      "FOREGROUND_SERVICE_MEDIA_PLAYBACK",
      "FOREGROUND_SERVICE_DATA_SYNC",
      "POST_NOTIFICATIONS",
      "READ_MEDIA_VIDEO",
      "READ_MEDIA_AUDIO",
    ],
    ...(androidKeystore && {
      keystore: androidKeystore,
      ...(androidKeyAlias && { keyAlias: androidKeyAlias }),
    }),
  },
};
