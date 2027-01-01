import BeePlayerCore
import SwiftUI

/// Large-type 10-foot Cinema Settings (Video/HDR, Audio/Passthrough, Subtitles, Sync, Playback)
/// featuring a 10-second auto-rollback safety modal for high-risk HDR & HDMI passthrough toggles.
public struct SettingsView: View {
    @EnvironmentObject private var appState: CinemaAppState

    private enum SettingsCategory: String, CaseIterable, Identifiable {
        case videoHDR = "Video & HDR"
        case audioPassthrough = "Audio & Passthrough"
        case subtitles = "Subtitles"
        case sync = "Cloud Sync"
        case playback = "Playback & Remote"

        var id: String { rawValue }
        var icon: String {
            switch self {
            case .videoHDR: return "tv.fill"
            case .audioPassthrough: return "hifispeaker.2.fill"
            case .subtitles: return "captions.bubble.fill"
            case .sync: return "icloud.and.arrow.up.fill"
            case .playback: return "appletvremote.gen4.fill"
            }
        }
    }

    @State private var selectedCategory: SettingsCategory = .videoHDR

    public init() {}

    public var body: some View {
        ZStack {
            HStack(alignment: .top, spacing: 40) {
                categoryColumn
                detailColumn
            }
            .padding(.horizontal, CinemaTheme.overscanHorizontal)
            .padding(.vertical, CinemaTheme.overscanVertical)
            .background(CinemaTheme.canvas.ignoresSafeArea())

            if let pending = appState.pendingRiskyChange {
                rollbackConfirmationOverlay(pending)
                    .transition(.opacity.combined(with: .scale(scale: 0.96)))
                    .zIndex(50)
            }
        }
        .animation(.easeInOut(duration: 0.2), value: appState.pendingRiskyChange != nil)
    }

    private var categoryColumn: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Settings")
                .font(.system(size: 42, weight: .bold))
                .foregroundStyle(CinemaTheme.textPrimary)
                .padding(.bottom, 12)

            ForEach(SettingsCategory.allCases) { category in
                let isSelected = selectedCategory == category
                Button {
                    selectedCategory = category
                } label: {
                    HStack(spacing: 16) {
                        Image(systemName: category.icon)
                            .font(.system(size: 22, weight: .semibold))
                            .frame(width: 34)
                        Text(category.rawValue)
                            .font(.system(size: 23, weight: isSelected ? .bold : .medium))
                        Spacer()
                    }
                    .padding(.horizontal, 22)
                    .padding(.vertical, 18)
                    .background(
                        RoundedRectangle(cornerRadius: 18, style: .continuous)
                            .fill(isSelected ? CinemaTheme.accent : CinemaTheme.glassFill)
                    )
                    .foregroundStyle(.white)
                }
                .buttonStyle(.plain)
            }

            Spacer()
        }
        .frame(width: 390)
        .focusSection()
    }

    private var detailColumn: some View {
        ScrollView(.vertical, showsIndicators: false) {
            VStack(alignment: .leading, spacing: 22) {
                Text(selectedCategory.rawValue)
                    .font(.system(size: 36, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)

                switch selectedCategory {
                case .videoHDR:
                    videoHDRSection
                case .audioPassthrough:
                    audioSection
                case .subtitles:
                    subtitlesSection
                case .sync:
                    syncSection
                case .playback:
                    playbackSection
                }
            }
            .padding(.bottom, 40)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .focusSection()
    }

    // MARK: - Video & HDR

    private var videoHDRSection: some View {
        VStack(spacing: 16) {
            riskyToggleRow(
                title: "Match Dynamic Range (HDR10 / HLG / Dolby Vision)",
                subtitle: "Automatically switches Apple TV output via AVDisplayCriteria. 10s rollback guard enabled.",
                isOn: appState.settings.matchDynamicRange
            ) {
                appState.proposeHighRiskSettingChange(
                    title: "Confirm Dynamic Range Mode",
                    description: "Verify your TV display synced cleanly without black screen or flicker."
                ) { $0.matchDynamicRange.toggle() }
            }

            riskyToggleRow(
                title: "Match Frame Rate (23.976 / 24 / 50 / 60 Hz)",
                subtitle: "Eliminates 3:2 pulldown judder on cinema content. 10s rollback guard enabled.",
                isOn: appState.settings.matchFrameRate
            ) {
                appState.proposeHighRiskSettingChange(
                    title: "Confirm Frame Rate Matching",
                    description: "Verify your display locked cleanly to native video refresh rates."
                ) { $0.matchFrameRate.toggle() }
            }

            riskyToggleRow(
                title: "Dolby Vision Profile Support",
                subtitle: "Prefer Dolby Vision when supported by display & HDMI chain.",
                isOn: appState.settings.enableDolbyVision
            ) {
                appState.proposeHighRiskSettingChange(
                    title: "Confirm Dolby Vision Switch",
                    description: "If colors appear purple/green or screen flickers, wait 10s to auto-revert."
                ) { $0.enableDolbyVision.toggle() }
            }

            riskyToggleRow(
                title: "Metal EDR (Extended Dynamic Range)",
                subtitle: "Enables 16-bit float CAMetalLayer headroom for MoltenVK gpu-next.",
                isOn: appState.settings.enableEDR
            ) {
                appState.proposeHighRiskSettingChange(
                    title: "Confirm Metal EDR",
                    description: "Reverts automatically in 10 seconds if not confirmed."
                ) { $0.enableEDR.toggle() }
            }

            stepperRow(
                title: "HDMI Handshake Start Delay",
                subtitle: "Pauses playback after HDR/refresh switch so opening dialogue isn't clipped.",
                valueText: String(format: "%.1fs", appState.settings.hdmiHandshakeDelaySec),
                onDecrement: {
                    appState.settings.hdmiHandshakeDelaySec = max(0, (appState.settings.hdmiHandshakeDelaySec - 0.5).rounded(toPlaces: 1))
                    appState.persistState()
                },
                onIncrement: {
                    appState.settings.hdmiHandshakeDelaySec = min(3.5, (appState.settings.hdmiHandshakeDelaySec + 0.5).rounded(toPlaces: 1))
                    appState.persistState()
                }
            )

            stepperRow(
                title: "HDR OSD / UI Brightness Dimming",
                subtitle: "Lowers white peak of playback controls during HDR viewing in dark rooms.",
                valueText: "\(Int(appState.settings.hdrOSDDimFactor * 100))%",
                onDecrement: {
                    appState.settings.hdrOSDDimFactor = max(0.45, appState.settings.hdrOSDDimFactor - 0.05)
                    appState.persistState()
                },
                onIncrement: {
                    appState.settings.hdrOSDDimFactor = min(1.0, appState.settings.hdrOSDDimFactor + 0.05)
                    appState.persistState()
                }
            )
        }
    }

    // MARK: - Audio & Passthrough

    private var audioSection: some View {
        VStack(spacing: 16) {
            riskyToggleRow(
                title: "HDMI Audio Passthrough (AC3 / EAC3 / DTS)",
                subtitle: "Passes bitstream audio to AVR / Soundbar. 10s auto-rollback prevents silent lockups.",
                isOn: appState.settings.audioPassthroughHDMI
            ) {
                appState.proposeHighRiskSettingChange(
                    title: "Confirm HDMI Audio Passthrough",
                    description: "Confirm your soundbar or AV receiver decodes audio properly."
                ) { $0.audioPassthroughHDMI.toggle() }
            }

            stepperRow(
                title: "Default Audio Delay",
                subtitle: "Compensates for AVR / wireless speaker latency.",
                valueText: "\(appState.settings.defaultAudioDelayMs) ms",
                onDecrement: {
                    appState.settings.defaultAudioDelayMs = max(-2000, appState.settings.defaultAudioDelayMs - 50)
                    appState.persistState()
                },
                onIncrement: {
                    appState.settings.defaultAudioDelayMs = min(2000, appState.settings.defaultAudioDelayMs + 50)
                    appState.persistState()
                }
            )

            infoRow(
                title: "System Volume Keys",
                subtitle: "BeePlayer never intercepts Apple TV / HDMI-CEC volume buttons — volume goes straight to your TV or AVR."
            )
        }
    }

    // MARK: - Subtitles

    private var subtitlesSection: some View {
        VStack(spacing: 16) {
            stepperRow(
                title: "Subtitle Font Size (10-foot)",
                subtitle: "CoreText / libass scale optimized for living-room viewing distance.",
                valueText: "\(Int(appState.settings.subtitleFontSize)) pt",
                onDecrement: {
                    appState.settings.subtitleFontSize = max(28, appState.settings.subtitleFontSize - 2)
                    appState.persistState()
                },
                onIncrement: {
                    appState.settings.subtitleFontSize = min(72, appState.settings.subtitleFontSize + 2)
                    appState.persistState()
                }
            )

            stepperRow(
                title: "HDR Subtitle Peak Luminance (sub-hdr-peak)",
                subtitle: "Caps subtitle white brightness in HDR10 / Dolby Vision so captions stay comfortable.",
                valueText: "\(appState.settings.subtitleHDRPeakNits) nits",
                onDecrement: {
                    appState.settings.subtitleHDRPeakNits = max(80, appState.settings.subtitleHDRPeakNits - 20)
                    appState.persistState()
                },
                onIncrement: {
                    appState.settings.subtitleHDRPeakNits = min(400, appState.settings.subtitleHDRPeakNits + 20)
                    appState.persistState()
                }
            )
        }
    }

    // MARK: - Sync

    private var syncSection: some View {
        VStack(spacing: 16) {
            standardToggleRow(
                title: "Auto Cloud Sync on Launch",
                subtitle: "Synchronizes watch progress, favorites, and sources via BeePlayer internal/sync v1.",
                isOn: Binding(
                    get: { appState.settings.autoCloudSync },
                    set: { appState.settings.autoCloudSync = $0; appState.persistState() }
                )
            )

            standardToggleRow(
                title: "iCloud CloudKit + Keychain Recovery",
                subtitle: "Automatically restores credentials and progress if tvOS purges Library/Caches.",
                isOn: Binding(
                    get: { appState.settings.cloudKitBackupEnabled },
                    set: { appState.settings.cloudKitBackupEnabled = $0; appState.persistState() }
                )
            )

            infoRow(
                title: "Installation Device ID",
                subtitle: "\(appState.deviceID) · Last sync: \(appState.syncStatusMessage)"
            )
        }
    }

    // MARK: - Playback & Remote

    private var playbackSection: some View {
        VStack(spacing: 16) {
            standardToggleRow(
                title: "Double-Press Back to Exit Playback",
                subtitle: "Requires pressing Back/Menu twice within 1.5s during video playback to prevent accidental exits.",
                isOn: Binding(
                    get: { appState.settings.doublePressBackToExit },
                    set: { appState.settings.doublePressBackToExit = $0; appState.persistState() }
                )
            )

            standardToggleRow(
                title: "Auto-Skip Intro Segments",
                subtitle: "Automatically jumps past marked intro chapters without waiting for confirmation.",
                isOn: Binding(
                    get: { appState.settings.autoSkipIntro },
                    set: { appState.settings.autoSkipIntro = $0; appState.persistState() }
                )
            )

            stepperRow(
                title: "Next Episode Countdown",
                subtitle: "Shows the floating Next Episode pill during final seconds.",
                valueText: "\(appState.settings.nextEpisodeCountdownSec)s",
                onDecrement: {
                    appState.settings.nextEpisodeCountdownSec = max(10, appState.settings.nextEpisodeCountdownSec - 5)
                    appState.persistState()
                },
                onIncrement: {
                    appState.settings.nextEpisodeCountdownSec = min(60, appState.settings.nextEpisodeCountdownSec + 5)
                    appState.persistState()
                }
            )

            stepperRow(
                title: "OLED Burn-In Dimmer Delay",
                subtitle: "Dims screen and drifts HUD gently when paused for extended periods.",
                valueText: "\(appState.settings.oledDimmerIdleSec)s",
                onDecrement: {
                    appState.settings.oledDimmerIdleSec = max(30, appState.settings.oledDimmerIdleSec - 15)
                    appState.persistState()
                },
                onIncrement: {
                    appState.settings.oledDimmerIdleSec = min(300, appState.settings.oledDimmerIdleSec + 15)
                    appState.persistState()
                }
            )
        }
    }

    // MARK: - 10-Second Auto-Rollback Modal

    private func rollbackConfirmationOverlay(_ pending: PendingRiskySettingChange) -> some View {
        ZStack {
            Color.black.opacity(0.78).ignoresSafeArea()

            VStack(spacing: 24) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 52))
                    .foregroundStyle(CinemaTheme.warning)

                Text(pending.title)
                    .font(.system(size: 36, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)

                Text(pending.description)
                    .font(.system(size: 22))
                    .foregroundStyle(CinemaTheme.textSecondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: 680)

                Text("Automatically reverting in \(pending.remainingSeconds)s…")
                    .font(.system(size: 26, weight: .bold, design: .monospaced))
                    .foregroundStyle(CinemaTheme.warning)

                HStack(spacing: 28) {
                    Button {
                        appState.confirmHighRiskSettingChange()
                    } label: {
                        Label("Keep New Setting", systemImage: "checkmark.circle.fill")
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: true))

                    Button(role: .cancel) {
                        appState.revertHighRiskSettingChange()
                    } label: {
                        Label("Revert Now", systemImage: "arrow.uturn.backward")
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                }
                .padding(.top, 10)
            }
            .padding(48)
            .background(
                RoundedRectangle(cornerRadius: 30, style: .continuous)
                    .fill(CinemaTheme.surface)
                    .overlay(RoundedRectangle(cornerRadius: 30).strokeBorder(CinemaTheme.warning.opacity(0.6), lineWidth: 2))
            )
            .shadow(color: .black.opacity(0.6), radius: 40)
        }
    }

    // MARK: - Row Builders

    private func riskyToggleRow(title: String, subtitle: String, isOn: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 24) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(title)
                        .font(.system(size: 23, weight: .semibold))
                        .foregroundStyle(CinemaTheme.textPrimary)
                    Text(subtitle)
                        .font(.system(size: 18))
                        .foregroundStyle(CinemaTheme.textSecondary)
                }
                Spacer()
                Text(isOn ? "ON" : "OFF")
                    .font(.system(size: 20, weight: .bold))
                    .foregroundStyle(isOn ? .white : CinemaTheme.textMuted)
                    .padding(.horizontal, 18)
                    .padding(.vertical, 8)
                    .background(Capsule().fill(isOn ? CinemaTheme.accent : CinemaTheme.elevatedSurface))
            }
            .padding(24)
            .background(
                RoundedRectangle(cornerRadius: 20, style: .continuous)
                    .fill(CinemaTheme.surface)
            )
        }
        .buttonStyle(CinemaCardButtonStyle(cornerRadius: 20, scaleFactor: 1.02))
    }

    private func standardToggleRow(title: String, subtitle: String, isOn: Binding<Bool>) -> some View {
        Button {
            isOn.wrappedValue.toggle()
        } label: {
            HStack(spacing: 24) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(title)
                        .font(.system(size: 23, weight: .semibold))
                        .foregroundStyle(CinemaTheme.textPrimary)
                    Text(subtitle)
                        .font(.system(size: 18))
                        .foregroundStyle(CinemaTheme.textSecondary)
                }
                Spacer()
                Text(isOn.wrappedValue ? "ON" : "OFF")
                    .font(.system(size: 20, weight: .bold))
                    .foregroundStyle(isOn.wrappedValue ? .white : CinemaTheme.textMuted)
                    .padding(.horizontal, 18)
                    .padding(.vertical, 8)
                    .background(Capsule().fill(isOn.wrappedValue ? CinemaTheme.accent : CinemaTheme.elevatedSurface))
            }
            .padding(24)
            .background(RoundedRectangle(cornerRadius: 20, style: .continuous).fill(CinemaTheme.surface))
        }
        .buttonStyle(CinemaCardButtonStyle(cornerRadius: 20, scaleFactor: 1.02))
    }

    private func stepperRow(
        title: String,
        subtitle: String,
        valueText: String,
        onDecrement: @escaping () -> Void,
        onIncrement: @escaping () -> Void
    ) -> some View {
        HStack(spacing: 20) {
            VStack(alignment: .leading, spacing: 6) {
                Text(title)
                    .font(.system(size: 23, weight: .semibold))
                    .foregroundStyle(CinemaTheme.textPrimary)
                Text(subtitle)
                    .font(.system(size: 18))
                    .foregroundStyle(CinemaTheme.textSecondary)
            }
            Spacer()
            HStack(spacing: 14) {
                Button(action: onDecrement) {
                    Image(systemName: "minus")
                }
                .buttonStyle(CinemaPillButtonStyle(isPrimary: false))

                Text(valueText)
                    .font(.system(size: 22, weight: .bold, design: .monospaced))
                    .foregroundStyle(CinemaTheme.accentBright)
                    .frame(minWidth: 110)

                Button(action: onIncrement) {
                    Image(systemName: "plus")
                }
                .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
            }
        }
        .padding(24)
        .background(RoundedRectangle(cornerRadius: 20, style: .continuous).fill(CinemaTheme.surface))
    }

    private func infoRow(title: String, subtitle: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title)
                .font(.system(size: 22, weight: .semibold))
                .foregroundStyle(CinemaTheme.textPrimary)
            Text(subtitle)
                .font(.system(size: 18))
                .foregroundStyle(CinemaTheme.textSecondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(24)
        .background(RoundedRectangle(cornerRadius: 20, style: .continuous).fill(CinemaTheme.surface))
    }
}

private extension Double {
    func rounded(toPlaces places: Int) -> Double {
        let divisor = pow(10.0, Double(places))
        return (self * divisor).rounded() / divisor
    }
}
