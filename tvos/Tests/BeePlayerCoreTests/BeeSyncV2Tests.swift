import Foundation
import os
import XCTest
@testable import BeePlayerCore

final class BeeSyncV2Tests: XCTestCase {
    private struct Golden: Decodable {
        struct Clock: Decodable {
            let encoded: String
            let logical: UInt16
            let nodeID: String
            let physicalMS: UInt64
            enum CodingKeys: String, CodingKey {
                case encoded, logical, nodeID = "node_id", physicalMS = "physical_ms"
            }
        }

        struct Recovery: Decodable {
            let formatted: String
            let raw: Data
            enum CodingKeys: String, CodingKey { case formatted, raw = "raw_b64" }
        }

        struct Password: Decodable {
            let iterations: Int
            let passphrase: String
            let salt: Data
            let master: Data
            enum CodingKeys: String, CodingKey { case iterations, passphrase, salt = "salt_b64", master = "master_key_b64" }
        }

        struct HKDF: Decodable {
            let master: Data
            let salt: Data
            let enc: Data
            let secrets: Data
            let meta: Data
            enum CodingKeys: String, CodingKey {
                case master = "master_key_b64", salt = "vault_salt_b64", enc = "enc_key_b64",
                     secrets = "secrets_key_b64", meta = "meta_key_b64"
            }
        }

        struct Envelope: Decodable {
            let aad: String
            let domain: SyncV2Domain
            let envelope: SyncV2Envelope
            let id: String
            let kind: String
            let salt: Data
            let nonce: Data
            let plaintext: Data
            let preEncryption: Data
            let vaultID: String
            let vaultSalt: Data
            enum CodingKeys: String, CodingKey {
                case aad, domain, envelope, id, kind, salt = "msg_salt_b64", nonce = "nonce_b64",
                     plaintext = "plaintext_b64", preEncryption = "pre_encryption_b64",
                     vaultID = "vault_id", vaultSalt = "vault_salt_b64"
            }
        }

        let version: Int
        let clocks: [Clock]
        let recovery: Recovery
        let pbkdf2: [Password]
        let hkdf: HKDF
        let envelopes: [Envelope]
        enum CodingKeys: String, CodingKey {
            case version, clocks = "hlc_ordered", recovery = "recovery_key", pbkdf2, hkdf, envelopes
        }
    }

    private func golden() throws -> Golden {
        var directory = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        while true {
            let file = directory.appendingPathComponent("internal/syncv2/testdata/sync_v2_golden.json")
            if FileManager.default.fileExists(atPath: file.path) {
                return try JSONDecoder().decode(Golden.self, from: Data(contentsOf: file))
            }
            let parent = directory.deletingLastPathComponent()
            if parent.path == directory.path { throw CocoaError(.fileNoSuchFile) }
            directory = parent
        }
    }

    func testGoGoldenHLCAndKeys() throws {
        let vectors = try golden()
        XCTAssertEqual(vectors.version, 2)
        let ordered = try vectors.clocks.map { vector in
            let clock = SyncV2HLC(physicalMS: vector.physicalMS, logical: vector.logical, nodeID: vector.nodeID)
            XCTAssertEqual(clock.description, vector.encoded)
            XCTAssertEqual(try SyncV2HLC(parsing: vector.encoded), clock)
            let wire = try JSONEncoder().encode(clock)
            XCTAssertEqual(String(decoding: wire, as: UTF8.self), "\"\(vector.encoded)\"")
            XCTAssertEqual(try JSONDecoder().decode(SyncV2HLC.self, from: wire), clock)
            return clock
        }
        XCTAssertEqual(ordered.reversed().sorted(), ordered)
        XCTAssertEqual(ordered.map(\.description).sorted(), ordered.map(\.description))
        for (a, b) in zip(ordered, ordered.dropFirst()) { XCTAssertLessThan(a, b) }
        XCTAssertThrowsError(try SyncV2HLC(parsing: "0000018BCFE56800-0000-mac-1"))
        XCTAssertThrowsError(try SyncV2HLC(parsing: "0000018bcfe56800-0000-_mac"))
        XCTAssertEqual(SyncV2Crypto.formatRecoveryKey(vectors.recovery.raw), vectors.recovery.formatted)
        XCTAssertEqual(try SyncV2Crypto.parseRecoveryKey(vectors.recovery.formatted), vectors.recovery.raw)
        XCTAssertEqual(try SyncV2Crypto.parseRecoveryKey(vectors.recovery.formatted.lowercased()), vectors.recovery.raw)
        XCTAssertEqual(try SyncV2Crypto.parseRecoveryKey(SyncV2Crypto.formatRecoveryKey(SyncV2Crypto.generateRecoveryKey())).count, 32)
        XCTAssertThrowsError(try SyncV2Crypto.parseRecoveryKey(vectors.recovery.formatted + "="))
        for vector in vectors.pbkdf2 {
            XCTAssertEqual(try SyncV2Crypto.deriveMasterKey(passphrase: vector.passphrase, salt: vector.salt,
                                                           iterations: vector.iterations), vector.master)
        }
        let keys = try SyncV2Crypto.deriveSubkeys(masterKey: vectors.hkdf.master, vaultSalt: vectors.hkdf.salt)
        XCTAssertEqual(keys.encKey, vectors.hkdf.enc)
        XCTAssertEqual(keys.secretsKey, vectors.hkdf.secrets)
        XCTAssertEqual(keys.metaKey, vectors.hkdf.meta)
    }

    func testGoGoldenEnvelopesDecryptAndReseal() throws {
        let vectors = try golden()
        XCTAssertEqual(vectors.envelopes.map(\.id), ["batch_small", "batch_large", "batch_secrets"])
        for vector in vectors.envelopes {
            let keys = try SyncV2Crypto.deriveSubkeys(masterKey: vectors.hkdf.master, vaultSalt: vector.vaultSalt)
            XCTAssertEqual(String(decoding: vector.envelope.aad, as: UTF8.self), vector.aad)
            XCTAssertEqual(try SyncV2Crypto.openEnvelope(keys: keys, vector.envelope), vector.plaintext)
            let stored = try SyncV2Crypto.openStoredBody(keys: keys, vector.envelope)
            XCTAssertEqual(stored, vector.preEncryption)
            switch vector.id {
            case "batch_large":
                XCTAssertEqual(try SyncV2Crypto.zlibDecompress(vector.preEncryption), vector.plaintext)
            case "batch_secrets":
                XCTAssertEqual(try SyncV2Crypto.padSecrets(vector.plaintext), vector.preEncryption)
                XCTAssertEqual(vector.preEncryption.count, 256)
            default: XCTAssertEqual(vector.preEncryption, vector.plaintext)
            }
            let resealed = try SyncV2Crypto.sealEnvelope(
                keys: keys, vaultID: vector.vaultID, domain: vector.domain, kind: vector.kind, id: vector.id,
                plaintext: vector.plaintext, random: { count in
                    XCTAssertEqual(count, 28)
                    return vector.salt + vector.nonce
                }, compressedRepresentation: vector.envelope.comp == "zlib" ? stored : nil
            )
            XCTAssertEqual(resealed, vector.envelope)
            XCTAssertEqual(try SyncV2Crypto.decode64(resealed.ct), try SyncV2Crypto.decode64(vector.envelope.ct))
            var edited = resealed
            edited.id += "_tampered"
            XCTAssertThrowsError(try SyncV2Crypto.openEnvelope(keys: keys, edited))
        }
    }

    func testNativeZlibStreamWithMultiBufferOutputAndSizeLimit() throws {
        let data = Data(repeating: 0x62, count: 3_000_000)
        let compressed = try SyncV2Crypto.zlibCompress(data)
        XCTAssertEqual(compressed.first, 0x78)
        XCTAssertEqual(try SyncV2Crypto.zlibDecompress(compressed), data)
        XCTAssertEqual(try SyncV2Crypto.zlibDecompress(SyncV2Crypto.zlibCompress(Data())), Data())
        XCTAssertThrowsError(try SyncV2Crypto.zlibDecompress(compressed, maxSize: data.count - 1))
        XCTAssertThrowsError(try SyncV2Crypto.zlibDecompress(compressed.dropLast()))
        XCTAssertThrowsError(try SyncV2Crypto.zlibDecompress(compressed + Data([0])))
    }

    func testWatchRollbackAndScrapeLock() {
        func watch(_ position: Double, _ time: UInt64, watched: Bool = false, deleted: Bool = false) -> SyncV2Op {
            SyncV2Op(domain: .playback, kind: "watch_progress", entityKey: "movie",
                     hlc: SyncV2HLC(physicalMS: time, logical: 0, nodeID: "tv"),
                     deleted: deleted, payload: .object(["position_sec": .number(position), "watched": .bool(watched)]))
        }
        let old = watch(2530, 100)
        let early = watch(3, 60_100)
        XCTAssertTrue(SyncV2Merge.shouldRejectWatchRollback(old, early))
        XCTAssertFalse(SyncV2Merge.shouldApply(early, over: old))
        XCTAssertTrue(SyncV2Merge.shouldApply(old, over: early))
        XCTAssertTrue(SyncV2Merge.shouldRejectWatchRollback(watch(5, 100, watched: true), early))
        XCTAssertTrue(SyncV2Merge.shouldApply(watch(3, 60_101), over: old))
        XCTAssertTrue(SyncV2Merge.shouldApply(watch(15, 101), over: old))
        XCTAssertTrue(SyncV2Merge.shouldApply(watch(0, 101, deleted: true), over: old))
        XCTAssertTrue(SyncV2Merge.shouldApply(watch(0, 100, deleted: true), over: old))

        func item(_ time: UInt64, locked: Bool, override: Bool = false) -> SyncV2Op {
            SyncV2Op(domain: .library, kind: "media_item", entityKey: "item",
                     hlc: SyncV2HLC(physicalMS: time, logical: 0, nodeID: "tv"),
                     payload: .object(["scrape_locked": .bool(locked), "scrape_locked_override": .bool(override)]))
        }
        XCTAssertFalse(SyncV2Merge.shouldApply(item(1000, locked: false), over: item(100, locked: true)))
        XCTAssertTrue(SyncV2Merge.shouldApply(item(1000, locked: false, override: true), over: item(100, locked: true)))
        XCTAssertFalse(SyncV2Merge.shouldApply(item(100, locked: false, override: true), over: item(1000, locked: true)))
    }

    func testTwoDevicesConvergeWithTwoHoursOfClockSkewAndChunkedOutbox() async throws {
        let backend = InMemoryCloudKitSyncV2Backend()
        let transport = CloudKitSyncV2Transport(backend: backend)
        let center: UInt64 = 1_800_000_000_000
        let masterKey = try SyncV2Crypto.generateRecoveryKey()
        let early = try SyncV2Engine(transport: transport, device: .init(deviceID: "early", name: "Early"),
                                     masterKey: masterKey,
                                     wallTime: { center - 7_200_000 })
        let late = try SyncV2Engine(transport: transport, device: .init(deviceID: "late", name: "Late"),
                                    masterKey: masterKey,
                                    wallTime: { center + 7_200_000 })
        try await early.record(domain: .playback, kind: "favorites", entityKey: "shared", payload: .string("early"))
        try await early.record(domain: .playback, kind: "favorites", entityKey: "shared", payload: .string("coalesced"))
        try await late.record(domain: .playback, kind: "favorites", entityKey: "shared", payload: .string("late"))
        for index in 0..<201 {
            try await early.record(domain: .playback, kind: "favorites", entityKey: "movie-\(index)")
        }
        let pending = await early.status.pendingCount
        XCTAssertEqual(pending, 202)
        async let pushEarly: Void = early.pushPending()
        async let pushLate: Void = late.pushPending()
        _ = try await (pushEarly, pushLate)
        try await early.pullRemote()
        try await late.pullRemote()

        let left = await early.records.sorted { $0.entityKey < $1.entityKey }
        let right = await late.records.sorted { $0.entityKey < $1.entityKey }
        XCTAssertEqual(left, right)
        XCTAssertEqual(left.count, 202)
        XCTAssertEqual(left.first(where: { $0.entityKey == "shared" })?.payload, .string("late"))
        let status = await early.status
        XCTAssertTrue(status.clockDriftWarning)
        XCTAssertEqual(status.pendingCount, 0)
        let page = try await transport.pullDeltas(cursor: "", limit: 100)
        XCTAssertEqual(page.batches.map(\.opCount).sorted(), [1, 2, 200])

        var clock = try SyncV2Clock(nodeID: "early", wallTime: { center })
        let remote = SyncV2HLC(physicalMS: center + 7_200_000, logical: .max, nodeID: "late")
        let receive = clock.receive(remote)
        XCTAssertTrue(receive.clamped)
        XCTAssertEqual(receive.timestamp.physicalMS, center + 300_000)
        XCTAssertEqual(receive.timestamp.logical, 1)
        XCTAssertGreaterThan(clock.now(), receive.timestamp)
    }

    func testDefaultSyncBootstrapsAndReusesKeychainMasterKey() async throws {
        let transport = CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend())
        let keychain = KeychainCredentialStore(service: "io.beeplayer.app.syncv2.test.\(UUID())")
        let masterKeyStore = SyncV2MasterKeyStore(keychain: keychain)
        let sender = try SyncV2Engine(transport: transport, device: .init(deviceID: "sender", name: "Sender"),
                                      masterKeyStore: masterKeyStore)
        await sender.setAutomaticScheduling(false)
        let defaultStatus = await sender.status
        XCTAssertTrue(defaultStatus.encryptionEnabled)
        for domain in SyncV2Domain.allCases {
            XCTAssertTrue(CinemaSettings().syncV2Domains[domain])
            try await sender.record(domain: domain, kind: "test", entityKey: domain.rawValue, payload: .string("test"))
        }

        try await sender.syncNow()
        let manifest = try await transport.fetchManifest()
        let account = "master-key." + manifest.vaultId
        defer { keychain.delete(account: account, synchronizable: true) }
        let masterKey = try XCTUnwrap(keychain.loadData(account: account, synchronizable: true))
        XCTAssertEqual(masterKey.count, 32)
        let page = try await transport.pullDeltas(cursor: "", limit: 100)
        XCTAssertEqual(Set(page.batches.map(\.domain)), Set(SyncV2Domain.allCases))
        XCTAssertTrue(page.batches.allSatisfy { $0.envelope.enc == SyncV2Crypto.encrypted })

        let receiver = try SyncV2Engine(transport: transport, device: .init(deviceID: "receiver", name: "Receiver"),
                                        masterKeyStore: masterKeyStore)
        await receiver.setAutomaticScheduling(false)
        try await receiver.pullRemote()
        let imported = await receiver.records
        XCTAssertEqual(Set(imported.map(\.domain)), Set(SyncV2Domain.allCases))
        let devices = await receiver.status.devices
        XCTAssertEqual(Set(devices.map(\.deviceId)), ["sender", "receiver"])

        keychain.delete(account: account, synchronizable: true)
        try await receiver.record(domain: .settings, kind: "test", entityKey: "offline")
        do {
            try await receiver.pushPending()
            XCTFail("An existing vault accepted writes without its master key")
        } catch { XCTAssertEqual(error as? SyncV2Error, .encryptionRequired) }
        XCTAssertNil(keychain.loadData(account: account, synchronizable: true))

        // Exercise the account-wide entry used by clients that do not scope their Keychain entry.
        try keychain.saveData(masterKey, account: "master-key", synchronizable: true)
        defer { keychain.delete(account: "master-key", synchronizable: true) }
        try await receiver.syncNow()
        XCTAssertEqual(keychain.loadData(account: account, synchronizable: true), masterKey)
        let restoredStatus = await receiver.status
        XCTAssertEqual(restoredStatus.pendingCount, 0)
    }

    func testSecretsRequireAnEncryptedVaultAndCorrectKey() async throws {
        let raw = Data("{}".utf8)
        XCTAssertThrowsError(try SyncV2Crypto.sealEnvelope(keys: nil, vaultID: "vault", domain: .secrets,
                                                          kind: "delta_batch", id: "id", plaintext: raw)) {
            XCTAssertEqual($0 as? SyncV2Error, .encryptionRequired)
        }
        var plain = try SyncV2Crypto.sealEnvelope(keys: nil, vaultID: "vault", domain: .settings,
                                                  kind: "delta_batch", id: "id", plaintext: raw)
        plain.domain = .secrets
        XCTAssertThrowsError(try SyncV2Crypto.openEnvelope(keys: nil, plain)) {
            XCTAssertEqual($0 as? SyncV2Error, .encryptionRequired)
        }
        let transport = CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend())
        let masterKey = try SyncV2Crypto.generateRecoveryKey()
        let sender = try SyncV2Engine(transport: transport, device: .init(deviceID: "sender", name: "Sender"),
                                      domains: .init([.secrets]), masterKey: masterKey)
        let emptyKeychain = KeychainCredentialStore(service: "io.beeplayer.app.syncv2.test.\(UUID())")
        let receiver = try SyncV2Engine(transport: transport, device: .init(deviceID: "receiver", name: "Receiver"),
                                        masterKeyStore: .init(keychain: emptyKeychain))
        try await sender.record(domain: .secrets, kind: "credential", entityKey: "source:one", payload: .string("value"))
        try await sender.pushPending()
        do {
            try await receiver.pullRemote()
            XCTFail("Encrypted vault opened without a Recovery Key")
        } catch { XCTAssertEqual(error as? SyncV2Error, .encryptionRequired) }
        do {
            try await receiver.configureRecoveryKey(SyncV2Crypto.generateRecoveryKey())
            XCTFail("Encrypted vault accepted the wrong Recovery Key")
        } catch { XCTAssertEqual(error as? SyncV2Error, .invalidEnvelope) }
        try await receiver.configureRecoveryKey(masterKey)
        try await receiver.setDomains(.init([.secrets]))
        try await receiver.pullRemote()
        let records = await receiver.records
        XCTAssertEqual(records.first?.payload, .string("value"))
    }

    func testOpensGoGeneratedBackup() throws {
        // ExportBackup in internal/syncv2 generated this fixture with key bytes 0 through 31.
        let file = #"""
        {"magic":"BEEBACKUP","version":2,"vault_id":"fixture_\u003c\u0026\u003e_电视","kdf":{"algorithm":"recovery-key","saltB64":"jtZ/PGLhPJVP1DbkivVd2w=="},"envelopes":[{"v":2,"vault_id":"fixture_\u003c\u0026\u003e_电视","domain":"library","kind":"backup","id":"library","enc":"aes-256-gcm-hkdf","comp":"zlib","salt":"2s8ZrYDn1i9RwGG0KMnoIQ==","nonce":"HQkX6S4eD6OMqheZ","ct":"K+nlLSAfm0+d1iU+qcOhvjEEcfiiaKtEb7sNXs5zapR8W6xrxwurb2+REcPFZMUGNHRu8TuJvExHzOAqulXVynZw"},{"v":2,"vault_id":"fixture_\u003c\u0026\u003e_电视","domain":"secrets","kind":"backup","id":"secrets","enc":"aes-256-gcm-hkdf","comp":"none","salt":"DXyKHK0MwsuB5mVAf3YFOg==","nonce":"uBa+MvzWBZlRBzQp","ct":"yF0L5B0Np5G3Rn/EGv8ezdflPzGuqhP+Lr8UIuY1rE86YjpJZdqSmAx1zsESEruv29MAUbfrlopjS8G3wpOwynNQx3u9OjU+X/fzaKVVjF2oBZINDHPcYofoqiKt4ZEtskiTOkoyVvqsHWKZBFJDu3ldmnJpT43RERdTi6Jg+k3JofbQaavySYzw2euh2y8k4Lgr4CG2LhlaF5zEx/DJmH54Ccp62Wr4MCNLFC+HCRPWqbO5UfV9RdhreD1ivLi3z9/77dbuIJoaxMYbqUxOPsBI8uHJUm+441YXoN718TicpmXKP5/Hm2MeHi8cPoLJ2vkKFpWiUKwInS40dxRMY8PWaVfsCHc/AfJXzn16ttM="}],"mac":"AUK7hfT8RjlL7o+LVYqCSJJzHA9laWckrkQBa4IGRfc="}
        """#
        let key = SyncV2Backup.KeyMaterial.recoveryKey(Data(0..<32))
        let archive = try SyncV2Backup.open(Data(file.utf8), key: key)
        XCTAssertEqual(archive.vaultID, "fixture_<&>_电视")
        let title = String(repeating: "海", count: 1600)
        XCTAssertEqual(archive.domains[.library], Data("{\"title\":\"\(title)\"}".utf8))
        XCTAssertEqual(archive.domains[.secrets], Data(#"{"token":"fixture"}"#.utf8))
    }

    func testBackupRoundTripAndOneByteTamperRejection() throws {
        let key = SyncV2Backup.KeyMaterial.recoveryKey(try SyncV2Crypto.generateRecoveryKey())
        let domains = Dictionary(uniqueKeysWithValues: SyncV2Domain.allCases.map {
            ($0, Data("{\"name\":\"\($0.rawValue)\"}".utf8))
        })
        let backup = try SyncV2Backup.export(domains: domains, key: key, vaultID: "vlt_<&>_测试")
        let archive = try SyncV2Backup.open(backup, key: key)
        XCTAssertEqual(archive.vaultID, "vlt_<&>_测试")
        XCTAssertEqual(archive.domains, domains)
        let text = String(decoding: backup, as: UTF8.self)
        XCTAssertTrue(text.hasPrefix("{\"magic\":\"BEEBACKUP\",\"version\":2,\"vault_id\":\"vlt_\\u003c\\u0026\\u003e_测试\",\"kdf\":"))
        let macStart = try XCTUnwrap(text.range(of: "\"mac\":\"")?.upperBound)
        let offset = text.utf8.distance(from: text.utf8.startIndex, to: macStart)
        var modified = backup
        modified[offset] = modified[offset] == 65 ? 66 : 65
        XCTAssertThrowsError(try SyncV2Backup.open(modified, key: key)) { XCTAssertEqual($0 as? SyncV2Error, .invalidBackup) }
        XCTAssertThrowsError(try SyncV2Backup.open(backup + Data([0x20]), key: key))
        let password = SyncV2Backup.KeyMaterial.passphrase("跨端📺")
        let withPassword = try SyncV2Backup.export(domains: domains, key: password, iterations: 1000)
        XCTAssertEqual(try SyncV2Backup.open(withPassword, key: password).domains, domains)
    }

    func testPerSourceCheckpointAndPassiveCinemaIndex() async throws {
        let backend = InMemoryCloudKitSyncV2Backend()
        let transport = CloudKitSyncV2Transport(backend: backend)
        let masterKey = try SyncV2Crypto.generateRecoveryKey()
        let sender = try SyncV2Engine(transport: transport, device: .init(deviceID: "desktop", name: "Desktop"),
                                      masterKey: masterKey)
        let receiver = try SyncV2Engine(transport: transport, device: .init(deviceID: "tv", name: "TV"),
                                        masterKey: masterKey)
        func checkpoint(_ source: String, title: String, locked: Bool) -> SyncV2Checkpoint {
            .init(domain: .library, sourceID: source, data: .object([
                "source_id": .string(source), "source_kind": .string("smb"),
                "media_items": .array([.object(["id": .string("item"), "title": .string(title), "kind": .string("movie"),
                                                 "scrape_locked": .bool(locked), "scrape_pending": .bool(true)])]),
                "episodes": .array([]),
                "media_files": .array([.object(["id": .string("file"), "item_id": .string("item"), "path": .string("/Movie.mkv")])])
            ]))
        }
        try await sender.pushLibraryCheckpoint(checkpoint("one", title: "Manual", locked: true))
        try await sender.pushLibraryCheckpoint(checkpoint("two", title: "Other source", locked: false))
        let asset = try await backend.fetchRecord(named: "ckpt-library:one")
        XCTAssertNotNil(asset.asset)
        let listed = try await backend.listRecords(of: .checkpoint)
        XCTAssertTrue(listed.allSatisfy { $0.asset == nil })
        try await receiver.pullLibraryCheckpoint(sourceID: "one")
        var installed = await receiver.libraryCheckpoints
        XCTAssertEqual(installed.map(\.sourceID), ["one"])
        try await sender.pushLibraryCheckpoint(checkpoint("one", title: "Automatic", locked: false))
        try await receiver.pullRemote()
        installed = await receiver.libraryCheckpoints
        XCTAssertEqual(Set(installed.compactMap(\.sourceID)), ["one", "two"])
        let index = try XCTUnwrap(installed.first(where: { $0.sourceID == "one" }))
        let row = index.data?.object?["media_items"]?.array?.first?.object
        XCTAssertEqual(row?["scrape_pending"], .bool(false))
        XCTAssertEqual(row?["title"], .string("Manual"))
        let source = MediaSource(id: "one", kind: .smb, name: "Server", endpoint: "smb://host/Share")
        let items = CinemaSyncProjection.indexedItems(index, source: source) { id, path, size in
            MediaVersion(id: id, label: "MKV", streamURL: URL(fileURLWithPath: path), fileSizeBytes: size)
        }
        XCTAssertEqual(items.first?.title, "Manual")
        XCTAssertEqual(items.first?.primaryVersion?.id, "file")
    }

    func testPersistenceAndDomainCursorCatchUp() async throws {
        let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().appendingPathComponent(".build/sync-v2-\(UUID().uuidString).state")
        defer { try? FileManager.default.removeItem(at: url) }
        let transport = CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend())
        let key = try SyncV2Crypto.generateRecoveryKey()
        let device = SyncV2Device(deviceID: "tv", name: "TV")
        let first = try SyncV2Engine(transport: transport, device: device, masterKey: key, fileURL: url, localStorageKey: key)
        try await first.record(domain: .settings, kind: "preference", entityKey: "secret-test-name", payload: .string("zh"))
        let bytes = try Data(contentsOf: url)
        XCTAssertNil(bytes.range(of: Data("secret-test-name".utf8)))
        let restored = try SyncV2Engine(transport: transport, device: device, masterKey: key, fileURL: url, localStorageKey: key)
        let restoredStatus = await restored.status
        XCTAssertEqual(restoredStatus.pendingCount, 1)
        try await restored.pushPending()

        let receiving = try SyncV2Engine(transport: transport, device: .init(deviceID: "mac", name: "Mac"),
                                          domains: .init([.playback]), masterKey: key)
        try await receiving.pullRemote()
        let disabled = await receiving.records
        XCTAssertTrue(disabled.isEmpty)
        try await receiving.setDomains(.init([.playback, .settings]))
        try await receiving.pullRemote()
        let enabled = await receiving.records
        XCTAssertEqual(enabled.first?.payload, .string("zh"))
    }

    func testEngineBackupRestoresProjectedState() async throws {
        let key = SyncV2Backup.KeyMaterial.recoveryKey(try SyncV2Crypto.generateRecoveryKey())
        let first = try SyncV2Engine(transport: CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend()),
                                     device: .init(deviceID: "sender", name: "Sender"),
                                     filter: { CinemaSyncProjection.filter($0) })
        let second = try SyncV2Engine(transport: CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend()),
                                      device: .init(deviceID: "tv", name: "TV"),
                                      filter: { CinemaSyncProjection.filter($0) })
        let source = MediaSource(id: "dav", kind: .webdav, name: "WebDAV", endpoint: "https://example.test/dav",
                                 username: "private-user", prefix: "movies")
        try await first.record(domain: .library, kind: "sources", entityKey: source.id,
                               payload: CinemaSyncProjection.sourcePayload(source))
        try await first.record(domain: .playback, kind: "favorites", entityKey: "movie")
        let rejectedKey = try await first.record(domain: .settings, kind: "preference", entityKey: "mcpEnabled", payload: .bool(true))
        XCTAssertFalse(rejectedKey)
        let forbiddenSource = try await first.record(domain: .library, kind: "sources", entityKey: "private",
                                                      payload: .object(["kind": .string("webdav"), "name": .string("Private"),
                                                                        "endpoint": .string("https://example.test/?token=private")]))
        XCTAssertFalse(forbiddenSource)
        let backup = try await first.exportBackup(key: key)
        try await second.importBackup(backup, key: key)
        let rows = await second.records
        XCTAssertEqual(rows.count, 2)
        let sourceRecord = try XCTUnwrap(rows.first(where: { $0.domain == .library }))
        XCTAssertEqual(CinemaSyncProjection.source(from: sourceRecord, preserving: nil)?.prefix, "movies")
        XCTAssertNil(CinemaSyncProjection.source(from: sourceRecord, preserving: nil)?.username)
        let status = await second.status
        XCTAssertEqual(status.pendingCount, 0)
    }

    func testRoutinePullWakeupAndPushUseOnlyDeltaTransportCalls() async throws {
        let (engine, transport) = try await makeCountingEngine()
        try await engine.pull()
        let cold = await transport.calls
        XCTAssertEqual(cold, [.available, .manifest, .pull(""), .register])

        try await engine.pull()
        let warm = await transport.calls
        XCTAssertEqual(Array(warm.dropFirst(cold.count)), [.pull("1")])
        XCTAssertEqual(warm.filter { $0 == .manifest }.count, 1)

        await engine.notifyWakeup()
        let nudged = await transport.calls
        XCTAssertEqual(Array(nudged.dropFirst(warm.count)), [.pull("2")])

        try await engine.record(domain: .settings, kind: "test", entityKey: "setting")
        try await engine.pushPending()
        let pushed = await transport.calls
        XCTAssertEqual(Array(pushed.dropFirst(nudged.count)), [.push])
        XCTAssertEqual(pushed.filter { $0 == .manifest }.count, 1)
    }

    func testSyncNowAndResyncRefreshManifestAndReuseRecoveredCursor() async throws {
        let (engine, transport) = try await makeCountingEngine()
        try await engine.pull()
        try await engine.syncNow()
        let manual = await transport.calls
        XCTAssertEqual(manual.filter { $0 == .manifest }.count, 2)
        XCTAssertEqual(Array(manual.suffix(3)), [.available, .manifest, .pull("1")])

        await transport.requireResyncOnNextPull()
        try await engine.pull()
        let recovered = await transport.calls
        XCTAssertEqual(Array(recovered.dropFirst(manual.count)), [.pull("2"), .manifest, .pull("")])
        XCTAssertEqual(recovered.filter { $0 == .manifest }.count, 3)

        try await engine.pull()
        let warm = await transport.calls
        XCTAssertEqual(Array(warm.dropFirst(recovered.count)), [.pull("2")])
        XCTAssertEqual(warm.filter { $0 == .manifest }.count, 3)

        try await transport.registerDevice(.init(deviceID: "mac", name: "Mac"))
        try await engine.refreshManifest()
        let refreshed = await transport.calls
        XCTAssertEqual(Array(refreshed.dropFirst(warm.count)), [.register, .available, .manifest])
        XCTAssertEqual(refreshed.filter { $0 == .manifest }.count, 4)
        let devices = await engine.status.devices
        XCTAssertEqual(Set(devices.map(\.deviceId)), ["tv", "mac"])
    }

    func testStaleCursorForcesManifestRefresh() async throws {
        let (engine, transport) = try await makeCountingEngine()
        try await engine.pull()
        await transport.requireMinimumCursorOnNextPull("2")
        try await engine.pull()
        let calls = await transport.calls
        XCTAssertEqual(Array(calls.suffix(3)), [.pull("1"), .manifest, .pull("2")])
        XCTAssertEqual(calls.filter { $0 == .manifest }.count, 2)
    }

    func testForegroundPollSkipsLibraryScansAndStopsInBackground() async throws {
        let (engine, transport) = try await makeCountingEngine(foregroundPollInterval: 0.02)
        await engine.setAutomaticScheduling(true)
        try await engine.pull()
        let initial = await transport.calls

        await engine.beginLibraryScan()
        await engine.setForeground(true)
        try await Task.sleep(for: .milliseconds(80))
        let scanning = await transport.calls
        XCTAssertEqual(scanning, initial)

        let polled = expectation(description: "foreground delta pull")
        await transport.observeNextPull { polled.fulfill() }
        await engine.endLibraryScan()
        await fulfillment(of: [polled], timeout: 2)
        await engine.setForeground(false)

        let inactive = await transport.calls
        let foregroundCalls = inactive.dropFirst(initial.count)
        XCTAssertFalse(foregroundCalls.isEmpty)
        XCTAssertTrue(foregroundCalls.allSatisfy {
            if case .pull(let cursor) = $0 { return !cursor.isEmpty }
            return false
        })
        try await Task.sleep(for: .milliseconds(80))
        let background = await transport.calls
        XCTAssertEqual(background, inactive)
    }

    func testLANWakeupTagsMatchProtocolAndFilterRejectsUnwantedAdvertisements() {
        let key = Data(0..<32)
        let keys = SyncV2Crypto.KeySet(encKey: key, secretsKey: key, metaKey: key)
        let own = LANWakeupTags(keys: keys, vaultID: "vlt_living_room", deviceID: "fixture-apple-tv")
        let peer = LANWakeupTags(keys: keys, vaultID: "vlt_living_room", deviceID: "mac")
        let secondPeer = LANWakeupTags(keys: keys, vaultID: "vlt_living_room", deviceID: "iphone")
        let otherVault = LANWakeupTags(keys: keys, vaultID: "vlt_other", deviceID: "mac")
        XCTAssertEqual(own.vaultTag, "523da7f92aa9965bf9d8a7525f25aff4")
        XCTAssertEqual(own.senderTag, "0e4b4fd60c6236b5")
        XCTAssertEqual(own.txtRecord(sequence: "1-1234abcd"),
                       Data("\u{22}v=523da7f92aa9965bf9d8a7525f25aff4\u{12}d=0e4b4fd60c6236b5\u{0c}s=1-1234abcd".utf8))
        XCTAssertEqual(BonjourLANWakeup.serviceType, "_beeplayer-sync._udp")

        func txt(_ tags: LANWakeupTags, seq: String = "1-1234abcd") -> [String: String] {
            ["v": tags.vaultTag, "d": tags.senderTag, "s": seq]
        }

        var filter = LANWakeupFilter(tags: own)
        let start = ContinuousClock.now
        XCTAssertFalse(filter.shouldTrigger(txt(otherVault), now: start))
        XCTAssertFalse(filter.shouldTrigger(txt(own), now: start))
        XCTAssertFalse(filter.shouldTrigger(txt(peer, seq: "1-1234abcg"), now: start))
        XCTAssertTrue(filter.shouldTrigger(txt(peer), now: start))
        XCTAssertFalse(filter.shouldTrigger(txt(peer, seq: "2-1234abcd"), now: start + .milliseconds(499)))
        XCTAssertFalse(filter.shouldTrigger(txt(peer), now: start + .milliseconds(500)))
        XCTAssertFalse(filter.shouldTrigger(txt(peer, seq: "2-1234abcd"), now: start + .milliseconds(500)))
        XCTAssertTrue(filter.shouldTrigger(txt(secondPeer), now: start + .milliseconds(500)))
        XCTAssertTrue(filter.shouldTrigger(txt(peer, seq: "3-1234abcd"), now: start + .seconds(1)))
        XCTAssertFalse(filter.shouldTrigger(txt(peer), now: start + .seconds(2)))
    }

    func testNudgeFiresAfterSuccessfulDeltaAndCheckpointPushes() async throws {
        let nudges = OSAllocatedUnfairLock(initialState: 0)
        let (engine, transport) = try await makeCountingEngine(onPushWakeup: { nudges.withLock { $0 += 1 } })
        try await engine.pull()
        try await engine.pushPending()
        XCTAssertEqual(nudges.withLock { $0 }, 0)

        for (index, error) in [SyncV2Error.vaultMismatch, .recordNotFound].enumerated() {
            try await engine.record(domain: .settings, kind: "test", entityKey: "setting-\(index)")
            await transport.failNextPush(with: error)
            do {
                try await engine.pushPending()
                XCTFail("The injected push failure should propagate")
            } catch let failure as SyncV2Error {
                XCTAssertEqual(failure, error)
            }
            XCTAssertEqual(nudges.withLock { $0 }, index)
            let failed = await transport.calls
            XCTAssertEqual(failed.last, .push)
            XCTAssertEqual(failed.filter { $0 == .manifest }.count, index + 1)

            try await engine.pushPending()
            let retried = await transport.calls
            XCTAssertEqual(Array(retried.dropFirst(failed.count)), [.available, .manifest, .push])
            XCTAssertEqual(nudges.withLock { $0 }, index + 1)
        }

        try await engine.pushPending()
        XCTAssertEqual(nudges.withLock { $0 }, 2)
        try await engine.pushLibraryCheckpoint(.init(domain: .library, sourceID: "movies"))
        let calls = await transport.calls
        XCTAssertEqual(calls.last, .checkpoint)
        XCTAssertEqual(nudges.withLock { $0 }, 3)
    }

    func testNowPlayingProjectionFreshnessAndBackupExclusion() async throws {
        let now = Date(timeIntervalSince1970: 1_750_000_000)
        let nowMS = Int64(now.timeIntervalSince1970 * 1_000)
        let payload = CinemaSyncProjection.NowPlaying(
            deviceID: "mac-pro",
            deviceName: "MacBook Pro",
            platform: "darwin",
            mediaKey: "file:abc123",
            mediaID: "series-1",
            episodeID: "ep-966",
            positionSec: 600,
            durationSec: 1800,
            updatedAt: nowMS
        )
        XCTAssertTrue(payload.isFresh(now: now.addingTimeInterval(34 * 60)))
        XCTAssertFalse(payload.isFresh(now: now.addingTimeInterval(36 * 60)))

        let transport = CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend())
        let key = try SyncV2Crypto.generateRecoveryKey()
        let sender = try SyncV2Engine(transport: transport, device: .init(deviceID: "mac-pro", name: "MacBook Pro"),
                                      masterKey: key, filter: { CinemaSyncProjection.filter($0) })
        let receiver = try SyncV2Engine(transport: transport, device: .init(deviceID: "tv", name: "Apple TV"),
                                        masterKey: key, filter: { CinemaSyncProjection.filter($0) })

        // Reject local file path and mismatched device ID.
        let badPath = CinemaSyncProjection.NowPlaying(deviceID: "mac-pro", deviceName: "Mac", mediaKey: "/Users/a/video.mkv", updatedAt: nowMS)
        let rejectedPath = try await sender.record(domain: .playback, kind: "now_playing", entityKey: "mac-pro",
                                                   payload: try SyncV2Value(encoding: badPath))
        XCTAssertFalse(rejectedPath)

        let accepted = try await sender.record(domain: .playback, kind: "now_playing", entityKey: "mac-pro",
                                               payload: try SyncV2Value(encoding: payload))
        XCTAssertTrue(accepted)
        try await sender.pushPending()
        try await receiver.pullRemote()

        let received = await receiver.records
        let op = try XCTUnwrap(received.first(where: { $0.kind == "now_playing" && $0.entityKey == "mac-pro" }))
        let decoded = try XCTUnwrap(CinemaSyncProjection.nowPlaying(from: op))
        XCTAssertEqual(decoded.deviceName, "MacBook Pro")
        XCTAssertEqual(decoded.mediaKey, "file:abc123")

        // Backups must exclude ephemeral now_playing state.
        let backup = try await receiver.exportBackup(key: .recoveryKey(key))
        let restored = try SyncV2Engine(transport: CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend()),
                                        device: .init(deviceID: "other", name: "Other"),
                                        filter: { CinemaSyncProjection.filter($0) })
        try await restored.importBackup(backup, key: .recoveryKey(key))
        let restoredRecords = await restored.records
        XCTAssertFalse(restoredRecords.contains(where: { $0.kind == "now_playing" }))

        // Stopping clears now_playing across devices.
        try await sender.record(domain: .playback, kind: "now_playing", entityKey: "mac-pro", deleted: true)
        try await sender.pushPending()
        try await receiver.pullRemote()
        let cleared = await receiver.records.first(where: { $0.kind == "now_playing" && $0.entityKey == "mac-pro" })
        XCTAssertEqual(cleared?.deleted, true)
    }

    private func makeCountingEngine(foregroundPollInterval: TimeInterval = 0,
                                    onPushWakeup: (@Sendable () -> Void)? = nil) async throws
        -> (SyncV2Engine, CountingSyncTransport) {
        let transport = CountingSyncTransport()
        let kdf = SyncV2KDF(algorithm: "recovery-key", saltB64: Data(repeating: 0, count: 16).base64EncodedString())
        try await transport.initializeVault(.init(vaultID: "vlt_test", kdf: kdf))
        let engine = try SyncV2Engine(transport: transport, device: .init(deviceID: "tv", name: "TV"),
                                      masterKey: Data(repeating: 1, count: 32),
                                      foregroundPollInterval: foregroundPollInterval, onPushWakeup: onPushWakeup)
        await engine.setAutomaticScheduling(false)
        return (engine, transport)
    }

    func testTombstoneRetentionAndLibraryScanSuppression() async throws {
        let transport = CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend())
        let now = SyncV2Clock.wallMS()
        let masterKey = try SyncV2Crypto.generateRecoveryKey()
        let old = try SyncV2Engine(transport: transport, device: .init(deviceID: "old", name: "Old"),
                                   masterKey: masterKey,
                                   wallTime: { now - SyncV2Merge.tombstoneRetentionMS - 60_000 })
        let recent = try SyncV2Engine(transport: transport, device: .init(deviceID: "recent", name: "Recent"),
                                      masterKey: masterKey)
        try await old.record(domain: .playback, kind: "favorites", entityKey: "old-delete", deleted: true)
        try await old.pushPending()
        await recent.beginLibraryScan()
        try await recent.record(domain: .library, kind: "sources", entityKey: "library")
        try await recent.record(domain: .playback, kind: "favorites", entityKey: "new-delete", deleted: true)
        try await recent.pushPending()
        let pending = await recent.status.pendingCount
        XCTAssertEqual(pending, 1)
        var page = try await transport.pullDeltas(cursor: "", limit: 100)
        XCTAssertFalse(page.batches.contains { $0.domain == .library })
        await recent.endLibraryScan()
        try await recent.pushPending()
        page = try await transport.pullDeltas(cursor: "", limit: 100)
        XCTAssertTrue(page.batches.contains { $0.domain == .library })
        try await recent.pullRemote()
        let keys = await recent.records.map(\.entityKey)
        XCTAssertFalse(keys.contains("old-delete"))
        XCTAssertTrue(keys.contains("new-delete"))
    }

}

private actor CountingSyncTransport: SyncV2Transport {
    enum Call: Equatable {
        case available, manifest, pull(String), push, checkpoint, register
    }

    nonisolated let id = "counting"
    private let transport = CloudKitSyncV2Transport(backend: InMemoryCloudKitSyncV2Backend())
    private(set) var calls: [Call] = []
    private var nextPullRequiresResync = false
    private var nextPullMinimumCursor: String?
    private var nextPullObserver: (@Sendable () -> Void)?
    private var nextPushError: SyncV2Error?

    func requireResyncOnNextPull() { nextPullRequiresResync = true }
    func requireMinimumCursorOnNextPull(_ cursor: String) { nextPullMinimumCursor = cursor }
    func observeNextPull(_ observer: @escaping @Sendable () -> Void) { nextPullObserver = observer }
    func failNextPush(with error: SyncV2Error) { nextPushError = error }

    func available() async throws {
        calls.append(.available)
        try await transport.available()
    }

    func fetchManifest() async throws -> SyncV2Manifest {
        calls.append(.manifest)
        return try await transport.fetchManifest()
    }

    func initializeVault(_ manifest: SyncV2Manifest) async throws {
        try await transport.initializeVault(manifest)
    }

    func pullDeltas(cursor: String, limit: Int) async throws -> SyncV2DeltaPage {
        calls.append(.pull(cursor))
        let observer = nextPullObserver
        nextPullObserver = nil
        observer?()
        if nextPullRequiresResync {
            nextPullRequiresResync = false
            var page = SyncV2DeltaPage()
            page.resyncRequired = true
            return page
        }
        var page = try await transport.pullDeltas(cursor: cursor, limit: limit)
        page.minValidCursor = nextPullMinimumCursor
        nextPullMinimumCursor = nil
        return page
    }

    func pushDeltas(_ batch: SyncV2Batch) async throws {
        calls.append(.push)
        if let error = nextPushError {
            nextPushError = nil
            throw error
        }
        try await transport.pushDeltas(batch)
    }

    func pullCheckpoint(scope: String) async throws -> SyncV2Envelope {
        try await transport.pullCheckpoint(scope: scope)
    }

    func pushCheckpoint(_ meta: SyncV2CheckpointMeta, _ envelope: SyncV2Envelope) async throws {
        calls.append(.checkpoint)
        try await transport.pushCheckpoint(meta, envelope)
    }

    func wakeups() async throws -> AsyncStream<Void> { AsyncStream { $0.finish() } }

    func registerDevice(_ device: SyncV2Device) async throws {
        calls.append(.register)
        try await transport.registerDevice(device)
    }

    func removeDevice(_ id: String) async throws { try await transport.removeDevice(id) }
    func resetVault() async throws { try await transport.resetVault() }
}
