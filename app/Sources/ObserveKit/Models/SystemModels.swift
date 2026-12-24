// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Liveness probe status returned by `GET /v1/healthz`.
public enum HealthStatus: String, Sendable, Hashable, CaseIterable, Codable {
    case ok
}

/// Readiness probe status returned by `GET /v1/readyz`.
public enum ReadinessStatus: String, Sendable, Hashable, CaseIterable, Codable {
    case ready
    case notReady
}

/// Metadata describing a single daily SQLite partition on the Observe server.
public struct PartitionInfo: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(day):\(path)"
    }

    public let day: String
    public let path: String
    public let sizeBytes: Int64
    public let isSealed: Bool
    public let isArchived: Bool

    public init(
        day: String,
        path: String,
        sizeBytes: Int64,
        isSealed: Bool,
        isArchived: Bool
    ) {
        self.day = day
        self.path = path
        self.sizeBytes = sizeBytes
        self.isSealed = isSealed
        self.isArchived = isArchived
    }
}

/// Self-observability telemetry snapshot returned by `GET /v1/stats`.
public struct ServerStats: Sendable, Hashable {
    public let uptimeSeconds: Int64
    public let envelopesAccepted: Int64
    public let envelopesRejected: Int64
    public let metricsIngested: Int64
    public let logsIngested: Int64
    public let eventsIngested: Int64
    public let attachmentsStored: Int64
    public let feedbackIngested: Int64
    public let transactionsStored: Int64
    public let sessionsIngested: Int64
    public let sdkDiscardedEvents: Int64
    public let unknownItems: Int64
    public let droppedOnBackpressure: Int64
    public let queueDepth: Int
    public let seriesCount: Int
    public let totalDiskBytes: Int64
    public let partitions: [PartitionInfo]

    public init(
        uptimeSeconds: Int64,
        envelopesAccepted: Int64,
        envelopesRejected: Int64,
        metricsIngested: Int64,
        logsIngested: Int64,
        eventsIngested: Int64,
        attachmentsStored: Int64,
        feedbackIngested: Int64,
        transactionsStored: Int64,
        sessionsIngested: Int64,
        sdkDiscardedEvents: Int64,
        unknownItems: Int64,
        droppedOnBackpressure: Int64,
        queueDepth: Int,
        seriesCount: Int,
        totalDiskBytes: Int64,
        partitions: [PartitionInfo]
    ) {
        self.uptimeSeconds = uptimeSeconds
        self.envelopesAccepted = envelopesAccepted
        self.envelopesRejected = envelopesRejected
        self.metricsIngested = metricsIngested
        self.logsIngested = logsIngested
        self.eventsIngested = eventsIngested
        self.attachmentsStored = attachmentsStored
        self.feedbackIngested = feedbackIngested
        self.transactionsStored = transactionsStored
        self.sessionsIngested = sessionsIngested
        self.sdkDiscardedEvents = sdkDiscardedEvents
        self.unknownItems = unknownItems
        self.droppedOnBackpressure = droppedOnBackpressure
        self.queueDepth = queueDepth
        self.seriesCount = seriesCount
        self.totalDiskBytes = totalDiskBytes
        self.partitions = partitions
    }
}

/// Configured Observe project returned by `GET /v1/projects`.
public struct ProjectSummary: Sendable, Hashable, Identifiable {
    public let id: String
    public let slug: String
    public let system: Bool
    public let stripIP: Bool
    public let allowedOrigins: [String]
    public let gitHubRepo: String?
    public let gitHubConfigured: Bool

    public init(
        id: String,
        slug: String,
        system: Bool = false,
        stripIP: Bool,
        allowedOrigins: [String],
        gitHubRepo: String? = nil,
        gitHubConfigured: Bool = false
    ) {
        self.id = id
        self.slug = slug
        self.system = system
        self.stripIP = stripIP
        self.allowedOrigins = allowedOrigins
        self.gitHubRepo = gitHubRepo
        self.gitHubConfigured = gitHubConfigured
    }
}
