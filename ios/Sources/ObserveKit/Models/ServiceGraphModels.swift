// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Domain-level query specification for `GET /v1/traces/service-graph`.
public struct ServiceGraphQuery: Sendable, Hashable {
    /// Server default directed edge cap when `limit` is omitted or `0`.
    public static let defaultLimit = 50
    /// Server maximum directed edge cap.
    public static let maxLimit = 200

    /// Required configured project ID or slug (whitespace-trimmed).
    public let project: String
    /// Optional child-span start time window (`nil` uses the server's default 1-hour window).
    public let timeRange: TimeRange?
    /// Optional directed edge limit (`0` is normalized to `nil` so omitted and `0` share cache keys).
    public let limit: Int?

    public init(
        project: String,
        timeRange: TimeRange? = nil,
        limit: Int? = nil
    ) {
        self.project = project.trimmingCharacters(in: .whitespacesAndNewlines)
        self.timeRange = timeRange
        self.limit = limit == 0 ? nil : limit
    }
}

/// Directed service dependency graph aggregated from retained trace spans (`GET /v1/traces/service-graph`).
public struct ServiceGraph: Sendable, Hashable {
    public let projectID: String
    public let from: Date
    public let to: Date
    public let edges: [ServiceGraphEdge]
    public let samplingUnknown: Bool
    public let truncated: Bool
    public let coverage: ServiceGraphCoverage

    /// Exact elapsed window duration in seconds (`to - from`).
    public var windowDuration: TimeInterval {
        to.timeIntervalSince(from)
    }

    /// Exact absolute time range matching the server response window `[from, to]`.
    public var timeRange: TimeRange {
        .absolute(from: from, to: to)
    }

    /// Indicates whether coverage reported incomplete, ambiguous, missing, or skipped span identities.
    public var hasMissingOrSkippedIdentities: Bool {
        coverage.hasIncompleteCoverage || coverage.skippedIdentityCount > 0
    }

    public init(
        projectID: String,
        from: Date,
        to: Date,
        edges: [ServiceGraphEdge],
        samplingUnknown: Bool,
        truncated: Bool,
        coverage: ServiceGraphCoverage
    ) {
        self.projectID = projectID
        self.from = from
        self.to = to
        self.edges = edges
        self.samplingUnknown = samplingUnknown
        self.truncated = truncated
        self.coverage = coverage
    }
}

/// One directed `source -> target` service dependency edge with observed metrics and representative traces.
public struct ServiceGraphEdge: Sendable, Hashable, Identifiable {
    /// Directed pair identity ensuring `A -> B` and `B -> A` never collide.
    public struct DirectedEdgeID: Sendable, Hashable {
        public let source: String
        public let target: String

        public init(source: String, target: String) {
            self.source = source
            self.target = target
        }
    }

    public var id: DirectedEdgeID {
        DirectedEdgeID(source: source, target: target)
    }

    public let source: String
    public let target: String
    public let calls: Int
    public let callsPerSecond: Double
    public let errors: Int
    public let unknownOutcomes: Int
    public let errorFraction: Double?
    public let missingDurations: Int
    public let p95Milliseconds: Double?
    public let examples: [ServiceGraphExample]
    public let examplesTruncated: Bool

    /// Number of observed calls with known outcomes (`calls - unknownOutcomes`).
    public var knownOutcomes: Int {
        let (difference, overflow) = calls.subtractingReportingOverflow(unknownOutcomes)
        if overflow {
            return calls >= unknownOutcomes ? Int.max : 0
        }
        return max(0, difference)
    }

    public init(
        source: String,
        target: String,
        calls: Int,
        callsPerSecond: Double,
        errors: Int,
        unknownOutcomes: Int,
        errorFraction: Double?,
        missingDurations: Int,
        p95Milliseconds: Double?,
        examples: [ServiceGraphExample],
        examplesTruncated: Bool
    ) {
        self.source = source
        self.target = target
        self.calls = calls
        self.callsPerSecond = callsPerSecond
        self.errors = errors
        self.unknownOutcomes = unknownOutcomes
        self.errorFraction = errorFraction
        self.missingDurations = missingDurations
        self.p95Milliseconds = p95Milliseconds
        self.examples = examples
        self.examplesTruncated = examplesTruncated
    }
}

/// Representative distributed trace reference returned on a ``ServiceGraphEdge``.
public struct ServiceGraphExample: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(projectID):\(traceID)"
    }

    public let projectID: String
    public let traceID: String

    public init(projectID: String, traceID: String) {
        self.projectID = projectID
        self.traceID = traceID
    }
}

/// Scan accounting and truncation diagnostics describing how spans contributed to a ``ServiceGraph``.
public struct ServiceGraphCoverage: Sendable, Hashable {
    public let scannedSpans: Int
    public let duplicates: Int
    public let invalidSpans: Int
    public let ambiguousSpans: Int
    public let orphans: Int
    public let ambiguousParents: Int
    public let missingService: Int
    public let sameService: Int
    public let scanTruncated: Bool
    public let edgesTruncated: Bool

    /// Indicates whether malformed, ambiguous, orphaned, missing-service, or truncated spans
    /// reduced graph completeness.
    public var hasIncompleteCoverage: Bool {
        invalidSpans > 0
            || ambiguousSpans > 0
            || orphans > 0
            || ambiguousParents > 0
            || missingService > 0
            || scanTruncated
            || edgesTruncated
    }

    /// Total number of scanned spans excluded from cross-service edges due to duplicate, invalid,
    /// ambiguous, orphaned, missing-service, or same-service identities.
    public var skippedIdentityCount: Int {
        let counters = [
            duplicates,
            invalidSpans,
            ambiguousSpans,
            orphans,
            ambiguousParents,
            missingService,
            sameService,
        ]
        return counters.reduce(0) { partial, count in
            let (sum, overflow) = partial.addingReportingOverflow(max(0, count))
            return overflow ? Int.max : sum
        }
    }

    public init(
        scannedSpans: Int,
        duplicates: Int,
        invalidSpans: Int,
        ambiguousSpans: Int,
        orphans: Int,
        ambiguousParents: Int,
        missingService: Int,
        sameService: Int,
        scanTruncated: Bool,
        edgesTruncated: Bool
    ) {
        self.scannedSpans = scannedSpans
        self.duplicates = duplicates
        self.invalidSpans = invalidSpans
        self.ambiguousSpans = ambiguousSpans
        self.orphans = orphans
        self.ambiguousParents = ambiguousParents
        self.missingService = missingService
        self.sameService = sameService
        self.scanTruncated = scanTruncated
        self.edgesTruncated = edgesTruncated
    }
}
