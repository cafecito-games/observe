// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard State Diagram Runtime & Overlay States")
@MainActor
struct StateDiagramRuntimeOverlayTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_274_400)  // 2025-12-09T10:00:00Z

    @Test("Matchmaking scenario renders live players, valid zero, and multiple non-zero states independently")
    func matchmakingScenarioLiveZeroAndMultipleStates() async throws {
        let services = FakeObserveServices()
        let document = Self.makeMatchmakingDocument()
        let clock = DashboardTestClock(Self.baseNow)
        Self.installMatchmakingHandlers(
            on: services, matchedMissing: LockedTestBox(false), failPlayers: LockedTestBox(false))

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = DashboardWidgetPosition(sectionID: "lifecycle", rowIndex: 0, widgetIndex: 0)
        store.onAppear()
        let loaded = try await Self.waitForDiagramData(store: store, at: position)
        let parsed = try DashboardMermaidParser.parse(try #require(document.sections[0].rows[0].widgets[0].mermaid))
        let overlay = DashboardDiagramOverlayModel.build(document: parsed, readings: loaded.readings)

        let lobby = try #require(overlay.overlaysByTarget["Lobby"])
        #expect(lobby.primaryPillText == "0 players")
        #expect(lobby.accessibleStatusText == "Lobby: 0 players")
        #expect(lobby.worstKnownSeverity == .neutral)

        let matchmaking = try #require(overlay.overlaysByTarget["Matchmaking"])
        #expect(matchmaking.primaryPillText == "42 players")
        #expect(matchmaking.accessibleStatusText == "Matchmaking: 42 players (Healthy)")
        #expect(matchmaking.worstKnownSeverity == .healthy)

        let playing = try #require(overlay.overlaysByTarget["Playing"])
        #expect(playing.primaryPillText == "128 players")
        #expect(playing.worstKnownSeverity == .neutral)

        let matched = try #require(overlay.overlaysByTarget["Matchmaking->Playing:matched"])
        #expect(matched.primaryPillText == "3 matches/s")
        #expect(matched.accessibleStatusText == "Matchmaking to Playing (matched): 3 matches/s")
        #expect(
            StateDiagramCanvasView.transitionBadgeText(labelText: "matched", overlay: matched)
                == "matched · 3 matches/s")
    }

    @Test("Missing rate marks only matched as No data; stale refresh exposes timestamp and resets on variable change")
    func missingRateStaleRefreshAndScopeReset() async throws {
        let services = FakeObserveServices()
        let document = Self.makeMatchmakingDocument()
        let clock = DashboardTestClock(Self.baseNow)
        let matchedMissing = LockedTestBox(false)
        let failPlayers = LockedTestBox(false)
        Self.installMatchmakingHandlers(on: services, matchedMissing: matchedMissing, failPlayers: failPlayers)

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = DashboardWidgetPosition(sectionID: "lifecycle", rowIndex: 0, widgetIndex: 0)
        store.onAppear()
        _ = try await Self.waitForDiagramData(store: store, at: position)
        let parsed = try DashboardMermaidParser.parse(try #require(document.sections[0].rows[0].widgets[0].mermaid))

        matchedMissing.value = true
        clock.advance(by: 60)
        await store.refresh()
        let missingOverlay = DashboardDiagramOverlayModel.build(
            document: parsed,
            readings: try Self.loadedDiagramData(store: store, at: position).readings
        )
        #expect(missingOverlay.overlaysByTarget["Matchmaking->Playing:matched"]?.primaryPillText == "No data")
        #expect(missingOverlay.overlaysByTarget["Matchmaking"]?.primaryPillText == "42 players")
        #expect(missingOverlay.hasPartialData)

        matchedMissing.value = false
        failPlayers.value = true
        clock.advance(by: 240)
        await store.refresh()
        let staleOverlay = DashboardDiagramOverlayModel.build(
            document: parsed,
            readings: try Self.loadedDiagramData(store: store, at: position).readings
        )
        let staleMatchmaking = try #require(staleOverlay.overlaysByTarget["Matchmaking"])
        #expect(staleMatchmaking.hasStaleData)
        #expect(staleMatchmaking.primaryPillText == "Stale (42 players · 10:01)")
        #expect(staleMatchmaking.accessibleStatusText == "Matchmaking: Stale (42 players, Healthy, as of 10:01:00 UTC)")
        #expect(staleOverlay.overlaysByTarget["Matchmaking->Playing:matched"]?.hasStaleData == false)

        store.setSelectedVariable("eu-west", for: "region")
        await DashboardRuntimeTestFixtures.waitUntil {
            guard let data = try? Self.loadedDiagramData(store: store, at: position),
                case .executable(let exec) = store.widgetState(at: position), !exec.isRefreshing
            else { return false }
            if case .failed = data.readings[1].status { return true }
            return false
        }
        let euData = try Self.loadedDiagramData(store: store, at: position)
        guard case .failed = euData.readings[1].status else {
            Issue.record("Expected stale cache to clear across $region scope change")
            return
        }
    }
}

extension StateDiagramRuntimeOverlayTests {
    private static func installMatchmakingHandlers(
        on services: FakeObserveServices,
        matchedMissing: LockedTestBox<Bool>,
        failPlayers: LockedTestBox<Bool>
    ) {
        let now = Self.baseNow
        services.metrics.setMetricQueryHandler { query in
            switch query.name {
            case "matchmaker.lobby.players":
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .last, value: 0)
            case "matchmaker.queue.players":
                if failPlayers.value {
                    throw ObserveError.transport(message: "queue metrics timeout")
                }
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .last, value: 42)
            case "matchmaker.playing.players":
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .last, value: 128)
            case "matchmaker.matches.started":
                if matchedMissing.value {
                    return MetricQueryResult(
                        name: query.name,
                        from: now.addingTimeInterval(-3_600),
                        to: now,
                        step: 60,
                        series: []
                    )
                }
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .rate, value: 3)
            default:
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .last, value: 1)
            }
        }
    }

    private static func makeMatchmakingDocument() -> DashboardDocument {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "lifecycle", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Player matchmaking flow",
            mermaid: """
                stateDiagram-v2
                  [*] --> Lobby
                  Lobby --> Matchmaking: queue
                  Matchmaking --> Playing: matched
                  Playing --> Lobby: return
                  Lobby --> [*]
                """,
            bindings: [
                DashboardDiagramBinding(target: "Lobby", query: "lobby_players", unit: "players"),
                DashboardDiagramBinding(
                    target: "Matchmaking", query: "matchmaking_players", unit: "players", warnAbove: 100),
                DashboardDiagramBinding(target: "Playing", query: "playing_players", unit: "players"),
                DashboardDiagramBinding(
                    target: "Matchmaking->Playing:matched",
                    query: "matchmaking_matched_rate",
                    unit: "matches/s"
                ),
            ]
        )
        return DashboardDocument(
            dashboard: "matchmaking-state",
            title: "Player Matchmaking",
            project: "game-matchmaker",
            range: "1h",
            variables: [DashboardVariable(name: "region", values: ["us-east", "eu-west"], defaultValue: "us-east")],
            queries: makeMatchmakingQueries(),
            sections: [
                DashboardSection(
                    id: "lifecycle", title: "Lifecycle", rows: [DashboardRow(height: .tall, widgets: [widget])])
            ]
        )
    }

    private static func makeMatchmakingQueries() -> [String: DashboardNamedQuery] {
        [
            "lobby_players": DashboardNamedQuery(
                metric: "matchmaker.lobby.players",
                whereFilters: ["region": "$region"],
                aggregation: .last
            ),
            "matchmaking_players": DashboardNamedQuery(
                metric: "matchmaker.queue.players",
                whereFilters: ["region": "$region"],
                aggregation: .last
            ),
            "playing_players": DashboardNamedQuery(
                metric: "matchmaker.playing.players",
                whereFilters: ["region": "$region"],
                aggregation: .last
            ),
            "matchmaking_matched_rate": DashboardNamedQuery(
                metric: "matchmaker.matches.started",
                whereFilters: ["region": "$region"],
                aggregation: .rate
            ),
        ]
    }

    private static func waitForDiagramData(
        store: DashboardStore,
        at position: DashboardWidgetPosition
    ) async throws -> DashboardDiagramData {
        await DashboardRuntimeTestFixtures.waitUntil {
            guard case .executable(let exec) = store.widgetState(at: position),
                case .loaded(.diagram) = exec.loadState, !exec.isRefreshing
            else { return false }
            return true
        }
        return try loadedDiagramData(store: store, at: position)
    }

    private static func loadedDiagramData(
        store: DashboardStore,
        at position: DashboardWidgetPosition
    ) throws -> DashboardDiagramData {
        guard case .executable(let exec) = store.widgetState(at: position),
            case .loaded(.diagram(let data)) = exec.loadState
        else {
            throw ObserveError.transport(message: "Expected loaded diagram data")
        }
        return data
    }
}
