import BeePlayerCore
import SwiftUI

/// Immersive full-bleed detail overlay with default focus on Resume/Play,
/// version selector, season/episode picker, metadata pills, and long-press context menu.
public struct MediaDetailView: View {
    @EnvironmentObject private var appState: CinemaAppState
    public let item: MediaItem

    @State private var selectedVersionID: String
    @State private var selectedSeasonNumber: Int

    private enum DetailFocus: Hashable {
        case primaryPlay
        case playFromStart
        case favorite
        case version(String)
        case season(Int)
        case episode(String)
        case back
    }

    @FocusState private var focusedField: DetailFocus?

    public init(item: MediaItem) {
        self.item = item
        self._selectedVersionID = State(initialValue: item.versions.first?.id ?? "")
        self._selectedSeasonNumber = State(initialValue: item.seasons.first?.seasonNumber ?? 1)
    }

    private var activeVersion: MediaVersion? {
        item.versions.first(where: { $0.id == selectedVersionID }) ?? item.versions.first
    }

    private var activeSeason: Season? {
        item.seasons.first(where: { $0.seasonNumber == selectedSeasonNumber }) ?? item.seasons.first
    }

    public var body: some View {
        ZStack(alignment: .topLeading) {
            backdrop
                .ignoresSafeArea()

            ScrollView(.vertical, showsIndicators: false) {
                VStack(alignment: .leading, spacing: 36) {
                    headerMetadata
                    actionButtonsRow

                    if item.versions.count > 1 {
                        versionPickerSection
                    }

                    if !item.seasons.isEmpty {
                        episodesSection
                    }

                    technicalSpecSection
                }
                .padding(.horizontal, CinemaTheme.overscanHorizontal + 20)
                .padding(.vertical, CinemaTheme.overscanVertical + 12)
            }
        }
        .onAppear {
            focusedField = .primaryPlay
        }
        .onExitCommand {
            appState.selectedDetailItem = nil
        }
    }

    private var backdrop: some View {
        ZStack {
            CinemaTheme.canvas
            MediaArtworkSurface(url: item.backdropURL ?? item.posterURL, seed: item.id)
                .opacity(0.52)
            LinearGradient(
                colors: [CinemaTheme.canvas.opacity(0.95), CinemaTheme.canvas.opacity(0.55), CinemaTheme.canvas.opacity(0.92)],
                startPoint: .leading,
                endPoint: .trailing
            )
            LinearGradient(
                colors: [.clear, CinemaTheme.canvas.opacity(0.96)],
                startPoint: .top,
                endPoint: .bottom
            )
        }
    }

    private var headerMetadata: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 14) {
                Button {
                    appState.selectedDetailItem = nil
                } label: {
                    Label("Back", systemImage: "chevron.left")
                }
                .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                .focused($focusedField, equals: .back)

                Spacer()
            }

            HStack(spacing: 12) {
                specBadge(activeVersion?.videoMetadata.resolutionBadge ?? "4K", highlight: true)
                if let dr = activeVersion?.videoMetadata.dynamicRange, dr.isHDR {
                    specBadge(dr.rawValue, highlight: false)
                }
                if let codec = activeVersion?.videoMetadata.audioCodec {
                    specBadge(codec, highlight: false)
                }
                if let fps = activeVersion?.videoMetadata.frameRate {
                    specBadge(String(format: "%.3g fps", fps), highlight: false)
                }
                if let year = item.year {
                    Text("\(year)")
                        .font(.system(size: 22, weight: .medium))
                        .foregroundStyle(CinemaTheme.textSecondary)
                }
                if let rating = item.rating {
                    Label(String(format: "%.1f", rating), systemImage: "star.fill")
                        .font(.system(size: 22, weight: .semibold))
                        .foregroundStyle(CinemaTheme.warning)
                }
            }

            Text(item.title)
                .font(.system(size: 58, weight: .bold))
                .foregroundStyle(CinemaTheme.textPrimary)

            if !item.subtitle.isEmpty {
                Text(item.episodeCode.map { "\($0) · \(item.subtitle)" } ?? item.subtitle)
                    .font(.system(size: 26, weight: .semibold))
                    .foregroundStyle(CinemaTheme.accentBright)
            }

            if !item.overview.isEmpty {
                Text(item.overview)
                    .font(.system(size: 23))
                    .foregroundStyle(CinemaTheme.textSecondary)
                    .lineLimit(4)
                    .frame(maxWidth: 1040, alignment: .leading)
            }
        }
    }

    private var actionButtonsRow: some View {
        HStack(spacing: 22) {
            Button {
                appState.launchPlayback(
                    item: item,
                    version: activeVersion,
                    episode: activeSeason?.episodes.first,
                    resume: item.isInContinueWatching
                )
            } label: {
                Label(
                    item.isInContinueWatching
                        ? "Resume · \(CinemaTimeFormatter.format(item.positionSec))"
                        : "Play",
                    systemImage: "play.fill"
                )
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: true))
            .focused($focusedField, equals: .primaryPlay)
            .contextMenu {
                detailContextMenu
            }

            if item.isInContinueWatching {
                Button {
                    appState.launchPlayback(item: item, version: activeVersion, episode: activeSeason?.episodes.first, resume: false)
                } label: {
                    Label("Play from Beginning", systemImage: "arrow.counterclockwise")
                }
                .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                .focused($focusedField, equals: .playFromStart)
            }

            Button {
                appState.toggleFavorite(item)
            } label: {
                Label(
                    item.isFavorite ? "Favorited" : "Favorite",
                    systemImage: item.isFavorite ? "heart.fill" : "heart"
                )
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
            .focused($focusedField, equals: .favorite)
        }
        .focusSection()
    }

    private var versionPickerSection: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Versions & Streams")
                .font(.system(size: 26, weight: .bold))
                .foregroundStyle(CinemaTheme.textPrimary)

            HStack(spacing: 16) {
                ForEach(item.versions) { version in
                    let selected = version.id == activeVersion?.id
                    Button {
                        selectedVersionID = version.id
                    } label: {
                        HStack(spacing: 10) {
                            Image(systemName: selected ? "checkmark.circle.fill" : "film")
                            Text(version.label)
                            if !version.formattedSize.isEmpty {
                                Text("· \(version.formattedSize)")
                                    .foregroundStyle(CinemaTheme.textSecondary)
                            }
                        }
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: selected))
                    .focused($focusedField, equals: .version(version.id))
                }
            }
        }
        .focusSection()
    }

    private var episodesSection: some View {
        VStack(alignment: .leading, spacing: 20) {
            HStack(spacing: 16) {
                Text("Episodes")
                    .font(.system(size: 28, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)

                ForEach(item.seasons) { season in
                    Button {
                        selectedSeasonNumber = season.seasonNumber
                    } label: {
                        Text(season.title)
                    }
                    .buttonStyle(CinemaPillButtonStyle(isPrimary: season.seasonNumber == selectedSeasonNumber))
                    .focused($focusedField, equals: .season(season.seasonNumber))
                }
            }

            if let season = activeSeason {
                ScrollView(.horizontal, showsIndicators: false) {
                    LazyHStack(spacing: 28) {
                        ForEach(season.episodes) { ep in
                            Button {
                                appState.launchPlayback(item: item, version: ep.versions.first ?? activeVersion, episode: ep, resume: ep.positionSec > 15)
                            } label: {
                                episodeCard(ep)
                            }
                            .buttonStyle(CinemaCardButtonStyle(cornerRadius: 18))
                            .focused($focusedField, equals: .episode(ep.id))
                            .contextMenu {
                                Button {
                                    appState.launchPlayback(item: item, version: ep.versions.first ?? activeVersion, episode: ep, resume: false)
                                } label: {
                                    Label("Play Episode from Start", systemImage: "play.fill")
                                }
                            }
                        }
                    }
                    .padding(.vertical, 16)
                }
            }
        }
        .focusSection()
    }

    private func episodeCard(_ episode: Episode) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            ZStack(alignment: .bottomLeading) {
                MediaArtworkSurface(url: episode.stillURL ?? item.backdropURL, seed: episode.id)
                    .frame(width: 340, height: 192)
                    .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))

                LinearGradient(colors: [.clear, .black.opacity(0.82)], startPoint: .center, endPoint: .bottom)
                    .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))

                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text(episode.episodeCode)
                            .font(.system(size: 15, weight: .bold))
                            .foregroundStyle(.white)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 4)
                            .background(Capsule().fill(CinemaTheme.accent))
                        Spacer()
                        Text(CinemaTimeFormatter.format(episode.durationSec))
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(CinemaTheme.textSecondary)
                    }
                    if episode.progressRatio > 0.02 {
                        GeometryReader { geo in
                            ZStack(alignment: .leading) {
                                Capsule().fill(Color.white.opacity(0.24))
                                Capsule().fill(CinemaTheme.accent).frame(width: geo.size.width * episode.progressRatio)
                            }
                        }
                        .frame(height: 5)
                    }
                }
                .padding(14)
            }

            Text(episode.title)
                .font(.system(size: 21, weight: .semibold))
                .foregroundStyle(CinemaTheme.textPrimary)
                .lineLimit(1)
                .frame(width: 340, alignment: .leading)

            Text(episode.overview)
                .font(.system(size: 16))
                .foregroundStyle(CinemaTheme.textSecondary)
                .lineLimit(2)
                .frame(width: 340, alignment: .leading)
        }
    }

    private var technicalSpecSection: some View {
        HStack(spacing: 40) {
            specColumn(title: "Source", value: "\(item.sourceName) (\(item.sourceKind.displayName))")
            specColumn(title: "Video", value: "\(activeVersion?.videoMetadata.videoCodec ?? "HEVC") · \(activeVersion?.videoMetadata.dynamicRange.rawValue ?? "SDR")")
            specColumn(title: "Audio", value: "\(activeVersion?.videoMetadata.audioCodec ?? "AAC") \(activeVersion?.videoMetadata.audioChannels ?? "")")
            specColumn(title: "Subtitles", value: item.subtitleTracks.isEmpty ? "Embedded / Auto" : "\(item.subtitleTracks.count) tracks")
        }
        .padding(24)
        .background(
            RoundedRectangle(cornerRadius: 20, style: .continuous)
                .fill(CinemaTheme.glassFill)
                .overlay(RoundedRectangle(cornerRadius: 20).strokeBorder(CinemaTheme.glassBorder, lineWidth: 1))
        )
    }

    private func specColumn(title: String, value: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title.uppercased())
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(CinemaTheme.textMuted)
            Text(value)
                .font(.system(size: 20, weight: .medium))
                .foregroundStyle(CinemaTheme.textPrimary)
        }
    }

    private func specBadge(_ text: String, highlight: Bool) -> some View {
        Text(text)
            .font(.system(size: 17, weight: .bold))
            .foregroundStyle(.white)
            .padding(.horizontal, 14)
            .padding(.vertical, 6)
            .background(Capsule().fill(highlight ? CinemaTheme.accent : CinemaTheme.glassFill))
    }

    @ViewBuilder
    private var detailContextMenu: some View {
        Button {
            appState.markWatched(item, watched: !item.watched)
        } label: {
            Label(item.watched ? "Mark Unwatched" : "Mark Watched", systemImage: "checkmark.circle")
        }

        if item.isInContinueWatching {
            Button(role: .destructive) {
                appState.removeFromContinueWatching(item)
            } label: {
                Label("Remove from Continue Watching", systemImage: "xmark.circle")
            }
        }
    }
}
