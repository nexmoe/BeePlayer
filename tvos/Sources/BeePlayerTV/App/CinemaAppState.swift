import BeePlayerCore
import Combine
import Foundation
import SwiftUI

#if canImport(UIKit)
import UIKit
#endif

public struct PlaybackLaunchRequest: Identifiable, Equatable {
    public let id = UUID()
    public let item: MediaItem
    public let version: MediaVersion
    public let episode: Episode?
    public let nextEpisode: Episode?
    public let startPositionSec: Double
}

@MainActor
public final class CinemaAppState: ObservableObject {
    // Navigation & Single-Window Layering
    @Published public var selectedDestination: CinemaDestination = .home
    @Published public var selectedHomeTab: HomeFilterTab = .all
    @Published public var selectedDetailItem: MediaItem?
    @Published public var activePlayback: PlaybackLaunchRequest?
    @Published public var isRailExpanded: Bool = false

    // Media Catalog & Sources
    @Published public var sources: [MediaSource] = []
    @Published public var mediaItems: [MediaItem] = []
    @Published public var spotlightFocusedItemID: String?
    @Published public var librarySearchText: String = ""
    @Published public var isRefreshingLibrary: Bool = false

    // Sync & Persistence
    @Published public var settings: CinemaSettings = CinemaSettings()
    @Published public private(set) var syncStatus = SyncV2Status()
    @Published public private(set) var syncSetupError: String?
    @Published public private(set) var sourceStatusMessage: String?
    public var isSyncing: Bool { syncStatus.syncing }
    @Published public var pendingRiskyChange: PendingRiskySettingChange?

    public let focusMemory = FocusMemoryStore()
    public let keychain = KeychainCredentialStore()
    public let cloudRecovery = CloudKitRecoveryStore()
    public let deviceID: String

    let cloudKitBackend = AppleCloudKitSyncV2Backend(
        containerIdentifier: Bundle.main.object(forInfoDictionaryKey: "BeePlayerCloudKitContainer") as? String
    )
    private var syncEngine: SyncV2Engine?
    private var syncStatusTask: Task<Void, Never>?
    private var bootstrapComplete = false
    private var syncForegroundActive = false
    private var projectedIndexes: [String: SyncV2Checkpoint] = [:]
    private var previousPreferences: [String: SyncV2Value] = [:]
    private var playbackSnapshot: (key: String, position: Double, duration: Double)?
    private var activeLocalNowPlaying: CinemaSyncProjection.NowPlaying?
    private let localStorageKeyAccount = "beeplayer.sync.v2.storage_key"
    private var rollbackTimer: Timer?

    public init() {
        self.deviceID = keychain.stableDeviceID()
        self.mediaItems = Self.cinemaSampleCatalog()
        self.spotlightFocusedItemID = mediaItems.first?.id
        Task {
            await bootstrapPersistentState()
        }
    }

    // MARK: - Derived Shelves

    public var continueWatchingItems: [MediaItem] {
        mediaItems
            .filter { $0.isInContinueWatching }
            .sorted { a, b in
                if a.isPlaying != b.isPlaying { return a.isPlaying }
                if a.isPlaying && b.isPlaying {
                    return (a.playingUpdatedAt ?? .distantPast) > (b.playingUpdatedAt ?? .distantPast)
                }
                return (a.lastPlayedAt ?? .distantPast) > (b.lastPlayedAt ?? .distantPast)
            }
    }

    public var spotlightItems: [MediaItem] {
        let filtered = filteredMedia(for: selectedHomeTab)
        let pool = filtered.isEmpty ? mediaItems : filtered
        return Array(pool.prefix(6))
    }

    public var activeBackdropItem: MediaItem? {
        if let id = spotlightFocusedItemID, let match = mediaItems.first(where: { $0.id == id }) {
            return match
        }
        return continueWatchingItems.first ?? spotlightItems.first ?? mediaItems.first
    }

    public func filteredMedia(for tab: HomeFilterTab) -> [MediaItem] {
        switch tab {
        case .all:
            return mediaItems
        case .movies:
            return mediaItems.filter { $0.kind == .movie }
        case .series:
            return mediaItems.filter { $0.kind == .series || $0.kind == .episode }
        case .favorites:
            return mediaItems.filter { $0.isFavorite }
        case .recent:
            return mediaItems.sorted { ($0.lastPlayedAt ?? .distantPast) > ($1.lastPlayedAt ?? .distantPast) }
        }
    }

    public var searchedLibraryItems: [MediaItem] {
        let query = librarySearchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !query.isEmpty else { return mediaItems }
        return mediaItems.filter { item in
            item.title.lowercased().contains(query) ||
                item.subtitle.lowercased().contains(query) ||
                item.searchTokens.lowercased().contains(query) ||
                item.genres.contains(where: { $0.lowercased().contains(query) }) ||
                Self.matchesInitials(item.title, query: query)
        }
    }

    // MARK: - Bootstrap & Zero-Data-Loss Recovery

    public func bootstrapPersistentState() async {
        let restored = await cloudRecovery.restore(allowCloudKit: false)
        if let restored {
            sources = restored.sources
            settings = restored.settings
        }
        settings.syncV2Domains = .all
        previousPreferences = CinemaSyncProjection.preferences(settings)
        do {
            let storageKey: Data
            if let saved = keychain.loadData(account: localStorageKeyAccount) { storageKey = saved }
            else {
                storageKey = try SyncV2Crypto.generateRecoveryKey()
                try keychain.saveData(storageKey, account: localStorageKeyAccount)
            }
            let folder = try FileManager.default.url(for: .cachesDirectory, in: .userDomainMask,
                                                      appropriateFor: nil, create: true)
            let engine = try BeeSyncClient.makeCloudSyncV2Engine(
                backend: cloudKitBackend,
                device: SyncV2Device(deviceID: deviceID, name: UIDevice.current.name,
                                     appVersion: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String),
                fileURL: folder.appendingPathComponent("BeePlayer/sync-v2.state"), localStorageKey: storageKey,
                legacyMasterKey: keychain.loadData(account: "beeplayer.sync.v2.recovery_key"),
                filter: { CinemaSyncProjection.filter($0) }
            )
            syncEngine = engine
            await engine.setAutomaticScheduling(settings.autoCloudSync)
            try await migrateLocalState(restored?.syncState, into: engine)
            await applySyncCatalog()
            let lastSyncedAt = await engine.status.lastSyncedAt
            syncStatusTask = Task { [weak self] in
                var previousSync = lastSyncedAt
                var wasSyncing = false
                var needsCredentialBackfill = true
                for await status in await engine.statuses() {
                    guard let self else { return }
                    self.syncStatus = status
                    if !status.syncing && (wasSyncing || previousSync != status.lastSyncedAt) {
                        await self.applySyncCatalog(refreshChangedSources: true)
                    }
                    if needsCredentialBackfill && !status.syncing && previousSync != status.lastSyncedAt {
                        needsCredentialBackfill = false
                        for source in self.sources {
                            let secret = self.keychain.loadCodable(SourceSecret.self, account: self.secretAccount(for: source.id))
                            await self.queueSourceCredential(source, secret: secret ?? SourceSecret(), onlyIfMissing: true)
                        }
                    }
                    previousSync = status.lastSyncedAt
                    wasSyncing = status.syncing
                }
            }
        } catch {
            syncSetupError = error.localizedDescription
        }
        bootstrapComplete = true
        persistState(captureSettings: false)
        await syncEngine?.setForeground(syncForegroundActive)
        if settings.autoCloudSync { await syncEngine?.schedule(.launch) }
        await refreshAllSources(automatic: true)
    }

    private func migrateLocalState(_ legacy: LocalSyncState?, into engine: SyncV2Engine) async throws {
        guard !UserDefaults.standard.bool(forKey: "beeplayer.sync.v2.migrated") else { return }
        for source in sources {
            try await engine.record(domain: .library, kind: "sources", entityKey: source.id,
                                    payload: CinemaSyncProjection.sourcePayload(source), onlyIfMissing: true)
        }
        for old in legacy?.records.values.map({ $0 }) ?? [] {
            let key = CinemaSyncProjection.portableMediaKey(old.key)
            switch old.kind {
            case BeeSyncConstants.kindWatch:
                let payload = try old.watch.map { try SyncV2Value(encoding: $0) }
                try await engine.record(domain: .playback, kind: "watch_progress", entityKey: key,
                                        payload: old.isDeleted ? nil : payload, deleted: old.isDeleted, onlyIfMissing: true)
            case BeeSyncConstants.kindFavorite:
                try await engine.record(domain: .playback, kind: "favorites", entityKey: key,
                                        deleted: old.isDeleted, onlyIfMissing: true)
            case BeeSyncConstants.kindSource where old.isDeleted:
                try await engine.record(domain: .library, kind: "sources", entityKey: old.key,
                                        deleted: true, onlyIfMissing: true)
            default: break
            }
        }
        UserDefaults.standard.set(true, forKey: "beeplayer.sync.v2.migrated")
    }

    public func persistState(captureSettings: Bool = true) {
        guard bootstrapComplete else { return }
        let backup = TVPersistentBackup(sources: sources, syncState: LocalSyncState(), settings: settings)
        let before = previousPreferences
        let after = CinemaSyncProjection.preferences(settings)
        previousPreferences = after
        updateTopShelfSnapshots()
        Task {
            await cloudRecovery.persist(backup, pushToCloudKit: false)
            if captureSettings {
                let edits = after.filter { before[$0.key] != $0.value }
                for (key, value) in edits {
                    await recordSyncEdit(domain: .settings, kind: "preference", key: key, payload: value)
                }
            }
        }
    }

    // MARK: - Playback & Context Actions

    public func launchPlayback(item: MediaItem, version: MediaVersion? = nil, episode: Episode? = nil, resume: Bool = true) {
        let chosenVersion: MediaVersion
        if let version {
            chosenVersion = version
        } else if let epVersion = episode?.versions.first {
            chosenVersion = epVersion
        } else if let primary = item.primaryVersion {
            chosenVersion = primary
        } else {
            return
        }

        let startPos: Double = if resume {
            episode?.positionSec ?? item.positionSec
        } else {
            0
        }

        let nextEp = resolveNextEpisode(for: item, current: episode)
        activePlayback = PlaybackLaunchRequest(
            item: item,
            version: chosenVersion,
            episode: episode,
            nextEpisode: nextEp,
            startPositionSec: startPos
        )
    }

    public func updatePlaybackSnapshot(mediaKey: String, positionSec: Double, durationSec: Double) {
        guard positionSec.isFinite, durationSec.isFinite else { return }
        playbackSnapshot = (mediaKey, max(0, positionSec), max(0, durationSec))
    }

    public func setActivePlaybackPlaying(item: MediaItem, episode: Episode?, playing: Bool,
                                         positionSec: Double, durationSec: Double) {
        let rawKey = episode?.mediaKey ?? item.mediaKey
        let portableKey = CinemaSyncProjection.portableMediaKey(rawKey)
        let nowMS = Int64(Date().timeIntervalSince1970 * 1_000)
        #if canImport(UIKit)
        let deviceName = UIDevice.current.name
        #else
        let deviceName = "Apple TV"
        #endif
        if playing {
            let np = CinemaSyncProjection.NowPlaying(
                deviceID: deviceID,
                deviceName: deviceName,
                platform: "tvos",
                mediaKey: portableKey,
                mediaID: item.id,
                episodeID: episode?.id,
                title: item.title,
                positionSec: max(0, positionSec.isFinite ? positionSec : 0),
                durationSec: max(0, durationSec.isFinite ? durationSec : 0),
                updatedAt: nowMS
            )
            if activeLocalNowPlaying?.mediaKey == np.mediaKey && activeLocalNowPlaying?.episodeID == np.episodeID {
                return
            }
            activeLocalNowPlaying = np
            Task {
                if item.sourceID != "sample-cinema", let payload = try? SyncV2Value(encoding: np) {
                    await recordSyncEdit(domain: .playback, kind: "now_playing", key: deviceID,
                                         payload: payload, event: .start)
                }
                await applySyncCatalog()
            }
        } else {
            guard activeLocalNowPlaying != nil else { return }
            activeLocalNowPlaying = nil
            Task {
                await recordSyncEdit(domain: .playback, kind: "now_playing", key: deviceID,
                                     deleted: true, event: .stop)
                await applySyncCatalog()
            }
        }
    }

    public func recordPlaybackProgress(mediaKey: String, positionSec: Double, durationSec: Double,
                                       event: SyncV2Engine.Event = .stop) {
        if (event == .stop || event == .episodeChange), playbackSnapshot?.key == mediaKey { playbackSnapshot = nil }
        if event == .stop || event == .episodeChange || event == .background,
           activeLocalNowPlaying != nil {
            activeLocalNowPlaying = nil
            Task {
                await recordSyncEdit(domain: .playback, kind: "now_playing", key: deviceID,
                                     deleted: true, event: event)
            }
        }
        guard positionSec.isFinite, durationSec.isFinite, positionSec > 1 else { return }
        let watched = durationSec > 0 && positionSec / durationSec >= 0.96
        updateLocalWatch(mediaKey: mediaKey, position: positionSec, duration: durationSec, watched: watched)
        Task {
            await queueWatch(mediaKey: mediaKey, position: positionSec, duration: durationSec, watched: watched, event: event)
        }
    }

    private func updateLocalWatch(mediaKey: String, position: Double, duration: Double, watched: Bool) {
        if let index = mediaItems.firstIndex(where: { $0.mediaKey == mediaKey }) {
            mediaItems[index].positionSec = position
            if duration > 0 { mediaItems[index].durationSec = duration }
            mediaItems[index].watched = watched
            mediaItems[index].lastPlayedAt = Date()
            if selectedDetailItem?.id == mediaItems[index].id { selectedDetailItem = mediaItems[index] }
        }
    }

    private func queueWatch(mediaKey: String, position: Double, duration: Double, watched: Bool,
                            event: SyncV2Engine.Event) async {
        guard let item = mediaItems.first(where: { $0.mediaKey == mediaKey || $0.seasons.contains { season in
            season.episodes.contains { $0.mediaKey == mediaKey }
        } }), item.sourceID != "sample-cinema", !item.sourceKind.hasServerCatalog else { return }
        let watch = SyncWatchValue(positionSec: position, durationSec: duration, watched: watched,
                                   lastPlayedAt: Int64(Date().timeIntervalSince1970 * 1_000_000))
        if let payload = try? SyncV2Value(encoding: watch) {
            await recordSyncEdit(domain: .playback, kind: "watch_progress", key: CinemaSyncProjection.portableMediaKey(mediaKey),
                                 payload: payload, event: event)
        }
        await applySyncCatalog()
    }

    public func markWatched(_ item: MediaItem, watched: Bool) {
        let position = watched ? item.durationSec : 0
        updateLocalWatch(mediaKey: item.mediaKey, position: position, duration: item.durationSec, watched: watched)
        Task { await queueWatch(mediaKey: item.mediaKey, position: position, duration: item.durationSec, watched: watched, event: .localEdit) }
    }

    public func removeFromContinueWatching(_ item: MediaItem) {
        updateLocalWatch(mediaKey: item.mediaKey, position: 0, duration: item.durationSec, watched: false)
        guard item.sourceID != "sample-cinema", !item.sourceKind.hasServerCatalog else { return }
        Task {
            await recordSyncEdit(domain: .playback, kind: "watch_progress",
                                 key: CinemaSyncProjection.portableMediaKey(item.mediaKey), deleted: true)
        }
    }

    public func toggleFavorite(_ item: MediaItem) {
        guard let index = mediaItems.firstIndex(where: { $0.id == item.id }) else { return }
        mediaItems[index].isFavorite.toggle()
        let favorite = mediaItems[index].isFavorite
        if selectedDetailItem?.id == item.id { selectedDetailItem = mediaItems[index] }
        guard item.sourceID != "sample-cinema" else { return }
        Task {
            await recordSyncEdit(domain: .playback, kind: "favorites", key: CinemaSyncProjection.portableMediaKey(item.mediaKey),
                                 deleted: !favorite)
        }
    }

    // MARK: - Deep Link Handling (Top Shelf `beeplayer://play/...`)

    public func handleDeepLink(_ url: URL) {
        guard let link = BeeDeepLink.parse(url) else { return }
        switch link {
        case .play(let itemID, let mediaKey, let resume):
            if let item = mediaItems.first(where: { $0.id == itemID || (mediaKey != nil && $0.mediaKey == mediaKey) }) {
                launchPlayback(item: item, resume: resume)
            }
        case .detail(let itemID):
            if let item = mediaItems.first(where: { $0.id == itemID }) {
                selectedDestination = .home
                selectedDetailItem = item
            }
        case .openURL(let streamURL):
            if let item = try? HTTPStreamClient.makeMediaItem(from: streamURL.absoluteString) {
                mediaItems.insert(item, at: 0)
                launchPlayback(item: item, resume: false)
            }
        }
    }

    // MARK: - Media Sources & Sync

    public func addSource(_ source: MediaSource, secret: SourceSecret) {
        if let idx = sources.firstIndex(where: { $0.id == source.id }) {
            sources[idx] = source
        } else {
            sources.append(source)
        }
        try? keychain.saveCodable(secret, account: secretAccount(for: source.id))
        Task {
            await recordSyncEdit(domain: .library, kind: "sources", key: source.id, payload: CinemaSyncProjection.sourcePayload(source))
            await queueSourceCredential(source, secret: secret)
            persistState(captureSettings: false)
            await refreshSource(source)
        }
    }

    public func removeSource(_ source: MediaSource) {
        sources.removeAll { $0.id == source.id }
        keychain.delete(account: secretAccount(for: source.id))
        mediaItems.removeAll { $0.sourceID == source.id }
        projectedIndexes.removeValue(forKey: source.id)
        Task {
            await recordSyncEdit(domain: .library, kind: "sources", key: source.id, deleted: true)
            await recordSyncEdit(domain: .secrets, kind: "credential", key: "source:" + source.id, deleted: true)
            persistState(captureSettings: false)
        }
    }

    public func refreshAllSources(automatic: Bool = false) async {
        guard !isRefreshingLibrary else { return }
        isRefreshingLibrary = true
        sourceStatusMessage = nil
        await syncEngine?.beginLibraryScan()
        for source in sources where source.scanEnabled {
            if automatic && settings.syncV2DesktopScanOnly && source.kind.usesPortableIndex { continue }
            await refreshSource(source)
        }
        await syncEngine?.endLibraryScan()
        isRefreshingLibrary = false
        updateTopShelfSnapshots()
    }

    public func refreshSource(_ source: MediaSource) async {
        let secret = keychain.loadCodable(SourceSecret.self, account: secretAccount(for: source.id)) ?? SourceSecret()
        do {
            var fetched: [MediaItem] = []
            switch source.kind {
            case .jellyfin, .emby:
                let client = try JellyfinEmbyClient(source: source, accessToken: secret.accessToken ?? "", deviceID: deviceID)
                let resume = (try? await client.listResumeItems()) ?? []
                let items = try await client.listItems(parentID: source.libraryID)
                var merged = resume
                let seen = Set(resume.map(\.id))
                merged.append(contentsOf: items.filter { !seen.contains($0.id) })
                fetched = merged
            case .plex:
                let client = try PlexClient(source: source, token: secret.accessToken ?? "", clientID: deviceID)
                let onDeck = (try? await client.listOnDeck()) ?? []
                let sections = (try? await client.listSections()) ?? []
                var all = onDeck
                var seen = Set(onDeck.map(\.id))
                for section in sections.prefix(3) {
                    if let sectionItems = try? await client.listSectionItems(sectionKey: section.id) {
                        for item in sectionItems where !seen.contains(item.id) {
                            seen.insert(item.id)
                            all.append(item)
                        }
                    }
                }
                fetched = all
            case .webdav:
                let client = try WebDAVClient(
                    endpoint: source.endpoint,
                    username: source.username,
                    password: secret.password,
                    bearerToken: secret.accessToken
                )
                let entries = try await client.listDirectory(source.prefix ?? "/")
                let videoExts = Set(["mkv", "mp4", "mov", "m4v", "ts", "webm", "avi", "m3u8"])
                fetched = entries.compactMap { entry -> MediaItem? in
                    guard !entry.isDirectory else { return nil }
                    let ext = (entry.path as NSString).pathExtension.lowercased()
                    guard videoExts.contains(ext) else { return nil }
                    let root = URL(string: source.endpoint)?.path ?? ""
                    let path = self.relativeIndexPath(entry.path, root: root)
                    let version = MediaVersion(
                        id: CinemaSyncProjection.mediaKey(sourceID: source.id, path: path),
                        label: ext.uppercased(),
                        streamURL: client.streamURL(for: path),
                        headers: client.authHeaders(),
                        fileSizeBytes: entry.contentLength
                    )
                    return MediaItem(
                        id: "\(source.id):\(entry.path)",
                        mediaKey: version.id,
                        sourceID: source.id,
                        sourceName: source.name,
                        sourceKind: .webdav,
                        kind: .video,
                        title: (entry.displayName as NSString).deletingPathExtension,
                        subtitle: source.name,
                        versions: [version]
                    )
                }
            case .s3:
                let client = try S3Client(
                    endpoint: source.endpoint,
                    bucket: source.bucket ?? "",
                    region: source.region ?? "auto",
                    accessKey: secret.accessKeyID ?? "",
                    secretKey: secret.secretAccessKey ?? "",
                    sessionToken: secret.sessionToken,
                    forcePathStyle: source.forcePathStyle
                )
                let entries = try await client.listFiles(in: source.prefix ?? "/")
                let videoExts = Set(["mkv", "mp4", "mov", "m4v", "ts", "webm", "m3u8"])
                fetched = entries.compactMap { entry -> MediaItem? in
                    guard !entry.isDirectory else { return nil }
                    let ext = (entry.path as NSString).pathExtension.lowercased()
                    guard videoExts.contains(ext) else { return nil }
                    let name = (entry.path as NSString).lastPathComponent
                    let path = self.relativeIndexPath(entry.path, root: source.prefix ?? "")
                    let version = MediaVersion(
                        id: CinemaSyncProjection.mediaKey(sourceID: source.id, path: path),
                        label: ext.uppercased(),
                        streamURL: client.objectURL(key: entry.path)
                    )
                    return MediaItem(
                        id: "\(source.id):\(entry.path)",
                        mediaKey: version.id,
                        sourceID: source.id,
                        sourceName: source.name,
                        sourceKind: .s3,
                        kind: .video,
                        title: (name as NSString).deletingPathExtension,
                        subtitle: source.name,
                        versions: [version]
                    )
                }
            case .http:
                let item = try HTTPStreamClient.makeMediaItem(from: source.endpoint, title: source.name, sourceID: source.id)
                fetched = [item]
            case .smb, .ftp, .sftp, .nfs:
                return
            }

            guard sources.contains(where: { $0.id == source.id }) else { return }
            if !fetched.isEmpty, projectedIndexes[source.id] == nil {
                mediaItems.removeAll { $0.sourceID == source.id || $0.sourceID == "sample-cinema" }
                mediaItems.append(contentsOf: fetched)
                await applySyncCatalog()
            }
        } catch {
            sourceStatusMessage = "Source \(source.name): \(error.localizedDescription)"
        }
    }

    // MARK: - iCloud Sync v2

    private func recordSyncEdit(domain: SyncV2Domain, kind: String, key: String, payload: SyncV2Value? = nil,
                                deleted: Bool = false, event: SyncV2Engine.Event = .localEdit) async {
        guard let syncEngine else { return }
        do {
            let changed = try await syncEngine.record(domain: domain, kind: kind, entityKey: key, payload: payload, deleted: deleted)
            if changed && event != .background && settings.autoCloudSync {
                await syncEngine.schedule(event)
            }
        } catch { syncSetupError = error.localizedDescription }
    }

    public func performCloudSync() async {
        guard settings.autoCloudSync, let syncEngine else { return }
        syncSetupError = nil
        try? await syncEngine.syncNow()
    }

    public func setSyncForeground(_ active: Bool) {
        guard syncForegroundActive != active else { return }
        syncForegroundActive = active
        Task {
            guard bootstrapComplete, syncForegroundActive == active, let syncEngine else { return }
            await syncEngine.setForeground(active)
            if active && syncForegroundActive && settings.autoCloudSync {
                await syncEngine.schedule(.foreground)
            }
        }
    }

    public func syncBackground() async {
        guard bootstrapComplete else { return }
        if !syncForegroundActive { await syncEngine?.setForeground(false) }
        if activeLocalNowPlaying != nil {
            activeLocalNowPlaying = nil
            await recordSyncEdit(domain: .playback, kind: "now_playing", key: deviceID,
                                 deleted: true, event: .background)
        }
        if let snapshot = playbackSnapshot {
            let watched = snapshot.duration > 0 && snapshot.position / snapshot.duration >= 0.96
            if snapshot.position > 1 {
                await queueWatch(mediaKey: snapshot.key, position: snapshot.position,
                                 duration: snapshot.duration, watched: watched, event: .background)
            }
        }
        persistState()
        if settings.autoCloudSync { try? await syncEngine?.pushPending() }
    }

    func syncRemoteNotification() async -> Bool {
        guard bootstrapComplete, settings.autoCloudSync, let syncEngine else { return false }
        do {
            try await syncEngine.pullRemote()
            return true
        } catch { return false }
    }

    public func setAutomaticSync(_ enabled: Bool) {
        settings.autoCloudSync = enabled
        persistState(captureSettings: false)
        Task {
            await syncEngine?.setAutomaticScheduling(enabled)
            if enabled { await syncEngine?.schedule(.launch) }
        }
    }

    private func queueSourceCredential(_ source: MediaSource, secret: SourceSecret, onlyIfMissing: Bool = false) async {
        guard let syncEngine else { return }
        do {
            guard let payload = try CinemaSyncProjection.credentialPayload(username: source.username, secret: secret) else { return }
            let changed = try await syncEngine.record(domain: .secrets, kind: "credential", entityKey: "source:" + source.id,
                                                      payload: payload, onlyIfMissing: onlyIfMissing)
            if changed, settings.autoCloudSync { await syncEngine.schedule(.localEdit) }
        } catch { syncSetupError = error.localizedDescription }
    }

    // MARK: - High-Risk Setting 10-Second Auto-Rollback

    public func proposeHighRiskSettingChange(
        title: String,
        description: String,
        mutate: (inout CinemaSettings) -> Void
    ) {
        let previous = settings
        var proposed = settings
        mutate(&proposed)
        guard proposed != previous else { return }

        settings = proposed
        rollbackTimer?.invalidate()
        pendingRiskyChange = PendingRiskySettingChange(
            title: title,
            description: description,
            remainingSeconds: 10,
            previousSettings: previous,
            proposedSettings: proposed
        )

        rollbackTimer = Timer.scheduledTimer(withTimeInterval: 1.0, repeats: true) { [weak self] _ in
            Task { @MainActor in
                guard let self else { return }
                guard var pending = self.pendingRiskyChange else {
                    self.rollbackTimer?.invalidate()
                    return
                }
                if pending.tick() {
                    self.revertHighRiskSettingChange()
                } else {
                    self.pendingRiskyChange = pending
                }
            }
        }
    }

    public func confirmHighRiskSettingChange() {
        rollbackTimer?.invalidate()
        rollbackTimer = nil
        pendingRiskyChange = nil
        persistState()
    }

    public func revertHighRiskSettingChange() {
        rollbackTimer?.invalidate()
        rollbackTimer = nil
        if let pending = pendingRiskyChange {
            settings = pending.previousSettings
        }
        pendingRiskyChange = nil
    }

    // MARK: - Helpers

    private func secretAccount(for sourceID: String) -> String {
        "beeplayer.source.secret.\(sourceID)"
    }

    private func applySyncCatalog(refreshChangedSources: Bool = false) async {
        guard let syncEngine else { return }
        let (records, checkpoints) = await syncEngine.catalogSnapshot()
        let beforeSources = sources
        var sourcesNeedingRefresh: Set<String> = []
        for op in records where op.domain == .library && op.kind == "sources" {
            let local = sources.first(where: { $0.id == op.entityKey })
            if op.deleted {
                sources.removeAll { $0.id == op.entityKey }
                mediaItems.removeAll { $0.sourceID == op.entityKey }
                projectedIndexes.removeValue(forKey: op.entityKey)
                keychain.delete(account: secretAccount(for: op.entityKey))
            } else if let source = CinemaSyncProjection.source(from: op, preserving: local), source != local {
                sources.removeAll { $0.id == source.id }
                sources.append(source)
                sourcesNeedingRefresh.insert(source.id)
            }
        }
        for op in records where op.domain == .secrets && op.entityKey.hasPrefix("source:") {
            let id = String(op.entityKey.dropFirst("source:".count))
            guard let index = sources.firstIndex(where: { $0.id == id }) else { continue }
            let account = secretAccount(for: id)
            if op.deleted {
                if keychain.loadData(account: account) != nil || sources[index].username != nil {
                    keychain.delete(account: account)
                    sources[index].username = nil
                    sourcesNeedingRefresh.insert(id)
                }
            } else if let result = CinemaSyncProjection.credential(from: op),
                      keychain.loadCodable(SourceSecret.self, account: account) != result.secret || sources[index].username != result.username {
                do {
                    try keychain.saveCodable(result.secret, account: account)
                    sources[index].username = result.username
                    sourcesNeedingRefresh.insert(id)
                } catch { syncSetupError = error.localizedDescription }
            }
        }
        // Each checkpoint replaces the file inventory for only its own source.
        for checkpoint in checkpoints {
            guard checkpoint.data != nil,
                  let source = sources.first(where: { $0.id == checkpoint.sourceID }), !source.kind.hasServerCatalog,
                  projectedIndexes[source.id] != checkpoint || sourcesNeedingRefresh.contains(source.id) else { continue }
            let indexed = indexedItems(checkpoint, source: source)
            projectedIndexes[source.id] = checkpoint
            mediaItems.removeAll { $0.sourceID == source.id || (!indexed.isEmpty && $0.sourceID == "sample-cinema") }
            mediaItems.append(contentsOf: indexed)
        }
        let watch = Dictionary(uniqueKeysWithValues: records.filter { $0.domain == .playback && $0.kind == "watch_progress" }
            .map { ($0.entityKey, $0) })
        let favorites = Dictionary(uniqueKeysWithValues: records.filter { $0.domain == .playback && $0.kind == "favorites" }
            .map { ($0.entityKey, !$0.deleted) })
        let now = Date()
        let deviceNames = Dictionary(uniqueKeysWithValues: syncStatus.devices.map { ($0.deviceId, $0.name) })
        var activeSessions: [CinemaSyncProjection.NowPlaying] = []
        if let local = activeLocalNowPlaying {
            activeSessions.append(local)
        }
        for op in records where op.domain == .playback && op.kind == "now_playing" && !op.deleted && op.entityKey != deviceID {
            if var np = CinemaSyncProjection.nowPlaying(from: op), np.isFresh(now: now) {
                if np.deviceName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    np.deviceName = deviceNames[np.deviceID] ?? np.platform ?? np.deviceID
                }
                activeSessions.append(np)
            }
        }
        activeSessions.sort { lhs, rhs in
            if (lhs.deviceID == deviceID) != (rhs.deviceID == deviceID) { return lhs.deviceID == deviceID }
            return lhs.updatedAt > rhs.updatedAt
        }
        for index in mediaItems.indices {
            let key = CinemaSyncProjection.portableMediaKey(mediaItems[index].mediaKey)
            if let op = watch[key], !mediaItems[index].sourceKind.hasServerCatalog {
                if op.deleted {
                    mediaItems[index].positionSec = 0
                    mediaItems[index].watched = false
                    mediaItems[index].lastPlayedAt = nil
                } else if let value = op.payload?.object {
                    mediaItems[index].positionSec = value["position_sec"]?.number ?? 0
                    if let duration = value["duration_sec"]?.number, duration > 0 { mediaItems[index].durationSec = duration }
                    mediaItems[index].watched = value["watched"]?.bool ?? false
                    if let played = value["last_played_at"]?.number, played > 0 {
                        mediaItems[index].lastPlayedAt = Date(timeIntervalSince1970: played / 1_000_000)
                    }
                }
            }
            if let favorite = favorites[key] ?? favorites[mediaItems[index].id] { mediaItems[index].isFavorite = favorite }
            let episodeKeys = Set(mediaItems[index].seasons.flatMap(\.episodes).map { CinemaSyncProjection.portableMediaKey($0.mediaKey) })
            let episodeIDs = Set(mediaItems[index].seasons.flatMap(\.episodes).map(\.id))
            var matchedDevices: [String] = []
            var latestPlaying: Date? = nil
            for sess in activeSessions {
                let matches = sess.mediaKey == key ||
                    episodeKeys.contains(sess.mediaKey) ||
                    (sess.episodeID.map { episodeIDs.contains($0) } ?? false) ||
                    (sess.episodeID == nil && sess.mediaID == mediaItems[index].id)
                guard matches else { continue }
                let label = sess.deviceName.trimmingCharacters(in: .whitespacesAndNewlines)
                if !label.isEmpty && !matchedDevices.contains(label) {
                    matchedDevices.append(label)
                }
                let updated = Date(timeIntervalSince1970: Double(sess.updatedAt) / 1_000.0)
                if latestPlaying == nil || updated > latestPlaying! {
                    latestPlaying = updated
                }
            }
            mediaItems[index].playingDevices = matchedDevices
            mediaItems[index].playingUpdatedAt = latestPlaying
            if !mediaItems[index].seasons.isEmpty {
                var item = mediaItems[index]
                for season in item.seasons.indices {
                    for index in item.seasons[season].episodes.indices {
                        var episode = item.seasons[season].episodes[index]
                        guard let op = watch[episode.mediaKey] else { continue }
                        episode.positionSec = op.deleted ? 0 : op.payload?.object?["position_sec"]?.number ?? 0
                        episode.watched = !op.deleted && op.payload?.object?["watched"]?.bool == true
                        item.seasons[season].episodes[index] = episode
                    }
                }
                mediaItems[index] = item
            }
        }
        if let detail = selectedDetailItem { selectedDetailItem = mediaItems.first(where: { $0.id == detail.id }) }
        let beforeSettings = settings
        for op in records where op.domain == .settings && op.kind == "preference" {
            CinemaSyncProjection.applyPreference(op, to: &settings)
        }
        if beforeSources != sources || beforeSettings != settings { persistState(captureSettings: false) }
        else { updateTopShelfSnapshots() }
        if refreshChangedSources {
            for source in sources where sourcesNeedingRefresh.contains(source.id) && source.scanEnabled {
                if settings.syncV2DesktopScanOnly && source.kind.usesPortableIndex { continue }
                await refreshSource(source)
            }
        }
    }

    private func relativeIndexPath(_ path: String, root: String) -> String {
        let slashes = CharacterSet(charactersIn: "/")
        let path = path.trimmingCharacters(in: slashes)
        let root = root.trimmingCharacters(in: slashes)
        return root.isEmpty || !path.hasPrefix(root + "/") ? path : String(path.dropFirst(root.count + 1))
    }

    private func indexedItems(_ checkpoint: SyncV2Checkpoint, source: MediaSource) -> [MediaItem] {
        let secret = keychain.loadCodable(SourceSecret.self, account: secretAccount(for: source.id)) ?? SourceSecret()
        let webdav = source.kind == .webdav ? try? WebDAVClient(endpoint: source.endpoint, username: source.username,
                                                               password: secret.password, bearerToken: secret.accessToken) : nil
        let s3 = source.kind == .s3 ? try? S3Client(endpoint: source.endpoint, bucket: source.bucket ?? "",
                                                  region: source.region ?? "auto", accessKey: secret.accessKeyID ?? "",
                                                  secretKey: secret.secretAccessKey ?? "", sessionToken: secret.sessionToken,
                                                  forcePathStyle: source.forcePathStyle) : nil
        return CinemaSyncProjection.indexedItems(checkpoint, source: source) { id, path, size in
            let url: URL
            var headers: [String: String] = [:]
            if let webdav {
                url = webdav.streamURL(for: path)
                headers = webdav.authHeaders()
            } else if let s3 {
                let slashes = CharacterSet(charactersIn: "/")
                let parts = [source.prefix ?? "", path].map { $0.trimmingCharacters(in: slashes) }.filter { !$0.isEmpty }
                url = s3.objectURL(key: parts.joined(separator: "/"))
            } else {
                guard var endpoint = URLComponents(string: source.endpoint), endpoint.host != nil,
                      endpoint.scheme == source.kind.rawValue || source.kind == .http && endpoint.scheme == "https" else { return nil }
                if [.smb, .ftp, .sftp].contains(source.kind) {
                    endpoint.user = source.username
                    endpoint.password = secret.password
                }
                if source.kind != .http {
                    let parts = [endpoint.path, source.networkShare ?? "", path]
                        .map { $0.trimmingCharacters(in: CharacterSet(charactersIn: "/")) }.filter { !$0.isEmpty }
                    endpoint.path = "/" + parts.joined(separator: "/")
                }
                guard let resolved = endpoint.url else { return nil }
                url = resolved
            }
            return MediaVersion(id: id, label: (path as NSString).pathExtension.uppercased(), streamURL: url,
                                headers: headers, fileSizeBytes: size)
        }
    }

    private func resolveNextEpisode(for item: MediaItem, current: Episode?) -> Episode? {
        let allEpisodes = item.seasons.flatMap(\.episodes)
        guard !allEpisodes.isEmpty else { return nil }
        guard let current, let idx = allEpisodes.firstIndex(where: { $0.id == current.id }) else {
            return allEpisodes.count > 1 ? allEpisodes[1] : nil
        }
        let nextIdx = idx + 1
        return nextIdx < allEpisodes.count ? allEpisodes[nextIdx] : nil
    }

    private func updateTopShelfSnapshots() {
        let cont = continueWatchingItems.prefix(8).map { item in
            TopShelfItemSnapshot(
                id: item.id,
                mediaKey: item.mediaKey,
                title: item.title,
                subtitle: item.episodeCode.map { "\($0) · \(item.subtitle)" } ?? item.subtitle,
                imageURL: item.backdropURL ?? item.posterURL,
                progressRatio: item.progressRatio,
                durationSec: item.durationSec,
                positionSec: item.positionSec
            )
        }
        let feat = spotlightItems.prefix(6).map { item in
            TopShelfItemSnapshot(
                id: item.id,
                mediaKey: item.mediaKey,
                title: item.title,
                subtitle: item.subtitle,
                imageURL: item.backdropURL ?? item.posterURL,
                progressRatio: item.progressRatio,
                durationSec: item.durationSec,
                positionSec: item.positionSec
            )
        }
        TopShelfSharedStore.save(continueWatching: Array(cont), featured: Array(feat))
    }

    private static func matchesInitials(_ title: String, query: String) -> Bool {
        let initials = title
            .split(whereSeparator: { !$0.isLetter && !$0.isNumber })
            .compactMap(\.first)
            .map { String($0).lowercased() }
            .joined()
        return !initials.isEmpty && initials.hasPrefix(query)
    }

    private static func cinemaSampleCatalog() -> [MediaItem] {
        let sampleStream = URL(string: "https://devstreaming-cdn.apple.com/videos/streaming/examples/img_bipbop_adv_example_fmp4/master.m3u8")!
        let ep1 = Episode(
            id: "ep-1",
            mediaKey: "sample://cinema/orbital-s01e01",
            seasonNumber: 1,
            episodeNumber: 1,
            title: "Apogee",
            overview: "A deep-space survey vessel detects an uncataloged gravitational echo beyond Neptune.",
            durationSec: 3420,
            positionSec: 1245,
            versions: [
                MediaVersion(
                    id: "v-4k-dv",
                    label: "4K Dolby Vision · Atmos",
                    streamURL: sampleStream,
                    fileSizeBytes: 8_420_000_000,
                    videoMetadata: VideoStreamMetadata(width: 3840, height: 2160, frameRate: 23.976, dynamicRange: .dolbyVision, videoCodec: "HEVC", audioCodec: "Dolby Atmos", audioChannels: "7.1.4")
                ),
            ],
            segments: [
                MediaSegment(kind: .intro, startSec: 45, endSec: 120),
                MediaSegment(kind: .outro, startSec: 3340, endSec: 3420),
            ],
            chapters: [
                Chapter(title: "Cold Open", startSec: 0),
                Chapter(title: "Opening Titles", startSec: 45),
                Chapter(title: "Orbital Burn", startSec: 840),
                Chapter(title: "The Signal", startSec: 1920),
            ]
        )
        let ep2 = Episode(
            id: "ep-2",
            mediaKey: "sample://cinema/orbital-s01e02",
            seasonNumber: 1,
            episodeNumber: 2,
            title: "Perigee",
            overview: "Telemetry points toward a derelict relay station orbiting an icy moon.",
            durationSec: 3300,
            positionSec: 0,
            versions: ep1.versions
        )
        return [
            MediaItem(
                id: "cinema-orbital",
                mediaKey: "sample://cinema/orbital-s01e01",
                sourceID: "sample-cinema",
                sourceName: "BeePlayer Showcase",
                sourceKind: .http,
                kind: .series,
                title: "Orbital Echoes",
                subtitle: "Apogee",
                overview: "Connect your Jellyfin, Emby, Plex, WebDAV, or S3/R2 library in Sources—or resume this 4K HDR reference showcase to experience BeePlayer's Metal + MoltenVK Cinema stage.",
                year: 2026,
                rating: 8.9,
                genres: ["Sci-Fi", "Cinema Reference"],
                durationSec: 3420,
                positionSec: 1245,
                isFavorite: true,
                lastPlayedAt: Date().addingTimeInterval(-1800),
                episodeCode: "S01E01",
                searchTokens: "Orbital Echoes Sci-Fi HDR Dolby Vision",
                versions: ep1.versions,
                seasons: [Season(id: "s1", seasonNumber: 1, title: "Season 1", episodes: [ep1, ep2])],
                segments: ep1.segments,
                chapters: ep1.chapters,
                audioTracks: [
                    AudioTrack(id: 1, title: "English · Dolby Atmos", language: "eng", codec: "eac3", channels: "7.1.4"),
                    AudioTrack(id: 2, title: "Original Director Commentary", language: "eng", codec: "aac", channels: "2.0"),
                ],
                subtitleTracks: [
                    SubtitleTrack(id: 1, title: "简体中文 (ASS)", language: "zho", codec: "ass"),
                    SubtitleTrack(id: 2, title: "English (SDH)", language: "eng", codec: "srt"),
                ]
            ),
            MediaItem(
                id: "cinema-nocturne",
                mediaKey: "sample://cinema/nocturne-4k",
                sourceID: "sample-cinema",
                sourceName: "BeePlayer Showcase",
                sourceKind: .http,
                kind: .movie,
                title: "Nocturne in 24p",
                subtitle: "4K HDR10 · 23.976 fps",
                overview: "A nighttime architectural study of Tokyo and Seoul shot in native 23.976fps HDR10 to demonstrate automatic AVDisplayCriteria frame-rate and dynamic-range matching.",
                year: 2025,
                rating: 8.5,
                genres: ["Documentary", "HDR10"],
                durationSec: 5400,
                positionSec: 1620,
                lastPlayedAt: Date().addingTimeInterval(-7200),
                searchTokens: "Nocturne 24p Tokyo Seoul HDR10",
                versions: [
                    MediaVersion(
                        id: "v-nocturne-4k",
                        label: "4K HDR10 Remux",
                        streamURL: sampleStream,
                        fileSizeBytes: 24_600_000_000,
                        videoMetadata: VideoStreamMetadata(width: 3840, height: 2160, frameRate: 23.976, dynamicRange: .hdr10, videoCodec: "HEVC", audioCodec: "TrueHD", audioChannels: "7.1")
                    ),
                    MediaVersion(
                        id: "v-nocturne-1080",
                        label: "1080p SDR Compact",
                        streamURL: sampleStream,
                        fileSizeBytes: 4_100_000_000,
                        videoMetadata: VideoStreamMetadata(width: 1920, height: 1080, frameRate: 23.976, dynamicRange: .sdr, videoCodec: "H.264", audioCodec: "AAC", audioChannels: "5.1")
                    ),
                ]
            ),
            MediaItem(
                id: "cinema-solstice",
                mediaKey: "sample://cinema/solstice",
                sourceID: "sample-cinema",
                sourceName: "BeePlayer Showcase",
                sourceKind: .http,
                kind: .movie,
                title: "Winter Solstice",
                subtitle: "4K HLG · 50 fps",
                overview: "Nordic fjords illuminated by twilight aurora, mastered in HLG for OLED living-room viewing.",
                year: 2025,
                rating: 8.2,
                genres: ["Nature", "HLG"],
                durationSec: 4120,
                positionSec: 0,
                searchTokens: "Winter Solstice Nordic HLG",
                versions: [
                    MediaVersion(
                        id: "v-solstice-hlg",
                        label: "4K HLG 50fps",
                        streamURL: sampleStream,
                        fileSizeBytes: 12_800_000_000,
                        videoMetadata: VideoStreamMetadata(width: 3840, height: 2160, frameRate: 50.0, dynamicRange: .hlg, videoCodec: "HEVC", audioCodec: "EAC3", audioChannels: "5.1")
                    ),
                ]
            ),
        ]
    }
}
