// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Security
import Testing

@testable import ObserveKit

@Suite("Certificate Pinning")
struct CertificatePinningTests {
    // Two synthetic EC P-256 self-signed X.509 certificates (DER, base64-encoded)
    // used exclusively for offline SecCertificate / SecTrust pinning verification.
    private static let certificateABase64 =
        "MIIBhzCCAS2gAwIBAgIUMitzj4WWuSmGzKRBdO9JuASW9scwCgYIKoZIzj0EAwIw"
        + "GTEXMBUGA1UEAwwOb2JzZXJ2ZS1hLnRlc3QwHhcNMjYxMjA4MTQwNDAwWhcNMzYx"
        + "MjA1MTQwNDAwWjAZMRcwFQYDVQQDDA5vYnNlcnZlLWEudGVzdDBZMBMGByqGSM49"
        + "AgEGCCqGSM49AwEHA0IABLC13kKQWZhGTYsHQEp1twLQM2R8/RMFj5EJ9BatuKvQ"
        + "NOlKDLg1ONS9Jt5B5QHoujnGEoDFj/Y3nxAnEcnv5UqjUzBRMB0GA1UdDgQWBBTq"
        + "vk3yvIqHvolbxpILFd5qfuT+NjAfBgNVHSMEGDAWgBTqvk3yvIqHvolbxpILFd5q"
        + "fuT+NjAPBgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0gAMEUCIQDsENbSffc4"
        + "EkrzhnupNl60yw2kjN8qAemWUoOBoUOYnAIgQeSk8p/ul7EoMdidY2Pfu9ThZ3V0"
        + "0iQ9NUpvAhMLfS4="
    private static let certificateAFingerprint =
        "sha256:ea9309de5cf6793320d3ee0b37c11c71da04ef915a0ffea52d3d1d84b0ef6ccf"

    private static let certificateBBase64 =
        "MIIBiDCCAS2gAwIBAgIUBzQi1t4a9n6nmAbdxhfPffvK2BswCgYIKoZIzj0EAwIw"
        + "GTEXMBUGA1UEAwwOb2JzZXJ2ZS1iLnRlc3QwHhcNMjYxMjA4MTQwNDAwWhcNMzYx"
        + "MjA1MTQwNDAwWjAZMRcwFQYDVQQDDA5vYnNlcnZlLWIudGVzdDBZMBMGByqGSM49"
        + "AgEGCCqGSM49AwEHA0IABL9VIDt6MLw49ISt4C154lN7O85l5SSaHUbKXITr1LwZ"
        + "HuYuTAGAyvQ2fhNSrH6bhqJ9tQe4m7UojZt87bn2zBCjUzBRMB0GA1UdDgQWBBRX"
        + "UNHDrx/butW8V79xt3kBEz8rxDAfBgNVHSMEGDAWgBRXUNHDrx/butW8V79xt3kB"
        + "Ez8rxDAPBgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0kAMEYCIQDjZ5S+zpMF"
        + "zPehsEVy3rptuFEWke6WfEb4PsqTQ5f36wIhALA6s7zjF/S3SKJj+V86PLPXyUd8"
        + "blzInt9wFSNqV1mO"
    private static let certificateBFingerprint =
        "sha256:d409e3be9e79b50bd0295bb4d2d6b5f8bde0e8336100e5b119a765183acc74f0"

    @Test("Normalizes sha256-prefixed, bare hex, and colon-separated fingerprints")
    func normalizesSupportedFormats() throws {
        let canonical = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        let colonSeparated =
            "01:23:45:67:89:AB:CD:EF:01:23:45:67:89:ab:cd:ef:"
            + "01:23:45:67:89:AB:CD:EF:01:23:45:67:89:ab:cd:ef"

        let candidates = [
            canonical,
            "  SHA256:0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF \n",
            "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
            colonSeparated,
            "sha256:\(colonSeparated)",
            "SHA256:\(colonSeparated)",
        ]

        for candidate in candidates {
            let parsed = try #require(CertificateFingerprint(rawValue: candidate))
            #expect(parsed.canonicalString == canonical)
            #expect(parsed.digest.count == 32)
        }
    }

    @Test("Rejects malformed fingerprints fail-closed")
    func rejectsMalformedFingerprints() {
        let invalidCandidates = [
            "",
            "   ",
            "sha256:",
            "sha256:bad",
            "sha1:0123456789abcdef0123456789abcdef01234567",
            "md5:0123456789abcdef0123456789abcdef",
            "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde",
            "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef00",
            "sha256:zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz",
            "01::23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd",
            ":01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef",
        ]

        for candidate in invalidCandidates {
            #expect(CertificateFingerprint(rawValue: candidate) == nil)
        }
        #expect(CertificateFingerprint(digest: Data(repeating: 0, count: 31)) == nil)
        #expect(CertificateFingerprint(digest: Data(repeating: 0, count: 33)) == nil)
    }

    @Test("Performs constant-time digest comparison across all 32 bytes")
    func comparesDigestsInConstantTime() throws {
        let baselineBytes = [UInt8](repeating: 0xAA, count: 32)
        let baseline = try #require(CertificateFingerprint(digest: Data(baselineBytes)))
        let identical = try #require(CertificateFingerprint(digest: Data(baselineBytes)))

        #expect(baseline.constantTimeEquals(identical))
        #expect(baseline == identical)

        for byteIndex in [0, 15, 31] {
            var mutated = baselineBytes
            mutated[byteIndex] ^= 0x01
            let candidate = try #require(CertificateFingerprint(digest: Data(mutated)))
            #expect(!baseline.constantTimeEquals(candidate))
            #expect(baseline != candidate)
        }

        #expect(!CertificateFingerprint.constantTimeEquals(Data(), Data()))
        #expect(!CertificateFingerprint.constantTimeEquals(Data([1, 2]), Data([1, 2, 3])))
    }

    @Test("Evaluates synthetic SecTrust leaf DER certificate against pinned SHA-256")
    func evaluatesSyntheticSecTrust() throws {
        let trustA = try makeTrust(base64DER: Self.certificateABase64)
        let trustB = try makeTrust(base64DER: Self.certificateBBase64)
        let pinA = try #require(CertificateFingerprint(rawValue: Self.certificateAFingerprint))
        let pinB = try #require(CertificateFingerprint(rawValue: Self.certificateBFingerprint))

        let evaluator = CertificatePinEvaluator(pinnedFingerprint: pinA)
        #expect(evaluator.evaluate(serverTrust: trustA) == .matched)
        #expect(evaluator.evaluate(serverTrust: trustB) == .mismatched(expected: pinA, actual: pinB))
    }

    @Test("Delegate accepts matching pinned leaf cert and cancels mismatched certs")
    func delegateHandlesServerTrustChallenges() throws {
        let trustA = try makeTrust(base64DER: Self.certificateABase64)
        let trustB = try makeTrust(base64DER: Self.certificateBBase64)
        let pinA = try #require(CertificateFingerprint(rawValue: Self.certificateAFingerprint))

        let delegate = PinnedCertificateDelegate(
            pinnedFingerprint: pinA,
            expectedHost: "observe-a.test"
        )

        let beforeMatch = delegate.mismatchCount
        let matchResult = delegate.evaluateServerTrustChallenge(host: "OBSERVE-A.TEST", serverTrust: trustA)
        #expect(matchResult.0 == .useCredential)
        #expect(matchResult.1 != nil)
        #expect(delegate.mismatch(since: beforeMatch) == nil)

        let beforeMismatch = delegate.mismatchCount
        let mismatchResult = delegate.evaluateServerTrustChallenge(host: "observe-a.test", serverTrust: trustB)
        #expect(mismatchResult.0 == .cancelAuthenticationChallenge)
        #expect(mismatchResult.1 == nil)
        let recordedMismatch = try #require(delegate.mismatch(since: beforeMismatch))
        #expect(recordedMismatch.expected == Self.certificateAFingerprint)
        #expect(recordedMismatch.actual == Self.certificateBFingerprint)

        let beforeWrongHost = delegate.mismatchCount
        let wrongHostResult = delegate.evaluateServerTrustChallenge(host: "attacker.test", serverTrust: trustA)
        #expect(wrongHostResult.0 == .cancelAuthenticationChallenge)
        #expect(wrongHostResult.1 == nil)
        let wrongHostRecord = try #require(delegate.mismatch(since: beforeWrongHost))
        #expect(wrongHostRecord.expected == Self.certificateAFingerprint)
        #expect(wrongHostRecord.actual == nil)

        let beforeMissingTrust = delegate.mismatchCount
        let missingTrustResult = delegate.evaluateServerTrustChallenge(host: "observe-a.test", serverTrust: nil)
        #expect(missingTrustResult.0 == .cancelAuthenticationChallenge)
        #expect(missingTrustResult.1 == nil)
        let missingTrustRecord = try #require(delegate.mismatch(since: beforeMissingTrust))
        #expect(missingTrustRecord.actual == nil)
    }

    @Test("Delegate performs default handling when no fingerprint pin is configured")
    func delegateDefaultsWhenUnpinned() throws {
        let trustA = try makeTrust(base64DER: Self.certificateABase64)
        let delegate = PinnedCertificateDelegate(pinnedFingerprint: nil, expectedHost: "observe-a.test")

        let result = delegate.evaluateServerTrustChallenge(host: "observe-a.test", serverTrust: trustA)
        #expect(result.0 == .performDefaultHandling)
        #expect(result.1 == nil)
    }

    @Test("Redirect origin guard blocks cross-origin and scheme-downgrading redirects")
    func blocksUnsafeRedirects() throws {
        let httpsBase = try #require(URL(string: "https://observe.example.com/v1/stats"))
        let httpsExplicitPort = try #require(URL(string: "https://OBSERVE.EXAMPLE.COM:443/v1/projects"))
        let httpDowngrade = try #require(URL(string: "http://observe.example.com/v1/stats"))
        let differentHost = try #require(URL(string: "https://evil.example.com/v1/stats"))
        let differentPort = try #require(URL(string: "https://observe.example.com:8443/v1/stats"))

        #expect(PinnedCertificateDelegate.isSameOrigin(httpsBase, httpsExplicitPort))
        #expect(!PinnedCertificateDelegate.isSameOrigin(httpsBase, httpDowngrade))
        #expect(!PinnedCertificateDelegate.isSameOrigin(httpsBase, differentHost))
        #expect(!PinnedCertificateDelegate.isSameOrigin(httpsBase, differentPort))
    }

    @Test("Pinned client rejects plaintext HTTP URLs fail-closed without network I/O")
    func rejectsPlaintextHTTPWhenPinned() async throws {
        let pin = try #require(CertificateFingerprint(rawValue: Self.certificateAFingerprint))
        let sleepRecorder = SleepRecorder()
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [FailingURLProtocol.self]

        let client = ObserveClient(
            baseURL: try #require(URL(string: "http://observe-a.test")),
            bearerToken: "obs_dev_secret",
            pinnedFingerprint: pin,
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 0.1, maxDelay: 1.0, jitterFactor: 0),
            sessionConfiguration: configuration,
            sleep: { duration in sleepRecorder.record(duration) }
        )
        defer { Task { await client.invalidate() } }

        do {
            _ = try await client.getHealthz()
            Issue.record("Expected fingerprintMismatch error for plaintext HTTP with pinned fingerprint")
        } catch let error as ObserveError {
            #expect(error == .fingerprintMismatch(expected: Self.certificateAFingerprint, actual: nil))
            #expect(!error.isRetryable)
            #expect(error.requiresReenrollment)
        }
        #expect(sleepRecorder.recorded.isEmpty)
    }

    @Test("URLSession-backed client sends bearer auth through stub URLProtocol with zero network I/O")
    func urlSessionTransportRoundTripViaStubURLProtocol() async throws {
        StubURLProtocol.reset()
        StubURLProtocol.setHandler { request in
            let url = try #require(request.url)
            let response = try #require(
                HTTPURLResponse(
                    url: url,
                    statusCode: 200,
                    httpVersion: "HTTP/1.1",
                    headerFields: ["Content-Type": "application/json"]
                )
            )
            let payload = Data(
                #"{"projects":[{"id":"proj-1","slug":"uzir","strip_ip":true,"github_configured":false}]}"#.utf8
            )
            return (response, payload)
        }

        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [StubURLProtocol.self]

        let client = ObserveClient(
            baseURL: try #require(URL(string: "https://observe-a.test")),
            bearerToken: "obs_dev_protocol_token",
            pinnedFingerprint: try #require(CertificateFingerprint(rawValue: Self.certificateAFingerprint)),
            retryPolicy: .disabled,
            sessionConfiguration: configuration
        )
        defer { Task { await client.invalidate() } }

        let response = try await client.listProjects()
        #expect(response.projects.count == 1)
        #expect(response.projects.first?.slug == "uzir")

        let capturedHeaders = StubURLProtocol.capturedAuthorizationHeaders
        #expect(capturedHeaders == ["Bearer obs_dev_protocol_token"])
    }

    private func makeTrust(base64DER: String) throws -> SecTrust {
        let derData = try #require(Data(base64Encoded: base64DER))
        let certificate = try #require(SecCertificateCreateWithData(nil, derData as CFData))
        var trust: SecTrust?
        let status = SecTrustCreateWithCertificates(certificate, SecPolicyCreateBasicX509(), &trust)
        #expect(status == errSecSuccess)
        return try #require(trust)
    }
}

private final class FailingURLProtocol: URLProtocol, @unchecked Sendable {
    override static func canInit(with request: URLRequest) -> Bool { true }
    override static func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        client?.urlProtocol(
            self,
            didFailWithError: URLError(.notConnectedToInternet)
        )
    }

    override func stopLoading() {}
}

private final class StubURLProtocol: URLProtocol, @unchecked Sendable {
    typealias Handler = @Sendable (URLRequest) throws -> (HTTPURLResponse, Data)

    private struct State: Sendable {
        var handler: Handler?
        var authorizationHeaders: [String?] = []
    }

    private static let state = LockedValue(State())

    static func reset() {
        state.withLock { current in
            current.handler = nil
            current.authorizationHeaders = []
        }
    }

    static func setHandler(_ handler: @escaping Handler) {
        state.withLock { current in
            current.handler = handler
        }
    }

    static var capturedAuthorizationHeaders: [String?] {
        state.withLock { $0.authorizationHeaders }
    }

    override static func canInit(with request: URLRequest) -> Bool { true }
    override static func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let handler = Self.state.withLock { current -> Handler? in
            current.authorizationHeaders.append(request.value(forHTTPHeaderField: "Authorization"))
            return current.handler
        }

        guard let handler else {
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
            return
        }

        do {
            let (response, data) = try handler(request)
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}
