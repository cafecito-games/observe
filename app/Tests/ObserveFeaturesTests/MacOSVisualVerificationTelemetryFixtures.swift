// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension MacOSVisualVerificationFixtures {
    static func makeRichIssuesFixture() -> [IssueGroup] {
        (checkoutIssueTemplates() + authAndWebhookIssueTemplates()).map(buildIssue(from:))
    }

    private static func buildIssue(from template: VisualIssueTemplate) -> IssueGroup {
        IssueGroup(
            groupID: template.groupID,
            projectID: template.projectID,
            status: .unresolved,
            level: template.level,
            title: template.title,
            culprit: template.culprit,
            service: template.service,
            firstSeen: fixedNow.addingTimeInterval(-template.firstSeenAgo),
            lastSeen: fixedNow.addingTimeInterval(-template.lastSeenAgo),
            eventCount: template.eventCount,
            lastEventID: "evt-\(template.groupID)",
            lastRelease: template.release,
            lastEnvironment: "prod"
        )
    }

    private static func checkoutIssueTemplates() -> [VisualIssueTemplate] {
        [
            VisualIssueTemplate(
                groupID: "grp-stripe-timeout",
                projectID: "checkout",
                level: .error,
                title: "TimeoutError: Upstream stripe-client charge exceeded 2500ms deadline",
                culprit: "payments/stripe_client.go:184",
                service: "payments-service",
                firstSeenAgo: 14_400,
                lastSeenAgo: 18,
                eventCount: 412,
                release: "v4.18.2"
            ),
            VisualIssueTemplate(
                groupID: "grp-pg-pool-timeout",
                projectID: "checkout",
                level: .fatal,
                title: "PgPoolTimeout: Acquire connection timeout after 1500ms on pg-orders-primary",
                culprit: "storage/pg_pool.go:92",
                service: "checkout-api",
                firstSeenAgo: 7_200,
                lastSeenAgo: 42,
                eventCount: 189,
                release: "v4.18.2"
            ),
            VisualIssueTemplate(
                groupID: "grp-context-deadline",
                projectID: "checkout",
                level: .error,
                title: "ContextDeadlineExceeded: ReserveInventory RPC timed out in eu-west-1",
                culprit: "checkout/inventory_client.go:241",
                service: "checkout-api",
                firstSeenAgo: 28_800,
                lastSeenAgo: 95,
                eventCount: 94,
                release: "v4.18.1"
            ),
        ]
    }

    private static func authAndWebhookIssueTemplates() -> [VisualIssueTemplate] {
        [
            VisualIssueTemplate(
                groupID: "grp-redis-read-timeout",
                projectID: "auth",
                level: .warning,
                title: "RedisReadTimeout: Session lookup exceeded 120ms budget on redis-edge-03",
                culprit: "auth/session_store.go:67",
                service: "auth-gateway",
                firstSeenAgo: 43_200,
                lastSeenAgo: 210,
                eventCount: 63,
                release: "v2.9.0"
            ),
            VisualIssueTemplate(
                groupID: "grp-jwks-timeout",
                projectID: "auth",
                level: .warning,
                title: "JWKSRefreshTimeout: Remote keyset fetch timed out; serving cached keys",
                culprit: "auth/jwks_cache.go:118",
                service: "auth-gateway",
                firstSeenAgo: 64_800,
                lastSeenAgo: 480,
                eventCount: 27,
                release: "v2.9.0"
            ),
            VisualIssueTemplate(
                groupID: "grp-webhook-timeout",
                projectID: "checkout",
                level: .error,
                title: "WebhookDeliveryTimeout: Partner fulfillment endpoint did not reply within 5s",
                culprit: "webhooks/dispatcher.go:153",
                service: "webhook-dispatcher",
                firstSeenAgo: 82_000,
                lastSeenAgo: 720,
                eventCount: 19,
                release: "v4.18.2"
            ),
        ]
    }

    static func makeRichLogsFixture() -> [LogRecord] {
        let templates =
            recentErrorAndWarnLogs()
            + recentInfoAndDebugLogs()
            + historicalWarnAndErrorLogs()
            + historicalInfoLogs()
        return templates.enumerated().map { index, item in
            LogRecord(
                recordID: Int64(10_000 - index),
                timestamp: fixedNow.addingTimeInterval(item.offsetSeconds),
                projectID: "checkout",
                level: item.level,
                service: item.service,
                serverID: "prod-eu-01",
                environment: "prod",
                release: "v4.18.2",
                traceID: "4b249cf4a1e80b91c4d2e7f019283106",
                spanID: "span-\(index)",
                body: item.body,
                attributes: item.attributes
            )
        }
    }

    private static func recentErrorAndWarnLogs() -> [VisualLogTemplate] {
        [
            VisualLogTemplate(
                offsetSeconds: -4,
                level: .error,
                service: "payments-service",
                body: "stripe charge timed out after 2500ms; scheduling idempotent retry",
                attributes: ["region": .string("eu-west-1"), "attempt": .integer(2)]
            ),
            VisualLogTemplate(
                offsetSeconds: -11,
                level: .warn,
                service: "checkout-api",
                body: "order reserve slow response above p99 SLO budget",
                attributes: ["duration_ms": .double(842.4), "route": .string("POST /v2/checkout")]
            ),
            VisualLogTemplate(
                offsetSeconds: -19,
                level: .info,
                service: "edge-gateway",
                body: "request completed",
                attributes: ["method": .string("POST"), "status": .integer(504), "duration_ms": .double(2514.2)]
            ),
            VisualLogTemplate(
                offsetSeconds: -35,
                level: .error,
                service: "checkout-api",
                body: "pgx pool acquire deadline exceeded on pg-orders-primary",
                attributes: ["pool_size": .integer(32), "wait_ms": .double(1502.1)]
            ),
        ]
    }

    private static func recentInfoAndDebugLogs() -> [VisualLogTemplate] {
        [
            VisualLogTemplate(
                offsetSeconds: -54,
                level: .info,
                service: "auth-gateway",
                body: "device token verified against pinned certificate",
                attributes: ["device": .string("mac-oncall-01"), "scope": .string("query,issue:status")]
            ),
            VisualLogTemplate(
                offsetSeconds: -88,
                level: .warn,
                service: "payments-service",
                body: "circuit breaker half-open for stripe-eu-west",
                attributes: ["failure_rate": .double(0.18), "window": .string("60s")]
            ),
            VisualLogTemplate(
                offsetSeconds: -125,
                level: .info,
                service: "checkout-api",
                body: "inventory hold committed",
                attributes: ["sku_count": .integer(3), "warehouse": .string("lhr-02")]
            ),
            VisualLogTemplate(
                offsetSeconds: -180,
                level: .debug,
                service: "redis-session",
                body: "session cache hit",
                attributes: ["ttl_sec": .integer(3512), "shard": .string("redis-edge-02")]
            ),
        ]
    }

    private static func historicalWarnAndErrorLogs() -> [VisualLogTemplate] {
        [
            VisualLogTemplate(
                offsetSeconds: -240,
                level: .error,
                service: "webhook-dispatcher",
                body: "partner fulfillment webhook returned HTTP 503",
                attributes: ["partner": .string("shipfast"), "retry_in_sec": .integer(30)]
            ),
            VisualLogTemplate(
                offsetSeconds: -320,
                level: .warn,
                service: "auth-gateway",
                body: "JWKS refresh exceeded 800ms budget; continuing with cached keyset",
                attributes: ["kid": .string("key-2026-12")]
            ),
            VisualLogTemplate(
                offsetSeconds: -460,
                level: .info,
                service: "checkout-api",
                body: "stripe retry succeeded on attempt 2",
                attributes: ["duration_ms": .double(312.7), "order_id": .string("ord_98214")]
            ),
            VisualLogTemplate(
                offsetSeconds: -610,
                level: .info,
                service: "edge-gateway",
                body: "TLS handshake resumed via session ticket",
                attributes: ["region": .string("us-east-1"), "protocol": .string("TLSv1.3")]
            ),
        ]
    }

    private static func historicalInfoLogs() -> [VisualLogTemplate] {
        [
            VisualLogTemplate(
                offsetSeconds: -820,
                level: .warn,
                service: "payments-service",
                body: "elevated upstream latency detected in eu-west-1",
                attributes: ["p95_ms": .double(1240.0)]
            ),
            VisualLogTemplate(
                offsetSeconds: -1150,
                level: .error,
                service: "payments-service",
                body: "stripe idempotency lock contention detected",
                attributes: ["order_id": .string("ord_98192")]
            ),
            VisualLogTemplate(
                offsetSeconds: -1620,
                level: .info,
                service: "checkout-api",
                body: "canary release v4.18.2 health check passed",
                attributes: ["replicas": .integer(6)]
            ),
            VisualLogTemplate(
                offsetSeconds: -2300,
                level: .info,
                service: "auth-gateway",
                body: "rotated signing key ring cleanly",
                attributes: ["active_keys": .integer(2)]
            ),
        ]
    }

    static func makeRichTraceFixture() -> TraceBundle {
        let traceID = "4b249cf4a1e80b91c4d2e7f019283106"
        let origin = fixedNow.addingTimeInterval(-30)
        let childSpans = makeSpanTemplates().map { template in
            TraceSpan(
                spanID: template.spanID,
                parentSpanID: template.parentSpanID,
                traceID: traceID,
                operation: template.operation,
                description: template.description,
                status: template.status,
                startTimestamp: origin.addingTimeInterval(template.startMs / 1_000),
                endTimestamp: origin.addingTimeInterval(template.endMs / 1_000),
                service: template.service,
                attributes: template.attributes
            )
        }
        let transaction = TransactionRecord(
            eventID: "txn-checkout-01",
            traceID: traceID,
            spanID: "span-root",
            parentSpanID: nil,
            startTimestamp: origin,
            timestamp: origin.addingTimeInterval(0.420),
            projectID: "checkout",
            name: "POST /v2/checkout",
            operation: "http.server",
            status: .deadlineExceeded,
            durationMilliseconds: 420,
            service: "edge-gateway",
            serverID: "edge-eu-01",
            environment: "prod",
            release: "v4.18.2",
            spanCount: childSpans.count + 1,
            spans: childSpans,
            tags: ["http.method": "POST", "region": "eu-west-1"]
        )
        let correlatedLog = LogRecord(
            recordID: 99_001,
            timestamp: origin.addingTimeInterval(0.391),
            projectID: "checkout",
            level: .error,
            service: "stripe-client",
            environment: "prod",
            release: "v4.18.2",
            traceID: traceID,
            spanID: "span-stripe",
            body: "POST api.stripe.com/v1/payment_intents exceeded 250ms retry budget",
            attributes: ["http.status_code": .integer(504), "attempt": .integer(2)]
        )
        return TraceBundle(traceID: traceID, transactions: [transaction], logs: [correlatedLog], events: [])
    }

    private static func makeSpanTemplates() -> [VisualSpanTemplate] {
        [
            VisualSpanTemplate(
                spanID: "span-auth", parentSpanID: "span-root", operation: "auth.verify",
                description: "Verify session JWT & device token", status: .ok,
                startMs: 4, endMs: 26, service: "auth-gateway",
                attributes: ["cache_hit": .bool(true), "region": .string("eu-west-1")]
            ),
            VisualSpanTemplate(
                spanID: "span-checkout", parentSpanID: "span-root", operation: "http.server",
                description: "CheckoutService.SubmitOrder", status: .deadlineExceeded,
                startMs: 28, endMs: 412, service: "checkout-api",
                attributes: ["order_id": .string("ord_98214"), "items": .integer(3)]
            ),
            VisualSpanTemplate(
                spanID: "span-redis", parentSpanID: "span-checkout", operation: "db.redis",
                description: "GET cart:user_4821", status: .ok,
                startMs: 34, endMs: 52, service: "redis-session",
                attributes: ["shard": .string("redis-edge-02")]
            ),
            VisualSpanTemplate(
                spanID: "span-pg-reserve", parentSpanID: "span-checkout", operation: "db.sql.query",
                description: "SELECT ReserveInventoryLineItems", status: .ok,
                startMs: 56, endMs: 118, service: "postgres-orders",
                attributes: ["db.system": .string("postgresql"), "rows": .integer(3)]
            ),
            VisualSpanTemplate(
                spanID: "span-payments", parentSpanID: "span-checkout", operation: "grpc.client",
                description: "PaymentsService/AuthorizeCharge", status: .deadlineExceeded,
                startMs: 124, endMs: 398, service: "payments-service",
                attributes: ["currency": .string("USD"), "amount_cents": .integer(14_900)]
            ),
            VisualSpanTemplate(
                spanID: "span-stripe", parentSpanID: "span-payments", operation: "http.client",
                description: "POST api.stripe.com/v1/payment_intents", status: .deadlineExceeded,
                startMs: 138, endMs: 392, service: "stripe-client",
                attributes: [
                    "http.status_code": .integer(504), "retry.attempt": .integer(2),
                    "peer.service": .string("stripe-eu-west"), "error.type": .string("TimeoutError"),
                ]
            ),
            VisualSpanTemplate(
                spanID: "span-audit", parentSpanID: "span-checkout", operation: "queue.publish",
                description: "Emit checkout.failed audit event", status: .ok,
                startMs: 400, endMs: 410, service: "audit-logger",
                attributes: ["topic": .string("checkout.audit")]
            ),
        ]
    }
}
