import CommonCrypto
import CryptoKit
import Foundation
import Security
import zlib

public enum SyncV2Domain: String, CaseIterable, Codable, Sendable {
    case playback, library, settings
    case pluginsReview = "plugins_review"
    case secrets
}

public struct SyncV2DomainSet: Codable, Hashable, Sendable {
    private var domains: Set<SyncV2Domain>
    public static let all = Self(Set(SyncV2Domain.allCases))

    public init(_ domains: Set<SyncV2Domain>) { self.domains = domains }

    public init(from decoder: Decoder) throws {
        let flags = try decoder.singleValueContainer().decode([String: Bool].self)
        domains = Set(try flags.compactMap { name, enabled in
            guard let domain = SyncV2Domain(rawValue: name) else { throw SyncV2Error.invalidRecord }
            return enabled ? domain : nil
        })
    }

    public func encode(to encoder: Encoder) throws {
        var value = encoder.singleValueContainer()
        try value.encode(Dictionary(uniqueKeysWithValues: domains.map { ($0.rawValue, true) }))
    }

    public subscript(_ domain: SyncV2Domain) -> Bool {
        get { domains.contains(domain) }
        set {
            if newValue { domains.insert(domain) } else { domains.remove(domain) }
        }
    }
}

public enum SyncV2Error: Error, Equatable, LocalizedError {
    case invalidHLC, invalidKey, invalidEnvelope, invalidBackup, invalidRecord
    case encryptionRequired, keySharingUnavailable, unencryptedVault, vaultMismatch, resyncRequired
    case recordNotFound, recordConflict, tokenExpired
    case unavailable(String), storage(String)

    public var errorDescription: String? {
        switch self {
        case .invalidHLC: return "Invalid sync clock value."
        case .invalidKey: return "Invalid Recovery Key or passphrase."
        case .invalidEnvelope: return "The sync data is invalid or could not be authenticated."
        case .invalidBackup: return "The backup is invalid or could not be authenticated."
        case .invalidRecord: return "Invalid sync record."
        case .encryptionRequired:
            #if os(tvOS)
            return "The vault key is missing from this Apple TV. tvOS keeps app Keychain items on this device."
            #else
            return "The vault key is unavailable in iCloud Keychain."
            #endif
        case .keySharingUnavailable: return "tvOS can’t share a new vault key through iCloud Keychain."
        case .unencryptedVault: return "This iCloud vault was created without end-to-end encryption."
        case .vaultMismatch: return "The local encryption configuration does not match the iCloud vault."
        case .resyncRequired: return "The iCloud vault requires a new checkpoint."
        case .recordNotFound: return "Sync record was not found."
        case .recordConflict: return "Another device updated this sync record."
        case .tokenExpired: return "The iCloud change token expired."
        case .unavailable(let reason), .storage(let reason): return reason
        }
    }
}

public struct SyncV2MasterKeyStore: Sendable {
    private let keychain: KeychainCredentialStore

    public init(keychain: KeychainCredentialStore = .init(service: "io.beeplayer.app.syncv2")) {
        self.keychain = keychain
    }

    static var canShareNewKeys: Bool {
        #if os(tvOS)
        // tvOS accepts kSecAttrSynchronizable but does not replicate app Keychain items.
        false
        #else
        true
        #endif
    }

    func load(vaultID: String) throws -> Data? {
        try keychain.readData(account: "master-key." + vaultID, synchronizable: true)
    }

    func loadUnscoped() throws -> Data? {
        try keychain.readData(account: "master-key", synchronizable: true)
    }

    func save(_ key: Data, vaultID: String) throws {
        try keychain.saveData(key, account: "master-key." + vaultID, synchronizable: true)
    }

    func delete(vaultID: String) {
        keychain.delete(account: "master-key." + vaultID, synchronizable: true)
    }
}

public struct SyncV2HLC: Comparable, Hashable, Codable, Sendable, CustomStringConvertible {
    public let physicalMS: UInt64
    public let logical: UInt16
    public let nodeID: String

    public init(physicalMS: UInt64, logical: UInt16, nodeID: String) {
        self.physicalMS = physicalMS
        self.logical = logical
        self.nodeID = nodeID
    }

    public var description: String {
        String(format: "%016llx-%04x-%@", physicalMS, UInt32(logical), nodeID)
    }

    public var isValid: Bool {
        let bytes = nodeID.utf8
        func alphanumeric(_ byte: UInt8) -> Bool { (97...122).contains(byte) || (48...57).contains(byte) }
        guard (1...32).contains(bytes.count), let first = bytes.first, alphanumeric(first) else { return false }
        return bytes.allSatisfy { alphanumeric($0) || $0 == 45 || $0 == 95 }
    }

    public init(parsing value: String) throws {
        let parts = value.split(separator: "-", maxSplits: 2, omittingEmptySubsequences: false)
        guard parts.count == 3, parts[0].utf8.count == 16, parts[1].utf8.count == 4,
              let physical = UInt64(parts[0], radix: 16), let logical = UInt16(parts[1], radix: 16)
        else { throw SyncV2Error.invalidHLC }
        self.init(physicalMS: physical, logical: logical, nodeID: String(parts[2]))
        guard isValid, description == value else { throw SyncV2Error.invalidHLC }
    }

    public static func < (lhs: Self, rhs: Self) -> Bool {
        (lhs.physicalMS, lhs.logical, lhs.nodeID) < (rhs.physicalMS, rhs.logical, rhs.nodeID)
    }

    public init(from decoder: Decoder) throws {
        try self.init(parsing: decoder.singleValueContainer().decode(String.self))
    }

    public func encode(to encoder: Encoder) throws {
        guard isValid else { throw SyncV2Error.invalidHLC }
        var container = encoder.singleValueContainer()
        try container.encode(description)
    }
}

public struct SyncV2Clock: Sendable {
    public static let maxForwardDriftMS: UInt64 = 300_000
    public private(set) var driftWarning = false
    public private(set) var last: SyncV2HLC
    private let wallTime: @Sendable () -> UInt64

    public init(nodeID: String, wallTime: @escaping @Sendable () -> UInt64 = { SyncV2Clock.wallMS() }) throws {
        last = SyncV2HLC(physicalMS: 0, logical: 0, nodeID: nodeID)
        guard last.isValid else { throw SyncV2Error.invalidHLC }
        self.wallTime = wallTime
    }

    public static func wallMS() -> UInt64 { UInt64(max(0, Date().timeIntervalSince1970 * 1_000)) }

    public mutating func now() -> SyncV2HLC { advance(nil).0 }

    @discardableResult
    public mutating func receive(_ remote: SyncV2HLC) -> (timestamp: SyncV2HLC, clamped: Bool) {
        advance(remote)
    }

    mutating func restore(_ previous: SyncV2HLC?) {
        if let previous, previous.nodeID == last.nodeID, previous > last { last = previous }
    }

    private mutating func advance(_ remote: SyncV2HLC?) -> (SyncV2HLC, Bool) {
        let wall = wallTime()
        let limit = wall + min(Self.maxForwardDriftMS, UInt64.max - wall)
        let clamped = (remote?.physicalMS ?? 0) > limit
        let received = min(remote?.physicalMS ?? 0, limit)
        driftWarning = driftWarning || clamped

        var physical = max(wall, last.physicalMS, received)
        var logical = physical == last.physicalMS ? UInt32(last.logical) + 1 : 0
        if let remote, !remote.nodeID.isEmpty, received == physical {
            logical = max(logical, clamped ? 1 : UInt32(remote.logical) + 1)
        }
        if logical > UInt16.max {
            physical &+= 1
            logical = 0
        }
        last = SyncV2HLC(physicalMS: physical, logical: UInt16(logical), nodeID: last.nodeID)
        return (last, clamped)
    }
}

public struct SyncV2Envelope: Codable, Equatable, Sendable {
    public var v: Int = 2
    public var vaultID: String
    public var domain: SyncV2Domain
    public var kind: String
    public var id: String
    public var enc: String
    public var comp: String
    public var salt: String? = nil
    public var nonce: String? = nil
    public var ct: String = ""
    public var sha256: String? = nil

    enum CodingKeys: String, CodingKey {
        case v, vaultID = "vault_id", domain, kind, id, enc, comp, salt, nonce, ct, sha256
    }

    public var aad: Data { Data("beeplayer-sync-v2|\(vaultID)|\(domain.rawValue)|\(kind)|\(id)".utf8) }

    var validHeader: Bool {
        v == 2 && [vaultID, kind, id].allSatisfy(Self.validPart)
    }

    static func validPart(_ string: String) -> Bool {
        !string.isEmpty && !string.utf8.contains(124) && !string.utf8.contains(0)
    }

    func canonicalJSON() -> String {
        var fields = [
            ("v", String(v)), ("vault_id", SyncV2JSON.quote(vaultID)), ("domain", SyncV2JSON.quote(domain.rawValue)),
            ("kind", SyncV2JSON.quote(kind)), ("id", SyncV2JSON.quote(id)),
            ("enc", SyncV2JSON.quote(enc)), ("comp", SyncV2JSON.quote(comp))
        ]
        if let salt, !salt.isEmpty { fields.append(("salt", SyncV2JSON.quote(salt))) }
        if let nonce, !nonce.isEmpty { fields.append(("nonce", SyncV2JSON.quote(nonce))) }
        fields.append(("ct", SyncV2JSON.quote(ct)))
        if let sha256, !sha256.isEmpty { fields.append(("sha256", SyncV2JSON.quote(sha256))) }
        return SyncV2JSON.object(fields)
    }
}

public enum SyncV2Crypto {
    public static let defaultIterations = 600_000
    public static let maxPlaintext = 256 << 20
    public static let encrypted = "aes-256-gcm-hkdf"
    private static let alphabet = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".utf8)

    public struct KeySet: Sendable, Equatable {
        public let encKey: Data
        public let secretsKey: Data
        public let metaKey: Data
    }

    static func randomBytes(_ count: Int) throws -> Data {
        var bytes = Data(count: count)
        let status = bytes.withUnsafeMutableBytes {
            SecRandomCopyBytes(kSecRandomDefault, count, $0.baseAddress!)
        }
        guard status == errSecSuccess else { throw SyncV2Error.invalidKey }
        return bytes
    }

    public static func generateRecoveryKey() throws -> Data { try randomBytes(32) }

    public static func formatRecoveryKey(_ key: Data) -> String {
        guard key.count == 32 else { return "" }
        var letters: [UInt8] = []
        var accumulator: UInt16 = 0
        var bits = 0
        for byte in key {
            accumulator = (accumulator << 8) | UInt16(byte)
            bits += 8
            while bits >= 5 {
                bits -= 5
                letters.append(alphabet[Int((accumulator >> bits) & 31)])
            }
        }
        if bits > 0 { letters.append(alphabet[Int((accumulator << (5 - bits)) & 31)]) }
        return stride(from: 0, to: letters.count, by: 4)
            .map { String(decoding: letters[$0..<$0 + 4], as: UTF8.self) }
            .joined(separator: "-")
    }

    public static func parseRecoveryKey(_ value: String) throws -> Data {
        let text = value.trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        let raw = text.replacingOccurrences(of: "-", with: "")
        guard raw.utf8.count == 52 else { throw SyncV2Error.invalidKey }
        var accumulator: UInt16 = 0
        var bits = 0
        var key = Data()
        for byte in raw.utf8 {
            guard let index = alphabet.firstIndex(of: byte) else { throw SyncV2Error.invalidKey }
            accumulator = (accumulator << 5) | UInt16(index)
            bits += 5
            if bits >= 8 {
                bits -= 8
                key.append(UInt8(truncatingIfNeeded: accumulator >> bits))
            }
        }
        let formatted = formatRecoveryKey(key)
        guard formatted == text || formatted.replacingOccurrences(of: "-", with: "") == text else {
            throw SyncV2Error.invalidKey
        }
        return key
    }

    public static func deriveMasterKey(passphrase: String, salt: Data, iterations: Int = defaultIterations) throws -> Data {
        guard !passphrase.isEmpty, salt.count == 16, let rounds = UInt32(exactly: iterations), rounds > 0 else {
            throw SyncV2Error.invalidKey
        }
        let password = passphrase.utf8CString
        var output = Data(count: 32)
        let status = output.withUnsafeMutableBytes { key in
            salt.withUnsafeBytes { salt in
                password.withUnsafeBufferPointer { password in
                    CCKeyDerivationPBKDF(CCPBKDFAlgorithm(kCCPBKDF2), password.baseAddress, password.count - 1,
                                        salt.bindMemory(to: UInt8.self).baseAddress, salt.count,
                                        CCPseudoRandomAlgorithm(kCCPRFHmacAlgSHA256), rounds,
                                        key.bindMemory(to: UInt8.self).baseAddress, key.count)
                }
            }
        }
        guard status == kCCSuccess else { throw SyncV2Error.invalidKey }
        return output
    }

    private static func expand(_ key: Data, salt: Data, info: Data) -> SymmetricKey {
        HKDF<SHA256>.deriveKey(inputKeyMaterial: SymmetricKey(data: key), salt: salt, info: info, outputByteCount: 32)
    }

    public static func deriveSubkeys(masterKey: Data, vaultSalt: Data) throws -> KeySet {
        guard masterKey.count == 32, vaultSalt.count == 16 else { throw SyncV2Error.invalidKey }
        func derive(_ suffix: String) -> Data {
            expand(masterKey, salt: vaultSalt, info: Data("beeplayer-sync-v2-\(suffix)".utf8))
                .withUnsafeBytes { Data($0) }
        }
        return KeySet(encKey: derive("enc"), secretsKey: derive("secrets"), metaKey: derive("meta"))
    }

    public static func zlibCompress(_ raw: Data) throws -> Data {
        guard raw.count <= maxPlaintext else { throw SyncV2Error.invalidEnvelope }
        var size = compressBound(uLong(raw.count))
        var data = Data(count: Int(size))
        let status = data.withUnsafeMutableBytes { output in
            raw.withUnsafeBytes { input in
                compress2(output.bindMemory(to: Bytef.self).baseAddress, &size,
                          input.bindMemory(to: Bytef.self).baseAddress, uLong(input.count), Z_DEFAULT_COMPRESSION)
            }
        }
        guard status == Z_OK else { throw SyncV2Error.invalidEnvelope }
        data.count = Int(size)
        return data
    }

    public static func zlibDecompress(_ encoded: Data, maxSize: Int = maxPlaintext) throws -> Data {
        guard !encoded.isEmpty, maxSize >= 0, maxSize <= maxPlaintext,
              let inputCount = uInt(exactly: encoded.count) else { throw SyncV2Error.invalidEnvelope }
        var stream = z_stream()
        guard inflateInit_(&stream, ZLIB_VERSION, Int32(MemoryLayout<z_stream>.size)) == Z_OK else {
            throw SyncV2Error.invalidEnvelope
        }
        defer { inflateEnd(&stream) }
        return try encoded.withUnsafeBytes { input in
            stream.next_in = UnsafeMutablePointer(mutating: input.bindMemory(to: Bytef.self).baseAddress)
            stream.avail_in = inputCount
            var raw = Data()
            var buffer = Data(count: 64 * 1024)
            while true {
                let status = buffer.withUnsafeMutableBytes { output in
                    stream.next_out = output.bindMemory(to: Bytef.self).baseAddress
                    stream.avail_out = uInt(output.count)
                    return inflate(&stream, Z_NO_FLUSH)
                }
                let count = buffer.count - Int(stream.avail_out)
                guard count <= maxSize - raw.count else { throw SyncV2Error.invalidEnvelope }
                raw.append(buffer.prefix(count))
                if status == Z_STREAM_END, stream.avail_in == 0 { return raw }
                guard status == Z_OK else { throw SyncV2Error.invalidEnvelope }
            }
        }
    }

    public static func padSecrets(_ raw: Data) throws -> Data {
        guard raw.count <= UInt16.max else { throw SyncV2Error.invalidEnvelope }
        var data = Data([UInt8(raw.count >> 8), UInt8(truncatingIfNeeded: raw.count)])
        data.append(raw)
        data.append(Data(count: (256 - data.count % 256) % 256))
        return data
    }

    private static func unpadSecrets(_ raw: Data) throws -> Data {
        guard !raw.isEmpty, raw.count % 256 == 0 else { throw SyncV2Error.invalidEnvelope }
        let end = raw.prefix(2).reduce(0) { ($0 << 8) | Int($1) } + 2
        guard end <= raw.count, raw.count - end < 256, raw.dropFirst(end).allSatisfy({ $0 == 0 }) else {
            throw SyncV2Error.invalidEnvelope
        }
        return Data(raw.dropFirst(2).prefix(end - 2))
    }

    static func decode64(_ string: String, count: Int? = nil) throws -> Data {
        guard let data = Data(base64Encoded: string), count == nil || data.count == count,
              data.base64EncodedString() == string else { throw SyncV2Error.invalidEnvelope }
        return data
    }

    static func hex<S: Sequence>(_ bytes: S) -> String where S.Element == UInt8 {
        bytes.map { String(format: "%02x", UInt32($0)) }.joined()
    }

    private static func compression(domain: SyncV2Domain, kind: String, count: Int) -> String {
        count >= 4096 || (domain == .library && kind == "checkpoint") ? "zlib" : "none"
    }

    private static func messageKey(_ envelope: SyncV2Envelope, keys: KeySet, salt: Data) -> SymmetricKey {
        let subkey: Data
        switch (envelope.domain, envelope.kind) {
        case (.secrets, _): subkey = keys.secretsKey
        case (_, "metadata"), (_, "backup_header"): subkey = keys.metaKey
        default: subkey = keys.encKey
        }
        return expand(subkey, salt: salt, info: envelope.aad)
    }

    public static func sealEnvelope(
        keys: KeySet?, vaultID: String, domain: SyncV2Domain, kind: String, id: String, plaintext: Data
    ) throws -> SyncV2Envelope {
        try sealEnvelope(keys: keys, vaultID: vaultID, domain: domain, kind: kind, id: id, plaintext: plaintext,
                         random: { try randomBytes($0) })
    }

    // Tests can supply Go's compression stream. DEFLATE permits several byte representations of the same plaintext.
    static func sealEnvelope(
        keys: KeySet?, vaultID: String, domain: SyncV2Domain, kind: String, id: String, plaintext: Data,
        random: (Int) throws -> Data, compressedRepresentation: Data? = nil
    ) throws -> SyncV2Envelope {
        let comp = compression(domain: domain, kind: kind, count: plaintext.count)
        var envelope = SyncV2Envelope(vaultID: vaultID, domain: domain, kind: kind, id: id,
                                      enc: keys == nil ? "none" : encrypted, comp: comp)
        guard envelope.validHeader, plaintext.count <= maxPlaintext else { throw SyncV2Error.invalidEnvelope }
        if domain == .secrets && keys == nil { throw SyncV2Error.encryptionRequired }
        let body: Data
        if let compressedRepresentation {
            guard comp == "zlib", try zlibDecompress(compressedRepresentation) == plaintext else {
                throw SyncV2Error.invalidEnvelope
            }
            body = compressedRepresentation
        } else {
            body = try comp == "zlib" ? zlibCompress(plaintext) : plaintext
        }

        guard let keys else {
            envelope.ct = body.base64EncodedString()
            envelope.sha256 = hex(SHA256.hash(data: body))
            return envelope
        }
        let material = try random(28)
        guard material.count == 28 else { throw SyncV2Error.invalidEnvelope }
        let salt = material.prefix(16)
        let nonce = material.suffix(12)
        let padded = try domain == .secrets ? padSecrets(body) : body
        let box = try AES.GCM.seal(padded, using: messageKey(envelope, keys: keys, salt: salt),
                                   nonce: AES.GCM.Nonce(data: nonce), authenticating: envelope.aad)
        envelope.salt = salt.base64EncodedString()
        envelope.nonce = nonce.base64EncodedString()
        envelope.ct = (box.ciphertext + box.tag).base64EncodedString()
        return envelope
    }

    public static func openEnvelope(keys: KeySet?, _ envelope: SyncV2Envelope) throws -> Data {
        var body = try openStoredBody(keys: keys, envelope)
        if envelope.domain == .secrets { body = try unpadSecrets(body) }
        if envelope.comp == "zlib" { body = try zlibDecompress(body) }
        guard body.count <= maxPlaintext,
              compression(domain: envelope.domain, kind: envelope.kind, count: body.count) == envelope.comp else {
            throw SyncV2Error.invalidEnvelope
        }
        return body
    }

    // Retains the authenticated original DEFLATE stream or padded secret.
    static func openStoredBody(keys: KeySet?, _ envelope: SyncV2Envelope) throws -> Data {
        let maxEncodedSize = (maxPlaintext + (1 << 20)) / 3 * 4
        guard envelope.validHeader, ["none", "zlib"].contains(envelope.comp),
              envelope.ct.utf8.count <= maxEncodedSize else {
            throw SyncV2Error.invalidEnvelope
        }
        if envelope.enc == "none" && (keys != nil || envelope.domain == .secrets) {
            throw SyncV2Error.encryptionRequired
        }
        var body = try decode64(envelope.ct)
        switch envelope.enc {
        case "none":
            guard (envelope.salt ?? "").isEmpty, (envelope.nonce ?? "").isEmpty,
                  envelope.sha256 == hex(SHA256.hash(data: body)) else { throw SyncV2Error.invalidEnvelope }
        case encrypted:
            guard (envelope.sha256 ?? "").isEmpty, body.count >= 16 else { throw SyncV2Error.invalidEnvelope }
            let salt = try decode64(envelope.salt ?? "", count: 16)
            let nonce = try decode64(envelope.nonce ?? "", count: 12)
            guard let keys else { throw SyncV2Error.encryptionRequired }
            do {
                let box = try AES.GCM.SealedBox(nonce: AES.GCM.Nonce(data: nonce),
                                               ciphertext: body.dropLast(16), tag: body.suffix(16))
                body = try AES.GCM.open(box, using: messageKey(envelope, keys: keys, salt: salt),
                                        authenticating: envelope.aad)
            } catch {
                throw SyncV2Error.invalidEnvelope
            }
        default: throw SyncV2Error.invalidEnvelope
        }
        return body
    }
}

enum SyncV2JSON {
    static func encode<T: Encodable>(_ value: T) throws -> Data {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        return try encoder.encode(value)
    }

    // Go's encoding/json escapes HTML-sensitive scalars and uses struct field order.
    static func quote(_ value: String) -> String {
        var output = "\""
        for scalar in value.unicodeScalars {
            switch scalar.value {
            case 8: output += "\\b"
            case 9: output += "\\t"
            case 10: output += "\\n"
            case 12: output += "\\f"
            case 13: output += "\\r"
            case 34: output += "\\\""
            case 92: output += "\\\\"
            case 0...31, 38, 60, 62, 0x2028, 0x2029: output += String(format: "\\u%04x", scalar.value)
            default: output.unicodeScalars.append(scalar)
            }
        }
        return output + "\""
    }

    static func object(_ fields: [(String, String)]) -> String {
        "{" + fields.map { quote($0.0) + ":" + $0.1 }.joined(separator: ",") + "}"
    }
}

public struct SyncV2KDF: Codable, Equatable, Sendable {
    public var algorithm: String
    public var iterations: Int?
    public var saltB64: String

    public init(algorithm: String, iterations: Int? = nil, saltB64: String = "") {
        self.algorithm = algorithm
        self.iterations = iterations
        self.saltB64 = saltB64
    }

    fileprivate func canonicalJSON() -> String {
        var fields = [("algorithm", SyncV2JSON.quote(algorithm))]
        if let iterations, iterations != 0 { fields.append(("iterations", String(iterations))) }
        fields.append(("saltB64", SyncV2JSON.quote(saltB64)))
        return SyncV2JSON.object(fields)
    }
}

public enum SyncV2Backup {
    public enum KeyMaterial: Sendable {
        case recoveryKey(Data)
        case passphrase(String)
    }

    public struct Archive: Sendable {
        public let vaultID: String
        public let kdf: SyncV2KDF
        public let domains: [SyncV2Domain: Data]
    }

    private struct File: Decodable {
        let magic: String
        let version: Int
        let vaultID: String
        let kdf: SyncV2KDF
        let envelopes: [SyncV2Envelope]
        var mac: String?

        enum CodingKeys: String, CodingKey {
            case magic, version, vaultID = "vault_id", kdf, envelopes, mac
        }

        func canonical(includeMAC: Bool) -> Data {
            var fields = [
                ("magic", SyncV2JSON.quote(magic)), ("version", String(version)),
                ("vault_id", SyncV2JSON.quote(vaultID)), ("kdf", kdf.canonicalJSON()),
                ("envelopes", "[" + envelopes.map { $0.canonicalJSON() }.joined(separator: ",") + "]")
            ]
            if includeMAC, let mac, !mac.isEmpty { fields.append(("mac", SyncV2JSON.quote(mac))) }
            return Data(SyncV2JSON.object(fields).utf8)
        }
    }

    private static func keys(_ kdf: SyncV2KDF, material: KeyMaterial) throws -> SyncV2Crypto.KeySet {
        guard let salt = try? SyncV2Crypto.decode64(kdf.saltB64, count: 16) else { throw SyncV2Error.invalidBackup }
        let master: Data
        switch (kdf.algorithm, material) {
        case ("recovery-key", .recoveryKey(let key)) where (kdf.iterations ?? 0) == 0:
            master = key
        case ("pbkdf2-sha256", .passphrase(let phrase)):
            guard let iterations = kdf.iterations, (1...10_000_000).contains(iterations) else {
                throw SyncV2Error.invalidKey
            }
            master = try SyncV2Crypto.deriveMasterKey(passphrase: phrase, salt: salt, iterations: iterations)
        default: throw SyncV2Error.invalidKey
        }
        return try SyncV2Crypto.deriveSubkeys(masterKey: master, vaultSalt: salt)
    }

    public static func export(
        domains: [SyncV2Domain: Data], key: KeyMaterial, vaultID: String? = nil,
        iterations: Int = SyncV2Crypto.defaultIterations
    ) throws -> Data {
        guard !domains.isEmpty else { throw SyncV2Error.invalidBackup }
        let salt = try SyncV2Crypto.randomBytes(16).base64EncodedString()
        let id = try vaultID.flatMap { $0.isEmpty ? nil : $0 } ?? ("vlt_" + SyncV2Crypto.hex(SyncV2Crypto.randomBytes(16)))
        let kdf: SyncV2KDF
        switch key {
        case .recoveryKey: kdf = .init(algorithm: "recovery-key", saltB64: salt)
        case .passphrase: kdf = .init(algorithm: "pbkdf2-sha256", iterations: iterations == 0 ? SyncV2Crypto.defaultIterations : iterations, saltB64: salt)
        }
        let keys = try keys(kdf, material: key)
        var envelopes: [SyncV2Envelope] = []
        for domain in SyncV2Domain.allCases {
            guard let payload = domains[domain] else { continue }
            guard (try? JSONSerialization.jsonObject(with: payload, options: .fragmentsAllowed)) != nil else {
                throw SyncV2Error.invalidRecord
            }
            try envelopes.append(SyncV2Crypto.sealEnvelope(keys: keys, vaultID: id, domain: domain, kind: "backup",
                                                          id: domain.rawValue, plaintext: payload))
        }
        var file = File(magic: "BEEBACKUP", version: 2, vaultID: id, kdf: kdf, envelopes: envelopes)
        let signature = HMAC<SHA256>.authenticationCode(for: file.canonical(includeMAC: false), using: SymmetricKey(data: keys.metaKey))
        file.mac = Data(signature).base64EncodedString()
        return file.canonical(includeMAC: true)
    }

    public static func export(
        to url: URL, domains: [SyncV2Domain: Data], key: KeyMaterial, vaultID: String? = nil,
        iterations: Int = SyncV2Crypto.defaultIterations
    ) throws {
        let data = try export(domains: domains, key: key, vaultID: vaultID, iterations: iterations)
        try data.write(to: url, options: .atomic)
    }

    public static func open(_ url: URL, key: KeyMaterial) throws -> Archive {
        try open(Data(contentsOf: url), key: key)
    }

    public static func open(_ data: Data, key: KeyMaterial) throws -> Archive {
        guard let file = try? JSONDecoder().decode(File.self, from: data), file.magic == "BEEBACKUP",
              file.version == 2, SyncV2Envelope.validPart(file.vaultID),
              (1...SyncV2Domain.allCases.count).contains(file.envelopes.count),
              file.canonical(includeMAC: true) == data,
              let signature = try? SyncV2Crypto.decode64(file.mac ?? "", count: 32) else {
            throw SyncV2Error.invalidBackup
        }
        let keys = try keys(file.kdf, material: key)
        guard HMAC<SHA256>.isValidAuthenticationCode(signature, authenticating: file.canonical(includeMAC: false),
                                                      using: SymmetricKey(data: keys.metaKey)) else {
            throw SyncV2Error.invalidBackup
        }
        var domains: [SyncV2Domain: Data] = [:]
        for envelope in file.envelopes {
            guard envelope.vaultID == file.vaultID, envelope.kind == "backup", envelope.id == envelope.domain.rawValue,
                  envelope.enc == SyncV2Crypto.encrypted, domains[envelope.domain] == nil,
                  let payload = try? SyncV2Crypto.openEnvelope(keys: keys, envelope),
                  (try? JSONSerialization.jsonObject(with: payload, options: .fragmentsAllowed)) != nil else {
                throw SyncV2Error.invalidBackup
            }
            domains[envelope.domain] = payload
        }
        return Archive(vaultID: file.vaultID, kdf: file.kdf, domains: domains)
    }
}
