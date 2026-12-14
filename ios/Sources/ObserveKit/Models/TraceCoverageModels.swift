// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Identifies the server budget limit that bounded an opted-in partial trace response.
public enum TraceCoverageReason: String, Sendable, Hashable, Codable {
    /// Candidate discovery hit the configured distinct trace candidate cap and covered only the
    /// largest provable recent sub-interval.
    case materializedTraceLimit = "materialized_trace_limit"
}

/// Exact UTC instant preserving full nanosecond precision from RFC 3339 wire timestamps.
///
/// `Foundation.Date` stores `Double` seconds since 2001 (~119 ns resolution in 2026), which
/// loses single-nanosecond cuts produced by `GET /v1/traces` and `GET /v1/traces/facets`.
/// `TraceCoverageTimestamp` preserves exact nanosecond bounds for validation and continuation
/// consistency checks while exposing a ``date`` projection for UI formatting.
public struct TraceCoverageTimestamp: Sendable, Hashable, Comparable {
    private static let nanosecondsPerSecond: Int64 = 1_000_000_000

    /// Whole seconds relative to the Unix epoch (1970-01-01T00:00:00Z).
    public let unixSeconds: Int64
    /// Subsecond nanoseconds in the canonical half-open range `0..<1_000_000_000`.
    public let nanoseconds: Int32

    public init(unixSeconds: Int64, nanoseconds: Int32 = 0) {
        let totalNanos = Int64(nanoseconds)
        let carrySeconds =
            totalNanos >= 0
            ? totalNanos / Self.nanosecondsPerSecond
            : -((-totalNanos + Self.nanosecondsPerSecond - 1) / Self.nanosecondsPerSecond)
        let normalizedNanos = totalNanos - carrySeconds * Self.nanosecondsPerSecond
        self.unixSeconds = unixSeconds + carrySeconds
        self.nanoseconds = Int32(normalizedNanos)
    }

    /// Creates a coverage timestamp from a `Foundation.Date`.
    ///
    /// Prefer ``parseRFC3339(_:)`` when decoding wire payloads so nanosecond cuts are not rounded
    /// through `Double`.
    public init(date: Date) {
        let interval = date.timeIntervalSince1970
        let flooredSeconds = floor(interval)
        let fractionalSeconds = interval - flooredSeconds
        let roundedNanos = Int64((fractionalSeconds * Double(Self.nanosecondsPerSecond)).rounded())
        if roundedNanos >= Self.nanosecondsPerSecond {
            self.unixSeconds = Int64(flooredSeconds) + 1
            self.nanoseconds = 0
        } else if roundedNanos < 0 {
            self.unixSeconds = Int64(flooredSeconds) - 1
            self.nanoseconds = Int32(Self.nanosecondsPerSecond + roundedNanos)
        } else {
            self.unixSeconds = Int64(flooredSeconds)
            self.nanoseconds = Int32(roundedNanos)
        }
    }

    /// Strictly parses an RFC 3339 timestamp with 0 through 9 fractional digits into exact UTC
    /// seconds and nanoseconds.
    public static func parseRFC3339(_ raw: String) -> TraceCoverageTimestamp? {
        ObserveDateTranscoder.parseRFC3339Exact(raw)
    }

    /// Lossy `Foundation.Date` projection suitable for localized calendar and time formatting.
    public var date: Date {
        Date(
            timeIntervalSince1970: Double(unixSeconds)
                + Double(nanoseconds) / Double(Self.nanosecondsPerSecond)
        )
    }

    /// `true` when this timestamp has a non-zero fractional-second component.
    public var hasSubsecondComponent: Bool {
        nanoseconds != 0
    }

    /// Exact elapsed duration in seconds from `earlier` to `self`, avoiding catastrophic
    /// cancellation when subtracting large epoch `Double` values.
    public func timeInterval(since earlier: TraceCoverageTimestamp) -> TimeInterval {
        let deltaSeconds = unixSeconds - earlier.unixSeconds
        let deltaNanoseconds = Int64(nanoseconds) - Int64(earlier.nanoseconds)
        return Double(deltaSeconds) + Double(deltaNanoseconds) / Double(Self.nanosecondsPerSecond)
    }

    public static func < (lhs: TraceCoverageTimestamp, rhs: TraceCoverageTimestamp) -> Bool {
        if lhs.unixSeconds != rhs.unixSeconds {
            return lhs.unixSeconds < rhs.unixSeconds
        }
        return lhs.nanoseconds < rhs.nanoseconds
    }
}

/// Exact inclusive UTC interval covered by an opted-in `GET /v1/traces` or
/// `GET /v1/traces/facets` response.
public struct TraceQueryCoverage: Sendable, Hashable {
    public let isPartial: Bool
    public let reason: TraceCoverageReason?
    public let requestedFromTimestamp: TraceCoverageTimestamp
    public let requestedToTimestamp: TraceCoverageTimestamp
    public let effectiveFromTimestamp: TraceCoverageTimestamp
    public let effectiveToTimestamp: TraceCoverageTimestamp
    public let candidatesExamined: Int64
    public let candidateLimit: Int64

    public var requestedFrom: Date { requestedFromTimestamp.date }
    public var requestedTo: Date { requestedToTimestamp.date }
    public var effectiveFrom: Date { effectiveFromTimestamp.date }
    public var effectiveTo: Date { effectiveToTimestamp.date }

    /// Requested window duration in seconds (`requestedTo - requestedFrom`).
    public var requestedDuration: TimeInterval {
        requestedToTimestamp.timeInterval(since: requestedFromTimestamp)
    }

    /// Provably covered duration in seconds (`effectiveTo - effectiveFrom`).
    public var effectiveDuration: TimeInterval {
        effectiveToTimestamp.timeInterval(since: effectiveFromTimestamp)
    }

    public init(
        isPartial: Bool,
        reason: TraceCoverageReason? = nil,
        requestedFromTimestamp: TraceCoverageTimestamp,
        requestedToTimestamp: TraceCoverageTimestamp,
        effectiveFromTimestamp: TraceCoverageTimestamp,
        effectiveToTimestamp: TraceCoverageTimestamp,
        candidatesExamined: Int64,
        candidateLimit: Int64
    ) {
        self.isPartial = isPartial
        self.reason = reason
        self.requestedFromTimestamp = requestedFromTimestamp
        self.requestedToTimestamp = requestedToTimestamp
        self.effectiveFromTimestamp = effectiveFromTimestamp
        self.effectiveToTimestamp = effectiveToTimestamp
        self.candidatesExamined = candidatesExamined
        self.candidateLimit = candidateLimit
    }

    public init(
        isPartial: Bool,
        reason: TraceCoverageReason? = nil,
        requestedFrom: Date,
        requestedTo: Date,
        effectiveFrom: Date,
        effectiveTo: Date,
        candidatesExamined: Int64,
        candidateLimit: Int64
    ) {
        self.init(
            isPartial: isPartial,
            reason: reason,
            requestedFromTimestamp: TraceCoverageTimestamp(date: requestedFrom),
            requestedToTimestamp: TraceCoverageTimestamp(date: requestedTo),
            effectiveFromTimestamp: TraceCoverageTimestamp(date: effectiveFrom),
            effectiveToTimestamp: TraceCoverageTimestamp(date: effectiveTo),
            candidatesExamined: candidatesExamined,
            candidateLimit: candidateLimit
        )
    }

    /// Validates this coverage payload fail-closed against the Observe `#525` coverage contract.
    ///
    /// - Parameter allowPartial: Whether the caller explicitly opted into `allow_partial=true`.
    ///   Strict callers (`false`) fail closed if the server returns partial coverage.
    public func validate(allowPartial: Bool = true) throws {
        try validateCounts()
        try validateBounds()
        try validatePartialSemantics(allowPartial: allowPartial)
    }

    /// Validates that a continuation page preserves the pinned coverage contract of the initial
    /// page. `candidatesExamined` may vary across pages; all other coverage fields and presence
    /// must remain identical.
    public static func validateContinuation(
        previous: TraceQueryCoverage?,
        next: TraceQueryCoverage?
    ) throws {
        switch (previous, next) {
        case (nil, nil):
            return
        case (.some, nil):
            throw MappingError(
                typeName: "TracePage",
                field: "coverage",
                reason: "continuation page omitted coverage from a covered trace query"
            )
        case (nil, .some):
            throw MappingError(
                typeName: "TracePage",
                field: "coverage",
                reason: "continuation page introduced coverage absent from the initial page"
            )
        case (let previous?, let next?):
            try validateContinuationMatch(previous: previous, next: next)
        }
    }

    private func validateCounts() throws {
        guard candidateLimit > 0 else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: "candidate_limit",
                reason: "must be positive (got \(candidateLimit))"
            )
        }
        guard candidatesExamined >= 0 else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: "candidates_examined",
                reason: "must be non-negative (got \(candidatesExamined))"
            )
        }
        guard candidatesExamined <= candidateLimit else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: "candidates_examined",
                reason: "must not exceed candidate_limit (\(candidatesExamined) > \(candidateLimit))"
            )
        }
    }

    private func validateBounds() throws {
        guard requestedFromTimestamp <= requestedToTimestamp else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: "requested_to",
                reason: "requested_to must not precede requested_from"
            )
        }
        guard effectiveFromTimestamp <= effectiveToTimestamp else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: "effective_to",
                reason: "effective_to must not precede effective_from"
            )
        }
        guard effectiveFromTimestamp >= requestedFromTimestamp else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: "effective_from",
                reason: "effective_from must not precede requested_from"
            )
        }
        guard effectiveToTimestamp == requestedToTimestamp else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: "effective_to",
                reason: "effective_to must equal requested_to"
            )
        }
    }

    private func validatePartialSemantics(allowPartial: Bool) throws {
        if isPartial {
            guard allowPartial else {
                throw MappingError(
                    typeName: "TraceQueryCoverage",
                    field: "partial",
                    reason: "unexpected partial coverage for strict query"
                )
            }
            guard effectiveFromTimestamp > requestedFromTimestamp else {
                throw MappingError(
                    typeName: "TraceQueryCoverage",
                    field: "effective_from",
                    reason: "partial coverage must have effective_from strictly after requested_from"
                )
            }
            guard reason != nil else {
                throw MappingError(
                    typeName: "TraceQueryCoverage",
                    field: "reason",
                    reason: "partial coverage requires a known reason"
                )
            }
            guard candidatesExamined > 0 else {
                throw MappingError(
                    typeName: "TraceQueryCoverage",
                    field: "candidates_examined",
                    reason: "partial coverage must include at least one examined candidate"
                )
            }
        } else {
            guard effectiveFromTimestamp == requestedFromTimestamp else {
                throw MappingError(
                    typeName: "TraceQueryCoverage",
                    field: "effective_from",
                    reason: "complete coverage must match requested_from"
                )
            }
            guard reason == nil else {
                throw MappingError(
                    typeName: "TraceQueryCoverage",
                    field: "reason",
                    reason: "complete coverage must not include a reason"
                )
            }
        }
    }

    private static func validateContinuationMatch(
        previous: TraceQueryCoverage,
        next: TraceQueryCoverage
    ) throws {
        guard previous.isPartial == next.isPartial else {
            throw MappingError(
                typeName: "TracePage",
                field: "coverage.partial",
                reason: "continuation page changed partial state from \(previous.isPartial) to \(next.isPartial)"
            )
        }
        guard previous.reason == next.reason else {
            throw MappingError(
                typeName: "TracePage",
                field: "coverage.reason",
                reason: "continuation page changed coverage reason"
            )
        }
        guard previous.requestedFromTimestamp == next.requestedFromTimestamp,
            previous.requestedToTimestamp == next.requestedToTimestamp
        else {
            throw MappingError(
                typeName: "TracePage",
                field: "coverage.requested_from",
                reason: "continuation page changed requested window bounds"
            )
        }
        guard previous.effectiveFromTimestamp == next.effectiveFromTimestamp,
            previous.effectiveToTimestamp == next.effectiveToTimestamp
        else {
            throw MappingError(
                typeName: "TracePage",
                field: "coverage.effective_from",
                reason: "continuation page changed effective covered interval"
            )
        }
        guard previous.candidateLimit == next.candidateLimit else {
            let reason =
                "continuation page changed candidate_limit "
                + "from \(previous.candidateLimit) to \(next.candidateLimit)"
            throw MappingError(
                typeName: "TracePage",
                field: "coverage.candidate_limit",
                reason: reason
            )
        }
    }
}
