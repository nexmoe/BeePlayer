import BeePlayerCore
import SwiftUI

/// Full 10-foot media library with voice/Siri dictation & text search, category filters,
/// and 5-column poster grid with focus memory.
public struct LibraryView: View {
    @EnvironmentObject private var appState: CinemaAppState
    @State private var selectedKindFilter: MediaKind? = nil
    @FocusState private var focusedItemID: String?

    private let gridColumns = Array(repeating: GridItem(.flexible(minimum: 240, maximum: 300), spacing: 32), count: 5)

    public init() {}

    private var displayedItems: [MediaItem] {
        let base = appState.searchedLibraryItems
        guard let filter = selectedKindFilter else { return base }
        return base.filter { $0.kind == filter }
    }

    public var body: some View {
        NavigationStack {
            ScrollView(.vertical, showsIndicators: false) {
                VStack(alignment: .leading, spacing: 28) {
                    headerAndFilters

                    if displayedItems.isEmpty {
                        emptyLibraryBanner
                    } else {
                        LazyVGrid(columns: gridColumns, spacing: 42) {
                            ForEach(displayedItems) { item in
                                Button {
                                    appState.selectedDetailItem = item
                                } label: {
                                    PosterMediaCardView(item: item)
                                }
                                .buttonStyle(CinemaCardButtonStyle(cornerRadius: 18))
                                .focused($focusedItemID, equals: item.id)
                                .contextMenu {
                                    Button {
                                        appState.launchPlayback(item: item, resume: true)
                                    } label: {
                                        Label("Play", systemImage: "play.fill")
                                    }
                                    Button {
                                        appState.toggleFavorite(item)
                                    } label: {
                                        Label(item.isFavorite ? "Remove Favorite" : "Favorite", systemImage: "heart")
                                    }
                                    Button {
                                        appState.markWatched(item, watched: !item.watched)
                                    } label: {
                                        Label(item.watched ? "Mark Unwatched" : "Mark Watched", systemImage: "checkmark.circle")
                                    }
                                }
                            }
                        }
                        .padding(.vertical, 12)
                    }
                }
                .padding(.horizontal, CinemaTheme.overscanHorizontal)
                .padding(.vertical, CinemaTheme.overscanVertical)
            }
            .background(CinemaTheme.canvas.ignoresSafeArea())
            .searchable(text: $appState.librarySearchText, prompt: "Voice or type title / initials…")
        }
        .onAppear {
            if let recalled = appState.focusMemory.recall(in: "library.grid") {
                focusedItemID = recalled
            }
        }
        .onChange(of: focusedItemID) { _, newID in
            if let newID {
                appState.focusMemory.remember(itemID: newID, in: "library.grid")
            }
        }
    }

    private var headerAndFilters: some View {
        HStack(spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Library")
                    .font(.system(size: 42, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)
                Text("\(displayedItems.count) titles across \(max(1, appState.sources.count)) sources")
                    .font(.system(size: 20))
                    .foregroundStyle(CinemaTheme.textSecondary)
            }

            Spacer()

            HStack(spacing: 12) {
                filterButton(title: "All", kind: nil)
                filterButton(title: "Movies", kind: .movie)
                filterButton(title: "Series", kind: .series)
                filterButton(title: "Videos", kind: .video)
            }
        }
    }

    private func filterButton(title: String, kind: MediaKind?) -> some View {
        Button {
            selectedKindFilter = kind
        } label: {
            Text(title)
        }
        .buttonStyle(CinemaPillButtonStyle(isPrimary: selectedKindFilter == kind))
    }

    private var emptyLibraryBanner: some View {
        VStack(spacing: 16) {
            Image(systemName: "film.stack")
                .font(.system(size: 56))
                .foregroundStyle(CinemaTheme.textMuted)
            Text("No Matching Titles")
                .font(.system(size: 30, weight: .bold))
                .foregroundStyle(CinemaTheme.textPrimary)
            Text("Try voice search with the Siri button or add a media server in Sources.")
                .font(.system(size: 22))
                .foregroundStyle(CinemaTheme.textSecondary)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 120)
    }
}
