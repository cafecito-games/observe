// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CryptoKit
import Foundation
import Security

/// Canonical SHA-256 fingerprint of a TLS leaf certificate's DER encoding.
///
/// Accepts `sha256:<64-hex>`, bare 64-character hex, or colon-separated byte pairs
/// (such as `AA:BB:...` with or without a `sha256:` prefix) and normalizes to the
/// server's canonical lowercase `sha256:<64-hex>` format.
public struct CertificateFingerprint: Sendable, Hashable, CustomStringConvertible {
    /// Raw 32-byte SHA-256 digest of the leaf certificate's DER representation.
    public let digest: Data

    /// Canonical lowercase representation matching the Observe server (`sha256:<64-hex>`).
    public var canonicalString: String {
        "sha256:" + digest.map { String(format: "%02x", $0) }.joined()
    }

    /// Abbreviated non-secret display form suitable for confirmation cards (`sha256:<8-hex>…`).
    public var shortDisplay: String {
        let hexPrefix = digest.prefix(4).map { String(format: "%02x", $0) }.joined()
        return "sha256:\(hexPrefix)…"
    }

    public var description: String { canonicalString }

    /// Creates a fingerprint from a raw 32-byte SHA-256 digest.
    public init?(digest: Data) {
        guard digest.count == 32 else {
            return nil
        }
        self.digest = digest
    }

    /// Parses and validates a SHA-256 fingerprint string.
    ///
    /// Fails closed (returns `nil`) for unsupported hash prefixes, invalid hex characters,
    /// malformed colon grouping, or incorrect byte lengths.
    public init?(rawValue: String) {
        guard let decoded = Self.parseDigest(rawValue) else {
            return nil
        }
        self.digest = decoded
    }

    /// Computes the SHA-256 fingerprint of a leaf certificate's DER-encoded bytes.
    public static func sha256(derData: Data) -> CertificateFingerprint {
        let hash = SHA256.hash(data: derData)
        return CertificateFingerprint(uncheckedDigest: Data(hash))
    }

    private init(uncheckedDigest: Data) {
        precondition(uncheckedDigest.count == 32)
        self.digest = uncheckedDigest
    }

    /// Compares two fingerprints in constant time across all 32 digest bytes.
    public func constantTimeEquals(_ other: CertificateFingerprint) -> Bool {
        Self.constantTimeEquals(digest, other.digest)
    }

    public static func == (lhs: CertificateFingerprint, rhs: CertificateFingerprint) -> Bool {
        lhs.constantTimeEquals(rhs)
    }

    internal static func constantTimeEquals(_ lhs: Data, _ rhs: Data) -> Bool {
        guard lhs.count == rhs.count, !lhs.isEmpty else {
            return false
        }
        return lhs.withUnsafeBytes { (leftBuffer: UnsafeRawBufferPointer) in
            rhs.withUnsafeBytes { (rightBuffer: UnsafeRawBufferPointer) in
                var accumulator: UInt8 = 0
                for index in 0..<leftBuffer.count {
                    accumulator |= leftBuffer[index] ^ rightBuffer[index]
                }
                return accumulator == 0
            }
        }
    }

    private static func parseDigest(_ rawValue: String) -> Data? {
        let trimmed = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return nil
        }

        let payload: Substring
        if let colonIndex = trimmed.firstIndex(of: ":") {
            let prefix = trimmed[..<colonIndex]
            let afterColon = trimmed[trimmed.index(after: colonIndex)...]
            if prefix.caseInsensitiveCompare("sha256") == .orderedSame {
                payload = afterColon
            } else if prefix.count == 2, hexNibble(prefix.first) != nil, hexNibble(prefix.last) != nil {
                // Colon-separated hex without algorithm prefix (e.g. "01:23:45:...").
                payload = trimmed[...]
            } else {
                return nil
            }
        } else {
            payload = trimmed[...]
        }

        let hexBytes: [UInt8]
        if payload.contains(":") {
            guard let parsed = decodeColonSeparatedHex(payload) else {
                return nil
            }
            hexBytes = parsed
        } else {
            guard let parsed = decodeContiguousHex(payload) else {
                return nil
            }
            hexBytes = parsed
        }

        guard hexBytes.count == 32 else {
            return nil
        }
        return Data(hexBytes)
    }

    private static func decodeContiguousHex(_ input: Substring) -> [UInt8]? {
        let asciiBytes = Array(input.utf8)
        guard asciiBytes.count == 64 else {
            return nil
        }
        var result: [UInt8] = []
        result.reserveCapacity(32)
        var index = 0
        while index < asciiBytes.count {
            guard let high = asciiHexNibble(asciiBytes[index]),
                let low = asciiHexNibble(asciiBytes[index + 1])
            else {
                return nil
            }
            result.append((high << 4) | low)
            index += 2
        }
        return result
    }

    private static func decodeColonSeparatedHex(_ input: Substring) -> [UInt8]? {
        let asciiBytes = Array(input.utf8)
        // 32 byte pairs (64 hex chars) + 31 single colons = 95 bytes.
        guard asciiBytes.count == 95 else {
            return nil
        }
        var result: [UInt8] = []
        result.reserveCapacity(32)
        var index = 0
        while index < asciiBytes.count {
            guard let high = asciiHexNibble(asciiBytes[index]),
                let low = asciiHexNibble(asciiBytes[index + 1])
            else {
                return nil
            }
            result.append((high << 4) | low)
            index += 2
            if index < asciiBytes.count {
                guard asciiBytes[index] == UInt8(ascii: ":") else {
                    return nil
                }
                index += 1
            }
        }
        return result
    }

    private static func hexNibble(_ character: Character?) -> UInt8? {
        guard let character, let ascii = character.asciiValue else {
            return nil
        }
        return asciiHexNibble(ascii)
    }

    private static func asciiHexNibble(_ byte: UInt8) -> UInt8? {
        switch byte {
        case UInt8(ascii: "0")...UInt8(ascii: "9"):
            return byte - UInt8(ascii: "0")
        case UInt8(ascii: "a")...UInt8(ascii: "f"):
            return byte - UInt8(ascii: "a") + 10
        case UInt8(ascii: "A")...UInt8(ascii: "F"):
            return byte - UInt8(ascii: "A") + 10
        default:
            return nil
        }
    }
}

internal enum CertificatePinEvaluation: Sendable, Equatable {
    case matched
    case mismatched(expected: CertificateFingerprint, actual: CertificateFingerprint?)
}

internal struct CertificatePinEvaluator: Sendable {
    internal let pinnedFingerprint: CertificateFingerprint

    internal func evaluate(leafDERData: Data) -> CertificatePinEvaluation {
        let actual = CertificateFingerprint.sha256(derData: leafDERData)
        if actual.constantTimeEquals(pinnedFingerprint) {
            return .matched
        }
        return .mismatched(expected: pinnedFingerprint, actual: actual)
    }

    internal func evaluate(serverTrust: SecTrust) -> CertificatePinEvaluation {
        guard let chain = SecTrustCopyCertificateChain(serverTrust) as? [SecCertificate],
            let leafCertificate = chain.first
        else {
            return .mismatched(expected: pinnedFingerprint, actual: nil)
        }
        let derData = SecCertificateCopyData(leafCertificate) as Data
        return evaluate(leafDERData: derData)
    }
}

internal struct FingerprintMismatchRecord: Sendable, Equatable {
    internal let expected: String
    internal let actual: String?
}

/// `URLSessionDelegate` enforcing leaf certificate DER SHA-256 pinning and blocking
/// cross-origin or scheme-downgrading HTTP redirects.
internal final class PinnedCertificateDelegate: NSObject, URLSessionDelegate, URLSessionTaskDelegate, Sendable {
    private struct MismatchState: Sendable {
        var counter: UInt64 = 0
        var lastMismatch: FingerprintMismatchRecord?
    }

    internal let evaluator: CertificatePinEvaluator?
    internal let expectedHost: String?
    private let mismatchState = LockedValue(MismatchState())

    internal init(
        pinnedFingerprint: CertificateFingerprint?,
        expectedHost: String?
    ) {
        self.evaluator = pinnedFingerprint.map { CertificatePinEvaluator(pinnedFingerprint: $0) }
        self.expectedHost = expectedHost?.lowercased()
        super.init()
    }

    internal var mismatchCount: UInt64 {
        mismatchState.withLock { $0.counter }
    }

    internal func mismatch(since snapshot: UInt64) -> FingerprintMismatchRecord? {
        mismatchState.withLock { state in
            guard state.counter > snapshot else {
                return nil
            }
            return state.lastMismatch
        }
    }

    internal func evaluateServerTrustChallenge(
        host: String,
        serverTrust: SecTrust?
    ) -> (URLSession.AuthChallengeDisposition, URLCredential?) {
        guard let evaluator else {
            return (.performDefaultHandling, nil)
        }

        if let expectedHost, host.lowercased() != expectedHost {
            recordMismatch(
                expected: evaluator.pinnedFingerprint.canonicalString,
                actual: nil
            )
            return (.cancelAuthenticationChallenge, nil)
        }

        guard let serverTrust else {
            recordMismatch(
                expected: evaluator.pinnedFingerprint.canonicalString,
                actual: nil
            )
            return (.cancelAuthenticationChallenge, nil)
        }

        switch evaluator.evaluate(serverTrust: serverTrust) {
        case .matched:
            return (.useCredential, URLCredential(trust: serverTrust))
        case .mismatched(let expected, let actual):
            recordMismatch(
                expected: expected.canonicalString,
                actual: actual?.canonicalString
            )
            return (.cancelAuthenticationChallenge, nil)
        }
    }

    internal func urlSession(
        _ session: URLSession,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust else {
            completionHandler(.performDefaultHandling, nil)
            return
        }

        let (disposition, credential) = evaluateServerTrustChallenge(
            host: challenge.protectionSpace.host,
            serverTrust: challenge.protectionSpace.serverTrust
        )
        completionHandler(disposition, credential)
    }

    internal func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        guard let originalURL = task.originalRequest?.url,
            let redirectedURL = request.url,
            Self.isSameOrigin(originalURL, redirectedURL)
        else {
            completionHandler(nil)
            return
        }
        completionHandler(request)
    }

    internal static func isSameOrigin(_ first: URL, _ second: URL) -> Bool {
        guard let firstScheme = first.scheme?.lowercased(),
            let secondScheme = second.scheme?.lowercased(),
            firstScheme == secondScheme,
            let firstHost = first.host?.lowercased(),
            let secondHost = second.host?.lowercased(),
            firstHost == secondHost
        else {
            return false
        }
        return effectivePort(for: first, scheme: firstScheme) == effectivePort(for: second, scheme: secondScheme)
    }

    private static func effectivePort(for url: URL, scheme: String) -> Int? {
        if let port = url.port {
            return port
        }
        switch scheme {
        case "https":
            return 443
        case "http":
            return 80
        default:
            return nil
        }
    }

    private func recordMismatch(expected: String, actual: String?) {
        mismatchState.withLock { state in
            state.counter &+= 1
            state.lastMismatch = FingerprintMismatchRecord(expected: expected, actual: actual)
        }
    }
}
