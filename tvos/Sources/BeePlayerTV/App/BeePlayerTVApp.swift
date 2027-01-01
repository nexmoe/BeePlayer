import BeePlayerCore
import SwiftUI

@main
public struct BeePlayerTVApp: App {
    @StateObject private var appState = CinemaAppState()
    @Environment(\.scenePhase) private var scenePhase

    public init() {}

    public var body: some Scene {
        WindowGroup {
            CinemaRootShellView()
                .environmentObject(appState)
                .preferredColorScheme(.dark)
                .background(CinemaTheme.canvas.ignoresSafeArea())
                .onOpenURL { url in
                    appState.handleDeepLink(url)
                }
                .onChange(of: scenePhase) { _, newPhase in
                    switch newPhase {
                    case .background, .inactive:
                        appState.persistState()
                    case .active:
                        if appState.settings.autoCloudSync, appState.settings.syncSourceID != nil {
                            Task { await appState.performCloudSync() }
                        }
                    @unknown default:
                        break
                    }
                }
        }
    }
}

/// Single-window Cinema Root Shell:
/// Layer 0: Translucent Left Rail (108pt -> 296pt) + Active Primary View
/// Layer 1: Immersive Media Detail Overlay
/// Layer 2: Full-Screen Metal Cinema Player Stage
public struct CinemaRootShellView: View {
    @EnvironmentObject private var appState: CinemaAppState

    public init() {}

    public var body: some View {
        ZStack(alignment: .leading) {
            CinemaTheme.canvas
                .ignoresSafeArea()

            // Layer 0: Primary Browse Shell
            HStack(spacing: 0) {
                CinemaRailView(
                    selectedDestination: $appState.selectedDestination,
                    isExpanded: $appState.isRailExpanded
                )
                .zIndex(10)

                Group {
                    switch appState.selectedDestination {
                    case .home:
                        HomeCinemaView()
                    case .library:
                        LibraryView()
                    case .sources:
                        SourcesView()
                    case .settings:
                        SettingsView()
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .focusSection()
            }
            .disabled(appState.selectedDetailItem != nil || appState.activePlayback != nil)
            .opacity(appState.activePlayback != nil ? 0 : 1)

            // Layer 1: Immersive Detail Overlay
            if let detailItem = appState.selectedDetailItem, appState.activePlayback == nil {
                MediaDetailView(item: detailItem)
                    .transition(.opacity.combined(with: .scale(scale: 0.98)))
                    .zIndex(20)
            }

            // Layer 2: Full-Screen Playback Stage
            if let playback = appState.activePlayback {
                CinemaPlayerView(request: playback) {
                    appState.activePlayback = nil
                }
                .transition(.opacity)
                .zIndex(30)
            }
        }
        .animation(.easeInOut(duration: 0.22), value: appState.selectedDetailItem?.id)
        .animation(.easeInOut(duration: 0.20), value: appState.activePlayback?.id)
        .onChange(of: appState.selectedDestination) { _, newDest in
            appState.focusMemory.rememberDestination(newDest)
        }
    }
}
