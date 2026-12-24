// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("DashboardViewer Controls & Sections")
struct DashboardViewerControlsTests {
    @Test("Header exposes source badge, revision/refresh status, Glance on regular only, and no Edit")
    @MainActor
    func headerPresentationMetadataAndGlanceVisibility() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        services.metrics.setMetricQueryHandler { request in
            DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, at: clock.now)
        }

        let document = DashboardViewerTestSupport.singleStatBoard()
        let store = await DashboardViewerTestSupport.makeStore(
            document: document,
            revision: 7,
            services: services,
            clock: clock
        )
        store.onAppear()
        await store.waitForActiveRefresh()

        let regular = DashboardHeaderPresentation.make(
            store: store,
            document: document,
            widthMode: .regular,
            hasGlanceAction: true,
            referenceDate: clock.now.addingTimeInterval(30)
        )
        #expect(regular.title == "Checkout health")
        #expect(regular.source == .published && regular.revisionText == "rev 7")
        #expect(regular.refreshStatusText == "Updated 30s ago")
        #expect(regular.activeRangeLabel == "1h" && !regular.isRangeOverridden)
        #expect(regular.showsGlanceAction && !regular.showsEditAction)

        let compact = DashboardHeaderPresentation.make(
            store: store,
            document: document,
            widthMode: .compact,
            hasGlanceAction: true,
            referenceDate: clock.now
        )
        #expect(!compact.showsGlanceAction && !compact.showsEditAction)
    }

    @Test("Range override, board-default reset, and manual refresh mutate DashboardStore")
    @MainActor
    func rangeOverrideAndManualRefresh() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        services.metrics.setMetricQueryHandler { request in
            DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, at: clock.now)
        }

        let document = DashboardViewerTestSupport.singleStatBoard()
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        store.setRangeOverride(.last6Hours)
        await store.waitForActiveRefresh()
        let overridden = DashboardHeaderPresentation.make(
            store: store,
            document: document,
            widthMode: .regular,
            hasGlanceAction: false,
            referenceDate: clock.now
        )
        #expect(overridden.isRangeOverridden && overridden.activeRangeLabel == "6h")
        #expect(overridden.rangeAccessibilityValue.contains("custom override"))

        store.setRangeOverride(nil)
        await store.waitForActiveRefresh()
        let reset = DashboardHeaderPresentation.make(
            store: store,
            document: document,
            widthMode: .regular,
            hasGlanceAction: false,
            referenceDate: clock.now
        )
        #expect(!reset.isRangeOverridden && reset.activeRangeLabel == "1h")
        #expect(reset.rangeAccessibilityValue.contains("board default"))

        let callsBefore = services.metrics.recordedMetricQueries.count
        await store.manualRefresh()
        #expect(services.metrics.recordedMetricQueries.count > callsBefore)
    }

    @Test("Variable pickers show explicit/discovered candidates, overrides, and disabled empty discovery states")
    @MainActor
    func variablePickersAndEmptyDiscoveryStates() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        let discovered = MetricNameInfo(
            projectID: "1",
            name: "api.latency",
            type: .gauge,
            seriesCount: 2,
            attributes: ["service": ["checkout-api", "search-api"]]
        )
        services.metrics.setMetricNamesResponse(.success([discovered]))
        services.metrics.setMetricQueryHandler { request in
            DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, at: clock.now)
        }

        let document = DashboardViewerTestSupport.variablesBoard()
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        let header = DashboardHeaderPresentation.make(
            store: store,
            document: document,
            widthMode: .regular,
            hasGlanceAction: false,
            referenceDate: clock.now
        )
        #expect(header.variables.count == 3)
        #expect(header.variables[0].isEnabled && header.variables[0].accessibilityValue == "prod, default")
        #expect(header.variables[1].isEnabled && header.variables[1].candidates == ["checkout-api", "search-api"])

        let region = header.variables[2]
        #expect(!region.isEnabled && region.displayValue == "No values discovered")
        #expect(region.emptyReason?.contains("$region") == true)
        #expect(region.accessibilityValue.contains("Unavailable"))

        store.setSelectedVariable("staging", for: "env")
        await store.waitForActiveRefresh()
        let updated = DashboardHeaderPresentation.make(
            store: store,
            document: document,
            widthMode: .regular,
            hasGlanceAction: false,
            referenceDate: clock.now
        )
        #expect(updated.variables[0].selectedValue == "staging" && updated.variables[0].canResetToDefault)

        store.setSelectedVariable(nil, for: "env")
        await store.waitForActiveRefresh()
        #expect(store.viewerState.selectedVariables["env"] == nil)
    }

    @Test("Collapsed sections suppress queries and expose accurate VoiceOver state")
    @MainActor
    func sectionCollapseSuppressesQueriesAndUpdatesAccessibility() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        services.metrics.setMetricQueryHandler { request in
            DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, at: clock.now)
        }

        let document = DashboardViewerTestSupport.collapsibleBoard()
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()
        #expect(services.metrics.recordedMetricQueries.map(\.name) == ["visible.metric"])

        let collapsedLayout = DashboardLayoutResolver.resolve(
            document: document,
            widthMode: .regular,
            isSectionExpanded: { store.isSectionExpanded($0) }
        )
        let closedHeader = DashboardSectionHeaderPresentation.make(from: collapsedLayout.sections[1])
        #expect(!closedHeader.isExpanded && closedHeader.accessibilityLabel == "Deep dive")
        #expect(closedHeader.accessibilityValue == "Collapsed, 1 widget")
        #expect(closedHeader.accessibilityHint.localizedCaseInsensitiveContains("expand"))

        store.toggleSection("hidden")
        await store.waitForActiveRefresh()
        #expect(services.metrics.recordedMetricQueries.map(\.name).contains("hidden.metric"))

        let expandedLayout = DashboardLayoutResolver.resolve(
            document: document,
            widthMode: .regular,
            isSectionExpanded: { store.isSectionExpanded($0) }
        )
        let openHeader = DashboardSectionHeaderPresentation.make(from: expandedLayout.sections[1])
        #expect(openHeader.isExpanded && openHeader.accessibilityValue == "Expanded, 1 widget")
        #expect(openHeader.accessibilityHint.localizedCaseInsensitiveContains("collapse"))
    }
}
