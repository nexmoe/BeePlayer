import AVFoundation
import AVKit
import BeePlayerCore
import CoreMedia
import Foundation
import UIKit

/// Manages Apple TV's native `AVDisplayCriteria` dynamic range (SDR / HDR10 / HLG / Dolby Vision)
/// and refresh rate (23.976 / 24 / 25 / 29.97 / 30 / 50 / 59.94 / 60 Hz) matching,
/// including a configurable 1.5-2.5s HDMI handshake start delay to prevent clipped opening audio.
@MainActor
public final class DisplayCriteriaManager: ObservableObject {
    @Published public private(set) var isSwitchingDisplayMode: Bool = false
    @Published public private(set) var activeModeDescription: String = ""

    private var modeStartObserver: NSObjectProtocol?
    private var modeEndObserver: NSObjectProtocol?

    public init() {
        let center = NotificationCenter.default
        modeStartObserver = center.addObserver(
            forName: NSNotification.Name.AVDisplayManagerModeSwitchStart,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor in
                self?.isSwitchingDisplayMode = true
            }
        }
        modeEndObserver = center.addObserver(
            forName: NSNotification.Name.AVDisplayManagerModeSwitchEnd,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor in
                self?.isSwitchingDisplayMode = false
            }
        }
    }

    deinit {
        if let obs = modeStartObserver { NotificationCenter.default.removeObserver(obs) }
        if let obs = modeEndObserver { NotificationCenter.default.removeObserver(obs) }
    }

    /// Requests display criteria on the active Apple TV window and awaits the configured
    /// HDMI handshake delay before returning so playback starts cleanly after TV mode lock.
    public func applyCriteriaAndAwaitHandshake(
        metadata: VideoStreamMetadata,
        settings: CinemaSettings
    ) async {
        guard settings.matchDynamicRange || settings.matchFrameRate else {
            activeModeDescription = "System Default Output"
            return
        }

        let targetRate = settings.matchFrameRate ? Float(Self.canonicalRefreshRate(metadata.frameRate)) : 60.0
        let targetRange: DynamicRangeFormat = if settings.matchDynamicRange {
            (metadata.dynamicRange == .dolbyVision && !settings.enableDolbyVision) ? .hdr10 : metadata.dynamicRange
        } else {
            .sdr
        }

        if let formatDesc = Self.makeFormatDescription(metadata: metadata, dynamicRange: targetRange),
           let displayManager = Self.activeWindowDisplayManager()
        {
            let criteria = AVDisplayCriteria(refreshRate: targetRate, formatDescription: formatDesc)
            displayManager.preferredDisplayCriteria = criteria
            activeModeDescription = "\(targetRange.rawValue) · \(String(format: "%.3g", targetRate)) Hz"
        } else {
            activeModeDescription = "\(targetRange.rawValue) · \(String(format: "%.3g", targetRate)) Hz"
        }

        let delaySec = max(0, min(3.5, settings.hdmiHandshakeDelaySec))
        if delaySec > 0.1 {
            isSwitchingDisplayMode = true
            let nanos = UInt64(delaySec * 1_000_000_000)
            try? await Task.sleep(nanoseconds: nanos)
            isSwitchingDisplayMode = false
        }
    }

    /// Resets `preferredDisplayCriteria` back to `nil` when returning to the Cinema browse UI.
    public func resetToUIStandardMode() {
        Self.activeWindowDisplayManager()?.preferredDisplayCriteria = nil
        isSwitchingDisplayMode = false
        activeModeDescription = ""
    }

    /// Maps stream frame rates to Apple TV's exact cinema refresh rates.
    public static func canonicalRefreshRate(_ raw: Double) -> Double {
        let supported: [Double] = [23.976, 24.0, 25.0, 29.97, 30.0, 50.0, 59.94, 60.0]
        guard raw.isFinite, raw > 10 else { return 24.0 }
        return supported.min(by: { abs($0 - raw) < abs($1 - raw) }) ?? 24.0
    }

    private static func activeWindowDisplayManager() -> AVDisplayManager? {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        let keyWindow = scenes.flatMap(\.windows).first(where: \.isKeyWindow) ?? scenes.flatMap(\.windows).first
        return keyWindow?.avDisplayManager
    }

    private static func makeFormatDescription(
        metadata: VideoStreamMetadata,
        dynamicRange: DynamicRangeFormat
    ) -> CMFormatDescription? {
        let codecType: CMVideoCodecType = switch dynamicRange {
        case .dolbyVision: kCMVideoCodecType_DolbyVisionHEVC
        case .hdr10, .hlg: kCMVideoCodecType_HEVC
        case .sdr: kCMVideoCodecType_H264
        }

        var extensions: [CFString: Any] = [:]
        switch dynamicRange {
        case .dolbyVision, .hdr10:
            extensions[kCMFormatDescriptionExtension_ColorPrimaries] = kCMFormatDescriptionColorPrimaries_ITU_R_2020
            extensions[kCMFormatDescriptionExtension_TransferFunction] = kCMFormatDescriptionTransferFunction_SMPTE_ST_2084_PQ
            extensions[kCMFormatDescriptionExtension_YCbCrMatrix] = kCMFormatDescriptionYCbCrMatrix_ITU_R_2020
        case .hlg:
            extensions[kCMFormatDescriptionExtension_ColorPrimaries] = kCMFormatDescriptionColorPrimaries_ITU_R_2020
            extensions[kCMFormatDescriptionExtension_TransferFunction] = kCMFormatDescriptionTransferFunction_ITU_R_2100_HLG
            extensions[kCMFormatDescriptionExtension_YCbCrMatrix] = kCMFormatDescriptionYCbCrMatrix_ITU_R_2020
        case .sdr:
            extensions[kCMFormatDescriptionExtension_ColorPrimaries] = kCMFormatDescriptionColorPrimaries_ITU_R_709_2
            extensions[kCMFormatDescriptionExtension_TransferFunction] = kCMFormatDescriptionTransferFunction_ITU_R_709_2
            extensions[kCMFormatDescriptionExtension_YCbCrMatrix] = kCMFormatDescriptionYCbCrMatrix_ITU_R_709_2
        }

        var formatDesc: CMVideoFormatDescription?
        let status = CMVideoFormatDescriptionCreate(
            allocator: kCFAllocatorDefault,
            codecType: codecType,
            width: Int32(max(1280, metadata.width)),
            height: Int32(max(720, metadata.height)),
            extensions: extensions as CFDictionary,
            formatDescriptionOut: &formatDesc
        )
        return status == noErr ? formatDesc : nil
    }
}
