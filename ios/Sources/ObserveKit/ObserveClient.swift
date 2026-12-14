// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

/// Readiness outcome returned by `GET /v1/readyz`.
internal enum ReadyzStatus: Sendable, Equatable {
    case ready(Components.Schemas.ReadyResponse)
    case notReady(Components.Schemas.ErrorModel)
}

/// Actor wrapping the OpenAPI-generated Observe Query API client.
///
/// Owns a single ephemeral `URLSession` configured with leaf certificate DER SHA-256 pinning,
/// applies bearer authentication, retries transient failures with exponential backoff and jitter,
/// and classifies all failures into ``ObserveError``.
public actor ObserveClient {
    /// Base URL of the Observe Query API server.
    public nonisolated let baseURL: URL
    /// Optional pinned SHA-256 fingerprint of the server's TLS leaf certificate.
    public nonisolated let pinnedFingerprint: CertificateFingerprint?
    /// Retry and backoff policy applied to transient failures.
    public nonisolated let retryPolicy: ObserveRetryPolicy

    internal typealias TraceBundleDecodeFunction = @Sendable (Data, (any Actor)?) async throws -> TraceBundle

    internal let tokenStore: BearerTokenStore
    internal let adminTokenStore: BearerTokenStore
    private let ownedURLSessionTransport: PinnedURLSessionTransport?
    internal let streamingTransport: any ObserveStreamingTransport
    internal nonisolated let pipelineTransport: ObservePipelineTransport
    internal nonisolated let traceBundleDecoder: TraceBundleDecodeFunction
    internal let nowProvider: NowFunction
    internal let generatedClient: Client

    /// Returns whether a non-empty bearer token is currently configured.
    public var hasBearerToken: Bool {
        tokenStore.currentToken != nil
    }

    /// Returns whether a non-empty admin bearer token is currently configured.
    public var hasAdminToken: Bool {
        adminTokenStore.currentToken != nil
    }

    /// Creates a client backed by an owned ephemeral `URLSession`.
    ///
    /// - Parameters:
    ///   - baseURL: Observe Query API base URL (must use `https` when `pinnedFingerprint` is set).
    ///   - bearerToken: Optional initial bearer token; may be omitted for unauthenticated routes
    ///     such as `/v1/enroll/claim` and set later via ``updateBearerToken(_:)``.
    ///   - pinnedFingerprint: Optional SHA-256 fingerprint of the server's leaf certificate DER bytes.
    ///   - retryPolicy: Retry policy for transient failures (defaults to ``ObserveRetryPolicy/default``).
    ///   - requestTimeout: Per-request timeout interval in seconds.
    ///   - resourceTimeout: Overall resource timeout interval in seconds.
    public init(
        baseURL: URL,
        bearerToken: String? = nil,
        adminToken: String? = nil,
        pinnedFingerprint: CertificateFingerprint? = nil,
        retryPolicy: ObserveRetryPolicy = .default,
        requestTimeout: TimeInterval = 30,
        resourceTimeout: TimeInterval = 60
    ) {
        let configuration = PinnedURLSessionTransport.makeDefaultConfiguration(
            timeoutIntervalForRequest: requestTimeout,
            timeoutIntervalForResource: resourceTimeout
        )
        self.init(
            baseURL: baseURL,
            bearerToken: bearerToken,
            adminToken: adminToken,
            pinnedFingerprint: pinnedFingerprint,
            retryPolicy: retryPolicy,
            sessionConfiguration: configuration
        )
    }

    /// Creates a client while parsing and validating a raw SHA-256 fingerprint string.
    ///
    /// Fails closed with ``ObserveError/badRequest(statusCode:message:)`` if a non-empty
    /// fingerprint string cannot be parsed into a valid 32-byte SHA-256 digest.
    public init(
        baseURL: URL,
        bearerToken: String? = nil,
        adminToken: String? = nil,
        pinnedFingerprintString: String?,
        retryPolicy: ObserveRetryPolicy = .default,
        requestTimeout: TimeInterval = 30,
        resourceTimeout: TimeInterval = 60
    ) throws {
        let parsedFingerprint = try Self.parseOptionalFingerprint(pinnedFingerprintString)
        self.init(
            baseURL: baseURL,
            bearerToken: bearerToken,
            adminToken: adminToken,
            pinnedFingerprint: parsedFingerprint,
            retryPolicy: retryPolicy,
            requestTimeout: requestTimeout,
            resourceTimeout: resourceTimeout
        )
    }

    internal init(
        baseURL: URL,
        bearerToken: String? = nil,
        adminToken: String? = nil,
        pinnedFingerprint: CertificateFingerprint? = nil,
        retryPolicy: ObserveRetryPolicy = .default,
        sessionConfiguration: URLSessionConfiguration,
        sleep: @escaping SleepFunction = { duration in try await Task.sleep(for: duration) },
        randomUnit: @escaping RandomUnitFunction = { Double.random(in: 0...1) },
        now: @escaping NowFunction = { Date() }
    ) {
        let sessionTransport = PinnedURLSessionTransport(
            baseURL: baseURL,
            pinnedFingerprint: pinnedFingerprint,
            configuration: sessionConfiguration
        )
        let tokenStore = BearerTokenStore(initialToken: bearerToken)
        let adminTokenStore = BearerTokenStore(initialToken: adminToken)
        let pipeline = ObservePipelineTransport(
            underlying: sessionTransport,
            tokenStore: tokenStore,
            adminTokenStore: adminTokenStore,
            retryPolicy: retryPolicy,
            sleep: sleep,
            randomUnit: randomUnit,
            now: now
        )

        self.baseURL = baseURL
        self.pinnedFingerprint = pinnedFingerprint
        self.retryPolicy = retryPolicy
        self.tokenStore = tokenStore
        self.adminTokenStore = adminTokenStore
        self.ownedURLSessionTransport = sessionTransport
        self.streamingTransport = sessionTransport
        self.pipelineTransport = pipeline
        self.traceBundleDecoder = { data, _ in
            try TraceBundleDecoder.decode(from: data)
        }
        self.nowProvider = now
        self.generatedClient = Client(
            serverURL: baseURL,
            configuration: Configuration(dateTranscoder: ObserveDateTranscoder()),
            transport: TraceCoverageCaptureTransport(
                underlying: LegacyLogCursorTransport(underlying: pipeline)
            )
        )
    }

    internal init(
        baseURL: URL,
        bearerToken: String? = nil,
        adminToken: String? = nil,
        pinnedFingerprint: CertificateFingerprint? = nil,
        retryPolicy: ObserveRetryPolicy = .default,
        transport: any ClientTransport,
        sleep: @escaping SleepFunction = { duration in try await Task.sleep(for: duration) },
        randomUnit: @escaping RandomUnitFunction = { Double.random(in: 0...1) },
        now: @escaping NowFunction = { Date() },
        decodeTraceBundle: @escaping TraceBundleDecodeFunction = { data, _ in
            try TraceBundleDecoder.decode(from: data)
        }
    ) {
        let tokenStore = BearerTokenStore(initialToken: bearerToken)
        let adminTokenStore = BearerTokenStore(initialToken: adminToken)
        let pipeline = ObservePipelineTransport(
            underlying: transport,
            tokenStore: tokenStore,
            adminTokenStore: adminTokenStore,
            retryPolicy: retryPolicy,
            sleep: sleep,
            randomUnit: randomUnit,
            now: now
        )

        self.baseURL = baseURL
        self.pinnedFingerprint = pinnedFingerprint
        self.retryPolicy = retryPolicy
        self.tokenStore = tokenStore
        self.adminTokenStore = adminTokenStore
        self.ownedURLSessionTransport = nil
        self.streamingTransport = ClientTransportStreamAdapter(underlying: transport)
        self.pipelineTransport = pipeline
        self.traceBundleDecoder = decodeTraceBundle
        self.nowProvider = now
        self.generatedClient = Client(
            serverURL: baseURL,
            configuration: Configuration(dateTranscoder: ObserveDateTranscoder()),
            transport: TraceCoverageCaptureTransport(
                underlying: LegacyLogCursorTransport(underlying: pipeline)
            )
        )
    }

    /// Updates the bearer token applied to subsequent authenticated requests.
    public func updateBearerToken(_ token: String?) {
        tokenStore.update(token)
    }

    /// Removes the configured bearer token so subsequent requests are sent unauthenticated.
    public func clearBearerToken() {
        tokenStore.update(nil)
    }

    /// Updates the optional admin bearer token preferred for dashboard write operations.
    public func updateAdminToken(_ token: String?) {
        adminTokenStore.update(token)
    }

    /// Removes the configured admin bearer token so dashboard writes fall back to the query token.
    public func clearAdminToken() {
        adminTokenStore.update(nil)
    }

    /// Invalidates and cancels the owned `URLSession`, releasing its delegate immediately.
    public func invalidate() {
        ownedURLSessionTransport?.invalidate()
    }

    /// Sends a raw HTTP request through the client's pinning, auth, retry, and error pipeline.
    internal func sendRaw(
        request: HTTPRequest,
        body: HTTPBody? = nil,
        operationID: String
    ) async throws -> (HTTPResponse, HTTPBody?) {
        try await perform {
            try await self.pipelineTransport.send(
                request,
                body: body,
                baseURL: self.baseURL,
                operationID: operationID
            )
        }
    }

    internal func perform<T: Sendable>(
        _ operation: @Sendable () async throws -> T
    ) async throws -> T {
        if Task.isCancelled {
            throw ObserveError.cancelled
        }
        do {
            return try await operation()
        } catch {
            throw ObserveError.classify(error)
        }
    }

    internal nonisolated func performNonisolated<T: Sendable>(
        _ operation: @Sendable () async throws -> T
    ) async throws -> T {
        if Task.isCancelled {
            throw ObserveError.cancelled
        }
        do {
            return try await operation()
        } catch {
            throw ObserveError.classify(error)
        }
    }

    private static func parseOptionalFingerprint(_ rawValue: String?) throws -> CertificateFingerprint? {
        guard let trimmed = rawValue?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        guard let parsed = CertificateFingerprint(rawValue: trimmed) else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "Invalid pinned certificate fingerprint."
            )
        }
        return parsed
    }
}
