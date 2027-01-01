import BeePlayerCore
import SwiftUI

/// Full-screen 10-foot BeePlayer Cinema Playback Stage for Apple TV:
/// - `MPVMetalVideoView` (`vo=gpu-next`, MoltenVK, VideoToolbox, EDR)
/// - `DisplayCriteriaManager` (HDR/DV/HLG + refresh rate + 1.5-2.5s HDMI handshake delay)
/// - Large-scale Cinema OSC with HDR-dimmed white peaks
/// - Progressive Seek (tap ±10s debounced 300ms, hold 2x->5x->15x->30x, paused touchpad/Jog Wheel scrub)
/// - Minimal bottom adjustment bar (subtitle/audio delay, scale, crop, brightness — 90% video visible)
/// - Long-press Select = temporary 2.0x speed
/// - Skip Intro / Outro pill + 30s Next Episode countdown pill
/// - Back-press double-confirm guard (1.5s)
/// - OLED burn-in dimmer & subtle drift on long pause
public struct CinemaPlayerView: View {
    @EnvironmentObject private var appState: CinemaAppState

    public let request: PlaybackLaunchRequest
    public let onExit: () -> Void

    @StateObject private var mpv = MPVPlayerController()
    @StateObject private var displayCriteria = DisplayCriteriaManager()
    @State private var didCleanUpPlayback = false

    // Overlay & Remote UX State
    @State private var isOSCVisible: Bool = true
    @State private var activeAdjustment: QuickAdjustmentKind? = nil
    @State private var liveAdjustments = LivePlaybackAdjustments()
    @State private var showQuickDrawer: Bool = false

    // Progressive Seek & Remote State
    @State private var seekEngine = ProgressiveSeekEngine()
    @State private var seekDebounceTask: Task<Void, Never>?
    @State private var holdSeekTimer: Timer?
    @State private var isTemporary2xActive: Bool = false
    @State private var preBoostSpeed: Double = 1.0

    // Segments, Next Episode, Back Guard, OLED Dimmer
    @State private var dismissedSegmentIDs: Set<String> = []
    @State private var dismissedNextEpisode: Bool = false
    @State private var backGuard = BackConfirmGuard(windowSec: 1.5)
    @State private var showBackConfirmToast: Bool = false
    @State private var pausedDurationSec: TimeInterval = 0
    @State private var oscAutoHideTask: Task<Void, Never>?
    @State private var heartbeatTimer: Timer?

    private enum PlayerFocus: Hashable {
        case stage
        case playPause
        case skipBack
        case skipForward
        case speed
        case adjustments
        case tracks
        case skipSegment
        case nextEpisode
    }

    @FocusState private var focusedControl: PlayerFocus?

    public init(request: PlaybackLaunchRequest, onExit: @escaping () -> Void) {
        self.request = request
        self.onExit = onExit
    }

    private var isHDRContent: Bool {
        request.version.videoMetadata.dynamicRange.isHDR
    }

    private var activeSegment: MediaSegment? {
        let segments = request.episode?.segments ?? request.item.segments
        return PlaybackOverlayEvaluator.activeSegment(
            at: mpv.positionSec,
            segments: segments,
            dismissedIDs: dismissedSegmentIDs
        )
    }

    private var nextEpisodePrompt: NextEpisodePromptState? {
        PlaybackOverlayEvaluator.nextEpisodeCountdown(
            position: mpv.positionSec,
            duration: mpv.durationSec,
            nextEpisode: request.nextEpisode,
            thresholdSec: appState.settings.nextEpisodeCountdownSec,
            dismissed: dismissedNextEpisode
        )
    }

    private var oledBurnInState: OLEDBurnInState {
        OLEDBurnInState.evaluate(
            pausedForSeconds: pausedDurationSec,
            thresholdSec: appState.settings.oledDimmerIdleSec
        )
    }

    public var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()

            // Native Metal / MoltenVK libmpv Video Surface
            MPVMetalVideoView(
                controller: mpv,
                streamURL: request.version.streamURL,
                headers: request.version.headers,
                startPositionSec: request.startPositionSec,
                settings: appState.settings,
                dynamicRange: request.version.videoMetadata.dynamicRange,
                gestures: RemotePlaybackGestureCallbacks(
                    onSelectLongPressChanged: { isHeld in
                        handleTemporary2xHold(isHeld)
                    },
                    onArrowHoldChanged: { direction, isHeld in
                        handleProgressiveHoldSeek(direction: direction, isHeld: isHeld)
                    },
                    onJogPanDelta: { delta in
                        handlePausedJogScrub(deltaSeconds: delta)
                    },
                    onJogEnded: {
                        commitPendingSeek()
                    },
                    onPlayPausePressed: {
                        togglePlayback()
                        revealOSCTemporarily()
                    }
                )
            )
            .ignoresSafeArea()

            // OLED Burn-In Dimmer Overlay on Extended Pause
            if oledBurnInState.isDimmed {
                Color.black.opacity(oledBurnInState.dimOpacity)
                    .ignoresSafeArea()
                    .allowsHitTesting(false)
                    .transition(.opacity)
            }

            // HDMI Handshake Mode Switch Indicator
            if displayCriteria.isSwitchingDisplayMode {
                hdmiHandshakeOverlay
                    .transition(.opacity)
            }

            // Temporary 2x Long-Press Speed Indicator
            if isTemporary2xActive {
                topStatusPill(icon: "forward.fill", text: "2.0x Speed (Hold Select)")
                    .hdrDimmed(isHDRContent, factor: appState.settings.hdrOSDDimFactor)
            }

            // Progressive Seek Preview HUD
            if seekEngine.state.isPreviewing {
                progressiveSeekHUD
                    .hdrDimmed(isHDRContent, factor: appState.settings.hdrOSDDimFactor)
            }

            // Back-Press Double-Confirm Guard Toast
            if showBackConfirmToast {
                VStack {
                    topStatusPill(icon: "arrow.uturn.backward.circle.fill", text: "Press Back again to exit playback")
                    Spacer()
                }
                .padding(.top, CinemaTheme.overscanVertical + 12)
                .transition(.move(edge: .top).combined(with: .opacity))
            }

            // Floating Skip Intro / Next Episode Pills
            VStack {
                Spacer()
                HStack {
                    Spacer()
                    VStack(alignment: .trailing, spacing: 14) {
                        if let segment = activeSegment {
                            skipSegmentPill(segment)
                        }
                        if let nextPrompt = nextEpisodePrompt {
                            nextEpisodePill(nextPrompt)
                        }
                    }
                }
                .padding(.trailing, CinemaTheme.overscanHorizontal)
                .padding(.bottom, isOSCVisible || activeAdjustment != nil ? 220 : 54)
            }
            .hdrDimmed(isHDRContent, factor: appState.settings.hdrOSDDimFactor)

            // Minimal Bottom Adjustment Bar (keeps 90% of video clear!)
            if let adjKind = activeAdjustment {
                VStack {
                    Spacer()
                    minimalAdjustmentBar(for: adjKind)
                }
                .padding(.horizontal, CinemaTheme.overscanHorizontal)
                .padding(.bottom, CinemaTheme.overscanVertical)
                .hdrDimmed(isHDRContent, factor: appState.settings.hdrOSDDimFactor)
                .transition(.move(edge: .bottom).combined(with: .opacity))
            } else if isOSCVisible {
                // Full 10-Foot Cinema OSC
                cinemaOSCOverlay
                    .offset(x: oledBurnInState.driftX, y: oledBurnInState.driftY)
                    .hdrDimmed(isHDRContent, factor: appState.settings.hdrOSDDimFactor)
                    .transition(.opacity)
            }

            // Audio / Subtitle / Chapter Quick Drawer
            if showQuickDrawer {
                quickTracksDrawer
                    .transition(.move(edge: .trailing).combined(with: .opacity))
            }
        }
        .focusable(true)
        .focused($focusedControl, equals: .stage)
        .onMoveCommand { direction in
            handleRemoteMove(direction)
        }
        .onPlayPauseCommand {
            togglePlayback()
            revealOSCTemporarily()
        }
        .onExitCommand {
            handleBackCommand()
        }
        .task {
            liveAdjustments.subtitleDelayMs = appState.settings.defaultSubtitleDelayMs
            liveAdjustments.audioDelayMs = appState.settings.defaultAudioDelayMs
            await displayCriteria.applyCriteriaAndAwaitHandshake(
                metadata: request.version.videoMetadata,
                settings: appState.settings
            )
            mpv.setSpeed(appState.settings.defaultPlaybackSpeed)
            mpv.play()
            appState.setActivePlaybackPlaying(item: request.item, episode: request.episode, playing: true,
                                              positionSec: request.startPositionSec, durationSec: playbackDuration)
            startHeartbeat()
            revealOSCTemporarily()
        }
        .onChange(of: mpv.positionSec) { _, position in
            guard !didCleanUpPlayback else { return }
            appState.updatePlaybackSnapshot(mediaKey: playbackMediaKey, positionSec: position, durationSec: playbackDuration)
        }
        .onDisappear {
            cleanupAndPersistProgress()
        }
    }

    // MARK: - 10-Foot Cinema OSC (Aligned with internal/ui/mainwin/osc.go)

    private var cinemaOSCOverlay: some View {
        VStack(spacing: 0) {
            // Top Cinema Info Bar
            HStack(alignment: .top) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(request.episode.map { "\(request.item.title) · \($0.episodeCode)" } ?? request.item.title)
                        .font(.system(size: 36, weight: .bold))
                        .foregroundStyle(.white)
                    Text(request.episode?.title ?? request.item.subtitle)
                        .font(.system(size: 22, weight: .medium))
                        .foregroundStyle(CinemaTheme.textSecondary)
                }

                Spacer()

                HStack(spacing: 12) {
                    oscBadge(request.version.videoMetadata.resolutionBadge)
                    if isHDRContent {
                        oscBadge(request.version.videoMetadata.dynamicRange.rawValue)
                    }
                    if !displayCriteria.activeModeDescription.isEmpty {
                        oscBadge(displayCriteria.activeModeDescription)
                    }
                    oscBadge(mpv.engineStatus)
                }
            }
            .padding(.horizontal, CinemaTheme.overscanHorizontal)
            .padding(.top, CinemaTheme.overscanVertical)
            .padding(.bottom, 40)
            .background(
                LinearGradient(
                    colors: [Color.black.opacity(0.76), Color.clear],
                    startPoint: .top,
                    endPoint: .bottom
                )
                .ignoresSafeArea(edges: .top)
            )

            Spacer()

            // Bottom Cinema Scrim & Transport Controls
            VStack(spacing: 18) {
                // Scrubber Timeline with Buffered Progress + Chapter Ticks
                timelineBar

                // Row 2: Transport + Time + Right Quick Actions
                HStack(spacing: 22) {
                    Button {
                        togglePlayback()
                        revealOSCTemporarily()
                    } label: {
                        Image(systemName: mpv.isPlaying ? "pause.fill" : "play.fill")
                            .font(.system(size: 28, weight: .bold))
                            .frame(width: 58, height: 58)
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: true))
                    .focused($focusedControl, equals: .playPause)

                    Button {
                        triggerTapSeek(.backward)
                    } label: {
                        Image(systemName: "gobackward.10")
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                    .focused($focusedControl, equals: .skipBack)

                    Button {
                        triggerTapSeek(.forward)
                    } label: {
                        Image(systemName: "goforward.10")
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                    .focused($focusedControl, equals: .skipForward)

                    Text("\(CinemaTimeFormatter.format(displayPosition)) / \(CinemaTimeFormatter.format(mpv.durationSec))")
                        .font(.system(size: 24, weight: .semibold, design: .monospaced))
                        .foregroundStyle(.white.opacity(0.92))
                        .padding(.leading, 8)

                    Spacer()

                    Button {
                        cyclePlaybackSpeed()
                    } label: {
                        Text(CinemaTimeFormatter.formatSpeed(mpv.playbackSpeed))
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                    .focused($focusedControl, equals: .speed)

                    Button {
                        withAnimation(CinemaTheme.focusSpring) {
                            activeAdjustment = .subtitleDelay
                            isOSCVisible = false
                        }
                    } label: {
                        Label("Fine Tune", systemImage: "slider.horizontal.3")
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                    .focused($focusedControl, equals: .adjustments)

                    Button {
                        withAnimation(CinemaTheme.focusSpring) {
                            showQuickDrawer.toggle()
                        }
                    } label: {
                        Label("Audio & Sub", systemImage: "captions.bubble")
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                    .focused($focusedControl, equals: .tracks)
                }
            }
            .padding(.horizontal, CinemaTheme.overscanHorizontal)
            .padding(.top, 56)
            .padding(.bottom, CinemaTheme.overscanVertical)
            .background(
                LinearGradient(
                    colors: [Color.clear, Color.black.opacity(0.45), Color.black.opacity(0.84)],
                    startPoint: .top,
                    endPoint: .bottom
                )
                .ignoresSafeArea(edges: .bottom)
            )
        }
    }

    private var displayPosition: Double {
        seekEngine.state.isPreviewing ? seekEngine.state.previewTargetSec : mpv.positionSec
    }

    private var timelineBar: some View {
        let dur = max(1, mpv.durationSec)
        let progress = min(1, max(0, displayPosition / dur))
        let buffered = min(1, max(progress, mpv.bufferedSec / dur))
        let chapters = request.episode?.chapters ?? request.item.chapters

        return GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule()
                    .fill(Color.white.opacity(0.22))
                    .frame(height: 10)

                Capsule()
                    .fill(Color.white.opacity(0.38))
                    .frame(width: geo.size.width * buffered, height: 10)

                Capsule()
                    .fill(CinemaTheme.accent)
                    .frame(width: geo.size.width * progress, height: 10)

                // Chapter tick markers
                ForEach(chapters) { ch in
                    let frac = min(1, max(0, ch.startSec / dur))
                    Rectangle()
                        .fill(Color.black.opacity(0.7))
                        .frame(width: 3, height: 10)
                        .offset(x: geo.size.width * frac)
                }

                Circle()
                    .fill(Color.white)
                    .frame(width: 22, height: 22)
                    .shadow(color: CinemaTheme.accent.opacity(0.8), radius: 8)
                    .offset(x: max(0, geo.size.width * progress - 11))
            }
        }
        .frame(height: 24)
    }

    // MARK: - Minimal Bottom Adjustment Bar (90% Video Visible — Section 4.2.3)

    private func minimalAdjustmentBar(for kind: QuickAdjustmentKind) -> some View {
        HStack(spacing: 24) {
            HStack(spacing: 10) {
                Image(systemName: "slider.horizontal.3")
                    .foregroundStyle(CinemaTheme.accentBright)
                Text(kind.title)
                    .font(.system(size: 24, weight: .bold))
                    .foregroundStyle(.white)
            }

            Text(liveAdjustments.formattedValue(for: kind))
                .font(.system(size: 26, weight: .bold, design: .monospaced))
                .foregroundStyle(CinemaTheme.accentBright)
                .frame(minWidth: 130)

            Text("◀ -\(kind.stepLabel)  |  +\(kind.stepLabel) ▶")
                .font(.system(size: 20, weight: .medium))
                .foregroundStyle(CinemaTheme.textSecondary)

            Spacer()

            Text("▲▼ Switch Parameter · Back to Done")
                .font(.system(size: 18))
                .foregroundStyle(CinemaTheme.textMuted)
        }
        .padding(.horizontal, 30)
        .padding(.vertical, 18)
        .background(
            Capsule(style: .continuous)
                .fill(Color.black.opacity(0.76))
                .overlay(Capsule().strokeBorder(Color.white.opacity(0.22), lineWidth: 1.5))
        )
    }

    // MARK: - Skip Segment & Next Episode Pills

    private func skipSegmentPill(_ segment: MediaSegment) -> some View {
        HStack(spacing: 10) {
            Button {
                mpv.seek(to: segment.endSec)
                dismissedSegmentIDs.insert(segment.id)
            } label: {
                Label(segment.displayLabel, systemImage: "forward.end.fill")
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: true))
            .focused($focusedControl, equals: .skipSegment)

            Button {
                dismissedSegmentIDs.insert(segment.id)
            } label: {
                Image(systemName: "xmark")
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
        }
    }

    private func nextEpisodePill(_ prompt: NextEpisodePromptState) -> some View {
        HStack(spacing: 14) {
            Button {
                let nextEp = prompt.nextEpisode
                cleanupAndPersistProgress(event: .episodeChange)
                appState.launchPlayback(
                    item: request.item,
                    version: nextEp.versions.first ?? request.version,
                    episode: nextEp,
                    resume: false
                )
            } label: {
                Label(
                    "Next: \(prompt.nextEpisode.episodeCode) · \(prompt.countdownSeconds)s",
                    systemImage: "play.circle.fill"
                )
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: true))
            .focused($focusedControl, equals: .nextEpisode)

            Button {
                dismissedNextEpisode = true
            } label: {
                Image(systemName: "xmark")
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
        }
    }

    // MARK: - Quick Tracks & Chapters Drawer

    private var quickTracksDrawer: some View {
        HStack {
            Spacer()
            ScrollView(.vertical, showsIndicators: false) {
                VStack(alignment: .leading, spacing: 26) {
                    HStack {
                        Text("Audio, Subtitles & Chapters")
                            .font(.system(size: 30, weight: .bold))
                            .foregroundStyle(.white)
                        Spacer()
                        Button {
                            showQuickDrawer = false
                        } label: {
                            Image(systemName: "xmark")
                        }
                        .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                    }

                    VStack(alignment: .leading, spacing: 12) {
                        Text("AUDIO TRACKS")
                            .font(.system(size: 16, weight: .bold))
                            .foregroundStyle(CinemaTheme.textMuted)
                        ForEach(request.item.audioTracks) { track in
                            Button {
                                mpv.selectAudioTrack(track.id)
                            } label: {
                                HStack {
                                    Text(track.title)
                                    Spacer()
                                    if mpv.activeAudioTrackID == track.id {
                                        Image(systemName: "checkmark.circle.fill")
                                    }
                                }
                            }
                            .buttonStyle(CinemaPillButtonStyle(isPrimary: mpv.activeAudioTrackID == track.id))
                        }
                    }

                    VStack(alignment: .leading, spacing: 12) {
                        Text("SUBTITLES")
                            .font(.system(size: 16, weight: .bold))
                            .foregroundStyle(CinemaTheme.textMuted)
                        Button {
                            mpv.selectSubtitleTrack(nil)
                        } label: {
                            Text("Off")
                        }
                        .buttonStyle(CinemaPillButtonStyle(isPrimary: mpv.activeSubtitleTrackID == 0))

                        ForEach(request.item.subtitleTracks) { track in
                            Button {
                                mpv.selectSubtitleTrack(track.id)
                            } label: {
                                HStack {
                                    Text(track.title)
                                    Spacer()
                                    if mpv.activeSubtitleTrackID == track.id {
                                        Image(systemName: "checkmark.circle.fill")
                                    }
                                }
                            }
                            .buttonStyle(CinemaPillButtonStyle(isPrimary: mpv.activeSubtitleTrackID == track.id))
                        }
                    }

                    let chapters = request.episode?.chapters ?? request.item.chapters
                    if !chapters.isEmpty {
                        VStack(alignment: .leading, spacing: 12) {
                            Text("CHAPTERS")
                                .font(.system(size: 16, weight: .bold))
                                .foregroundStyle(CinemaTheme.textMuted)
                            ForEach(chapters) { ch in
                                Button {
                                    mpv.seek(to: ch.startSec)
                                    showQuickDrawer = false
                                } label: {
                                    HStack {
                                        Text(ch.title)
                                        Spacer()
                                        Text(CinemaTimeFormatter.format(ch.startSec))
                                            .font(.system(size: 20, design: .monospaced))
                                    }
                                }
                                .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                            }
                        }
                    }
                }
                .padding(36)
            }
            .frame(width: 560)
            .background(
                Rectangle()
                    .fill(.ultraThinMaterial)
                    .overlay(CinemaTheme.canvas.opacity(0.84))
            )
            .ignoresSafeArea()
        }
    }

    // MARK: - HUDs

    private var progressiveSeekHUD: some View {
        let st = seekEngine.state
        let sign = st.accumulatedDeltaSec >= 0 ? "+" : "-"
        let absDelta = Int(abs(st.accumulatedDeltaSec).rounded())
        let subtitle: String = if st.isHoldSeeking {
            "\(Int(st.holdSpeedMultiplier))x Fast Seek"
        } else if st.isPausedJogScrubbing {
            "Jog Wheel Precision Scrub"
        } else {
            "\(sign)\(absDelta)s"
        }

        return VStack(spacing: 8) {
            Text(CinemaTimeFormatter.format(st.previewTargetSec))
                .font(.system(size: 48, weight: .bold, design: .monospaced))
                .foregroundStyle(.white)
            Text(subtitle)
                .font(.system(size: 22, weight: .semibold))
                .foregroundStyle(CinemaTheme.accentBright)
        }
        .padding(.horizontal, 40)
        .padding(.vertical, 24)
        .background(
            RoundedRectangle(cornerRadius: 24, style: .continuous)
                .fill(Color.black.opacity(0.78))
                .overlay(RoundedRectangle(cornerRadius: 24).strokeBorder(CinemaTheme.accent.opacity(0.6), lineWidth: 2))
        )
    }

    private var hdmiHandshakeOverlay: some View {
        VStack(spacing: 14) {
            ProgressView()
                .scaleEffect(1.4)
            Text("Matching Display Mode")
                .font(.system(size: 28, weight: .bold))
                .foregroundStyle(.white)
            Text("\(displayCriteria.activeModeDescription) · Waiting for HDMI handshake…")
                .font(.system(size: 20))
                .foregroundStyle(CinemaTheme.textSecondary)
        }
        .padding(36)
        .background(
            RoundedRectangle(cornerRadius: 24, style: .continuous)
                .fill(Color.black.opacity(0.82))
        )
    }

    private func topStatusPill(icon: String, text: String) -> some View {
        Label(text, systemImage: icon)
            .font(.system(size: 22, weight: .bold))
            .foregroundStyle(.white)
            .padding(.horizontal, 26)
            .padding(.vertical, 14)
            .background(
                Capsule(style: .continuous)
                    .fill(Color.black.opacity(0.82))
                    .overlay(Capsule().strokeBorder(CinemaTheme.accent, lineWidth: 2))
            )
    }

    private func oscBadge(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 16, weight: .bold))
            .foregroundStyle(.white.opacity(0.92))
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(Capsule().fill(Color.white.opacity(0.14)))
    }

    // MARK: - Remote UX Logic

    private func handleRemoteMove(_ direction: MoveCommandDirection) {
        pausedDurationSec = 0

        if let kind = activeAdjustment {
            switch direction {
            case .left:
                liveAdjustments.step(kind, direction: -1)
                mpv.applyLiveAdjustments(liveAdjustments)
            case .right:
                liveAdjustments.step(kind, direction: 1)
                mpv.applyLiveAdjustments(liveAdjustments)
            case .up:
                cycleAdjustmentKind(delta: -1)
            case .down:
                cycleAdjustmentKind(delta: 1)
            @unknown default:
                break
            }
            return
        }

        guard !showQuickDrawer else { return }

        switch direction {
        case .left:
            if !isOSCVisible || focusedControl == .stage {
                triggerTapSeek(.backward)
            }
        case .right:
            if !isOSCVisible || focusedControl == .stage {
                triggerTapSeek(.forward)
            }
        case .up, .down:
            revealOSCTemporarily()
        @unknown default:
            break
        }
    }

    private func triggerTapSeek(_ direction: SeekDirection) {
        _ = seekEngine.tap(direction, currentPosition: mpv.positionSec, duration: mpv.durationSec)
        revealOSCTemporarily()
        seekDebounceTask?.cancel()
        seekDebounceTask = Task {
            try? await Task.sleep(nanoseconds: UInt64(ProgressiveSeekEngine.debounceIntervalSec * 1_000_000_000))
            guard !Task.isCancelled else { return }
            commitPendingSeek()
        }
    }

    private func handleProgressiveHoldSeek(direction: SeekDirection, isHeld: Bool) {
        if isHeld {
            seekDebounceTask?.cancel()
            seekEngine.beginHold(direction, currentPosition: mpv.positionSec)
            holdSeekTimer?.invalidate()
            holdSeekTimer = Timer.scheduledTimer(withTimeInterval: 0.1, repeats: true) { _ in
                Task { @MainActor in
                    _ = seekEngine.advanceHold(dt: 0.1, currentPosition: mpv.positionSec, duration: mpv.durationSec)
                }
            }
        } else {
            holdSeekTimer?.invalidate()
            holdSeekTimer = nil
            commitPendingSeek()
        }
    }

    private func handlePausedJogScrub(deltaSeconds: Double) {
        guard !mpv.isPlaying else { return }
        pausedDurationSec = 0
        _ = seekEngine.jogScrub(deltaSeconds: deltaSeconds, currentPosition: mpv.positionSec, duration: mpv.durationSec)
    }

    private func commitPendingSeek() {
        if let target = seekEngine.commit() {
            mpv.seek(to: target)
        }
    }

    private func handleTemporary2xHold(_ isHeld: Bool) {
        if isHeld {
            preBoostSpeed = mpv.playbackSpeed
            isTemporary2xActive = true
            mpv.setSpeed(2.0)
        } else if isTemporary2xActive {
            isTemporary2xActive = false
            mpv.setSpeed(preBoostSpeed)
        }
    }

    private func cyclePlaybackSpeed() {
        let presets: [Double] = [0.75, 1.0, 1.25, 1.5, 2.0]
        let idx = presets.firstIndex(where: { abs($0 - mpv.playbackSpeed) < 0.05 }) ?? 1
        mpv.setSpeed(presets[(idx + 1) % presets.count])
        revealOSCTemporarily()
    }

    private func cycleAdjustmentKind(delta: Int) {
        let all = QuickAdjustmentKind.allCases
        guard let current = activeAdjustment, let idx = all.firstIndex(of: current) else { return }
        activeAdjustment = all[(idx + delta + all.count) % all.count]
    }

    private func handleBackCommand() {
        if showQuickDrawer {
            withAnimation { showQuickDrawer = false }
            return
        }
        if activeAdjustment != nil {
            withAnimation {
                activeAdjustment = nil
                isOSCVisible = true
            }
            return
        }
        if !appState.settings.doublePressBackToExit {
            onExit()
            return
        }
        switch backGuard.registerBackPress() {
        case .showConfirmPrompt:
            withAnimation { showBackConfirmToast = true }
            Task {
                try? await Task.sleep(nanoseconds: 1_600_000_000)
                withAnimation { showBackConfirmToast = false }
            }
        case .exitConfirmed:
            onExit()
        }
    }

    private func revealOSCTemporarily() {
        withAnimation(.easeOut(duration: 0.18)) {
            isOSCVisible = true
        }
        oscAutoHideTask?.cancel()
        oscAutoHideTask = Task {
            try? await Task.sleep(nanoseconds: 4_500_000_000)
            guard !Task.isCancelled else { return }
            if mpv.isPlaying && !showQuickDrawer && activeAdjustment == nil {
                withAnimation(.easeIn(duration: 0.25)) {
                    isOSCVisible = false
                }
            }
        }
    }

    private func startHeartbeat() {
        heartbeatTimer?.invalidate()
        heartbeatTimer = Timer.scheduledTimer(withTimeInterval: 1.0, repeats: true) { _ in
            Task { @MainActor in
                if mpv.isPlaying {
                    pausedDurationSec = 0
                    if appState.settings.autoSkipIntro, let seg = activeSegment, seg.kind == .intro {
                        mpv.seek(to: seg.endSec)
                        dismissedSegmentIDs.insert(seg.id)
                    }
                } else {
                    pausedDurationSec += 1.0
                }
            }
        }
    }

    private var playbackMediaKey: String { request.episode?.mediaKey ?? request.item.mediaKey }

    private var playbackDuration: Double {
        max(mpv.durationSec, request.episode?.durationSec ?? request.item.durationSec)
    }

    private func togglePlayback() {
        let wasPlaying = mpv.isPlaying
        mpv.togglePlayPause()
        if wasPlaying {
            appState.recordPlaybackProgress(mediaKey: playbackMediaKey, positionSec: mpv.positionSec,
                                            durationSec: playbackDuration, event: .pause)
        } else {
            appState.setActivePlaybackPlaying(item: request.item, episode: request.episode, playing: true,
                                              positionSec: mpv.positionSec, durationSec: playbackDuration)
        }
    }

    private func cleanupAndPersistProgress(event: SyncV2Engine.Event = .stop) {
        guard !didCleanUpPlayback else { return }
        didCleanUpPlayback = true
        heartbeatTimer?.invalidate()
        holdSeekTimer?.invalidate()
        seekDebounceTask?.cancel()
        oscAutoHideTask?.cancel()

        appState.recordPlaybackProgress(mediaKey: playbackMediaKey, positionSec: mpv.positionSec,
                                        durationSec: playbackDuration, event: event)
        mpv.shutdown()
        displayCriteria.resetToUIStandardMode()
    }
}
