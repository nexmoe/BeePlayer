import CryptoKit
import Foundation
import Network

public struct LANWakeupTags: Equatable, Sendable {
    public let vaultTag: String
    public let senderTag: String

    public init(keys: SyncV2Crypto.KeySet, vaultID: String, deviceID: String) {
        let message = Data(("beeplayer-lan-wakeup-v2:" + vaultID).utf8)
        let digest = HMAC<SHA256>.authenticationCode(for: message, using: SymmetricKey(data: keys.metaKey))
        vaultTag = SyncV2Crypto.hex(digest.prefix(16))
        senderTag = SyncV2Crypto.hex(SHA256.hash(data: Data(deviceID.utf8)).prefix(8))
    }

    func txtRecord(sequence: String) -> Data {
        var record = Data()
        for entry in ["v=\(vaultTag)", "d=\(senderTag)", "s=\(sequence)"] {
            record.append(UInt8(entry.utf8.count))
            record.append(contentsOf: entry.utf8)
        }
        return record
    }
}

public struct LANWakeupFilter: Sendable {
    private struct Advertisement: Hashable, Sendable {
        let sender: String
        let sequence: String
    }

    private let tags: LANWakeupTags
    private var seen: Set<Advertisement> = []
    private var lastTrigger: ContinuousClock.Instant?

    public init(tags: LANWakeupTags) { self.tags = tags }

    public mutating func shouldTrigger(_ txt: [String: String], now: ContinuousClock.Instant = .now) -> Bool {
        guard txt["v"] == tags.vaultTag,
              let sender = txt["d"], sender != tags.senderTag, sender.utf8.count == 16,
              sender.utf8.allSatisfy(Self.isLowercaseHex),
              let sequence = txt["s"], Self.validSequence(sequence),
              seen.insert(Advertisement(sender: sender, sequence: sequence)).inserted else { return false }
        if let lastTrigger, now < lastTrigger.advanced(by: .milliseconds(500)) { return false }
        lastTrigger = now
        return true
    }

    private static func isLowercaseHex(_ byte: UInt8) -> Bool {
        (48...57).contains(byte) || (97...102).contains(byte)
    }

    private static func validSequence(_ value: String) -> Bool {
        let parts = value.utf8.split(separator: 45, omittingEmptySubsequences: false)
        guard parts.count == 2, !parts[0].isEmpty, parts[0].count <= 20, parts[1].count == 8 else { return false }
        return parts[0].allSatisfy { (48...57).contains($0) }
            && UInt64(String(decoding: parts[0], as: UTF8.self)) != nil
            && parts[1].allSatisfy { isLowercaseHex($0) || (65...70).contains($0) }
    }
}

public final class BonjourLANWakeup: @unchecked Sendable {
    public static let serviceType = "_beeplayer-sync._udp"

    // The listener, browser and their callbacks share this queue.
    private let queue = DispatchQueue(label: "com.beeplayer.sync.lan-wakeup")
    private var tags: LANWakeupTags?
    private var filter: LANWakeupFilter?
    private var sessionID: UUID?
    private var browser: NWBrowser?
    private var listener: NWListener?
    private var counter: UInt64 = 0

    public init() {}

    deinit {
        browser?.cancel()
        listener?.cancel()
    }

    public func start(tags: LANWakeupTags, onWakeup: @escaping @Sendable () async -> Void) {
        queue.sync {
            guard self.tags != tags else { return }
            cancelSession()
            self.tags = tags
            filter = LANWakeupFilter(tags: tags)
            let sessionID = UUID()
            self.sessionID = sessionID
            let browser = NWBrowser(for: .bonjourWithTXTRecord(type: Self.serviceType, domain: nil), using: .udp)
            browser.browseResultsChangedHandler = { [weak self] _, changes in
                guard let self, self.sessionID == sessionID else { return }
                for change in changes {
                    let result: NWBrowser.Result
                    switch change {
                    case .added(let found): result = found
                    case .changed(_, let updated, _): result = updated
                    default: continue
                    }
                    if case .bonjour(let txt) = result.metadata,
                       self.filter?.shouldTrigger(txt.dictionary) == true {
                        Task { await onWakeup() }
                    }
                }
            }
            self.browser = browser
            browser.start(queue: queue)
        }
    }

    public func stop() {
        queue.sync { cancelSession() }
    }

    public func nudge() {
        queue.sync {
            guard let tags, let bytes = try? SyncV2Crypto.randomBytes(4) else { return }
            counter &+= 1
            let txt = tags.txtRecord(sequence: "\(counter)-\(SyncV2Crypto.hex(bytes))")
            let service = NWListener.Service(name: tags.senderTag, type: Self.serviceType, txtRecord: txt)
            if let listener {
                listener.service = service
            } else if let listener = try? NWListener(using: .udp) {
                listener.service = service
                listener.newConnectionHandler = { $0.cancel() }
                self.listener = listener
                listener.start(queue: queue)
            }
        }
    }

    private func cancelSession() {
        sessionID = nil
        browser?.cancel()
        browser = nil
        listener?.cancel()
        listener = nil
        tags = nil
        filter = nil
    }
}
