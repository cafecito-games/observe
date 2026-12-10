// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("DashboardViewer Widget States & Hosting")
struct DashboardViewerWidgetStatesTests {
    @Test("Independent loading, loaded, empty, failed, and placeholder states coexist without hiding siblings")
    @MainActor
    func independentSiblingStatesCoexist() async {
        let env = await DashboardViewerTestSupport.makeMixedStatesEnvironment()
        env.store.onAppear()
        await env.pendingGate.waitUntilArrivals(atLeast: 1)
        await DashboardRuntimeTestFixtures.waitUntil {
            env.store.widgetState(at: env.positions.loaded)?.loadState?.isLoaded == true
                && env.store.widgetState(at: env.positions.empty)?.loadState?.isLoaded == true
                && env.store.widgetState(at: env.positions.failed)?.loadState?.isFailed == true
                && env.store.widgetState(at: env.positions.stale)?.loadState?.isLoaded == true
                && env.store.widgetState(at: env.positions.histogram)
                    == .placeholder(.serverSupportRequired(.histogram))
        }

        let slowPres = presentation(env.widgets.slow, in: env.store)
        #expect(slowPres.phase == .loading && slowPres.accessibilityValue == "Loading" && !slowPres.canRetry)

        if case .loaded = presentation(env.widgets.loaded, in: env.store).phase {
        } else {
            Issue.record("Expected loaded sibling while slow.metric is loading")
        }

        let emptyPres = presentation(env.widgets.empty, in: env.store)
        if case .empty = emptyPres.phase {
            #expect(emptyPres.accessibilityValue.contains("No data"))
        } else {
            Issue.record("Expected empty phase for empty.metric")
        }

        let failedPres = presentation(env.widgets.failed, in: env.store)
        if case .failed = failedPres.phase {
            #expect(failedPres.canRetry && failedPres.accessibilityValue.contains("Failed to load"))
        } else {
            Issue.record("Expected failed phase for broken.metric")
        }

        verifyPlaceholder(presentation(env.widgets.formula, in: env.store), expected: .serverSupportRequired(.formula))
        verifyPlaceholder(
            presentation(env.widgets.histogram, in: env.store),
            expected: .serverSupportRequired(.histogram)
        )
        verifyPlaceholder(
            presentation(env.widgets.unknown, in: env.store),
            expected: .unknownWidget(rawType: "sankey_flow")
        )

        env.pendingGate.releaseAll()
        await env.store.waitForActiveRefresh()
    }

    @Test("Widget retry recovers failed sibling, preserves stale-refresh, and never converts placeholders to errors")
    @MainActor
    func widgetRetryAndStaleRefreshBehavior() async {
        let env = await DashboardViewerTestSupport.makeMixedStatesEnvironment(blockSlowMetric: false)
        env.store.onAppear()
        await env.store.waitForActiveRefresh()

        env.failBrokenMetric.value = false
        await env.store.retryWidget(at: env.positions.failed)
        await env.store.retryWidget(at: env.positions.formula)
        await env.store.retryWidget(at: env.positions.histogram)
        await env.store.retryWidget(at: env.positions.unknown)

        if case .loaded = presentation(env.widgets.failed, in: env.store).phase {
        } else {
            Issue.record("Expected broken.metric to recover after targeted widget retry")
        }
        #expect(presentation(env.widgets.formula, in: env.store).phase == .serverSupportRequired(.formula))
        #expect(presentation(env.widgets.histogram, in: env.store).phase == .serverSupportRequired(.histogram))
        #expect(presentation(env.widgets.unknown, in: env.store).phase == .unknownWidget(rawType: "sankey_flow"))

        env.failStaleMetric.value = true
        await env.store.retryWidget(at: env.positions.stale)
        let stalePres = presentation(env.widgets.stale, in: env.store)
        if case .staleRefresh(_, let error) = stalePres.phase {
            #expect(error == .unreachable(message: "Temporary disconnect") && stalePres.canRetry)
            #expect(stalePres.headerStatus?.label == "Stale")
            #expect(stalePres.accessibilityValue.contains("Showing last loaded data"))
        } else {
            Issue.record("Expected staleRefresh phase after refresh failure on loaded widget")
        }
    }

    @Test("First-load document failure stays full-screen; later refresh error is non-destructive")
    @MainActor
    func documentFailureVsNonDestructiveRefreshError() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        services.dashboards.setListResponse(.failure(.unreachable(message: "Offline")))

        let catalog = DashboardCatalogStore(
            serverProfileID: "profile-1",
            dashboardService: services.dashboards,
            localRepository: InMemoryLocalDashboardRepository(),
            now: { clock.now }
        )
        await catalog.load()

        let store = DashboardStore(
            boardID: DashboardCatalogID(source: .published, stableID: "checkout"),
            catalogStore: catalog,
            services: services.container,
            refreshPolicy: .manualOnly,
            now: { clock.now }
        )
        #expect(store.activeDocument == nil && store.documentState.isFailed)

        let document = DashboardViewerTestSupport.noteBoard()
        let record = DashboardRuntimeTestFixtures.makePublishedRecord(document: document, updatedAt: clock.now)
        let summaryV1 = DashboardStoreTestBoards.makeRevisionSummary(
            name: record.name, title: document.title, revision: 1)
        services.dashboards.setListResponse(.success([summaryV1]))
        services.dashboards.setRecordHandler { _ in record }

        await store.refreshCatalogAndSync()
        #expect(store.activeDocument == document)

        let summaryV2 = DashboardStoreTestBoards.makeRevisionSummary(
            name: record.name, title: document.title, revision: 2)
        services.dashboards.setListResponse(.success([summaryV2]))
        services.dashboards.setRecordHandler { _ in
            throw ObserveError.serverError(statusCode: 502, message: "Bad gateway")
        }
        await store.refreshCatalogAndSync()
        #expect(store.activeDocument == document)
        let header = DashboardHeaderPresentation.make(
            store: store,
            document: document,
            widthMode: .regular,
            hasGlanceAction: false,
            referenceDate: clock.now
        )
        #expect(header.nonDestructiveError == .serverError(statusCode: 502, message: "Bad gateway"))
        #expect(header.isDocumentRefreshError)
    }

    @Test("Filtered alert widget with zero matching states classifies as empty in the shell")
    func filteredAlertWidgetWithNoMatchesIsEmptyInShell() {
        let position = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let widget = DashboardWidget(
            position: position,
            kind: .known(.alertList),
            title: "Firing alerts",
            states: [.firing]
        )
        let healthyOnlySnapshot = AlertsSnapshot(
            states: [
                AlertState(
                    ruleID: "payments/latency",
                    status: .ok,
                    severity: .info,
                    since: DashboardRuntimeTestFixtures.baseNow,
                    lastEvaluatedAt: DashboardRuntimeTestFixtures.baseNow,
                    lastValue: 10,
                    lastMessage: "Healthy"
                )
            ],
            history: []
        )
        let filter = DashboardAlertFilter(states: [.firing])
        let data = DashboardWidgetData.alerts(
            snapshot: healthyOnlySnapshot,
            filteredStates: filter.filterStates(from: healthyOnlySnapshot),
            filter: filter
        )
        let runtimeState = DashboardWidgetRuntimeState.executable(
            DashboardWidgetExecutionState(
                loadState: .loaded(data),
                primaryRequest: .alerts(CanonicalAlertRequest())
            )
        )

        let shellPresentation = DashboardWidgetCardPresentation.make(
            widget: widget,
            runtimeState: runtimeState,
            hasConcreteRenderer: false
        )
        #expect(shellPresentation.phase == .empty(data))
        #expect(shellPresentation.accessibilityValue == "No data")

        let rendererPresentation = DashboardWidgetCardPresentation.make(
            widget: widget,
            runtimeState: runtimeState,
            hasConcreteRenderer: true
        )
        #expect(rendererPresentation.phase == .loaded(data))
    }

    @Test("Loaded and empty refreshing states omit transient Refreshing pill while preserving durable statuses")
    @MainActor
    func loadedRefreshingOmitsGenericPillAndPreservesDurableStatuses() {
        let fixtures = RefreshCardFixtures.make()
        #expect(fixtures.loadedRefreshing.phase == .loaded(fixtures.metricData))
        #expect(fixtures.loadedRefreshing.isRefreshing && fixtures.loadedRefreshing.headerStatus == nil)
        #expect(fixtures.loadedRefreshing.accessibilityValue == "Loaded, refreshing")

        #expect(fixtures.emptyRefreshing.phase == .empty(fixtures.emptyData))
        #expect(fixtures.emptyRefreshing.isRefreshing && fixtures.emptyRefreshing.headerStatus == nil)
        #expect(fixtures.emptyRefreshing.accessibilityValue == "No data, refreshing")

        #expect(fixtures.staleRetrying.isRefreshing && fixtures.staleRetrying.canRetry)
        #expect(fixtures.staleRetrying.headerStatus?.label == "Stale")
        #expect(fixtures.staleRetrying.headerStatus?.showsSpinner == true)

        let warningStatus = DashboardWidgetHeaderStatus(
            label: "Warning", systemImage: "exclamationmark.triangle.fill", severity: .warning
        )
        let warningChrome = DashboardWidgetCardChrome(
            subtitle: "api.latency", severity: .warning, headerStatus: warningStatus, accessibilityValue: "42 ms"
        )
        let resolvedWarning = DashboardWidgetHostView.resolveCardChrome(
            presentation: fixtures.loadedRefreshing, customChrome: warningChrome
        )
        #expect(resolvedWarning.headerStatus == warningStatus && resolvedWarning.accessibilityValue == "42 ms")

        let healthyChrome = DashboardWidgetCardChrome(
            subtitle: "api.latency", severity: .healthy, headerStatus: nil, accessibilityValue: "42 ms"
        )
        let resolvedHealthy = DashboardWidgetHostView.resolveCardChrome(
            presentation: fixtures.loadedRefreshing, customChrome: healthyChrome
        )
        #expect(resolvedHealthy.headerStatus == nil && resolvedHealthy.accessibilityValue == "42 ms")

        let resolvedStale = DashboardWidgetHostView.resolveCardChrome(
            presentation: fixtures.staleRetrying, customChrome: warningChrome
        )
        #expect(resolvedStale.headerStatus?.label == "Stale")
        #expect(resolvedStale.accessibilityValue.contains("Showing last loaded data"))
    }

    @Test("Renderer registry composes independent families and viewer hosts cleanly on iPad and AX5 iPhone")
    @MainActor
    func rendererRegistryAndSwiftUIHosting() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        services.metrics.setMetricQueryHandler { request in
            DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, value: 321, at: clock.now)
        }

        let combined = DashboardViewerTestSupport.makeSampleRegistry()
        #expect(combined.registeredTypes == [.stat, .note])
        #expect(combined.hasRenderer(for: .stat) && combined.hasRenderer(for: .note))
        #expect(!combined.hasRenderer(for: .timeseries))
        #expect(combined.registration(for: .unsupported(type: "custom", rawObject: [:])) == nil)

        let document = DashboardViewerTestSupport.hostedBoard()
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        let iPadHost = UIHostingController(
            rootView: DashboardViewerView(
                store: store,
                serverURL: URL(string: "https://observe.internal:8081"),
                rendererRegistry: combined,
                navigation: DashboardNavigationActions(router: AppRouter()),
                onEnterGlance: {}
            )
            .environment(\.horizontalSizeClass, .regular)
        )
        iPadHost.view.frame = CGRect(x: 0, y: 0, width: 1_024, height: 768)
        iPadHost.view.layoutIfNeeded()
        #expect(iPadHost.view.bounds.width == 1_024)

        let iPhoneHost = UIHostingController(
            rootView: DashboardViewerView(store: store, rendererRegistry: combined)
                .environment(\.horizontalSizeClass, .compact)
                .environment(\.dynamicTypeSize, .accessibility5)
        )
        iPhoneHost.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        iPhoneHost.view.layoutIfNeeded()
        #expect(iPhoneHost.view.bounds.width == 390)
    }
}

extension DashboardViewerWidgetStatesTests {
    @MainActor
    fileprivate func presentation(
        _ widget: DashboardWidget,
        in store: DashboardStore
    ) -> DashboardWidgetCardPresentation {
        DashboardWidgetCardPresentation.make(
            widget: widget,
            runtimeState: store.widgetState(at: widget.position),
            hasConcreteRenderer: false
        )
    }

    fileprivate func verifyPlaceholder(
        _ presentation: DashboardWidgetCardPresentation,
        expected: DashboardWidgetCardPhase
    ) {
        #expect(presentation.phase == expected && !presentation.canRetry)
        #expect(presentation.placeholderCopy != nil)
        #expect(presentation.placeholderCopy?.message.contains("#200") == false)
    }
}

private struct RefreshCardFixtures {
    let metricData: DashboardWidgetData
    let emptyData: DashboardWidgetData
    let loadedRefreshing: DashboardWidgetCardPresentation
    let emptyRefreshing: DashboardWidgetCardPresentation
    let staleRetrying: DashboardWidgetCardPresentation

    static func make() -> RefreshCardFixtures {
        let now = DashboardRuntimeTestFixtures.baseNow
        let widget = DashboardViewerTestSupport.statWidget(
            section: "s1",
            row: 0,
            index: 0,
            title: "p99 checkout",
            metric: "api.latency"
        )
        let metricData = DashboardWidgetData.metric(
            primary: DashboardRuntimeTestFixtures.makeMetricResult(name: "api.latency", value: 42, at: now),
            previousWindow: nil
        )
        let emptyData = DashboardWidgetData.metric(
            primary: MetricQueryResult(
                name: "empty.metric",
                from: now.addingTimeInterval(-3_600),
                to: now,
                step: 60,
                series: []
            ),
            previousWindow: nil
        )
        return RefreshCardFixtures(
            metricData: metricData,
            emptyData: emptyData,
            loadedRefreshing: makePresentation(widget: widget, data: metricData, refreshError: nil, hasRenderer: false),
            emptyRefreshing: makePresentation(widget: widget, data: emptyData, refreshError: nil, hasRenderer: false),
            staleRetrying: makePresentation(
                widget: widget,
                data: metricData,
                refreshError: .unreachable(message: "Temporary disconnect"),
                hasRenderer: true
            )
        )
    }

    private static func makePresentation(
        widget: DashboardWidget,
        data: DashboardWidgetData,
        refreshError: ObserveError?,
        hasRenderer: Bool
    ) -> DashboardWidgetCardPresentation {
        DashboardWidgetCardPresentation.make(
            widget: widget,
            runtimeState: .executable(
                DashboardWidgetExecutionState(
                    loadState: .loaded(data),
                    isRefreshing: true,
                    refreshError: refreshError,
                    primaryRequest: .alerts(CanonicalAlertRequest()),
                    lastSucceededAt: DashboardRuntimeTestFixtures.baseNow
                )
            ),
            hasConcreteRenderer: hasRenderer
        )
    }
}
