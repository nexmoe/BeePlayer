import SwiftUI

/// BeePlayer Cinema UI 1:1 visual tokens adapted for Apple TV 10-foot viewing.
/// Matches `internal/ui/theme/theme.go` and `internal/ui/studio/tokens.go` with tvOS overscan safety.
public enum CinemaTheme {
    // Canvas & Surfaces
    public static let canvas = Color(red: 11 / 255, green: 12 / 255, blue: 16 / 255) // #0B0C10
    public static let surface = Color(red: 22 / 255, green: 24 / 255, blue: 30 / 255)
    public static let elevatedSurface = Color(red: 32 / 255, green: 35 / 255, blue: 44 / 255)
    public static let glassFill = Color.white.opacity(0.08)
    public static let glassFocusedFill = Color.white.opacity(0.16)
    public static let glassBorder = Color.white.opacity(0.16)
    public static let glassStrongBorder = Color.white.opacity(0.32)

    // BeePlayer Kubai Brand Blue Accent
    public static let accent = Color(red: 83 / 255, green: 147 / 255, blue: 255 / 255) // #5393FF
    public static let accentBright = Color(red: 107 / 255, green: 164 / 255, blue: 255 / 255) // #6BA4FF
    public static let accentDeep = Color(red: 59 / 255, green: 130 / 255, blue: 246 / 255) // #3B82F6
    public static let warning = Color(red: 245 / 255, green: 158 / 255, blue: 11 / 255) // #F59E0B
    public static let danger = Color(red: 255 / 255, green: 69 / 255, blue: 58 / 255) // #FF453A

    // Typography Colors
    public static let textPrimary = Color.white.opacity(0.95)
    public static let textSecondary = Color.white.opacity(0.70)
    public static let textMuted = Color.white.opacity(0.46)

    // tvOS 5% Overscan Safe Padding (horizontal >= 48pt, vertical >= 27pt)
    public static let overscanHorizontal: CGFloat = 56
    public static let overscanVertical: CGFloat = 34

    // Left Cinema Rail Dimensions
    public static let railCollapsedWidth: CGFloat = 108
    public static let railExpandedWidth: CGFloat = 296

    // Focus Motion (1.07x Fluid Spring)
    public static let focusScale: CGFloat = 1.07
    public static let focusSpring = Animation.spring(response: 0.26, dampingFraction: 0.82)
    public static let spotlightSpring = Animation.spring(response: 0.28, dampingFraction: 0.86)
}

/// High-contrast 10-foot focus card button style with crisp accent/white focus ring and 1.07x spring scale.
public struct CinemaCardButtonStyle: ButtonStyle {
    public var cornerRadius: CGFloat
    public var scaleFactor: CGFloat

    public init(cornerRadius: CGFloat = 20, scaleFactor: CGFloat = CinemaTheme.focusScale) {
        self.cornerRadius = cornerRadius
        self.scaleFactor = scaleFactor
    }

    public func makeBody(configuration: Configuration) -> some View {
        CinemaCardButtonBody(
            configuration: configuration,
            cornerRadius: cornerRadius,
            scaleFactor: scaleFactor
        )
    }
}

private struct CinemaCardButtonBody: View {
    let configuration: ButtonStyle.Configuration
    let cornerRadius: CGFloat
    let scaleFactor: CGFloat
    @Environment(\.isFocused) private var isFocused

    var body: some View {
        configuration.label
            .scaleEffect(configuration.isPressed ? 0.98 : (isFocused ? scaleFactor : 1.0))
            .overlay(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .strokeBorder(
                        isFocused ? Color.white.opacity(0.95) : CinemaTheme.glassBorder,
                        lineWidth: isFocused ? 4 : 1
                    )
            )
            .shadow(
                color: isFocused ? CinemaTheme.accent.opacity(0.42) : Color.black.opacity(0.35),
                radius: isFocused ? 24 : 10,
                x: 0,
                y: isFocused ? 14 : 6
            )
            .animation(CinemaTheme.focusSpring, value: isFocused)
            .animation(.easeOut(duration: 0.12), value: configuration.isPressed)
    }
}

/// Pill button style for primary/secondary Cinema actions (Play, Resume, Tabs, Skip Pill).
public struct CinemaPillButtonStyle: ButtonStyle {
    public var isPrimary: Bool

    public init(isPrimary: Bool = false) {
        self.isPrimary = isPrimary
    }

    public func makeBody(configuration: Configuration) -> some View {
        CinemaPillButtonBody(configuration: configuration, isPrimary: isPrimary)
    }
}

private struct CinemaPillButtonBody: View {
    let configuration: ButtonStyle.Configuration
    let isPrimary: Bool
    @Environment(\.isFocused) private var isFocused

    var body: some View {
        configuration.label
            .font(.system(size: 24, weight: .semibold))
            .foregroundStyle(isFocused || isPrimary ? Color.white : CinemaTheme.textPrimary)
            .padding(.horizontal, 28)
            .padding(.vertical, 16)
            .background(
                Capsule(style: .continuous)
                    .fill(backgroundColor)
            )
            .overlay(
                Capsule(style: .continuous)
                    .strokeBorder(
                        isFocused ? Color.white : CinemaTheme.glassBorder,
                        lineWidth: isFocused ? 3.5 : 1
                    )
            )
            .scaleEffect(configuration.isPressed ? 0.96 : (isFocused ? 1.06 : 1.0))
            .shadow(
                color: isFocused ? CinemaTheme.accent.opacity(0.48) : Color.black.opacity(0.32),
                radius: isFocused ? 20 : 8,
                y: isFocused ? 10 : 4
            )
            .animation(CinemaTheme.focusSpring, value: isFocused)
    }

    private var backgroundColor: Color {
        if isPrimary {
            return isFocused ? CinemaTheme.accentBright : CinemaTheme.accent
        }
        return isFocused ? CinemaTheme.glassFocusedFill : CinemaTheme.glassFill
    }
}

/// BeePlayer brand mark badge rendered inside the Cinema rail header.
public struct BeePlayerBrandMark: View {
    public var size: CGFloat = 46

    public init(size: CGFloat = 46) {
        self.size = size
    }

    public var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.28, style: .continuous)
                .fill(
                    LinearGradient(
                        colors: [CinemaTheme.accentBright, CinemaTheme.accentDeep],
                        startPoint: .topLeading,
                        endPoint: .bottomTrailing
                    )
                )
                .frame(width: size, height: size)
            Image(systemName: "play.fill")
                .font(.system(size: size * 0.44, weight: .bold))
                .foregroundStyle(.white)
                .offset(x: size * 0.03)
        }
        .shadow(color: CinemaTheme.accent.opacity(0.45), radius: 14, y: 6)
    }
}

/// Dimming modifier applied to OSD/OSC overlays during HDR playback to avoid retina-searing white peaks.
public struct HDRBrightnessDimModifier: ViewModifier {
    let isHDR: Bool
    let dimFactor: Double

    public func body(content: Content) -> some View {
        content
            .opacity(isHDR ? max(0.45, min(1.0, dimFactor)) : 1.0)
    }
}

public extension View {
    func hdrDimmed(_ isHDR: Bool, factor: Double) -> some View {
        modifier(HDRBrightnessDimModifier(isHDR: isHDR, dimFactor: factor))
    }
}
