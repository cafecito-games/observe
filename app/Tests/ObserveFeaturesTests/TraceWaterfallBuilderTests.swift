// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("TraceWaterfallBuilder Parentage, Timing, & Error Differentiation")
struct TraceWaterfallBuilderTests {
    @Test("Reconstructs exact parent-child nesting from out-of-order spans")
    func reconstructsParentageFromOutOfOrderSpans() {
        let traceID = "trace-out-of-order"
        let grandchild = TraceTestSupport.span(
            .init(
                id: "span-grandchild",
                parent: "span-child",
                traceID: traceID,
                operation: "pg.query",
                status: .internalError,
                offsetMs: 60,
                durationMs: 120,
                service: "postgres",
                attributes: ["db.system": .string("postgres"), "db.pool.waiters": .integer(7)]
            )
        )
        let child = TraceTestSupport.span(
            .init(
                id: "span-child", parent: "span-root", traceID: traceID, operation: "orders.fetch", offsetMs: 50,
                durationMs: 150, service: "checkout-api")
        )
        let auth = TraceTestSupport.span(
            .init(
                id: "span-auth", parent: "span-root", traceID: traceID, operation: "auth.verify", offsetMs: 10,
                durationMs: 34, service: "auth-service")
        )
        let tx = TraceTestSupport.transaction(
            .init(
                id: "span-root", traceID: traceID, name: "POST /checkout", operation: "http.server", durationMs: 250,
                service: "checkout-api", spans: [grandchild, child, auth])
        )

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [tx], logs: [], events: [])
        )

        #expect(waterfall.title == "POST /checkout")
        #expect(waterfall.rows.map(\.spanID) == ["span-root", "span-auth", "span-child", "span-grandchild"])
        #expect(waterfall.rows.map(\.depth) == [0, 1, 1, 2])
        #expect(waterfall.errorSpanCount == 1)
        #expect(waterfall.defaultSelectedSpanID == "span-grandchild")

        let row = waterfall.row(for: "span-grandchild")
        #expect(row?.isError == true)
        #expect(row?.visualTreatment.iconSystemName == "exclamationmark.triangle.fill")
        #expect(row?.visualTreatment.usesPatternedBar == true)
        #expect(row?.visualTreatment.usesLeadingAccentRail == true)
        #expect(row?.visualTreatment.statusBadgeLabel == "ERROR")
        #expect(row?.attributes.map(\.chipText) == ["db.pool.waiters=7", "db.system=postgres"])
    }

    @Test("Handles multi-root transactions, cross-transaction parenting, and orphan spans")
    func handlesMultiRootAndOrphanSpans() {
        let traceID = "trace-multi-root"
        let rpc = TraceTestSupport.span(
            .init(
                id: "span-rpc-call", parent: "tx-gateway", traceID: traceID, operation: "grpc.client", offsetMs: 50,
                durationMs: 250, service: "gateway")
        )
        let orphan = TraceTestSupport.span(
            .init(
                id: "span-orphan", parent: "missing-parent-999", traceID: traceID, operation: "worker.async",
                offsetMs: 400, durationMs: 50, service: "worker")
        )
        let primary = TraceTestSupport.transaction(
            .init(
                id: "tx-gateway", traceID: traceID, name: "GET /feed", operation: "http.server", durationMs: 500,
                service: "gateway", spans: [rpc, orphan])
        )
        let downstream = TraceTestSupport.transaction(
            .init(
                id: "tx-feed-service", parent: "span-rpc-call", traceID: traceID, name: "FeedService.List",
                operation: "grpc.server", offsetMs: 60, durationMs: 230, service: "feed-service")
        )
        let audit = TraceTestSupport.transaction(
            .init(
                id: "tx-audit", traceID: traceID, name: "audit.flush", operation: "queue.process", offsetMs: 510,
                durationMs: 50, service: "audit")
        )

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [audit, downstream, primary], logs: [], events: [])
        )

        #expect(
            waterfall.rows.map(\.spanID) == [
                "tx-gateway", "span-rpc-call", "tx-feed-service", "span-orphan", "tx-audit",
            ])
        #expect(waterfall.rows.map(\.depth) == [0, 1, 2, 0, 0])
        #expect(waterfall.row(for: "span-orphan")?.isOrphan == true)
        #expect(waterfall.row(for: "tx-gateway")?.isOrphan == false)
    }

    @Test("Breaks self-parent and multi-node cycles defensively without dropping spans")
    func breaksParentageCyclesDefensively() {
        let traceID = "trace-cycles"
        let cycleSpans = [
            TraceTestSupport.span(
                .init(
                    id: "cycle-a", parent: "cycle-b", traceID: traceID, operation: "step.a", offsetMs: 10,
                    durationMs: 40)),
            TraceTestSupport.span(
                .init(
                    id: "cycle-b", parent: "cycle-c", traceID: traceID, operation: "step.b", offsetMs: 20,
                    durationMs: 40)),
            TraceTestSupport.span(
                .init(
                    id: "cycle-c", parent: "cycle-a", traceID: traceID, operation: "step.c", offsetMs: 30,
                    durationMs: 40)),
        ]
        let tx = TraceTestSupport.transaction(
            .init(
                id: "span-self", parent: "span-self", traceID: traceID, name: "cycle.root", operation: "root",
                durationMs: 100, service: "api", spans: cycleSpans)
        )

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [tx], logs: [], events: [])
        )

        #expect(waterfall.rows.count == 4)
        #expect(Set(waterfall.rows.map(\.spanID)) == ["span-self", "cycle-a", "cycle-b", "cycle-c"])
        #expect(waterfall.row(for: "span-self")?.depth == 0)
        #expect(waterfall.row(for: "cycle-a")?.hasBrokenCycleParent == true)
        #expect(waterfall.row(for: "cycle-a")?.depth == 0)
        #expect(waterfall.row(for: "cycle-c")?.depth == 1)
        #expect(waterfall.row(for: "cycle-b")?.depth == 2)
    }

    @Test("Computes exact self duration using interval union for overlapping parallel children")
    func computesSelfDurationWithOverlappingParallelChildren() throws {
        let traceID = "trace-parallel"
        let childA = TraceTestSupport.span(
            .init(id: "child-a", parent: "root", traceID: traceID, operation: "fetch.a", offsetMs: 10, durationMs: 50))
        let childB = TraceTestSupport.span(
            .init(id: "child-b", parent: "root", traceID: traceID, operation: "fetch.b", offsetMs: 30, durationMs: 50))
        let tx = TraceTestSupport.transaction(
            .init(
                id: "root", traceID: traceID, name: "parallel.work", operation: "batch", durationMs: 100,
                service: "worker", spans: [childA, childB])
        )

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [tx], logs: [], events: [])
        )
        let rootRow = try #require(waterfall.row(for: "root"))
        #expect(abs(rootRow.durationMilliseconds - 100.0) < 0.01)
        #expect(abs(rootRow.selfDurationMilliseconds - 30.0) < 0.01)
    }

    @Test("Assigns deterministic non-critical service colors and preserves error lightness contrast")
    func assignsNonCriticalServiceColorsAndErrorContrast() {
        let traceID = "trace-services"
        let serviceNames = ["checkout-api", "postgres", "stripe", "redis", "mailer", "analytics"]
        let children = serviceNames.dropFirst().enumerated().map { idx, service in
            TraceTestSupport.span(
                .init(
                    id: "span-\(idx + 1)",
                    parent: "span-0",
                    traceID: traceID,
                    operation: "op.\(service)",
                    status: idx == 0 ? .deadlineExceeded : .ok,
                    offsetMs: Double(idx + 1) * 10,
                    durationMs: 20,
                    service: service
                )
            )
        }
        let tx = TraceTestSupport.transaction(
            .init(
                id: "span-0", traceID: traceID, name: "POST /checkout", operation: "op.checkout-api", durationMs: 100,
                service: "checkout-api", spans: children)
        )

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [tx], logs: [], events: [])
        )

        #expect(waterfall.serviceLegend.map(\.serviceName) == serviceNames)
        for item in waterfall.serviceLegend {
            #expect(item.paletteIndex != 3)
        }
        for palette in [ObserveColorPalette.dark, ObserveColorPalette.light] {
            let deltaL = palette.severityCritical.desaturated
                .perceptualLightnessDifference(to: palette.severityHealthy.desaturated)
            #expect(deltaL >= 20.0)
            #expect(palette.severityCritical.contrastRatio(against: palette.severityCriticalSurface) >= 4.5)
        }
    }

    @Test("Handles large traces with 600+ spans and deep nesting iteratively without stack overflow")
    func handlesLargeTracesAndDeepNesting() {
        let traceID = "trace-large-600"
        let spanCount = 600
        let childSpans = (1...spanCount).map { index in
            TraceTestSupport.span(
                .init(
                    id: "span-\(index)",
                    parent: index <= 250 ? "span-\(index - 1)" : "span-0",
                    traceID: traceID,
                    operation: "work.\(index)",
                    status: index == 420 ? .internalError : .ok,
                    offsetMs: Double(index),
                    durationMs: 3,
                    service: index.isMultiple(of: 2) ? "worker" : "postgres"
                )
            )
        }
        let tx = TraceTestSupport.transaction(
            .init(
                id: "span-0", traceID: traceID, name: "batch.process", operation: "root", durationMs: 1_000,
                service: "worker", spans: childSpans.reversed())
        )

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [tx], logs: [], events: [])
        )

        #expect(waterfall.rows.count == spanCount + 1)
        #expect(waterfall.row(for: "span-250")?.depth == 250)
        #expect(waterfall.row(for: "span-420")?.depth == 1)
        #expect(waterfall.errorSpanCount == 1)
        #expect(waterfall.defaultSelectedSpanID == "span-420")
    }
}
