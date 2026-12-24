// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

internal enum TraceTestSupport {
    static let baseDate = Date(timeIntervalSince1970: 1_765_200_000)

    struct SpanSpec {
        let id: String
        let parent: String?
        let traceID: String
        let operation: String
        let status: SpanStatus
        let offsetMs: Double
        let durationMs: Double
        let service: String
        let attributes: [String: JSONValue]

        init(
            id: String,
            parent: String? = nil,
            traceID: String,
            operation: String,
            status: SpanStatus = .ok,
            offsetMs: Double,
            durationMs: Double,
            service: String = "api",
            attributes: [String: JSONValue] = [:]
        ) {
            self.id = id
            self.parent = parent
            self.traceID = traceID
            self.operation = operation
            self.status = status
            self.offsetMs = offsetMs
            self.durationMs = durationMs
            self.service = service
            self.attributes = attributes
        }
    }

    struct TransactionSpec {
        let id: String
        let parent: String?
        let traceID: String
        let name: String
        let operation: String
        let offsetMs: Double
        let durationMs: Double
        let service: String
        let spans: [TraceSpan]

        init(
            id: String,
            parent: String? = nil,
            traceID: String,
            name: String,
            operation: String,
            offsetMs: Double = 0,
            durationMs: Double,
            service: String,
            spans: [TraceSpan] = []
        ) {
            self.id = id
            self.parent = parent
            self.traceID = traceID
            self.name = name
            self.operation = operation
            self.offsetMs = offsetMs
            self.durationMs = durationMs
            self.service = service
            self.spans = spans
        }
    }

    struct CheckoutFixture {
        let traceID: String
        let errorSpan: TraceSpan
        let bundle: TraceBundle
    }

    static func span(_ spec: SpanSpec) -> TraceSpan {
        let start = baseDate.addingTimeInterval(spec.offsetMs / 1_000)
        return TraceSpan(
            spanID: spec.id,
            parentSpanID: spec.parent,
            traceID: spec.traceID,
            operation: spec.operation,
            status: spec.status,
            startTimestamp: start,
            endTimestamp: start.addingTimeInterval(spec.durationMs / 1_000),
            service: spec.service,
            attributes: spec.attributes
        )
    }

    static func transaction(_ spec: TransactionSpec) -> TransactionRecord {
        let start = baseDate.addingTimeInterval(spec.offsetMs / 1_000)
        return TransactionRecord(
            eventID: "evt-\(spec.id)",
            traceID: spec.traceID,
            spanID: spec.id,
            parentSpanID: spec.parent,
            startTimestamp: start,
            timestamp: start.addingTimeInterval(spec.durationMs / 1_000),
            projectID: "1",
            name: spec.name,
            operation: spec.operation,
            status: .ok,
            durationMilliseconds: spec.durationMs,
            service: spec.service,
            spanCount: spec.spans.count,
            spans: spec.spans
        )
    }

    static func makeCheckoutFixture() -> CheckoutFixture {
        let traceID = "4f2a91be001122334455667788990c81"
        let errorSpan = makeCheckoutErrorSpan(traceID: traceID)
        let shortSpan = span(
            SpanSpec(
                id: "span-audit",
                parent: "span-root",
                traceID: traceID,
                operation: "audit.emit",
                offsetMs: 1_294,
                durationMs: 3,
                service: "checkout-api"
            )
        )
        let rootTx = transaction(
            TransactionSpec(
                id: "span-root",
                traceID: traceID,
                name: "POST /checkout",
                operation: "http.server",
                durationMs: 1_300,
                service: "checkout-api",
                spans: [errorSpan, shortSpan]
            )
        )
        let bundle = TraceBundle(
            traceID: traceID,
            transactions: [rootTx],
            logs: [makeCheckoutSpanLog(traceID: traceID)],
            events: [makeCheckoutErrorEvent(traceID: traceID)]
        )
        return CheckoutFixture(traceID: traceID, errorSpan: errorSpan, bundle: bundle)
    }

    private static func makeCheckoutErrorSpan(traceID: String) -> TraceSpan {
        span(
            SpanSpec(
                id: "span-pg-err",
                parent: "span-root",
                traceID: traceID,
                operation: "pg.query",
                status: .internalError,
                offsetMs: 120,
                durationMs: 1_120,
                service: "postgres",
                attributes: [
                    "db.system": .string("postgres"),
                    "db.pool.waiters": .integer(7),
                    "stmt": .string("orders_fetch"),
                ]
            )
        )
    }

    private static func makeCheckoutSpanLog(traceID: String) -> LogRecord {
        LogRecord(
            recordID: 42,
            timestamp: baseDate.addingTimeInterval(0.650),
            projectID: "1",
            level: .error,
            service: "postgres",
            traceID: traceID,
            spanID: "span-pg-err",
            body: "connection pool exhausted"
        )
    }

    private static func makeCheckoutErrorEvent(traceID: String) -> EventRecord {
        EventRecord(
            eventID: "err-evt-1",
            groupID: "grp-pg-timeout",
            timestamp: baseDate.addingTimeInterval(1.239),
            projectID: "1",
            level: .error,
            service: "postgres",
            title: "TimeoutError: db pool exhausted",
            traceID: traceID,
            payload: [
                "contexts": .object([
                    "trace": .object([
                        "span_id": .string("span-pg-err"),
                        "trace_id": .string(traceID),
                    ])
                ])
            ]
        )
    }
}
