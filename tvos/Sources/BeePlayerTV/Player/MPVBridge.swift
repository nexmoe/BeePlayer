import AVFoundation
import BeePlayerCore
import Combine
import Darwin
import Foundation
import QuartzCore

/// Dynamic C-ABI bridge to BeePlayer's tvOS `libmpv.framework` (`@rpath/libmpv.framework/libmpv`).
/// Configured for Apple TV hardware decoding (`hwdec=videotoolbox`) and MoltenVK (`vo=gpu-next`,
/// `gpu-api=vulkan`, `gpu-context=moltenvk`) directly onto a `CAMetalLayer`.
@MainActor
public final class MPVPlayerController: ObservableObject {
    @Published public var isPlaying: Bool = false
    @Published public var isBuffering: Bool = false
    @Published public var positionSec: Double = 0
    @Published public var durationSec: Double = 0
    @Published public var bufferedSec: Double = 0
    @Published public var playbackSpeed: Double = 1.0
    @Published public var activeSubtitleTrackID: Int = 1
    @Published public var activeAudioTrackID: Int = 1
    @Published public var engineStatus: String = "Initializing…"
    @Published public var usingNativeLibmpv: Bool = false

    private var mpvHandle: OpaquePointer?
    private var api: LibmpvAPI?
    private var metalLayer: CAMetalLayer?
    private var currentURL: URL?
    private var currentHeaders: [String: String] = [:]
    private var isVideoOutputSuspendedForBackground: Bool = false
    private var pollTimer: Timer?
    private var fallbackPlayer: AVPlayer?
    private var fallbackTimeObserver: Any?

    public init() {}

    deinit {
        pollTimer?.invalidate()
        if let handle = mpvHandle, let destroy = api?.terminateDestroy {
            destroy(handle)
        }
    }

    public func attach(
        metalLayer: CAMetalLayer,
        url: URL,
        headers: [String: String],
        startPosition: Double,
        settings: CinemaSettings,
        dynamicRange: DynamicRangeFormat
    ) {
        self.metalLayer = metalLayer
        self.currentURL = url
        self.currentHeaders = headers
        self.positionSec = startPosition
        self.isVideoOutputSuspendedForBackground = false

        configureAudioSession(passthrough: settings.audioPassthroughHDMI)
        configureMetalLayer(metalLayer, settings: settings, dynamicRange: dynamicRange)

        if let loadedAPI = LibmpvAPI.load() {
            self.api = loadedAPI
            self.usingNativeLibmpv = true
            startNativeLibmpv(
                api: loadedAPI,
                metalLayer: metalLayer,
                url: url,
                headers: headers,
                startPosition: startPosition,
                settings: settings
            )
        } else {
            self.usingNativeLibmpv = false
            self.engineStatus = "AVPlayer preview (run scripts/build_tvos_libmpv.sh to embed libmpv.xcframework)"
            startAVPlayerFallback(url: url, headers: headers, startPosition: startPosition)
        }
    }

    public func play() {
        if usingNativeLibmpv {
            setProperty("pause", value: "no")
        } else {
            fallbackPlayer?.play()
            fallbackPlayer?.rate = Float(playbackSpeed)
        }
        isPlaying = true
    }

    public func pause() {
        if usingNativeLibmpv {
            setProperty("pause", value: "yes")
        } else {
            fallbackPlayer?.pause()
        }
        isPlaying = false
    }

    public func togglePlayPause() {
        if isPlaying {
            pause()
        } else {
            play()
        }
    }

    public func seek(to seconds: Double) {
        let clamped = durationSec > 0 ? min(durationSec, max(0, seconds)) : max(0, seconds)
        positionSec = clamped
        if usingNativeLibmpv {
            sendCommand(["seek", String(format: "%.3f", clamped), "absolute+exact"])
        } else {
            let cm = CMTime(seconds: clamped, preferredTimescale: 600)
            fallbackPlayer?.seek(to: cm, toleranceBefore: .zero, toleranceAfter: .zero)
        }
    }

    public func setSpeed(_ speed: Double) {
        let clamped = min(4.0, max(0.25, speed))
        playbackSpeed = clamped
        if usingNativeLibmpv {
            setProperty("speed", value: String(format: "%.2f", clamped))
        } else if isPlaying {
            fallbackPlayer?.rate = Float(clamped)
        }
    }

    public func applyLiveAdjustments(_ adj: LivePlaybackAdjustments) {
        guard usingNativeLibmpv else { return }
        setProperty("sub-delay", value: String(format: "%.3f", Double(adj.subtitleDelayMs) / 1000.0))
        setProperty("audio-delay", value: String(format: "%.3f", Double(adj.audioDelayMs) / 1000.0))
        let zoom = log2(max(0.5, Double(adj.videoScalePercent) / 100.0))
        setProperty("video-zoom", value: String(format: "%.4f", zoom))
        setProperty("brightness", value: "\(adj.brightnessDelta)")
        switch adj.cropPreset {
        case .none:
            setProperty("video-aspect-override", value: "-1")
            setProperty("panscan", value: "0")
        case .fill16x9:
            setProperty("video-aspect-override", value: "16:9")
            setProperty("panscan", value: "1.0")
        case .scope235:
            setProperty("video-aspect-override", value: "2.35:1")
            setProperty("panscan", value: "0")
        case .ratio4x3:
            setProperty("video-aspect-override", value: "4:3")
            setProperty("panscan", value: "0")
        }
    }

    public func selectAudioTrack(_ trackID: Int) {
        activeAudioTrackID = trackID
        if usingNativeLibmpv {
            setProperty("aid", value: "\(trackID)")
        }
    }

    public func selectSubtitleTrack(_ trackID: Int?) {
        activeSubtitleTrackID = trackID ?? 0
        if usingNativeLibmpv {
            setProperty("sid", value: trackID.map(String.init) ?? "no")
        }
    }

    /// Synchronously tears down Metal / MoltenVK video output (`vo=null`, `vid=no`)
    /// before tvOS backgrounds the app so GPU submissions never trigger background termination.
    public func teardownVideoOutputForBackground() {
        guard !isVideoOutputSuspendedForBackground else { return }
        isVideoOutputSuspendedForBackground = true
        if usingNativeLibmpv {
            setProperty("pause", value: "yes")
            setProperty("vid", value: "no")
            setProperty("vo", value: "null")
        } else {
            fallbackPlayer?.pause()
        }
        isPlaying = false
    }

    /// Restores MoltenVK video output cleanly when returning to the foreground.
    public func reattachVideoOutput() {
        guard isVideoOutputSuspendedForBackground else { return }
        isVideoOutputSuspendedForBackground = false
        if usingNativeLibmpv {
            setProperty("vo", value: "gpu-next")
            setProperty("vid", value: "auto")
        }
    }

    public func shutdown() {
        pollTimer?.invalidate()
        pollTimer = nil
        if let obs = fallbackTimeObserver {
            fallbackPlayer?.removeTimeObserver(obs)
            fallbackTimeObserver = nil
        }
        fallbackPlayer?.pause()
        fallbackPlayer = nil

        if let handle = mpvHandle, let api {
            setProperty("vid", value: "no")
            setProperty("vo", value: "null")
            api.terminateDestroy(handle)
            mpvHandle = nil
        }
        isPlaying = false
    }

    // MARK: - Private libmpv Setup

    private func startNativeLibmpv(
        api: LibmpvAPI,
        metalLayer: CAMetalLayer,
        url: URL,
        headers: [String: String],
        startPosition: Double,
        settings: CinemaSettings
    ) {
        guard let handle = api.create() else {
            engineStatus = "Failed to allocate libmpv handle"
            return
        }
        self.mpvHandle = handle

        // Core BeePlayer tvOS MoltenVK + VideoToolbox pipeline
        setOption("vo", value: "gpu-next")
        setOption("gpu-api", value: "vulkan")
        setOption("gpu-context", value: "moltenvk")
        setOption("hwdec", value: settings.hardwareDecoding ? "videotoolbox" : "no")
        setOption("hwdec-codecs", value: "all")
        setOption("target-colorspace-hint", value: settings.enableEDR ? "yes" : "no")
        setOption("sub-font-provider", value: "coretext")
        setOption("sub-font-size", value: "\(Int(settings.subtitleFontSize))")
        setOption("sub-hdr-peak", value: "\(settings.subtitleHDRPeakNits)")
        setOption("sub-delay", value: String(format: "%.3f", Double(settings.defaultSubtitleDelayMs) / 1000.0))
        setOption("audio-delay", value: String(format: "%.3f", Double(settings.defaultAudioDelayMs) / 1000.0))
        setOption("alang", value: settings.preferredAudioLanguage)
        setOption("slang", value: settings.preferredSubtitleLanguage)
        setOption("keep-open", value: "yes")
        setOption("pause", value: "yes") // Starts paused until HDMI handshake delay completes

        if settings.audioPassthroughHDMI {
            setOption("audio-spdif", value: "ac3,eac3,dts,dts-hd,truehd")
        }

        if !headers.isEmpty {
            let headerFields = headers.map { "\($0.key): \($0.value)" }.joined(separator: ",")
            setOption("http-header-fields", value: headerFields)
        }

        if startPosition > 2 {
            setOption("start", value: String(format: "%.2f", startPosition))
        }

        // Bind CAMetalLayer raw pointer to libmpv `wid`
        var wid = Int64(bitPattern: UInt64(UInt(bitPattern: Unmanaged.passUnretained(metalLayer).toOpaque())))
        _ = api.setOption(handle, "wid", LibmpvAPI.formatInt64, &wid)

        let initErr = api.initialize(handle)
        guard initErr >= 0 else {
            engineStatus = "libmpv initialize failed (code \(initErr))"
            return
        }

        engineStatus = "libmpv · MoltenVK · VideoToolbox"
        sendCommand(["loadfile", url.absoluteString, "replace"])
        startPollingLibmpv()
    }

    private func startPollingLibmpv() {
        pollTimer?.invalidate()
        pollTimer = Timer.scheduledTimer(withTimeInterval: 0.25, repeats: true) { [weak self] _ in
            Task { @MainActor in
                self?.pollLibmpvProperties()
            }
        }
    }

    private func pollLibmpvProperties() {
        guard mpvHandle != nil, usingNativeLibmpv else { return }
        if let posStr = getProperty("time-pos"), let pos = Double(posStr) {
            positionSec = pos
        }
        if let durStr = getProperty("duration"), let dur = Double(durStr), dur > 0 {
            durationSec = dur
        }
        if let bufStr = getProperty("demuxer-cache-time"), let buf = Double(bufStr) {
            bufferedSec = buf
        }
        if let pauseStr = getProperty("pause") {
            isPlaying = (pauseStr == "no")
        }
        if let cacheIdle = getProperty("paused-for-cache") {
            isBuffering = (cacheIdle == "yes")
        }
    }

    private func setOption(_ name: String, value: String) {
        guard let handle = mpvHandle, let api else { return }
        _ = name.withCString { nPtr in
            value.withCString { vPtr in
                api.setOptionString(handle, nPtr, vPtr)
            }
        }
    }

    private func setProperty(_ name: String, value: String) {
        guard let handle = mpvHandle, let api else { return }
        _ = name.withCString { nPtr in
            value.withCString { vPtr in
                api.setPropertyString(handle, nPtr, vPtr)
            }
        }
    }

    private func getProperty(_ name: String) -> String? {
        guard let handle = mpvHandle, let api else { return nil }
        guard let cStr = name.withCString({ api.getPropertyString(handle, $0) }) else {
            return nil
        }
        defer { api.free(cStr) }
        return String(cString: cStr)
    }

    private func sendCommand(_ args: [String]) {
        guard let handle = mpvHandle, let api else { return }
        let cStrings = args.map { strdup($0) }
        defer { cStrings.forEach { if let p = $0 { Darwin.free(p) } } }
        var pointers: [UnsafePointer<CChar>?] = cStrings.map { UnsafePointer($0) }
        pointers.append(nil)
        _ = pointers.withUnsafeMutableBufferPointer { buf in
            api.command(handle, buf.baseAddress)
        }
    }

    // MARK: - Metal Layer & Audio Session Configuration

    private func configureMetalLayer(_ layer: CAMetalLayer, settings: CinemaSettings, dynamicRange: DynamicRangeFormat) {
        layer.framebufferOnly = true
        layer.isOpaque = true
        if settings.enableEDR && dynamicRange.isHDR {
            layer.pixelFormat = .rgba16Float
            switch dynamicRange {
            case .hdr10, .dolbyVision:
                layer.colorspace = CGColorSpace(name: CGColorSpace.itur_2100_PQ)
            case .hlg:
                layer.colorspace = CGColorSpace(name: CGColorSpace.itur_2100_HLG)
            case .sdr:
                layer.colorspace = CGColorSpace(name: CGColorSpace.displayP3)
            }
        } else {
            layer.pixelFormat = .bgra8Unorm
            layer.colorspace = CGColorSpace(name: CGColorSpace.displayP3)
        }
    }

    private func configureAudioSession(passthrough: Bool) {
        let session = AVAudioSession.sharedInstance()
        do {
            try session.setCategory(.playback, mode: .moviePlayback, options: [])
            if passthrough {
                try? session.setSupportsMultichannelContent(true)
            }
            try session.setActive(true)
        } catch {
            // Keep playback running even if simulator rejects multichannel hints
        }
    }

    // MARK: - Simulator / Unbundled AVPlayer Preview Fallback

    private func startAVPlayerFallback(url: URL, headers: [String: String], startPosition: Double) {
        let options: [String: Any] = headers.isEmpty ? [:] : ["AVURLAssetHTTPHeaderFieldsKey": headers]
        let asset = AVURLAsset(url: url, options: options)
        let playerItem = AVPlayerItem(asset: asset)
        let player = AVPlayer(playerItem: playerItem)
        self.fallbackPlayer = player

        if let layer = metalLayer {
            let avLayer = AVPlayerLayer(player: player)
            avLayer.videoGravity = .resizeAspect
            avLayer.frame = layer.bounds
            layer.sublayers?.forEach { $0.removeFromSuperlayer() }
            layer.addSublayer(avLayer)
        }

        if startPosition > 2 {
            player.seek(to: CMTime(seconds: startPosition, preferredTimescale: 600))
        }

        let interval = CMTime(seconds: 0.25, preferredTimescale: 600)
        fallbackTimeObserver = player.addPeriodicTimeObserver(forInterval: interval, queue: .main) { [weak self] time in
            Task { @MainActor in
                guard let self else { return }
                let sec = time.seconds
                if sec.isFinite {
                    self.positionSec = sec
                }
                if let dur = player.currentItem?.duration.seconds, dur.isFinite, dur > 0 {
                    self.durationSec = dur
                }
                self.isPlaying = (player.timeControlStatus == .playing)
                self.isBuffering = (player.timeControlStatus == .waitingToPlayAtSpecifiedRate)
            }
        }
    }
}

// MARK: - Dynamic Symbol Table for `@rpath/libmpv.framework/libmpv`

private struct LibmpvAPI {
    static let formatInt64: Int32 = 4

    typealias CreateFn = @convention(c) () -> OpaquePointer?
    typealias InitializeFn = @convention(c) (OpaquePointer?) -> Int32
    typealias SetOptionStringFn = @convention(c) (OpaquePointer?, UnsafePointer<CChar>?, UnsafePointer<CChar>?) -> Int32
    typealias SetOptionFn = @convention(c) (OpaquePointer?, UnsafePointer<CChar>?, Int32, UnsafeMutableRawPointer?) -> Int32
    typealias SetPropertyStringFn = @convention(c) (OpaquePointer?, UnsafePointer<CChar>?, UnsafePointer<CChar>?) -> Int32
    typealias GetPropertyStringFn = @convention(c) (OpaquePointer?, UnsafePointer<CChar>?) -> UnsafeMutablePointer<CChar>?
    typealias CommandFn = @convention(c) (OpaquePointer?, UnsafeMutablePointer<UnsafePointer<CChar>?>?) -> Int32
    typealias FreeFn = @convention(c) (UnsafeMutableRawPointer?) -> Void
    typealias TerminateDestroyFn = @convention(c) (OpaquePointer?) -> Void

    let create: CreateFn
    let initialize: InitializeFn
    let setOptionString: SetOptionStringFn
    let setOption: SetOptionFn
    let setPropertyString: SetPropertyStringFn
    let getPropertyString: GetPropertyStringFn
    let command: CommandFn
    let free: FreeFn
    let terminateDestroy: TerminateDestroyFn

    static func load() -> LibmpvAPI? {
        let candidates = [
            "@rpath/libmpv.framework/libmpv",
            Bundle.main.privateFrameworksPath.map { "\($0)/libmpv.framework/libmpv" },
        ].compactMap { $0 }

        var handle: UnsafeMutableRawPointer?
        for path in candidates {
            if let opened = dlopen(path, RTLD_NOW | RTLD_LOCAL) {
                handle = opened
                break
            }
        }
        guard let lib = handle else { return nil }

        func sym<T>(_ name: String, as type: T.Type) -> T? {
            guard let ptr = dlsym(lib, name) else { return nil }
            return unsafeBitCast(ptr, to: type)
        }

        guard let create = sym("mpv_create", as: CreateFn.self),
              let initialize = sym("mpv_initialize", as: InitializeFn.self),
              let setOptionString = sym("mpv_set_option_string", as: SetOptionStringFn.self),
              let setOption = sym("mpv_set_option", as: SetOptionFn.self),
              let setPropertyString = sym("mpv_set_property_string", as: SetPropertyStringFn.self),
              let getPropertyString = sym("mpv_get_property_string", as: GetPropertyStringFn.self),
              let command = sym("mpv_command", as: CommandFn.self),
              let free = sym("mpv_free", as: FreeFn.self),
              let terminateDestroy = sym("mpv_terminate_destroy", as: TerminateDestroyFn.self)
        else {
            return nil
        }

        return LibmpvAPI(
            create: create,
            initialize: initialize,
            setOptionString: setOptionString,
            setOption: setOption,
            setPropertyString: setPropertyString,
            getPropertyString: getPropertyString,
            command: command,
            free: free,
            terminateDestroy: terminateDestroy
        )
    }
}
