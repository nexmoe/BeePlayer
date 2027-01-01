import BeePlayerCore
import Foundation
import XCTest

final class BeePlayerCoreTests: XCTestCase {

    // MARK: - BeePlayer internal/sync Protocol Tests

    func testSnapshotEnvelopeRoundTripAndChecksumVerification() throws {
        let records: [SyncRecord] = [
            SyncRecord(
                kind: BeeSyncConstants.kindWatch,
                key: "jellyfin://nas/item-42",
                updatedAt: 1_700_000_123_456,
                syncRev: 3,
                watch: SyncWatchValue(positionSec: 1245.5, durationSec: 3600.0, watched: false, lastPlayedAt: 1_700_000_123_456)
            ),
            SyncRecord(
                kind: BeeSyncConstants.kindFavorite,
                key: "jellyfin://nas/item-42",
                updatedAt: 1_700_000_123_999,
                syncRev: 1
            ),
            SyncRecord(
                kind: BeeSyncConstants.kindSource,
                key: "home-nas",
                updatedAt: 1_700_000_100_000,
                syncRev: 2,
                source: SyncSourceValue(
                    kind: "s3",
                    name: "Cloudflare R2",
                    endpoint: "https://r2.example.com",
                    config: [
                        "bucket": .string("movies"),
                        "region": .string("auto"),
                        "force_path_style": .bool(true),
                        "secretAccessKey": .string("MUST_BE_STRIPPED"),
                    ],
                    scanEnabled: true
                )
            ),
        ]

        let snap = SyncSnapshot(device: "appletv-livingroom", generation: 1, records: records)
        let encoded = try SyncCodec.encodeSnapshot(snap)
        let decoded = try SyncCodec.decodeSnapshot(encoded)

        XCTAssertEqual(decoded.version, BeeSyncConstants.snapshotVersion)
        XCTAssertEqual(decoded.device, "appletv-livingroom")
        XCTAssertEqual(decoded.generation, 1)
        XCTAssertEqual(decoded.records.count, 3)

        // Private keys such as secretAccessKey must never leave the device
        let srcRecord = try XCTUnwrap(decoded.records.first(where: { $0.kind == BeeSyncConstants.kindSource }))
        XCTAssertEqual(srcRecord.source?.config?["bucket"], .string("movies"))
        XCTAssertNil(srcRecord.source?.config?["secretAccessKey"])

        // Tampering with payload must fail SHA-256 verification
        var tampered = String(decoding: encoded, as: UTF8.self)
        tampered = tampered.replacingOccurrences(of: "Cloudflare R2", with: "Tampered Name")
        XCTAssertThrowsError(try SyncCodec.decodeSnapshot(Data(tampered.utf8))) { error in
            XCTAssertEqual(error as? BeeSyncError, .invalidChecksum)
        }
    }

    func testAlternatingSlotSyncBetweenTwoDevices() async throws {
        let storage = InMemorySyncStorage()
        let macClient = try BeeSyncClient(deviceID: "mac-studio")
        let tvClient = try BeeSyncClient(deviceID: "appletv-4k")

        await macClient.recordWatchProgress(
            mediaKey: "plex://srv/100",
            positionSec: 900,
            durationSec: 5400,
            watched: false,
            now: Date(timeIntervalSince1970: 1_700_000_100)
        )
        let macRun = try await macClient.sync(storage: storage, folder: "/sync")
        XCTAssertEqual(macRun.publishedGeneration, 1)

        let filesAfterMac = await storage.allFiles()
        XCTAssertNotNil(filesAfterMac["/sync/beeplayer-sync-mac-studio.1.json"])

        // Apple TV syncs and receives mac-studio's progress
        let tvRun1 = try await tvClient.sync(storage: storage, folder: "/sync")
        XCTAssertEqual(tvRun1.mergedRecordCount, 1)
        XCTAssertEqual(tvRun1.publishedGeneration, 1)

        let tvState1 = await tvClient.currentState()
        let mergedWatch = tvState1.records[LocalSyncState.compositeKey(kind: BeeSyncConstants.kindWatch, key: "plex://srv/100")]
        XCTAssertEqual(mergedWatch?.watch?.positionSec, 900)

        // Apple TV advances watch progress and writes alternating slot .0.json (generation 2)
        await tvClient.recordWatchProgress(
            mediaKey: "plex://srv/100",
            positionSec: 1850,
            durationSec: 5400,
            watched: false,
            now: Date(timeIntervalSince1970: 1_700_000_200)
        )
        let tvRun2 = try await tvClient.sync(storage: storage, folder: "/sync")
        XCTAssertEqual(tvRun2.publishedGeneration, 2)
        let filesAfterTV2 = await storage.allFiles()
        XCTAssertNotNil(filesAfterTV2["/sync/beeplayer-sync-appletv-4k.0.json"])

        // Mac syncs again and picks up Apple TV's newer timestamp
        _ = try await macClient.sync(storage: storage, folder: "/sync")
        let macState = await macClient.currentState()
        let updated = macState.records[LocalSyncState.compositeKey(kind: BeeSyncConstants.kindWatch, key: "plex://srv/100")]
        XCTAssertEqual(updated?.watch?.positionSec, 1850)
    }

    // MARK: - Media Server Clients Tests

    func testPlexBestConnectionRanking() {
        let server = PlexServerResource(
            name: "Home Plex",
            clientIdentifier: "srv-1",
            accessToken: "tok",
            owned: true,
            connections: [
                PlexConnection(protocolName: "https", address: "relay.plex.direct", uri: "https://relay.plex.direct:443", port: 443, local: false, relay: true),
                PlexConnection(protocolName: "http", address: "192.168.1.50", uri: "http://192.168.1.50:32400", port: 32400, local: true, relay: false),
                PlexConnection(protocolName: "https", address: "192-168-1-50.plex.direct", uri: "https://192-168-1-50.plex.direct:32400", port: 32400, local: true, relay: false),
                PlexConnection(protocolName: "https", address: "public.example.com", uri: "https://public.example.com:32400", port: 32400, local: false, relay: false),
            ]
        )
        XCTAssertEqual(PlexClient.bestConnectionURL(for: server), "https://192-168-1-50.plex.direct:32400")
    }

    func testWebDAVPropfindXMLParsing() {
        let xml = """
        <?xml version="1.0" encoding="utf-8"?>
        <D:multistatus xmlns:D="DAV:">
          <D:response>
            <D:href>/movies/</D:href>
            <D:propstat><D:prop><D:displayname>movies</D:displayname><D:resourcetype><D:collection/></D:resourcetype></D:prop></D:propstat>
          </D:response>
          <D:response>
            <D:href>/movies/Blade%20Runner%202049.mkv</D:href>
            <D:propstat><D:prop><D:displayname>Blade Runner 2049.mkv</D:displayname><D:getcontentlength>18432000000</D:getcontentlength></D:prop></D:propstat>
          </D:response>
        </D:multistatus>
        """
        let entries = WebDAVClient.parsePropfindXML(Data(xml.utf8), requestedFolderPath: "/movies")
        XCTAssertEqual(entries.count, 1)
        XCTAssertEqual(entries.first?.displayName, "Blade Runner 2049.mkv")
        XCTAssertEqual(entries.first?.contentLength, 18_432_000_000)
        XCTAssertFalse(entries.first?.isDirectory ?? true)
    }

    func testAWSSigV4SigningHeaders() {
        var req = URLRequest(url: URL(string: "https://r2.example.com/media/beeplayer-sync-appletv.1.json")!)
        req.httpMethod = "GET"
        let fixedDate = Date(timeIntervalSince1970: 1_700_000_000)
        AWSSigV4Signer.sign(
            request: &req,
            region: "auto",
            accessKey: "AKIAEXAMPLE",
            secretKey: "SECRETEXAMPLE",
            now: fixedDate
        )
        let auth = req.value(forHTTPHeaderField: "Authorization") ?? ""
        XCTAssertTrue(auth.hasPrefix("AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/20231114/auto/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature="))
        XCTAssertEqual(req.value(forHTTPHeaderField: "X-Amz-Content-Sha256"), AWSSigV4Signer.emptySHA256)
    }

    // MARK: - TV Remote UX State Machine Tests

    func testProgressiveSeekTapAndHoldAcceleration() {
        var engine = ProgressiveSeekEngine()
        XCTAssertEqual(engine.tap(.forward, currentPosition: 100, duration: 1000), 110)
        XCTAssertEqual(engine.tap(.forward, currentPosition: 100, duration: 1000), 120)
        XCTAssertEqual(engine.state.accumulatedDeltaSec, 20)
        XCTAssertEqual(engine.commit(), 120)
        XCTAssertFalse(engine.state.isPreviewing)

        engine.beginHold(.forward, currentPosition: 100)
        _ = engine.advanceHold(dt: 0.5, currentPosition: 100, duration: 1000)
        XCTAssertEqual(engine.state.holdSpeedMultiplier, 2)
        _ = engine.advanceHold(dt: 1.0, currentPosition: 100, duration: 1000)
        XCTAssertEqual(engine.state.holdSpeedMultiplier, 5)
        _ = engine.advanceHold(dt: 1.5, currentPosition: 100, duration: 1000)
        XCTAssertEqual(engine.state.holdSpeedMultiplier, 15)
        _ = engine.advanceHold(dt: 2.0, currentPosition: 100, duration: 1000)
        XCTAssertEqual(engine.state.holdSpeedMultiplier, 30)
    }

    func testBackPressGuardAndDeepLinksAndRollback() {
        var guardState = BackConfirmGuard(windowSec: 1.5)
        let t0 = Date(timeIntervalSince1970: 1000)
        XCTAssertEqual(guardState.registerBackPress(at: t0), .showConfirmPrompt)
        XCTAssertEqual(guardState.registerBackPress(at: t0.addingTimeInterval(2.0)), .showConfirmPrompt)
        XCTAssertEqual(guardState.registerBackPress(at: t0.addingTimeInterval(2.8)), .exitConfirmed)

        let link = BeeDeepLink.parse(URL(string: "beeplayer://play/cinema-orbital?mediaKey=sample%3A%2F%2F1&resume=1")!)
        XCTAssertEqual(link, .play(itemID: "cinema-orbital", mediaKey: "sample://1", resume: true))

        var pending = PendingRiskySettingChange(
            title: "HDR",
            description: "Confirm",
            remainingSeconds: 2,
            previousSettings: CinemaSettings(),
            proposedSettings: CinemaSettings()
        )
        XCTAssertFalse(pending.tick())
        XCTAssertTrue(pending.tick())
    }
}
