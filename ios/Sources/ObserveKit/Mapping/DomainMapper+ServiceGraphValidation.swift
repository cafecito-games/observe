// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    private struct ServiceCallTotals {
        var incoming = 0
        var outgoing = 0
    }

    internal static func validateServiceGraphCoverageTotals(
        _ coverage: ServiceGraphCoverage
    ) throws {
        let skippedCounters: [(name: String, value: Int)] = [
            ("duplicates", coverage.duplicates),
            ("invalid_spans", coverage.invalidSpans),
            ("ambiguous_spans", coverage.ambiguousSpans),
            ("orphans", coverage.orphans),
            ("ambiguous_parents", coverage.ambiguousParents),
            ("missing_service", coverage.missingService),
            ("same_service", coverage.sameService),
        ]

        var skippedTotal = 0
        for counter in skippedCounters {
            let (nextTotal, overflow) = skippedTotal.addingReportingOverflow(counter.value)
            guard !overflow else {
                throw MappingError(
                    typeName: "ServiceGraphCoverage",
                    field: counter.name,
                    reason: "sum of skipped identity coverage counters overflows Int"
                )
            }
            skippedTotal = nextTotal
        }
    }

    internal static func validateServiceGraphAggregateCalls(
        _ edges: [ServiceGraphEdge]
    ) throws {
        var totalGraphCalls = 0
        var totalsByService: [String: ServiceCallTotals] = [:]

        for (index, edge) in edges.enumerated() {
            let field = "edges[\(index)].calls"
            try accumulateOutgoingCalls(
                for: edge.source,
                calls: edge.calls,
                field: field,
                totalsByService: &totalsByService
            )
            try accumulateIncomingCalls(
                for: edge.target,
                calls: edge.calls,
                field: field,
                totalsByService: &totalsByService
            )
            let (nextGraphTotal, graphTotalOverflow) = totalGraphCalls.addingReportingOverflow(edge.calls)
            guard !graphTotalOverflow else {
                throw MappingError(
                    typeName: "ServiceGraph",
                    field: field,
                    reason: "total graph calls overflow Int"
                )
            }
            totalGraphCalls = nextGraphTotal
        }
    }

    private static func accumulateOutgoingCalls(
        for service: String,
        calls: Int,
        field: String,
        totalsByService: inout [String: ServiceCallTotals]
    ) throws {
        var totals = totalsByService[service] ?? ServiceCallTotals()
        let (nextOutgoing, outgoingOverflow) = totals.outgoing.addingReportingOverflow(calls)
        guard !outgoingOverflow else {
            throw MappingError(
                typeName: "ServiceGraph",
                field: field,
                reason: "outgoing calls for service '\(service)' overflow Int"
            )
        }
        let (_, incidentOverflow) = nextOutgoing.addingReportingOverflow(totals.incoming)
        guard !incidentOverflow else {
            throw MappingError(
                typeName: "ServiceGraph",
                field: field,
                reason: "incident calls for service '\(service)' overflow Int"
            )
        }
        totals.outgoing = nextOutgoing
        totalsByService[service] = totals
    }

    private static func accumulateIncomingCalls(
        for service: String,
        calls: Int,
        field: String,
        totalsByService: inout [String: ServiceCallTotals]
    ) throws {
        var totals = totalsByService[service] ?? ServiceCallTotals()
        let (nextIncoming, incomingOverflow) = totals.incoming.addingReportingOverflow(calls)
        guard !incomingOverflow else {
            throw MappingError(
                typeName: "ServiceGraph",
                field: field,
                reason: "incoming calls for service '\(service)' overflow Int"
            )
        }
        let (_, incidentOverflow) = totals.outgoing.addingReportingOverflow(nextIncoming)
        guard !incidentOverflow else {
            throw MappingError(
                typeName: "ServiceGraph",
                field: field,
                reason: "incident calls for service '\(service)' overflow Int"
            )
        }
        totals.incoming = nextIncoming
        totalsByService[service] = totals
    }
}
