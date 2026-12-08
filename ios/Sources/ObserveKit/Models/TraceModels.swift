// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Execution outcome of a performance transaction or child span.
public enum SpanStatus: Sendable, Hashable, Codable {
    case ok
    case cancelled
    case unknown
    case unknownError
    case invalidArgument
    case deadlineExceeded
    case notFound
    case alreadyExists
    case permissionDenied
    case resourceExhausted
    case failedPrecondition
    case aborted
    case outOfRange
    case unimplemented
    case internalError
    case unavailable
    case dataLoss
    case unauthenticated
    case other(String)

    private static let wireStatusTable: [String: SpanStatus] = [
        "ok": .ok,
        "cancelled": .cancelled,
        "canceled": .cancelled,
        "unknown": .unknown,
        "unknown_error": .unknownError,
        "invalid_argument": .invalidArgument,
        "deadline_exceeded": .deadlineExceeded,
        "not_found": .notFound,
        "already_exists": .alreadyExists,
        "permission_denied": .permissionDenied,
        "resource_exhausted": .resourceExhausted,
        "failed_precondition": .failedPrecondition,
        "aborted": .aborted,
        "out_of_range": .outOfRange,
        "unimplemented": .unimplemented,
        "internal_error": .internalError,
        "unavailable": .unavailable,
        "data_loss": .dataLoss,
        "unauthenticated": .unauthenticated,
    ]

    public init(wireValue: String) {
        let normalized = wireValue.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        self = Self.wireStatusTable[normalized] ?? .other(normalized)
    }

    /// Canonical wire spelling of this span status.
    public var rawValue: String {
        switch self {
        case .ok:
            return "ok"
        case .cancelled:
            return "cancelled"
        case .unknown:
            return "unknown"
        case .unknownError:
            return "unknown_error"
        case .invalidArgument:
            return "invalid_argument"
        case .deadlineExceeded:
            return "deadline_exceeded"
        case .notFound:
            return "not_found"
        case .alreadyExists:
            return "already_exists"
        case .permissionDenied:
            return "permission_denied"
        case .resourceExhausted:
            return "resource_exhausted"
        case .failedPrecondition:
            return "failed_precondition"
        case .aborted:
            return "aborted"
        case .outOfRange:
            return "out_of_range"
        case .unimplemented:
            return "unimplemented"
        case .internalError:
            return "internal_error"
        case .unavailable:
            return "unavailable"
        case .dataLoss:
            return "data_loss"
        case .unauthenticated:
            return "unauthenticated"
        case .other(let value):
            return value
        }
    }

    /// Indicates whether this span status represents an error or failure outcome.
    public var isError: Bool {
        switch self {
        case .ok, .unknown:
            return false
        case .other(let value):
            return value != "unset" && value != "ok"
        case .cancelled,
            .unknownError,
            .invalidArgument,
            .deadlineExceeded,
            .notFound,
            .alreadyExists,
            .permissionDenied,
            .resourceExhausted,
            .failedPrecondition,
            .aborted,
            .outOfRange,
            .unimplemented,
            .internalError,
            .unavailable,
            .dataLoss,
            .unauthenticated:
            return true
        }
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        let rawValue = try container.decode(String.self)
        self.init(wireValue: rawValue)
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(rawValue)
    }
}

/// A single span inside a trace waterfall (either a transaction root span or a child span).
public struct TraceSpan: Sendable, Hashable, Identifiable {
    public var id: String {
        spanID
    }

    public let spanID: String
    public let parentSpanID: String?
    public let traceID: String
    public let operation: String?
    public let description: String?
    public let status: SpanStatus?
    public let startTimestamp: Date
    public let endTimestamp: Date
    public let service: String?
    public let attributes: [String: JSONValue]

    /// Elapsed duration of this span in seconds.
    public var duration: TimeInterval {
        max(endTimestamp.timeIntervalSince(startTimestamp), 0)
    }

    /// Whether this span completed with an error status.
    public var isError: Bool {
        status?.isError ?? false
    }

    public init(
        spanID: String,
        parentSpanID: String? = nil,
        traceID: String,
        operation: String? = nil,
        description: String? = nil,
        status: SpanStatus? = nil,
        startTimestamp: Date,
        endTimestamp: Date,
        service: String? = nil,
        attributes: [String: JSONValue] = [:]
    ) {
        self.spanID = spanID
        self.parentSpanID = parentSpanID
        self.traceID = traceID
        self.operation = operation
        self.description = description
        self.status = status
        self.startTimestamp = startTimestamp
        self.endTimestamp = endTimestamp
        self.service = service
        self.attributes = attributes
    }
}

/// Performance transaction record returned by `GET /v1/transactions` and `GET /v1/traces/{trace_id}`.
public struct TransactionRecord: Sendable, Hashable, Identifiable {
    public var id: String {
        eventID
    }

    public let eventID: String
    public let traceID: String
    public let spanID: String
    public let parentSpanID: String?
    public let startTimestamp: Date
    public let timestamp: Date
    public let projectID: String
    public let name: String
    public let operation: String?
    public let status: SpanStatus?
    public let durationMilliseconds: Double
    public let service: String?
    public let serverID: String?
    public let environment: String?
    public let release: String?
    public let spanCount: Int
    public let spans: [TraceSpan]
    public let tags: [String: String]
    public let payload: [String: JSONValue]

    /// Transaction duration in seconds.
    public var duration: TimeInterval {
        durationMilliseconds / 1_000
    }

    /// Whether this transaction completed with an error status.
    public var isError: Bool {
        status?.isError ?? false
    }

    /// Represents this transaction itself as a waterfall span node.
    public var rootSpan: TraceSpan {
        TraceSpan(
            spanID: spanID,
            parentSpanID: parentSpanID,
            traceID: traceID,
            operation: operation,
            description: name,
            status: status,
            startTimestamp: startTimestamp,
            endTimestamp: timestamp,
            service: service,
            attributes: tags.mapValues { .string($0) }
        )
    }

    public init(
        eventID: String,
        traceID: String,
        spanID: String,
        parentSpanID: String? = nil,
        startTimestamp: Date? = nil,
        timestamp: Date,
        projectID: String,
        name: String,
        operation: String? = nil,
        status: SpanStatus? = nil,
        durationMilliseconds: Double,
        service: String? = nil,
        serverID: String? = nil,
        environment: String? = nil,
        release: String? = nil,
        spanCount: Int,
        spans: [TraceSpan] = [],
        tags: [String: String] = [:],
        payload: [String: JSONValue] = [:]
    ) {
        self.eventID = eventID
        self.traceID = traceID
        self.spanID = spanID
        self.parentSpanID = parentSpanID
        self.startTimestamp = startTimestamp ?? timestamp.addingTimeInterval(-(durationMilliseconds / 1_000))
        self.timestamp = timestamp
        self.projectID = projectID
        self.name = name
        self.operation = operation
        self.status = status
        self.durationMilliseconds = durationMilliseconds
        self.service = service
        self.serverID = serverID
        self.environment = environment
        self.release = release
        self.spanCount = spanCount
        self.spans = spans
        self.tags = tags
        self.payload = payload
    }
}

/// Correlated trace bundle returned by `GET /v1/traces/{trace_id}`.
public struct TraceBundle: Sendable, Hashable, Identifiable {
    public var id: String {
        traceID
    }

    public let traceID: String
    public let transactions: [TransactionRecord]
    public let logs: [LogRecord]
    public let events: [EventRecord]

    /// All transaction root spans and child spans deduplicated by `spanID` and sorted chronologically.
    public var allSpans: [TraceSpan] {
        var seen: Set<String> = []
        var combined: [TraceSpan] = []
        for transaction in transactions {
            let root = transaction.rootSpan
            if seen.insert(root.spanID).inserted {
                combined.append(root)
            }
            for child in transaction.spans where seen.insert(child.spanID).inserted {
                combined.append(child)
            }
        }
        return combined.sorted { lhs, rhs in
            if lhs.startTimestamp != rhs.startTimestamp {
                return lhs.startTimestamp < rhs.startTimestamp
            }
            return lhs.spanID < rhs.spanID
        }
    }

    /// Sorted unique service names participating in this trace across transactions, spans, logs, and events.
    public var services: [String] {
        var names: Set<String> = []
        for transaction in transactions {
            if let service = transaction.service {
                names.insert(service)
            }
            for span in transaction.spans {
                if let service = span.service {
                    names.insert(service)
                }
            }
        }
        for log in logs {
            if let service = log.service {
                names.insert(service)
            }
        }
        for event in events {
            if let service = event.service {
                names.insert(service)
            }
        }
        return names.sorted()
    }

    /// Overall elapsed wall-clock span of the trace from earliest span start to latest span end, if any spans exist.
    public var totalDuration: TimeInterval? {
        let spans = allSpans
        guard
            let earliestStart = spans.map(\.startTimestamp).min(),
            let latestEnd = spans.map(\.endTimestamp).max()
        else {
            return nil
        }
        return max(latestEnd.timeIntervalSince(earliestStart), 0)
    }

    public init(
        traceID: String,
        transactions: [TransactionRecord],
        logs: [LogRecord],
        events: [EventRecord]
    ) {
        self.traceID = traceID
        self.transactions = transactions
        self.logs = logs
        self.events = events
    }
}

/// Domain-level query specification for `GET /v1/transactions`.
public struct TransactionQuery: Sendable, Hashable {
    public let project: String?
    public let timeRange: TimeRange?
    public let operation: String?
    public let name: String?
    public let service: String?
    public let serverID: String?
    public let minimumDurationMilliseconds: Double?
    public let limit: Int?

    public init(
        project: String? = nil,
        timeRange: TimeRange? = nil,
        operation: String? = nil,
        name: String? = nil,
        service: String? = nil,
        serverID: String? = nil,
        minimumDurationMilliseconds: Double? = nil,
        limit: Int? = nil
    ) {
        self.project = project
        self.timeRange = timeRange
        self.operation = operation
        self.name = name
        self.service = service
        self.serverID = serverID
        self.minimumDurationMilliseconds = minimumDurationMilliseconds
        self.limit = limit
    }
}
