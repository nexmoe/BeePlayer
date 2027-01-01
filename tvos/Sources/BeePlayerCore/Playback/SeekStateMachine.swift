import Foundation

// MARK: - Progressive Seek Engine (Design Section 4.2.2)

public enum SeekDirection: Int, Sendable {
    case backward = -1
    case forward = 1
}

public struct ProgressiveSeekState: Equatable, Sendable {
    public var isPreviewing: Bool = false
    public var previewTargetSec: Double = 0
    public var accumulatedDeltaSec: Double = 0
    public var holdSpeedMultiplier: Double = 1.0
    public var isHoldSeeking: Bool = false
    public var isPausedJogScrubbing: Bool = false

    public init() {}
}

/// Implements BeePlayer TV's debounced ±10s tap seek, 2x→5x→15x→30x progressive hold seek,
/// and Siri Remote paused touchpad / circular Jog Wheel scrubbing.
public struct ProgressiveSeekEngine: Sendable {
    public static let tapStepSec: Double = 10.0
    public static let debounceIntervalSec: TimeInterval = 0.30
    public static let holdSpeedTiers: [Double] = [2, 5, 15, 30]

    public private(set) var state = ProgressiveSeekState()
    private var holdElapsedSec: TimeInterval = 0
    private var holdDirection: SeekDirection = .forward

    public init() {}

    public mutating func tap(_ direction: SeekDirection, currentPosition: Double, duration: Double) -> Double {
        let base = state.isPreviewing ? state.previewTargetSec : currentPosition
        let delta = Double(direction.rawValue) * Self.tapStepSec
        let clamped = clamp(base + delta, duration: duration)
        state.isPreviewing = true
        state.isHoldSeeking = false
        state.isPausedJogScrubbing = false
        state.holdSpeedMultiplier = 1.0
        state.previewTargetSec = clamped
        state.accumulatedDeltaSec = clamped - currentPosition
        return clamped
    }

    public mutating func beginHold(_ direction: SeekDirection, currentPosition: Double) {
        holdDirection = direction
        holdElapsedSec = 0
        state.isPreviewing = true
        state.isHoldSeeking = true
        state.isPausedJogScrubbing = false
        state.previewTargetSec = currentPosition
        state.accumulatedDeltaSec = 0
        state.holdSpeedMultiplier = Self.holdSpeedTiers[0]
    }

    public mutating func advanceHold(dt: TimeInterval, currentPosition: Double, duration: Double) -> Double {
        guard state.isHoldSeeking else { return state.previewTargetSec }
        holdElapsedSec += max(0, dt)
        let tierIndex: Int = switch holdElapsedSec {
        case ..<1.2: 0
        case 1.2..<2.6: 1
        case 2.6..<4.2: 2
        default: 3
        }
        let speed = Self.holdSpeedTiers[tierIndex]
        state.holdSpeedMultiplier = speed
        let nextPos = clamp(state.previewTargetSec + Double(holdDirection.rawValue) * speed * dt, duration: duration)
        state.previewTargetSec = nextPos
        state.accumulatedDeltaSec = nextPos - currentPosition
        return nextPos
    }

    /// Supports Siri Remote touchpad fine scrubbing and Jog Wheel circular angular deltas while paused.
    public mutating func jogScrub(deltaSeconds: Double, currentPosition: Double, duration: Double) -> Double {
        let base = state.isPreviewing ? state.previewTargetSec : currentPosition
        let clamped = clamp(base + deltaSeconds, duration: duration)
        state.isPreviewing = true
        state.isHoldSeeking = false
        state.isPausedJogScrubbing = true
        state.holdSpeedMultiplier = 1.0
        state.previewTargetSec = clamped
        state.accumulatedDeltaSec = clamped - currentPosition
        return clamped
    }

    public mutating func commit() -> Double? {
        guard state.isPreviewing else { return nil }
        let target = state.previewTargetSec
        reset()
        return target
    }

    public mutating func reset() {
        state = ProgressiveSeekState()
        holdElapsedSec = 0
    }

    private func clamp(_ value: Double, duration: Double) -> Double {
        guard duration > 0 else { return max(0, value) }
        return min(duration, max(0, value))
    }
}

// MARK: - Back-Press Double-Confirm Guard (Design Section 4.2.4)

public struct BackConfirmGuard: Sendable {
    public let windowSec: TimeInterval
    private var lastPressTimestamp: Date?

    public init(windowSec: TimeInterval = 1.5) {
        self.windowSec = windowSec
    }

    public enum Action: Equatable, Sendable {
        case showConfirmPrompt
        case exitConfirmed
    }

    public mutating func registerBackPress(at now: Date = Date()) -> Action {
        if let last = lastPressTimestamp, now.timeIntervalSince(last) <= windowSec {
            lastPressTimestamp = nil
            return .exitConfirmed
        }
        lastPressTimestamp = now
        return .showConfirmPrompt
    }

    public mutating func reset() {
        lastPressTimestamp = nil
    }
}

// MARK: - Minimal Bottom Adjustment Bar Items (Design Section 4.2.3)

public enum QuickAdjustmentKind: String, CaseIterable, Identifiable, Sendable {
    case subtitleDelay
    case audioDelay
    case videoScale
    case crop
    case brightness

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .subtitleDelay: return "Subtitle Delay"
        case .audioDelay: return "Audio Delay"
        case .videoScale: return "Video Scale"
        case .crop: return "Crop"
        case .brightness: return "Brightness"
        }
    }

    public var stepLabel: String {
        switch self {
        case .subtitleDelay, .audioDelay: return "50ms"
        case .videoScale: return "5%"
        case .crop: return "Mode"
        case .brightness: return "5%"
        }
    }
}

public enum VideoCropPreset: String, CaseIterable, Codable, Sendable {
    case none = "Original"
    case fill16x9 = "16:9 Fill"
    case scope235 = "2.35:1 Scope"
    case ratio4x3 = "4:3 Classic"
}

public struct LivePlaybackAdjustments: Equatable, Sendable {
    public var subtitleDelayMs: Int = 0
    public var audioDelayMs: Int = 0
    public var videoScalePercent: Int = 100
    public var cropPreset: VideoCropPreset = .none
    public var brightnessDelta: Int = 0 // -50...50

    public init() {}

    public mutating func step(_ kind: QuickAdjustmentKind, direction: Int) {
        switch kind {
        case .subtitleDelay:
            subtitleDelayMs = min(10_000, max(-10_000, subtitleDelayMs + direction * 50))
        case .audioDelay:
            audioDelayMs = min(5_000, max(-5_000, audioDelayMs + direction * 50))
        case .videoScale:
            videoScalePercent = min(150, max(50, videoScalePercent + direction * 5))
        case .crop:
            let all = VideoCropPreset.allCases
            let currentIdx = all.firstIndex(of: cropPreset) ?? 0
            let nextIdx = (currentIdx + direction + all.count) % all.count
            cropPreset = all[nextIdx]
        case .brightness:
            brightnessDelta = min(50, max(-50, brightnessDelta + direction * 5))
        }
    }

    public func formattedValue(for kind: QuickAdjustmentKind) -> String {
        switch kind {
        case .subtitleDelay: return subtitleDelayMs >= 0 ? "+\(subtitleDelayMs)ms" : "\(subtitleDelayMs)ms"
        case .audioDelay: return audioDelayMs >= 0 ? "+\(audioDelayMs)ms" : "\(audioDelayMs)ms"
        case .videoScale: return "\(videoScalePercent)%"
        case .crop: return cropPreset.rawValue
        case .brightness: return brightnessDelta >= 0 ? "+\(brightnessDelta)%" : "\(brightnessDelta)%"
        }
    }
}

// MARK: - 10-Second Auto-Rollback Guard for High-Risk HDR / Passthrough Settings

public struct PendingRiskySettingChange: Equatable, Sendable {
    public var title: String
    public var description: String
    public var remainingSeconds: Int
    public var previousSettings: CinemaSettings
    public var proposedSettings: CinemaSettings

    public init(
        title: String,
        description: String,
        remainingSeconds: Int = 10,
        previousSettings: CinemaSettings,
        proposedSettings: CinemaSettings
    ) {
        self.title = title
        self.description = description
        self.remainingSeconds = remainingSeconds
        self.previousSettings = previousSettings
        self.proposedSettings = proposedSettings
    }

    public mutating func tick() -> Bool {
        remainingSeconds -= 1
        return remainingSeconds <= 0
    }
}

// MARK: - Next Episode & Skip Segment Evaluation

public struct NextEpisodePromptState: Equatable, Sendable {
    public var nextEpisode: Episode
    public var countdownSeconds: Int
}

public enum PlaybackOverlayEvaluator {
    public static func activeSegment(at position: Double, segments: [MediaSegment], dismissedIDs: Set<String>) -> MediaSegment? {
        segments.first { !dismissedIDs.contains($0.id) && $0.contains(position: position) }
    }

    public static func nextEpisodeCountdown(
        position: Double,
        duration: Double,
        nextEpisode: Episode?,
        thresholdSec: Int,
        dismissed: Bool
    ) -> NextEpisodePromptState? {
        guard !dismissed, let nextEpisode, duration > 60 else { return nil }
        let remaining = duration - position
        guard remaining > 0, remaining <= Double(max(5, thresholdSec)) else { return nil }
        return NextEpisodePromptState(
            nextEpisode: nextEpisode,
            countdownSeconds: max(1, Int(remaining.rounded(.up)))
        )
    }
}

// MARK: - Focus Memory Registry (Zero Focus Loss)

public final class FocusMemoryStore: @unchecked Sendable {
    private let lock = NSLock()
    private var shelfFocus: [String: String] = [:]
    private var lastDestination: CinemaDestination = .home

    public init() {}

    public func remember(itemID: String, in shelfKey: String) {
        lock.lock()
        defer { lock.unlock() }
        shelfFocus[shelfKey] = itemID
    }

    public func recall(in shelfKey: String) -> String? {
        lock.lock()
        defer { lock.unlock() }
        return shelfFocus[shelfKey]
    }

    public func rememberDestination(_ dest: CinemaDestination) {
        lock.lock()
        defer { lock.unlock() }
        lastDestination = dest
    }

    public func recallDestination() -> CinemaDestination {
        lock.lock()
        defer { lock.unlock() }
        return lastDestination
    }
}

// MARK: - OLED Burn-In Dimmer Calculator

public struct OLEDBurnInState: Equatable, Sendable {
    public var isDimmed: Bool
    public var dimOpacity: Double
    public var driftX: Double
    public var driftY: Double

    public static func evaluate(pausedForSeconds: TimeInterval, thresholdSec: Int) -> OLEDBurnInState {
        let threshold = Double(max(15, thresholdSec))
        guard pausedForSeconds >= threshold else {
            return OLEDBurnInState(isDimmed: false, dimOpacity: 0, driftX: 0, driftY: 0)
        }
        let phase = (pausedForSeconds - threshold) * 0.15
        return OLEDBurnInState(
            isDimmed: true,
            dimOpacity: 0.58,
            driftX: sin(phase) * 18.0,
            driftY: cos(phase * 0.7) * 10.0
        )
    }
}

// MARK: - LAN QR Pairing Payload (Design Section 4.2.6)

public struct LANPairingSubmission: Codable, Hashable, Sendable {
    public var kind: MediaSourceKind
    public var name: String
    public var endpoint: String
    public var username: String?
    public var password: String?
    public var token: String?
    public var bucket: String?
    public var region: String?
    public var accessKeyID: String?
    public var secretAccessKey: String?

    public init(
        kind: MediaSourceKind,
        name: String,
        endpoint: String,
        username: String? = nil,
        password: String? = nil,
        token: String? = nil,
        bucket: String? = nil,
        region: String? = nil,
        accessKeyID: String? = nil,
        secretAccessKey: String? = nil
    ) {
        self.kind = kind
        self.name = name
        self.endpoint = endpoint
        self.username = username
        self.password = password
        self.token = token
        self.bucket = bucket
        self.region = region
        self.accessKeyID = accessKeyID
        self.secretAccessKey = secretAccessKey
    }
}
