// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Active per-server service container paired with its cache and client teardown handler.
public struct ObserveServiceSession: Sendable {
    public let serverID: String
    public let container: ObserveServiceContainer
    private let onInvalidate: @Sendable () async -> Void

    public init(
        serverID: String,
        container: ObserveServiceContainer,
        onInvalidate: @escaping @Sendable () async -> Void = {}
    ) {
        self.serverID = serverID
        self.container = container
        self.onInvalidate = onInvalidate
    }

    /// Discards every cached response in ``container`` and releases owned transport resources.
    public func invalidate() async {
        await container.invalidateAllCaches()
        await onInvalidate()
    }
}

/// Seam creating an ``ObserveServiceSession`` bound to an enrolled server's URL, bearer token,
/// and pinned TLS certificate fingerprint.
public protocol ObserveServiceSessionFactory: Sendable {
    func makeSession(
        for profile: ServerProfileSnapshot,
        credentials: ServerCredentials
    ) -> ObserveServiceSession
}

/// Production factory wiring ``ObserveClient`` and ``ObserveServiceContainer/live(client:cacheConfiguration:now:)``
/// for an enrolled server profile.
public struct LiveObserveServiceSessionFactory: ObserveServiceSessionFactory {
    private let cacheConfiguration: ObserveServiceCacheConfiguration

    public init(cacheConfiguration: ObserveServiceCacheConfiguration = .default) {
        self.cacheConfiguration = cacheConfiguration
    }

    public func makeSession(
        for profile: ServerProfileSnapshot,
        credentials: ServerCredentials
    ) -> ObserveServiceSession {
        let client = ObserveClient(
            baseURL: profile.baseURL,
            bearerToken: credentials.token,
            pinnedFingerprint: credentials.pinnedFingerprint ?? profile.pinnedFingerprint
        )
        let container = ObserveServiceContainer.live(
            client: client,
            cacheConfiguration: cacheConfiguration
        )
        return ObserveServiceSession(
            serverID: profile.id,
            container: container,
            onInvalidate: {
                await client.invalidate()
            }
        )
    }
}
