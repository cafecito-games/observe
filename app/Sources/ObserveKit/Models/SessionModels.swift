// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Hourly aggregated release-health session rollup returned by `GET /v1/sessions`.
public struct SessionRollup: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(projectID):\(bucketHour.timeIntervalSince1970):\(release):\(environment)"
    }

    public let projectID: String
    public let bucketHour: Date
    public let release: String
    public let environment: String
    public let total: Int64
    public let ok: Int64
    public let errored: Int64
    public let crashed: Int64
    public let abnormal: Int64
    /// Crash-free ratio in the range `0.0...1.0`.
    public let crashFreeRate: Double

    public init(
        projectID: String,
        bucketHour: Date,
        release: String,
        environment: String,
        total: Int64,
        ok: Int64,
        errored: Int64,
        crashed: Int64,
        abnormal: Int64,
        crashFreeRate: Double
    ) {
        self.projectID = projectID
        self.bucketHour = bucketHour
        self.release = release
        self.environment = environment
        self.total = total
        self.ok = ok
        self.errored = errored
        self.crashed = crashed
        self.abnormal = abnormal
        self.crashFreeRate = crashFreeRate
    }
}

/// Domain-level query specification for `GET /v1/sessions`.
public struct SessionQuery: Sendable, Hashable {
    public let project: String?
    public let timeRange: TimeRange?
    public let release: String?
    public let environment: String?

    public init(
        project: String? = nil,
        timeRange: TimeRange? = nil,
        release: String? = nil,
        environment: String? = nil
    ) {
        self.project = project
        self.timeRange = timeRange
        self.release = release
        self.environment = environment
    }
}
