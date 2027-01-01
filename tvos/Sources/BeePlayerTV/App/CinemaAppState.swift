import BeePlayerCore
import Combine
import Foundation
import Network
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
    @Published public var syncStatusMessage: String = "Ready"
    @Published public var lastSyncedAt: Date?
    @Published public var isSyncing: Bool = false
    @Published public var pendingRiskyChange: PendingRiskySettingChange?

    // LAN QR Pairing Server
    @Published public var pairingURLString: String?
    @Published public var pairingStatusMessage: String = ""

    public let focusMemory = FocusMemoryStore()
    public let keychain = KeychainCredentialStore()
    public let cloudRecovery = CloudKitRecoveryStore()
    public let deviceID: String

    private var syncClient: BeeSyncClient?
    private var rollbackTimer: Timer?
    private var pairingListener: NWListener?

    public init() {
        self.deviceID = keychain.stableDeviceID()
        self.syncClient = try? BeeSyncClient(deviceID: deviceID)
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
            .sorted { ($0.lastPlayedAt ?? .distantPast) > ($1.lastPlayedAt ?? .distantPast) }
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
        if let restored = await cloudRecovery.restore(allowCloudKit: settings.cloudKitBackupEnabled) {
            self.sources = restored.sources
            self.settings = restored.settings
            if let client = syncClient {
                await client.replaceState(restored.syncState)
                applySyncStateToCatalog(restored.syncState)
            }
            self.syncStatusMessage = "Recovered \(restored.sources.count) sources from Keychain/iCloud"
        }
        updateTopShelfSnapshots()
        if !sources.isEmpty {
            await refreshAllSources()
        }
        if settings.autoCloudSync, settings.syncSourceID != nil {
            await performCloudSync()
        }
    }

    public func persistState() {
        Task {
            let syncState = await syncClient?.currentState() ?? LocalSyncState()
            let backup = TVPersistentBackup(sources: sources, syncState: syncState, settings: settings)
            await cloudRecovery.persist(backup, pushToCloudKit: settings.cloudKitBackupEnabled)
            updateTopShelfSnapshots()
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

    public func recordPlaybackProgress(mediaKey: String, positionSec: Double, durationSec: Double) {
        let watched = durationSec > 0 && (positionSec / durationSec) >= 0.96
        if let idx = mediaItems.firstIndex(where: { $0.mediaKey == mediaKey }) {
            mediaItems[idx].positionSec = positionSec
            if durationSec > 0 {
                mediaItems[idx].durationSec = durationSec
            }
            mediaItems[idx].watched = watched
            mediaItems[idx].lastPlayedAt = Date()
        }
        Task {
            await syncClient?.recordWatchProgress(
                mediaKey: mediaKey,
                positionSec: positionSec,
                durationSec: durationSec,
                watched: watched
            )
            persistState()
        }
    }

    public func markWatched(_ item: MediaItem, watched: Bool) {
        guard let idx = mediaItems.firstIndex(where: { $0.id == item.id }) else { return }
        mediaItems[idx].watched = watched
        mediaItems[idx].positionSec = watched ? mediaItems[idx].durationSec : 0
        mediaItems[idx].lastPlayedAt = Date()
        if selectedDetailItem?.id == item.id {
            selectedDetailItem = mediaItems[idx]
        }
        Task {
            await syncClient?.recordWatchProgress(
                mediaKey: item.mediaKey,
                positionSec: mediaItems[idx].positionSec,
                durationSec: mediaItems[idx].durationSec,
                watched: watched
            )
            persistState()
        }
    }

    public func removeFromContinueWatching(_ item: MediaItem) {
        guard let idx = mediaItems.firstIndex(where: { $0.id == item.id }) else { return }
        mediaItems[idx].positionSec = 0
        mediaItems[idx].watched = false
        if selectedDetailItem?.id == item.id {
            selectedDetailItem = mediaItems[idx]
        }
        Task {
            await syncClient?.recordWatchProgress(
                mediaKey: item.mediaKey,
                positionSec: 0,
                durationSec: mediaItems[idx].durationSec,
                watched: false
            )
            persistState()
        }
    }

    public func toggleFavorite(_ item: MediaItem) {
        guard let idx = mediaItems.firstIndex(where: { $0.id == item.id }) else { return }
        mediaItems[idx].isFavorite.toggle()
        let fav = mediaItems[idx].isFavorite
        if selectedDetailItem?.id == item.id {
            selectedDetailItem = mediaItems[idx]
        }
        Task {
            await syncClient?.recordFavorite(mediaKey: item.mediaKey, isFavorite: fav)
            persistState()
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
            await syncClient?.recordSource(source, deleted: false)
            persistState()
            await refreshSource(source)
        }
    }

    public func removeSource(_ source: MediaSource) {
        sources.removeAll { $0.id == source.id }
        keychain.delete(account: secretAccount(for: source.id))
        mediaItems.removeAll { $0.sourceID == source.id }
        Task {
            await syncClient?.recordSource(source, deleted: true)
            persistState()
        }
    }

    public func refreshAllSources() async {
        isRefreshingLibrary = true
        defer { isRefreshingLibrary = false }
        for source in sources where source.scanEnabled {
            await refreshSource(source)
        }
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
                    let version = MediaVersion(
                        id: "\(source.id):\(entry.path)",
                        label: ext.uppercased(),
                        streamURL: client.streamURL(for: entry.path),
                        headers: client.authHeaders(),
                        fileSizeBytes: entry.contentLength
                    )
                    return MediaItem(
                        id: "\(source.id):\(entry.path)",
                        mediaKey: "webdav://\(source.id)\(entry.path)",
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
                    let version = MediaVersion(
                        id: "\(source.id):\(entry.path)",
                        label: ext.uppercased(),
                        streamURL: client.objectURL(key: entry.path)
                    )
                    return MediaItem(
                        id: "\(source.id):\(entry.path)",
                        mediaKey: "s3://\(source.id)\(entry.path)",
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
            }

            if !fetched.isEmpty {
                mediaItems.removeAll { $0.sourceID == source.id || $0.sourceID == "sample-cinema" }
                mediaItems.append(contentsOf: fetched)
                if let state = await syncClient?.currentState() {
                    applySyncStateToCatalog(state)
                }
            }
        } catch {
            syncStatusMessage = "Source \(source.name): \(error.localizedDescription)"
        }
    }

    public func performCloudSync() async {
        guard let syncClient else { return }
        guard let syncSourceID = settings.syncSourceID,
              let source = sources.first(where: { $0.id == syncSourceID })
        else {
            syncStatusMessage = "Select a WebDAV or S3/R2 source for BeePlayer Cloud Sync"
            return
        }
        let secret = keychain.loadCodable(SourceSecret.self, account: secretAccount(for: source.id)) ?? SourceSecret()
        isSyncing = true
        defer { isSyncing = false }

        do {
            let backend: SyncStorageBackend
            switch source.kind {
            case .webdav:
                backend = try WebDAVClient(
                    endpoint: source.endpoint,
                    username: source.username,
                    password: secret.password,
                    bearerToken: secret.accessToken
                )
            case .s3:
                backend = try S3Client(
                    endpoint: source.endpoint,
                    bucket: source.bucket ?? "",
                    region: source.region ?? "auto",
                    accessKey: secret.accessKeyID ?? "",
                    secretKey: secret.secretAccessKey ?? "",
                    sessionToken: secret.sessionToken,
                    forcePathStyle: source.forcePathStyle
                )
            default:
                throw BeeSyncError.storageNotConfigured
            }
            let folder = (settings.syncSnapshotPath as NSString).deletingLastPathComponent
            let result = try await syncClient.sync(storage: backend, folder: folder.isEmpty ? "/" : folder)
            let updatedState = await syncClient.currentState()
            applySyncStateToCatalog(updatedState)
            lastSyncedAt = result.syncedAt
            syncStatusMessage = "Synced \(result.mergedRecordCount) records across \(max(1, result.deviceCount)) devices"
            persistState()
        } catch {
            syncStatusMessage = "Sync failed: \(error.localizedDescription)"
        }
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

    // MARK: - LAN QR Pairing Local HTTP Receiver

    public func startLANPairingServer() {
        stopLANPairingServer()
        let port = NWEndpoint.Port(rawValue: 28765)!
        do {
            let listener = try NWListener(using: .tcp, on: port)
            listener.newConnectionHandler = { [weak self] connection in
                connection.start(queue: .global(qos: .userInitiated))
                connection.receive(minimumIncompleteLength: 1, maximumLength: 65_536) { data, _, _, _ in
                    guard let data, let raw = String(data: data, encoding: .utf8) else {
                        connection.cancel()
                        return
                    }
                    if raw.hasPrefix("POST /pair"), let bodyRange = raw.range(of: "\r\n\r\n") {
                        let jsonBody = Data(raw[bodyRange.upperBound...].utf8)
                        if let payload = try? JSONDecoder().decode(LANPairingSubmission.self, from: jsonBody) {
                            let appStateRef = self
                            Task { @MainActor in
                                appStateRef?.applyLANPairing(payload)
                            }
                            let okResp = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n{\"ok\":true}"
                            connection.send(content: Data(okResp.utf8), completion: .contentProcessed { _ in connection.cancel() })
                            return
                        }
                    }
                    let html = Self.lanPairingHTMLPage()
                    let resp = "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nConnection: close\r\n\r\n\(html)"
                    connection.send(content: Data(resp.utf8), completion: .contentProcessed { _ in connection.cancel() })
                }
            }
            listener.start(queue: .global(qos: .userInitiated))
            pairingListener = listener
            let ip = Self.localLANIPAddress() ?? "appletv.local"
            pairingURLString = "http://\(ip):28765/"
            pairingStatusMessage = "Scan with your phone on the same Wi-Fi to add a server or stream URL."
        } catch {
            pairingStatusMessage = "Could not start LAN pairing server: \(error.localizedDescription)"
        }
    }

    public func stopLANPairingServer() {
        pairingListener?.cancel()
        pairingListener = nil
    }

    private func applyLANPairing(_ payload: LANPairingSubmission) {
        let sourceID = "\(payload.kind.rawValue)-\(UUID().uuidString.prefix(6).lowercased())"
        let source = MediaSource(
            id: sourceID,
            kind: payload.kind,
            name: payload.name.isEmpty ? payload.kind.displayName : payload.name,
            endpoint: payload.endpoint,
            username: payload.username,
            bucket: payload.bucket,
            region: payload.region
        )
        let secret = SourceSecret(
            accessToken: payload.token,
            password: payload.password,
            accessKeyID: payload.accessKeyID,
            secretAccessKey: payload.secretAccessKey
        )
        addSource(source, secret: secret)
        pairingStatusMessage = "Added \(source.name) (\(source.kind.displayName)) from phone!"
    }

    // MARK: - Helpers

    private func secretAccount(for sourceID: String) -> String {
        "beeplayer.source.secret.\(sourceID)"
    }

    private func applySyncStateToCatalog(_ state: LocalSyncState) {
        for record in state.records.values {
            switch record.kind {
            case BeeSyncConstants.kindWatch:
                guard let watch = record.watch, !record.isDeleted else { continue }
                if let idx = mediaItems.firstIndex(where: { $0.mediaKey == record.key }) {
                    mediaItems[idx].positionSec = watch.positionSec
                    if watch.durationSec > 0 {
                        mediaItems[idx].durationSec = watch.durationSec
                    }
                    mediaItems[idx].watched = watch.watched
                    if watch.lastPlayedAt > 0 {
                        mediaItems[idx].lastPlayedAt = Date(timeIntervalSince1970: Double(watch.lastPlayedAt) / 1_000_000.0)
                    }
                }
            case BeeSyncConstants.kindFavorite:
                if let idx = mediaItems.firstIndex(where: { $0.mediaKey == record.key }) {
                    mediaItems[idx].isFavorite = !record.isDeleted
                }
            case BeeSyncConstants.kindSource:
                if record.isDeleted {
                    sources.removeAll { $0.id == record.key }
                } else if let srcVal = record.source,
                          let kind = MediaSourceKind(rawValue: srcVal.kind)
                {
                    if !sources.contains(where: { $0.id == record.key }) {
                        sources.append(
                            MediaSource(
                                id: record.key,
                                kind: kind,
                                name: srcVal.name,
                                endpoint: srcVal.endpoint ?? "",
                                libraryID: srcVal.config?["library_id"]?.stringValue ?? srcVal.config?["libraryId"]?.stringValue,
                                bucket: srcVal.config?["bucket"]?.stringValue,
                                region: srcVal.config?["region"]?.stringValue,
                                prefix: srcVal.config?["prefix"]?.stringValue,
                                forcePathStyle: srcVal.config?["force_path_style"]?.boolValue ?? false,
                                scanEnabled: srcVal.scanEnabled
                            )
                        )
                    }
                }
            default:
                break
            }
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

    private static func localLANIPAddress() -> String? {
        var address: String?
        var ifaddr: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&ifaddr) == 0, let firstAddr = ifaddr else { return nil }
        defer { freeifaddrs(ifaddr) }
        for ptr in sequence(first: firstAddr, next: { $0.pointee.ifa_next }) {
            let flags = Int32(ptr.pointee.ifa_flags)
            let addr = ptr.pointee.ifa_addr.pointee
            if (flags & (IFF_UP | IFF_RUNNING | IFF_LOOPBACK)) == (IFF_UP | IFF_RUNNING),
               addr.sa_family == UInt8(AF_INET)
            {
                var hostname = [CChar](repeating: 0, count: Int(NI_MAXHOST))
                if getnameinfo(
                    ptr.pointee.ifa_addr,
                    socklen_t(addr.sa_len),
                    &hostname,
                    socklen_t(hostname.count),
                    nil,
                    0,
                    NI_NUMERICHOST
                ) == 0 {
                    let ip = String(cString: hostname)
                    if !ip.hasPrefix("169.254.") {
                        address = ip
                        break
                    }
                }
            }
        }
        return address
    }

    private static func lanPairingHTMLPage() -> String {
        """
        <!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1">
        <title>BeePlayer Apple TV Pairing</title>
        <style>body{background:#0B0C10;color:#fff;font-family:-apple-system,sans-serif;padding:24px;max-width:480px;margin:auto}
        input,select,button{width:100%;padding:12px;margin:8px 0;border-radius:10px;border:1px solid #333;background:#16181E;color:#fff}
        button{background:#5393FF;border:none;font-weight:600}</style></head><body>
        <h2>Pair Media Source to Apple TV</h2>
        <select id="kind"><option value="jellyfin">Jellyfin</option><option value="emby">Emby</option><option value="plex">Plex</option><option value="webdav">WebDAV</option><option value="s3">S3 / R2</option><option value="http">HTTP Stream</option></select>
        <input id="name" placeholder="Display Name (e.g. Home NAS)">
        <input id="endpoint" placeholder="Server or Stream URL (https://...)">
        <input id="username" placeholder="Username (optional)">
        <input id="password" type="password" placeholder="Password (optional)">
        <input id="token" placeholder="API Token / Access Token (optional)">
        <button onclick="send()">Send to Apple TV</button><p id="msg"></p>
        <script>async function send(){const r=await fetch('/pair',{method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({kind:kind.value,name:name.value,endpoint:endpoint.value,username:username.value||null,password:password.value||null,token:token.value||null})});
        msg.textContent=r.ok?'Sent to Apple TV!':'Failed';}</script></body></html>
        """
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
