// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Aggregated sample statistics for one transaction group (`name` and optional `operation`).
public struct DashboardTransactionSummaryRow: Sendable, Hashable, Identifiable {
    public let id: String
    public let name: String
    public let operation: String?
    public let sampleCount: Int
    public let errorCount: Int
    public let p99DurationMilliseconds: Double
    public let throughputPerSecond: Double?
    public let errorRate: Double
    public let representativeTraceID: String?
    public let errorSeverity: ObserveSeverity
    public let formattedP99: String
    public let formattedThroughput: String
    public let formattedErrorRate: String
    public let accessibilityLabel: String

    public init(
        id: String,
        name: String,
        operation: String?,
        sampleCount: Int,
        errorCount: Int,
        p99DurationMilliseconds: Double,
        throughputPerSecond: Double?,
        errorRate: Double,
        representativeTraceID: String?,
        errorSeverity: ObserveSeverity,
        formattedP99: String,
        formattedThroughput: String,
        formattedErrorRate: String,
        accessibilityLabel: String
    ) {
        self.id = id
        self.name = name
        self.operation = operation
        self.sampleCount = sampleCount
        self.errorCount = errorCount
        self.p99DurationMilliseconds = p99DurationMilliseconds
        self.throughputPerSecond = throughputPerSecond
        self.errorRate = errorRate
        self.representativeTraceID = representativeTraceID
        self.errorSeverity = errorSeverity
        self.formattedP99 = formattedP99
        self.formattedThroughput = formattedThroughput
        self.formattedErrorRate = formattedErrorRate
        self.accessibilityLabel = accessibilityLabel
    }
}

/// Complete pure presentation model for the `transactions` dashboard widget.
public struct DashboardTransactionsPresentation: Sendable, Hashable {
    public let rows: [DashboardTransactionSummaryRow]
    public let returnedRecordCount: Int
    public let validRecordCount: Int
    public let skippedInvalidCount: Int
    public let totalGroupCount: Int
    public let requestedLimit: Int?
    public let windowDurationSeconds: TimeInterval?
    public let isSampleLimited: Bool
    public let subtitle: String
    public let sampleCaption: String
    public let accessibilitySummary: String

    public var isEmpty: Bool {
        rows.isEmpty && skippedInvalidCount == 0
    }

    /// `true` when records were returned but every single one was rejected as negative or non-finite.
    public var hasOnlyInvalidRecords: Bool {
        rows.isEmpty && skippedInvalidCount > 0
    }
}
