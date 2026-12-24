// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

@testable import ObserveKit

internal final class ServiceGraphTestClock: Sendable {
    private let currentDate: LockedValue<Date>

    init(_ initial: Date = Date(timeIntervalSince1970: 1_765_315_200)) {
        self.currentDate = LockedValue(initial)
    }

    var now: Date {
        currentDate.withLock { $0 }
    }

    func advance(by seconds: TimeInterval) {
        currentDate.withLock { $0 = $0.addingTimeInterval(seconds) }
    }
}

extension ServiceGraphMappingAndClientTests {
    // MARK: - DTO Factories

    internal static func makeCoverageDTO(
        duplicates: Int64 = 0,
        invalidSpans: Int64 = 0,
        orphans: Int64 = 0,
        sameService: Int64 = 0
    ) -> Components.Schemas.ServiceGraphCoverage {
        Components.Schemas.ServiceGraphCoverage(
            ambiguous_parents: 0,
            ambiguous_spans: 0,
            duplicates: duplicates,
            edges_truncated: false,
            invalid_spans: invalidSpans,
            missing_service: 0,
            orphans: orphans,
            same_service: sameService,
            scan_truncated: false,
            scanned_spans: 5
        )
    }

    internal static func makeEdgeDTO(
        source: String = "A",
        target: String = "B",
        calls: Int64 = 2,
        callsPerSecond: Double = 0.2,
        errors: Int64 = 1,
        unknownOutcomes: Int64 = 0,
        errorFraction: Double? = 0.5,
        missingDurations: Int64 = 0,
        p95Ms: Double? = 50,
        examples: [Components.Schemas.ServiceGraphExample] = [
            Components.Schemas.ServiceGraphExample(project_id: "1", trace_id: "trace-1")
        ]
    ) -> Components.Schemas.ServiceGraphEdge {
        Components.Schemas.ServiceGraphEdge(
            calls: calls,
            calls_per_second: callsPerSecond,
            error_fraction: errorFraction,
            errors: errors,
            examples: examples,
            examples_truncated: false,
            missing_durations: missingDurations,
            p95_ms: p95Ms,
            source: source,
            target: target,
            unknown_outcomes: unknownOutcomes
        )
    }

    internal static func makeValidGraphDTO(
        projectID: String = "1",
        from: Date = Date(timeIntervalSince1970: 1_765_238_400),
        to: Date = Date(timeIntervalSince1970: 1_765_238_410),
        coverage: Components.Schemas.ServiceGraphCoverage = makeCoverageDTO(),
        edges: [Components.Schemas.ServiceGraphEdge] = [makeEdgeDTO()]
    ) -> Components.Schemas.ServiceGraph {
        Components.Schemas.ServiceGraph(
            coverage: coverage,
            edges: edges,
            from: from,
            project_id: projectID,
            sampling_unknown: true,
            to: to,
            truncated: false
        )
    }
}
