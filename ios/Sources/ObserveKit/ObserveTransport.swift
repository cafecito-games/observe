// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import OpenAPIURLSession

internal typealias SleepFunction = @Sendable (Duration) async throws -> Void
internal typealias RandomUnitFunction = @Sendable () -> Double
internal typealias NowFunction = @Sendable () -> Date

/// `ClientTransport` owning an ephemeral `URLSession` pair configured with leaf
/// certificate SHA-256 pinning and TLS 1.2+ enforcement (one for unary requests and one
/// long-lived session for SSE streaming).
internal final class PinnedURLSessionTransport: ClientTransport, Sendable {
    private let session: URLSession
    internal let streamingSession: URLSession
    internal let delegate: PinnedCertificateDelegate
    private let underlying: URLSessionTransport
    internal let pinnedFingerprint: CertificateFingerprint?
    private let invalidated = LockedValue(false)

    internal init(
        baseURL: URL,
        pinnedFingerprint: CertificateFingerprint?,
        configuration: URLSessionConfiguration = PinnedURLSessionTransport.makeDefaultConfiguration()
    ) {
        let delegate = PinnedCertificateDelegate(
            pinnedFingerprint: pinnedFingerprint,
            expectedHost: baseURL.host
        )
        let session = URLSession(configuration: configuration, delegate: delegate, delegateQueue: nil)
        let streamingConfiguration = Self.makeStreamingConfiguration(from: configuration)
        let streamingSession = URLSession(
            configuration: streamingConfiguration,
            delegate: delegate,
            delegateQueue: nil
        )
        self.session = session
        self.streamingSession = streamingSession
        self.delegate = delegate
        self.pinnedFingerprint = pinnedFingerprint
        let transportConfiguration = URLSessionTransport.Configuration(
            session: session, httpBodyProcessingMode: .buffered)
        self.underlying = URLSessionTransport(configuration: transportConfiguration)
    }

    deinit {
        invalidate()
    }

    internal static func makeDefaultConfiguration(
        timeoutIntervalForRequest: TimeInterval = 30,
        timeoutIntervalForResource: TimeInterval = 60
    ) -> URLSessionConfiguration {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.urlCache = nil
        configuration.httpCookieStorage = nil
        configuration.httpShouldSetCookies = false
        configuration.requestCachePolicy = .reloadIgnoringLocalCacheData
        configuration.tlsMinimumSupportedProtocolVersion = .TLSv12
        configuration.timeoutIntervalForRequest = timeoutIntervalForRequest
        configuration.timeoutIntervalForResource = timeoutIntervalForResource
        return configuration
    }

    internal func invalidate() {
        let shouldInvalidate = invalidated.withLock { alreadyInvalidated in
            if alreadyInvalidated {
                return false
            }
            alreadyInvalidated = true
            return true
        }
        if shouldInvalidate {
            session.invalidateAndCancel()
            streamingSession.invalidateAndCancel()
        }
    }

    internal func send(
        _ request: HTTPRequest,
        body: HTTPBody?,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, HTTPBody?) {
        if let pinnedFingerprint, baseURL.scheme?.lowercased() != "https" {
            throw ObserveError.fingerprintMismatch(
                expected: pinnedFingerprint.canonicalString,
                actual: nil
            )
        }

        let mismatchSnapshot = delegate.mismatchCount
        do {
            return try await underlying.send(
                request,
                body: body,
                baseURL: baseURL,
                operationID: operationID
            )
        } catch {
            if let mismatch = matchingPinFailure(for: error, since: mismatchSnapshot) {
                throw ObserveError.fingerprintMismatch(
                    expected: mismatch.expected,
                    actual: mismatch.actual
                )
            }
            throw ObserveError.classify(error)
        }
    }

    internal func matchingPinFailure(
        for error: any Error,
        since snapshot: UInt64
    ) -> FingerprintMismatchRecord? {
        guard Self.isPinningFailureCandidate(error) else {
            return nil
        }
        return delegate.mismatch(since: snapshot)
    }

    internal static func isPinningFailureCandidate(_ error: any Error) -> Bool {
        guard let urlError = error as? URLError else { return false }
        switch urlError.code {
        case .cancelled, .secureConnectionFailed, .serverCertificateHasBadDate, .serverCertificateUntrusted,
            .serverCertificateHasUnknownRoot, .serverCertificateNotYetValid, .clientCertificateRejected:
            return true
        default:
            return false
        }
    }
}

/// Transport middleware applying bearer authentication, error classification,
/// and transient-only retry with exponential backoff + jitter.
internal struct ObservePipelineTransport: ClientTransport, Sendable {
    internal static let putDashboardDryRunOperationID = "putDashboardDryRun"

    private static let unauthenticatedOperations: Set<String> = [
        Operations.getHealthz.id,
        Operations.getReadyz.id,
        Operations.claimEnrollCode.id,
        "claimEnrollment",
    ]
    private static let adminPreferredOperations: Set<String> = [
        Operations.putDashboard.id, putDashboardDryRunOperationID, Operations.deleteDashboard.id,
    ]
    private static let dashboardReadOperations: Set<String> = [
        Operations.listDashboards.id, Operations.getDashboard.id,
    ]
    private static let nonRetryableOperations: Set<String> = [
        Operations.createIssueGitHubIssue.id, Operations.putDashboard.id, Operations.deleteDashboard.id,
    ]
    private static let maxBufferedRequestBodyBytes = 1 << 20
    private static let maxErrorResponseBodyBytes = 64 * 1024

    private let underlying: any ClientTransport
    private let tokenStore: BearerTokenStore
    private let adminTokenStore: BearerTokenStore
    private let retryPolicy: ObserveRetryPolicy
    private let sleep: SleepFunction
    private let randomUnit: RandomUnitFunction
    private let now: NowFunction

    internal init(
        underlying: any ClientTransport,
        tokenStore: BearerTokenStore,
        adminTokenStore: BearerTokenStore = BearerTokenStore(initialToken: nil),
        retryPolicy: ObserveRetryPolicy,
        sleep: @escaping SleepFunction = { duration in try await Task.sleep(for: duration) },
        randomUnit: @escaping RandomUnitFunction = { Double.random(in: 0...1) },
        now: @escaping NowFunction = { Date() }
    ) {
        self.underlying = underlying
        self.tokenStore = tokenStore
        self.adminTokenStore = adminTokenStore
        self.retryPolicy = retryPolicy
        self.sleep = sleep
        self.randomUnit = randomUnit
        self.now = now
    }

    internal func send(
        _ request: HTTPRequest,
        body: HTTPBody?,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, HTTPBody?) {
        let preparedRequest = applyingBearerAuth(to: request, operationID: operationID)
        let replayableBodyData = try await bufferBodyIfRetryable(body, operationID: operationID)

        var retryAttempt = 0
        while true {
            if Task.isCancelled {
                throw ObserveError.cancelled
            }

            let attemptBody = replayableBodyData.map { HTTPBody($0) } ?? body
            switch await executeAttempt(
                request: preparedRequest,
                body: attemptBody,
                baseURL: baseURL,
                operationID: operationID
            ) {
            case .success(let result):
                return result
            case .failure(let failure):
                guard
                    let delay = nextRetryDelay(
                        for: failure,
                        retryAttempt: retryAttempt,
                        operationID: operationID
                    )
                else {
                    throw failure
                }
                retryAttempt += 1
                try await performBackoffSleep(delay)
            }
        }
    }

    private func bufferBodyIfRetryable(_ body: HTTPBody?, operationID: String) async throws -> Data? {
        guard let body, retryPolicy.maxRetries > 0, !Self.nonRetryableOperations.contains(operationID) else {
            return nil
        }
        return try await collectBodyData(body, maxBytes: Self.maxBufferedRequestBodyBytes)
    }

    private func executeAttempt(
        request: HTTPRequest,
        body: HTTPBody?,
        baseURL: URL,
        operationID: String
    ) async -> Result<(HTTPResponse, HTTPBody?), ObserveError> {
        do {
            let (response, responseBody) = try await underlying.send(
                request,
                body: body,
                baseURL: baseURL,
                operationID: operationID
            )
            if shouldPassThrough(response: response, operationID: operationID) {
                return .success((response, responseBody))
            }
            let errorMessage = try await extractErrorMessage(from: responseBody)
            let retryAfter =
                response.status.code == 429
                ? RetryAfterParser.parse(response.headerFields[.retryAfter], now: now())
                : nil
            return .failure(
                ObserveError.fromHTTPStatus(
                    response.status.code,
                    retryAfter: retryAfter,
                    message: errorMessage
                )
            )
        } catch {
            return .failure(ObserveError.classify(error))
        }
    }

    private func nextRetryDelay(
        for failure: ObserveError,
        retryAttempt: Int,
        operationID: String
    ) -> Duration? {
        guard !Self.nonRetryableOperations.contains(operationID), failure.isRetryable else {
            return nil
        }
        let retryAfter: TimeInterval?
        if case .rateLimited(let headerDelay, _) = failure {
            retryAfter = headerDelay
        } else {
            retryAfter = nil
        }
        return retryPolicy.delay(
            forRetryAttempt: retryAttempt,
            retryAfter: retryAfter,
            randomUnit: randomUnit
        )
    }

    private func performBackoffSleep(_ delay: Duration) async throws {
        do {
            try await sleep(delay)
        } catch is CancellationError {
            throw ObserveError.cancelled
        } catch {
            throw ObserveError.classify(error)
        }
    }

    private func applyingBearerAuth(to request: HTTPRequest, operationID: String) -> HTTPRequest {
        guard !Self.unauthenticatedOperations.contains(operationID),
            request.headerFields[.authorization] == nil,
            let token = resolvedBearerToken(for: operationID)
        else {
            return request
        }

        var authenticated = request
        authenticated.headerFields[.authorization] = "Bearer \(token)"
        return authenticated
    }

    private func resolvedBearerToken(for operationID: String) -> String? {
        if Self.adminPreferredOperations.contains(operationID) {
            return adminTokenStore.currentToken ?? tokenStore.currentToken
        }
        if Self.dashboardReadOperations.contains(operationID) {
            return tokenStore.currentToken ?? adminTokenStore.currentToken
        }
        return tokenStore.currentToken
    }

    private func shouldPassThrough(response: HTTPResponse, operationID: String) -> Bool {
        if (200..<300).contains(response.status.code) {
            return true
        }
        // GET /v1/readyz documents 503 with a typed ErrorModel payload.
        if operationID == Operations.getReadyz.id, response.status.code == 503 {
            return true
        }
        let isDashboardPut =
            operationID == Operations.putDashboard.id || operationID == Self.putDashboardDryRunOperationID
        if isDashboardPut && (response.status.code == 409 || response.status.code == 422) {
            return true
        }
        return false
    }

    private func collectBodyData(_ body: HTTPBody, maxBytes: Int) async throws -> Data {
        do {
            return try await Data(collecting: body, upTo: maxBytes)
        } catch is CancellationError {
            throw ObserveError.cancelled
        } catch {
            throw ObserveError.badRequest(
                statusCode: 413,
                message: "Request body exceeds retry buffer limit."
            )
        }
    }

    private func extractErrorMessage(from responseBody: HTTPBody?) async throws -> String? {
        guard let data = try await collectErrorBodyData(from: responseBody), !data.isEmpty else {
            return nil
        }
        return Self.decodeErrorMessage(from: data)
    }

    private func collectErrorBodyData(from responseBody: HTTPBody?) async throws -> Data? {
        if Task.isCancelled {
            throw ObserveError.cancelled
        }
        guard let responseBody else {
            return nil
        }
        do {
            let data = try await Data(collecting: responseBody, upTo: Self.maxErrorResponseBodyBytes)
            if Task.isCancelled {
                throw ObserveError.cancelled
            }
            return data
        } catch {
            if ObserveError.classify(error) == .cancelled || Task.isCancelled {
                throw ObserveError.cancelled
            }
            return nil
        }
    }

    internal static func decodeErrorMessage(from data: Data) -> String? {
        if let envelope = try? JSONDecoder().decode(ServerErrorEnvelope.self, from: data) {
            for candidate in [envelope.error, envelope.detail, envelope.title] {
                if let trimmed = candidate?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty {
                    return trimmed
                }
            }
        }
        if let text = String(data: data, encoding: .utf8) {
            let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                return trimmed
            }
        }
        return nil
    }
}

private struct ServerErrorEnvelope: Decodable {
    let error: String?
    let detail: String?
    let title: String?
}
