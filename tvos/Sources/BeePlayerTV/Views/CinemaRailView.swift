import BeePlayerCore
import SwiftUI

/// 108pt translucent left icon rail matching BeePlayer PC's Cinema rail,
/// expanding smoothly to 296pt with crisp 20pt labels when any rail item receives focus.
public struct CinemaRailView: View {
    @Binding public var selectedDestination: CinemaDestination
    @Binding public var isExpanded: Bool

    @FocusState private var focusedDestination: CinemaDestination?

    public init(selectedDestination: Binding<CinemaDestination>, isExpanded: Binding<Bool>) {
        self._selectedDestination = selectedDestination
        self._isExpanded = isExpanded
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            // Brand Header (respects 5% vertical overscan safe inset)
            HStack(spacing: 16) {
                BeePlayerBrandMark(size: 48)
                if isExpanded {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("BeePlayer")
                            .font(.system(size: 24, weight: .bold))
                            .foregroundStyle(CinemaTheme.textPrimary)
                        Text("Cinema TV")
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(CinemaTheme.accentBright)
                    }
                    .transition(.opacity.combined(with: .move(edge: .leading)))
                }
            }
            .padding(.top, CinemaTheme.overscanVertical)
            .padding(.horizontal, isExpanded ? 24 : 30)

            Spacer(minLength: 24)

            // Primary Destinations (Home, Library, Sources)
            VStack(alignment: .leading, spacing: 14) {
                ForEach([CinemaDestination.home, .library, .sources]) { destination in
                    railButton(for: destination)
                }
            }

            Spacer(minLength: 24)

            // Bottom Footer Action (Settings — aligned with PC Cinema Rail)
            Divider()
                .overlay(Color.white.opacity(0.12))
                .padding(.horizontal, 22)

            railButton(for: .settings)
                .padding(.bottom, CinemaTheme.overscanVertical)
        }
        .frame(width: isExpanded ? CinemaTheme.railExpandedWidth : CinemaTheme.railCollapsedWidth)
        .frame(maxHeight: .infinity)
        .background(
            ZStack {
                Rectangle()
                    .fill(.ultraThinMaterial)
                LinearGradient(
                    colors: [
                        CinemaTheme.canvas.opacity(isExpanded ? 0.92 : 0.78),
                        CinemaTheme.canvas.opacity(isExpanded ? 0.86 : 0.62),
                    ],
                    startPoint: .leading,
                    endPoint: .trailing
                )
            }
            .ignoresSafeArea()
        )
        .overlay(alignment: .trailing) {
            Rectangle()
                .fill(Color.white.opacity(isExpanded ? 0.14 : 0.08))
                .frame(width: 1)
                .ignoresSafeArea()
        }
        .focusSection()
        .onChange(of: focusedDestination) { _, newValue in
            withAnimation(CinemaTheme.focusSpring) {
                isExpanded = (newValue != nil)
            }
        }
        .animation(CinemaTheme.focusSpring, value: isExpanded)
    }

    private func railButton(for destination: CinemaDestination) -> some View {
        let isSelected = selectedDestination == destination
        let isFocused = focusedDestination == destination

        return Button {
            selectedDestination = destination
        } label: {
            HStack(spacing: 18) {
                ZStack {
                    RoundedRectangle(cornerRadius: 18, style: .continuous)
                        .fill(tileBackground(isSelected: isSelected, isFocused: isFocused))
                        .frame(width: 56, height: 56)

                    Image(systemName: destination.systemImage)
                        .font(.system(size: 23, weight: .semibold))
                        .foregroundStyle(tileForeground(isSelected: isSelected, isFocused: isFocused))
                }

                if isExpanded {
                    Text(destination.title)
                        .font(.system(size: 20, weight: isSelected || isFocused ? .semibold : .medium))
                        .foregroundStyle(isFocused ? Color.white : (isSelected ? CinemaTheme.textPrimary : CinemaTheme.textSecondary))
                        .lineLimit(1)
                        .transition(.opacity.combined(with: .move(edge: .leading)))
                }

                Spacer(minLength: 0)

                if isSelected && isExpanded {
                    Circle()
                        .fill(CinemaTheme.accent)
                        .frame(width: 8, height: 8)
                }
            }
            .padding(.horizontal, isExpanded ? 20 : 26)
            .padding(.vertical, 6)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .focused($focusedDestination, equals: destination)
        .scaleEffect(isFocused ? 1.04 : 1.0)
        .animation(CinemaTheme.focusSpring, value: isFocused)
    }

    private func tileBackground(isSelected: Bool, isFocused: Bool) -> Color {
        if isFocused {
            return CinemaTheme.accent
        }
        if isSelected {
            return Color.white.opacity(0.16)
        }
        return Color.white.opacity(0.05)
    }

    private func tileForeground(isSelected: Bool, isFocused: Bool) -> Color {
        if isFocused || isSelected {
            return .white
        }
        return CinemaTheme.textSecondary
    }
}
