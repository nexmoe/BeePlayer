import BeePlayerCore
import SwiftUI

/// BeePlayer 1:1 Home Cinema View for Apple TV:
/// - Full-bleed cross-fading backdrop artwork
/// - Sliding pill tab bar
/// - Continue Watching shelf first (initial focus lands here so 2 clicks resume playback)
/// - Expandable Spotlight hero cards (210pt -> 540pt 16:9 spring expansion on focus)
/// - Horizontal shelves (4-5 large cards per row, 1.07x spring scale, high-contrast focus ring)
public struct HomeCinemaView: View {
    @EnvironmentObject private var appState: CinemaAppState
    @Namespace private var tabPillNamespace

    private enum FocusTarget: Hashable {
        case tab(HomeFilterTab)
        case continueWatching(String)
        case spotlight(String)
        case shelfItem(shelf: String, itemID: String)
    }

    @FocusState private var focusedTarget: FocusTarget?

    public init() {}

    public var body: some View {
        ZStack(alignment: .topLeading) {
            backdropLayer
                .ignoresSafeArea()

            ScrollView(.vertical, showsIndicators: false) {
                VStack(alignment: .leading, spacing: 36) {
                    topBar
                    heroOverviewBanner

                    // Continue Watching FIRST so default focus + 2 clicks resumes playback
                    if !appState.continueWatchingItems.isEmpty {
                        continueWatchingShelf
                    }

                    // Expandable Spotlight Hero Row (PC 130->332 scaled 1:1 to tvOS 10-foot)
                    if !appState.spotlightItems.isEmpty {
                        spotlightShelf
                    }

                    // Category Shelves (4-5 large cards per row)
                    if !moviesShelfItems.isEmpty {
                        posterShelf(
                            shelfKey: "movies",
                            title: "Cinema Movies",
                            items: moviesShelfItems
                        )
                    }

                    if !seriesShelfItems.isEmpty {
                        posterShelf(
                            shelfKey: "series",
                            title: "Series & Shows",
                            items: seriesShelfItems
                        )
                    }

                    if !favoritesShelfItems.isEmpty {
                        posterShelf(
                            shelfKey: "favorites",
                            title: "Favorites",
                            items: favoritesShelfItems
                        )
                    }
                }
                .padding(.horizontal, CinemaTheme.overscanHorizontal)
                .padding(.top, CinemaTheme.overscanVertical)
                .padding(.bottom, CinemaTheme.overscanVertical + 40)
            }
        }
        .onAppear {
            restoreOrAssignInitialFocus()
        }
        .onChange(of: appState.selectedDetailItem) { oldVal, newVal in
            if oldVal != nil && newVal == nil {
                restoreOrAssignInitialFocus()
            }
        }
        .onChange(of: focusedTarget) { _, target in
            handleFocusChange(target)
        }
    }

    // MARK: - Full-Bleed Cross-Fading Backdrop

    private var backdropLayer: some View {
        let item = appState.activeBackdropItem
        return ZStack {
            CinemaTheme.canvas

            Group {
                if let url = item?.backdropURL ?? item?.posterURL {
                    AsyncImage(url: url) { phase in
                        switch phase {
                        case .success(let image):
                            image
                                .resizable()
                                .aspectRatio(contentMode: .fill)
                        default:
                            proceduralCinemaBackdrop(for: item)
                        }
                    }
                } else {
                    proceduralCinemaBackdrop(for: item)
                }
            }
            .id(item?.id ?? "default-backdrop")
            .transition(.opacity)
            .animation(.easeInOut(duration: 0.45), value: item?.id)

            // Cinema Vignette Scrims (Left + Bottom)
            LinearGradient(
                colors: [
                    CinemaTheme.canvas.opacity(0.92),
                    CinemaTheme.canvas.opacity(0.45),
                    Color.clear,
                ],
                startPoint: .leading,
                endPoint: .trailing
            )

            LinearGradient(
                colors: [
                    Color.clear,
                    CinemaTheme.canvas.opacity(0.55),
                    CinemaTheme.canvas.opacity(0.96),
                ],
                startPoint: .top,
                endPoint: .bottom
            )
        }
        .clipped()
    }

    private func proceduralCinemaBackdrop(for item: MediaItem?) -> some View {
        let seed = abs((item?.id ?? "bee").hashValue)
        let hue = Double(seed % 360) / 360.0
        return LinearGradient(
            colors: [
                Color(hue: hue, saturation: 0.48, brightness: 0.24),
                CinemaTheme.canvas,
            ],
            startPoint: .topTrailing,
            endPoint: .bottomLeading
        )
    }

    // MARK: - Sliding Pill Tab Bar

    private var topBar: some View {
        HStack(spacing: 16) {
            HStack(spacing: 8) {
                ForEach(HomeFilterTab.allCases) { tab in
                    let isSelected = appState.selectedHomeTab == tab
                    Button {
                        withAnimation(CinemaTheme.focusSpring) {
                            appState.selectedHomeTab = tab
                        }
                    } label: {
                        Text(tab.rawValue)
                            .font(.system(size: 22, weight: isSelected ? .semibold : .medium))
                            .foregroundStyle(isSelected ? .white : CinemaTheme.textSecondary)
                            .padding(.horizontal, 22)
                            .padding(.vertical, 12)
                            .background {
                                if isSelected {
                                    Capsule(style: .continuous)
                                        .fill(CinemaTheme.accent.opacity(0.88))
                                        .matchedGeometryEffect(id: "home-sliding-pill", in: tabPillNamespace)
                                }
                            }
                    }
                    .buttonStyle(.plain)
                    .focused($focusedTarget, equals: .tab(tab))
                    .overlay(
                        Capsule(style: .continuous)
                            .strokeBorder(
                                focusedTarget == .tab(tab) ? Color.white : Color.clear,
                                lineWidth: 3
                            )
                    )
                }
            }
            .padding(6)
            .background(
                Capsule(style: .continuous)
                    .fill(CinemaTheme.glassFill)
                    .overlay(
                        Capsule(style: .continuous)
                            .strokeBorder(CinemaTheme.glassBorder, lineWidth: 1)
                    )
            )
            .focusSection()

            Spacer()

            if appState.isSyncing || appState.isRefreshingLibrary {
                HStack(spacing: 10) {
                    ProgressView()
                    Text(appState.isSyncing ? "Syncing…" : "Updating…")
                        .font(.system(size: 18, weight: .medium))
                        .foregroundStyle(CinemaTheme.textSecondary)
                }
                .padding(.horizontal, 18)
                .padding(.vertical, 10)
                .background(Capsule().fill(CinemaTheme.glassFill))
            }
        }
    }

    // MARK: - Hero Metadata Banner (Reflects Focused Card)

    private var heroOverviewBanner: some View {
        let item = appState.activeBackdropItem
        return VStack(alignment: .leading, spacing: 12) {
            if let item {
                HStack(spacing: 12) {
                    badgePill(item.videoMetadata.resolutionBadge, accent: true)
                    if item.videoMetadata.dynamicRange.isHDR {
                        badgePill(item.videoMetadata.dynamicRange.rawValue, accent: false)
                    }
                    badgePill(item.sourceName, accent: false)
                    if let year = item.year {
                        Text("\(year)")
                            .font(.system(size: 20, weight: .medium))
                            .foregroundStyle(CinemaTheme.textSecondary)
                    }
                    if let rating = item.rating {
                        Label(String(format: "%.1f", rating), systemImage: "star.fill")
                            .font(.system(size: 20, weight: .semibold))
                            .foregroundStyle(CinemaTheme.warning)
                    }
                }

                Text(item.title)
                    .font(.system(size: 52, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)
                    .lineLimit(1)

                if !item.overview.isEmpty {
                    Text(item.overview)
                        .font(.system(size: 22, weight: .regular))
                        .foregroundStyle(CinemaTheme.textSecondary)
                        .lineLimit(2)
                        .frame(maxWidth: 920, alignment: .leading)
                }
            }
        }
        .animation(.easeOut(duration: 0.25), value: item?.id)
    }

    // MARK: - Continue Watching Shelf (2 Clicks to Resume)

    private var continueWatchingShelf: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack {
                Text("Continue Watching")
                    .font(.system(size: 30, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)
                Spacer()
                Text("Select to open · Play to resume")
                    .font(.system(size: 18, weight: .medium))
                    .foregroundStyle(CinemaTheme.textMuted)
            }

            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(spacing: 32) {
                    ForEach(appState.continueWatchingItems) { item in
                        Button {
                            appState.selectedDetailItem = item
                        } label: {
                            ContinueWatchingCardView(item: item)
                        }
                        .buttonStyle(CinemaCardButtonStyle(cornerRadius: 20))
                        .focused($focusedTarget, equals: .continueWatching(item.id))
                        .contextMenu {
                            contextActions(for: item, showRemoveContinue: true)
                        }
                    }
                }
                .padding(.vertical, 18)
                .padding(.horizontal, 6)
            }
            .focusSection()
        }
    }

    // MARK: - Expandable Spotlight Hero Cards

    private var spotlightShelf: some View {
        VStack(alignment: .leading, spacing: 18) {
            Text("Spotlight")
                .font(.system(size: 30, weight: .bold))
                .foregroundStyle(CinemaTheme.textPrimary)

            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(spacing: 28) {
                    ForEach(appState.spotlightItems) { item in
                        let isExpanded = focusedTarget == .spotlight(item.id)
                        Button {
                            appState.selectedDetailItem = item
                        } label: {
                            ExpandableSpotlightCard(item: item, isExpanded: isExpanded)
                        }
                        .buttonStyle(CinemaCardButtonStyle(cornerRadius: 22, scaleFactor: 1.04))
                        .focused($focusedTarget, equals: .spotlight(item.id))
                        .contextMenu {
                            contextActions(for: item, showRemoveContinue: item.isInContinueWatching)
                        }
                    }
                }
                .padding(.vertical, 18)
                .padding(.horizontal, 6)
            }
            .focusSection()
        }
    }

    // MARK: - Standard Poster Shelf (4-5 Cards Per Row)

    private func posterShelf(shelfKey: String, title: String, items: [MediaItem]) -> some View {
        VStack(alignment: .leading, spacing: 18) {
            Text(title)
                .font(.system(size: 30, weight: .bold))
                .foregroundStyle(CinemaTheme.textPrimary)

            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(spacing: 30) {
                    ForEach(items) { item in
                        Button {
                            appState.selectedDetailItem = item
                        } label: {
                            PosterMediaCardView(item: item)
                        }
                        .buttonStyle(CinemaCardButtonStyle(cornerRadius: 18))
                        .focused($focusedTarget, equals: .shelfItem(shelf: shelfKey, itemID: item.id))
                        .contextMenu {
                            contextActions(for: item, showRemoveContinue: item.isInContinueWatching)
                        }
                    }
                }
                .padding(.vertical, 18)
                .padding(.horizontal, 6)
            }
            .focusSection()
        }
    }

    // MARK: - Long-Press Context Actions

    @ViewBuilder
    private func contextActions(for item: MediaItem, showRemoveContinue: Bool) -> some View {
        Button {
            appState.launchPlayback(item: item, resume: true)
        } label: {
            Label(item.isInContinueWatching ? "Resume Playback" : "Play Now", systemImage: "play.fill")
        }

        Button {
            appState.markWatched(item, watched: !item.watched)
        } label: {
            Label(item.watched ? "Mark Unwatched" : "Mark Watched", systemImage: item.watched ? "eye.slash" : "checkmark.circle")
        }

        Button {
            appState.toggleFavorite(item)
        } label: {
            Label(item.isFavorite ? "Remove Favorite" : "Add to Favorites", systemImage: item.isFavorite ? "heart.slash" : "heart.fill")
        }

        if showRemoveContinue {
            Button(role: .destructive) {
                appState.removeFromContinueWatching(item)
            } label: {
                Label("Remove from Continue Watching", systemImage: "xmark.circle")
            }
        }
    }

    // MARK: - Focus Memory & Shelf Pools

    private var moviesShelfItems: [MediaItem] {
        appState.filteredMedia(for: appState.selectedHomeTab).filter { $0.kind == .movie || $0.kind == .video }
    }

    private var seriesShelfItems: [MediaItem] {
        appState.filteredMedia(for: appState.selectedHomeTab).filter { $0.kind == .series || $0.kind == .episode }
    }

    private var favoritesShelfItems: [MediaItem] {
        appState.mediaItems.filter(\.isFavorite)
    }

    private func restoreOrAssignInitialFocus() {
        if let recalledID = appState.focusMemory.recall(in: "home.continue"),
           appState.continueWatchingItems.contains(where: { $0.id == recalledID })
        {
            focusedTarget = .continueWatching(recalledID)
            return
        }
        if let firstContinue = appState.continueWatchingItems.first {
            focusedTarget = .continueWatching(firstContinue.id)
            return
        }
        if let recalledSpot = appState.focusMemory.recall(in: "home.spotlight"),
           appState.spotlightItems.contains(where: { $0.id == recalledSpot })
        {
            focusedTarget = .spotlight(recalledSpot)
            return
        }
        if let firstSpot = appState.spotlightItems.first {
            focusedTarget = .spotlight(firstSpot.id)
        }
    }

    private func handleFocusChange(_ target: FocusTarget?) {
        switch target {
        case .continueWatching(let id):
            appState.spotlightFocusedItemID = id
            appState.focusMemory.remember(itemID: id, in: "home.continue")
        case .spotlight(let id):
            appState.spotlightFocusedItemID = id
            appState.focusMemory.remember(itemID: id, in: "home.spotlight")
        case .shelfItem(let shelf, let id):
            appState.spotlightFocusedItemID = id
            appState.focusMemory.remember(itemID: id, in: "home.\(shelf)")
        case .tab, .none:
            break
        }
    }

    private func badgePill(_ text: String, accent: Bool) -> some View {
        Text(text)
            .font(.system(size: 16, weight: .semibold))
            .foregroundStyle(accent ? .white : CinemaTheme.textPrimary)
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(
                Capsule(style: .continuous)
                    .fill(accent ? CinemaTheme.accent : CinemaTheme.glassFill)
            )
    }
}

// MARK: - Cards

private struct ContinueWatchingCardView: View {
    let item: MediaItem

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ZStack(alignment: .bottomLeading) {
                MediaArtworkSurface(url: item.backdropURL ?? item.posterURL, seed: item.id)
                    .frame(width: 360, height: 202)
                    .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))

                LinearGradient(
                    colors: [.clear, Color.black.opacity(0.84)],
                    startPoint: .center,
                    endPoint: .bottom
                )
                .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))

                if let device = item.playingDeviceSummary {
                    VStack {
                        HStack {
                            Spacer()
                            HStack(spacing: 6) {
                                Image(systemName: "play.fill")
                                    .font(.system(size: 11, weight: .bold))
                                    .foregroundStyle(.white)
                                Text("Playing · \(device)")
                                    .font(.system(size: 14, weight: .semibold))
                                    .foregroundStyle(.white)
                                    .lineLimit(1)
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 6)
                            .background(Capsule().fill(CinemaTheme.accent.opacity(0.92)))
                        }
                        Spacer()
                    }
                    .padding(14)
                }

                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        if let ep = item.episodeCode {
                            Text(ep)
                                .font(.system(size: 15, weight: .bold))
                                .padding(.horizontal, 10)
                                .padding(.vertical, 4)
                                .background(Capsule().fill(CinemaTheme.accent))
                                .foregroundStyle(.white)
                        }
                        Spacer()
                        let remaining = max(0, item.durationSec - item.positionSec)
                        Text("\(CinemaTimeFormatter.format(remaining)) left")
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(CinemaTheme.textSecondary)
                    }

                    // Progress bar
                    GeometryReader { geo in
                        ZStack(alignment: .leading) {
                            Capsule().fill(Color.white.opacity(0.24))
                            Capsule()
                                .fill(CinemaTheme.accent)
                                .frame(width: geo.size.width * item.progressRatio)
                        }
                    }
                    .frame(height: 6)
                }
                .padding(16)
            }

            Text(item.title)
                .font(.system(size: 22, weight: .semibold))
                .foregroundStyle(CinemaTheme.textPrimary)
                .lineLimit(1)
                .frame(width: 360, alignment: .leading)

            Text(item.subtitle.isEmpty ? item.sourceName : item.subtitle)
                .font(.system(size: 17, weight: .regular))
                .foregroundStyle(CinemaTheme.textSecondary)
                .lineLimit(1)
                .frame(width: 360, alignment: .leading)
        }
    }
}

private struct ExpandableSpotlightCard: View {
    let item: MediaItem
    let isExpanded: Bool

    var body: some View {
        ZStack(alignment: .bottomLeading) {
            MediaArtworkSurface(url: isExpanded ? (item.backdropURL ?? item.posterURL) : (item.posterURL ?? item.backdropURL), seed: item.id)
                .frame(width: isExpanded ? 540 : 214, height: 304)
                .clipShape(RoundedRectangle(cornerRadius: 22, style: .continuous))

            LinearGradient(
                colors: [.clear, Color.black.opacity(isExpanded ? 0.85 : 0.72)],
                startPoint: .top,
                endPoint: .bottom
            )
            .clipShape(RoundedRectangle(cornerRadius: 22, style: .continuous))

            VStack(alignment: .leading, spacing: 6) {
                Text(item.title)
                    .font(.system(size: isExpanded ? 28 : 20, weight: .bold))
                    .foregroundStyle(.white)
                    .lineLimit(1)

                if isExpanded {
                    HStack(spacing: 10) {
                        Text(item.videoMetadata.resolutionBadge)
                            .font(.system(size: 15, weight: .bold))
                            .foregroundStyle(CinemaTheme.accentBright)
                        if item.videoMetadata.dynamicRange.isHDR {
                            Text(item.videoMetadata.dynamicRange.rawValue)
                                .font(.system(size: 15, weight: .semibold))
                                .foregroundStyle(.white.opacity(0.9))
                        }
                        Text(item.videoMetadata.audioCodec)
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(CinemaTheme.textSecondary)
                    }
                    .transition(.opacity)
                }
            }
            .padding(20)
        }
        .frame(width: isExpanded ? 540 : 214, height: 304)
        .animation(CinemaTheme.spotlightSpring, value: isExpanded)
    }
}

public struct PosterMediaCardView: View {
    public let item: MediaItem

    public init(item: MediaItem) {
        self.item = item
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ZStack(alignment: .topTrailing) {
                MediaArtworkSurface(url: item.posterURL ?? item.backdropURL, seed: item.id)
                    .frame(width: 260, height: 376)
                    .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))

                if item.watched {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.system(size: 24))
                        .foregroundStyle(CinemaTheme.accent)
                        .padding(12)
                }
            }

            Text(item.title)
                .font(.system(size: 21, weight: .semibold))
                .foregroundStyle(CinemaTheme.textPrimary)
                .lineLimit(1)
                .frame(width: 260, alignment: .leading)

            HStack(spacing: 8) {
                if let year = item.year {
                    Text("\(year)")
                }
                Text(item.videoMetadata.resolutionBadge)
                    .foregroundStyle(CinemaTheme.accentBright)
            }
            .font(.system(size: 17, weight: .medium))
            .foregroundStyle(CinemaTheme.textSecondary)
        }
    }
}

public struct MediaArtworkSurface: View {
    public let url: URL?
    public let seed: String

    public init(url: URL?, seed: String) {
        self.url = url
        self.seed = seed
    }

    public var body: some View {
        if let url {
            AsyncImage(url: url) { phase in
                switch phase {
                case .success(let img):
                    img.resizable().aspectRatio(contentMode: .fill)
                default:
                    fallbackGradient
                }
            }
        } else {
            fallbackGradient
        }
    }

    private var fallbackGradient: some View {
        let hue = Double(abs(seed.hashValue) % 360) / 360.0
        return LinearGradient(
            colors: [
                Color(hue: hue, saturation: 0.45, brightness: 0.34),
                CinemaTheme.surface,
            ],
            startPoint: .topLeading,
            endPoint: .bottomTrailing
        )
    }
}
