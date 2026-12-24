// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit

internal enum DashboardStoreTestBoards {
    static func pos(_ section: String = "s1", _ row: Int = 0, _ widget: Int = 0) -> DashboardWidgetPosition {
        DashboardWidgetPosition(sectionID: section, rowIndex: row, widgetIndex: widget)
    }

    static func singleSectionBoard(
        id: String,
        title: String? = nil,
        project: String? = nil,
        refresh: String = "30s",
        variables: [DashboardVariable] = [],
        rows: [[DashboardWidget]]
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: id,
            title: title ?? id,
            project: project,
            refresh: refresh,
            variables: variables,
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Main",
                    rows: rows.map { DashboardRow(height: .compact, widgets: $0) }
                )
            ]
        )
    }

    @MainActor
    static func makeStore(
        for document: DashboardDocument,
        revision: Int64 = 1,
        services: FakeObserveServices,
        clock: DashboardTestClock = DashboardTestClock(),
        sleeper: DashboardSleepController? = nil,
        streamSleeper: DashboardSleepController? = nil,
        streamReconnectPolicy: LogTailReconnectPolicy = .default,
        planCompiler: DashboardPlanCompiler? = nil,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) async -> DashboardStore {
        let record = DashboardRuntimeTestFixtures.makePublishedRecord(document: document, revision: revision)
        let catalog = await DashboardRuntimeTestFixtures.makePublishedCatalog(
            records: [record],
            services: services,
            now: clock.now
        )
        return makeStore(
            boardID: DashboardCatalogID(source: .published, stableID: document.dashboard),
            catalog: catalog,
            services: services,
            clock: clock,
            sleeper: sleeper,
            streamSleeper: streamSleeper,
            streamReconnectPolicy: streamReconnectPolicy,
            planCompiler: planCompiler,
            onReenrollmentRequired: onReenrollmentRequired
        )
    }

    @MainActor
    static func makeStore(
        boardID: DashboardCatalogID,
        catalog: DashboardCatalogStore,
        services: FakeObserveServices,
        clock: DashboardTestClock = DashboardTestClock(),
        sleeper: DashboardSleepController? = nil,
        streamSleeper: DashboardSleepController? = nil,
        streamReconnectPolicy: LogTailReconnectPolicy = .default,
        planCompiler: DashboardPlanCompiler? = nil,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) -> DashboardStore {
        let pollSleep: DashboardSleepClosure = { duration in
            if let sleeper {
                try await sleeper.sleep(duration)
            } else {
                try await Task.sleep(for: duration)
            }
        }
        let reconnectSleep: DashboardSleepClosure = { duration in
            if let streamSleeper {
                try await streamSleeper.sleep(duration)
            } else {
                try await Task.sleep(for: duration)
            }
        }
        let compiler =
            planCompiler
            ?? { doc, state, discovery, now in
                DashboardQueryPlanner.compile(
                    document: doc,
                    viewerState: state,
                    metricDiscovery: discovery,
                    now: now
                )
            }
        return DashboardStore(
            boardID: boardID,
            catalogStore: catalog,
            services: services.container,
            streamReconnectPolicy: streamReconnectPolicy,
            now: { clock.now },
            sleep: pollSleep,
            streamReconnectSleep: reconnectSleep,
            randomUnit: { 0.5 },
            planCompiler: compiler,
            onReenrollmentRequired: onReenrollmentRequired
        )
    }

    @MainActor
    static func streamSnapshot(
        in store: DashboardStore,
        at position: DashboardWidgetPosition
    ) -> DashboardLogStreamSnapshot? {
        guard case .executable(let exec) = store.widgetState(at: position),
            case .loaded(.logStream(let snapshot)) = exec.loadState
        else {
            return nil
        }
        return snapshot
    }

    @MainActor
    static func metricValue(
        in store: DashboardStore,
        at position: DashboardWidgetPosition
    ) -> (primary: MetricQueryResult, previous: MetricQueryResult?)? {
        guard case .executable(let exec) = store.widgetState(at: position),
            case .loaded(.metric(let primary, let previous)) = exec.loadState
        else {
            return nil
        }
        return (primary, previous)
    }

    static func makeCorruptThreeStreamPlanCompiler(
        positions: [DashboardWidgetPosition]
    ) -> DashboardPlanCompiler {
        let requests = (1...3).map { index in
            CanonicalLogStreamRequest(
                project: nil, search: nil, levels: [.error], service: "svc-\(index)",
                serverID: nil, environment: nil, release: nil, traceID: nil, attributes: [], limit: 10
            )
        }
        return { doc, _, _, now in
            let keys = requests.map { DashboardRequestKey.logStream($0) }
            let widgets = zip(positions, keys).map { position, key in
                DashboardWidgetPlan(
                    position: position,
                    kind: .known(.logStream),
                    state: .executable(DashboardWidgetExecution(primaryRequest: key))
                )
            }
            let dependents = Dictionary(uniqueKeysWithValues: zip(keys, positions.map { [$0] }))
            return DashboardQueryPlan(
                dashboardID: doc.dashboard,
                compiledAt: now,
                resolvedRange: .last1Hour,
                resolvedBoardWindow: DashboardAbsoluteWindow(from: now.addingTimeInterval(-3_600), to: now),
                rangeError: nil,
                refreshInterval: 30,
                refreshError: nil,
                variables: [],
                selectedVariables: [:],
                expandedSectionIDs: ["s1"],
                sections: [DashboardSectionPlan(sectionID: "s1", isExpanded: true, widgets: widgets)],
                requests: keys,
                dependentsByRequest: dependents
            )
        }
    }

    static func makeRevisionSummary(name: String, title: String, revision: Int64) -> DashboardSummary {
        DashboardSummary(
            name: name,
            title: title,
            revision: revision,
            updatedAt: DashboardRuntimeTestFixtures.baseNow.addingTimeInterval(120),
            updatedBy: "ops@example.com",
            widgetCount: 1
        )
    }
}

extension DashboardStoreTestBoards {
    static func fanOutBoard() -> DashboardDocument {
        singleSectionBoard(
            id: "fanout",
            project: "game-prod",
            rows: [
                [
                    DashboardWidget(
                        position: pos("s1", 0, 0), kind: .known(.stat), metric: "http.latency_ms", aggregation: .avg),
                    DashboardWidget(
                        position: pos("s1", 0, 1), kind: .known(.timeseries), metric: "http.latency_ms",
                        aggregation: .avg),
                ],
                [
                    DashboardWidget(position: pos("s1", 1, 0), kind: .known(.alertStatus), ruleset: "payments"),
                    DashboardWidget(
                        position: pos("s1", 1, 1), kind: .known(.alertList), ruleset: "payments", states: [.firing]),
                ],
                [
                    DashboardWidget(position: pos("s1", 2, 0), kind: .known(.note), markdown: "Static"),
                    DashboardWidget(position: pos("s1", 2, 1), kind: .known(.histogram), metric: "http.latency_ms"),
                ],
            ]
        )
    }

    static func discoveryCompareBoard() -> DashboardDocument {
        singleSectionBoard(
            id: "discovery",
            project: "game-prod",
            variables: [DashboardVariable(name: "region", from: .dimension, defaultValue: "us-east")],
            rows: [
                [
                    DashboardWidget(
                        position: pos("s1", 0, 0),
                        kind: .known(.stat),
                        metric: "api.latency",
                        whereFilters: ["region": "$region"],
                        compare: .previousWindow
                    ),
                    DashboardWidget(position: pos("s1", 0, 1), kind: .known(.histogram), metric: "api.latency"),
                ]
            ]
        )
    }

    static func twoSectionStreamCapBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "streams-cap",
            title: "Streams",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Live",
                    rows: [
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(
                                    position: pos("s1", 0, 0),
                                    kind: .known(.logStream),
                                    whereFilters: ["service": "api"]
                                ),
                                DashboardWidget(
                                    position: pos("s1", 0, 1),
                                    kind: .known(.logStream),
                                    whereFilters: ["service": "worker"]
                                ),
                                DashboardWidget(
                                    position: pos("s1", 0, 2),
                                    kind: .known(.logStream),
                                    whereFilters: ["service": "billing"]
                                ),
                            ]
                        )
                    ]
                ),
                DashboardSection(
                    id: "s2",
                    title: "Collapsed",
                    collapsed: true,
                    rows: [
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(
                                    position: pos("s2", 0, 0),
                                    kind: .known(.logStream),
                                    whereFilters: ["service": "hidden"]
                                )
                            ]
                        )
                    ]
                ),
            ]
        )
    }

    static func streamEvictionBoard() -> DashboardDocument {
        singleSectionBoard(
            id: "stream-evict",
            rows: [
                [
                    DashboardWidget(
                        position: pos("s1", 0, 0),
                        kind: .known(.logStream),
                        whereFilters: ["service": "a"],
                        limit: 3
                    ),
                    DashboardWidget(
                        position: pos("s1", 0, 1),
                        kind: .known(.logStream),
                        whereFilters: ["service": "b"],
                        limit: 2_500
                    ),
                ]
            ]
        )
    }

    static func streamWithDimensionDiscoveryBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "stream-plus-discovery",
            title: "Stream + Discovery",
            project: "game-prod",
            variables: [DashboardVariable(name: "region", from: .dimension, defaultValue: "us-east")],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Stream Section",
                    rows: [
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(
                                    position: pos("s1", 0, 0),
                                    kind: .known(.logStream),
                                    whereFilters: ["service": "api"]
                                )
                            ]
                        )
                    ]
                ),
                DashboardSection(
                    id: "s2",
                    title: "Metrics Section",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                DashboardWidget(
                                    position: pos("s2", 0, 0),
                                    kind: .known(.stat),
                                    metric: "api.latency",
                                    whereFilters: ["region": "$region"]
                                )
                            ]
                        )
                    ]
                ),
            ]
        )
    }
}
