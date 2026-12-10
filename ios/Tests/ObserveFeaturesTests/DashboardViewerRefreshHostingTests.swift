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

@Suite("DashboardViewer Hosted Refresh Geometry & VoiceOver (#326)")
@MainActor
struct DashboardViewerRefreshHostingTests {
    @Test("Hosted viewer (regular and compact) and Glance cards keep stable header geometry and board refresh cues")
    func hostedViewerAndGlanceKeepStableGeometryAndBoardRefreshCues() async {
        let env = await HostedRefreshEnvironment.make()
        env.store.onAppear()
        await env.store.waitForActiveRefresh()

        let before = HostedRefreshSnapshot.capture(env: env)
        #expect(!before.headerPresentation.isRefreshing)
        #expect(before.headerPresentation.refreshAccessibilityValue.isEmpty)
        #expect(before.resolvedCardChrome.headerStatus == nil)

        let refreshGate = FakeSuspensionGate()
        env.activeGate.value = refreshGate
        env.valueBox.value = 45
        let refreshTask = Task {
            await env.store.manualRefresh()
        }
        await refreshGate.waitUntilArrivals(atLeast: 1)

        env.observedContextRefreshing.value.removeAll()
        let during = HostedRefreshSnapshot.capture(env: env)
        #expect(env.observedContextRefreshing.value.contains(true))
        #expect(during.headerPresentation.isRefreshing)
        #expect(during.headerPresentation.refreshStatusText == "Refreshing…")
        #expect(during.headerPresentation.refreshAccessibilityValue == "Refreshing")
        #expect(during.resolvedCardChrome.headerStatus == nil)
        #expect(during.headerSize.height > 0)

        env.activeGate.value = nil
        refreshGate.releaseAll()
        await refreshTask.value

        let after = HostedRefreshSnapshot.capture(env: env)
        #expect(!after.headerPresentation.isRefreshing)
        #expect(after.headerPresentation.refreshAccessibilityValue.isEmpty)
        #expect(after.resolvedCardChrome.headerStatus == nil)

        #expect(before.regularSize == during.regularSize && during.regularSize == after.regularSize)
        #expect(before.compactSize == during.compactSize && during.compactSize == after.compactSize)
        #expect(before.glanceSize == during.glanceSize && during.glanceSize == after.glanceSize)

        // Positive control on live DashboardWidgetHostView: stale refresh failure adds the Stale badge and banner.
        env.nextError.value = .unreachable(message: "Gateway timeout")
        await env.store.manualRefresh()
        let stale = HostedRefreshSnapshot.capture(env: env)
        #expect(stale.resolvedCardChrome.headerStatus?.label == "Stale")
        #expect(stale.compactSize.height > before.compactSize.height)
    }

    @Test("Hosted DashboardViewerView and DashboardGlanceView remain layout-stable during active refresh")
    func hostedViewerAndGlanceRootViewsRemainStableDuringRefresh() async {
        let env = await HostedRefreshEnvironment.make()
        env.store.onAppear()
        await env.store.waitForActiveRefresh()

        let glanceController = DashboardGlanceController(
            brightnessController: FakeDashboardBrightnessController(),
            clock: { env.clock.now }
        )
        #expect(glanceController.enter(store: env.store, widthMode: .regular))
        await env.store.waitForActiveRefresh()

        let viewerBefore = HostedRefreshSnapshot.hostViewSize(
            DashboardViewerView(store: env.store, rendererRegistry: env.registry)
                .environment(\.horizontalSizeClass, .regular),
            frame: CGRect(x: 0, y: 0, width: 1_024, height: 768)
        )
        let glanceBefore = HostedRefreshSnapshot.hostViewSize(
            DashboardGlanceView(controller: glanceController, rendererRegistry: env.registry)
                .environment(\.horizontalSizeClass, .regular),
            frame: CGRect(x: 0, y: 0, width: 1_024, height: 768)
        )

        let refreshGate = FakeSuspensionGate()
        env.activeGate.value = refreshGate
        let refreshTask = Task { await env.store.manualRefresh() }
        await refreshGate.waitUntilArrivals(atLeast: 1)

        let viewerDuring = HostedRefreshSnapshot.hostViewSize(
            DashboardViewerView(store: env.store, rendererRegistry: env.registry)
                .environment(\.horizontalSizeClass, .regular),
            frame: CGRect(x: 0, y: 0, width: 1_024, height: 768)
        )
        let glanceDuring = HostedRefreshSnapshot.hostViewSize(
            DashboardGlanceView(controller: glanceController, rendererRegistry: env.registry)
                .environment(\.horizontalSizeClass, .regular),
            frame: CGRect(x: 0, y: 0, width: 1_024, height: 768)
        )

        env.activeGate.value = nil
        refreshGate.releaseAll()
        await refreshTask.value
        glanceController.exit(reason: .userClose)

        #expect(viewerBefore == viewerDuring && viewerBefore.height > 0)
        #expect(glanceBefore == glanceDuring && glanceBefore.height > 0)
    }
}

@MainActor
private struct HostedRefreshEnvironment {
    let store: DashboardStore
    let document: DashboardDocument
    let widget: DashboardWidget
    let slot: DashboardResolvedWidgetSlot
    let registry: DashboardWidgetRendererRegistry
    let clock: DashboardTestClock
    let activeGate: LockedTestBox<FakeSuspensionGate?>
    let valueBox: LockedTestBox<Double>
    let nextError: LockedTestBox<ObserveError?>
    let observedContextRefreshing: LockedTestBox<[Bool]>

    static func make() async -> HostedRefreshEnvironment {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        let activeGate = LockedTestBox<FakeSuspensionGate?>(nil)
        let valueBox = LockedTestBox<Double>(42)
        let nextError = LockedTestBox<ObserveError?>(nil)
        services.metrics.setMetricQueryHandler { request in
            if let gate = activeGate.value {
                try await gate.wait()
            }
            if let error = nextError.value {
                throw error
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(
                name: request.name, value: valueBox.value, at: clock.now
            )
        }

        let widget = DashboardViewerTestSupport.statWidget(
            section: "overview", row: 0, index: 0, title: "Checkout p99 API latency", metric: "api.latency", span: 6
        )
        let document = DashboardDocument(
            dashboard: "hosted-refresh",
            title: "Hosted refresh",
            range: "1h",
            refresh: "15s",
            sections: [
                DashboardSection(
                    id: "overview", title: "Overview", rows: [DashboardRow(height: .compact, widgets: [widget])]
                )
            ]
        )
        let observedContextRefreshing = LockedTestBox<[Bool]>([])
        let registry = makeStatRegistry(observedContextRefreshing: observedContextRefreshing)
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        return HostedRefreshEnvironment(
            store: store,
            document: document,
            widget: widget,
            slot: DashboardResolvedWidgetSlot(widget: widget, columnStart: 0, columnSpan: 6),
            registry: registry,
            clock: clock,
            activeGate: activeGate,
            valueBox: valueBox,
            nextError: nextError,
            observedContextRefreshing: observedContextRefreshing
        )
    }

    private static func makeStatRegistry(
        observedContextRefreshing: LockedTestBox<[Bool]>
    ) -> DashboardWidgetRendererRegistry {
        var registry = DashboardWidgetRendererRegistry()
        registry.register(
            .stat,
            registration: DashboardWidgetRegistration(
                chrome: { context in
                    observedContextRefreshing.value.append(context.isRefreshing)
                    return DashboardWidgetCardChrome(
                        subtitle: "api.latency · p99",
                        severity: .healthy,
                        headerStatus: nil,
                        accessibilityValue: "42 ms"
                    )
                },
                makeBody: { _ in
                    Text("42 ms").font(ObserveTypography.metricHero)
                }
            )
        )
        return registry
    }
}

@MainActor
private struct HostedRefreshSnapshot {
    let regularSize: CGSize
    let compactSize: CGSize
    let glanceSize: CGSize
    let headerSize: CGSize
    let headerPresentation: DashboardHeaderPresentation
    let resolvedCardChrome: DashboardWidgetHostView.ResolvedCardChrome

    static func capture(env: HostedRefreshEnvironment) -> HostedRefreshSnapshot {
        let presentation = DashboardWidgetCardPresentation.make(
            widget: env.widget,
            runtimeState: env.store.widgetState(at: env.widget.position),
            hasConcreteRenderer: true
        )
        let headerPresentation = DashboardHeaderPresentation.make(
            store: env.store,
            document: env.document,
            widthMode: .regular,
            hasGlanceAction: true,
            referenceDate: env.clock.now
        )
        return HostedRefreshSnapshot(
            regularSize: measureCard(env: env, widthMode: .regular, presentationMode: .viewer, width: 300),
            compactSize: measureCard(env: env, widthMode: .compact, presentationMode: .viewer, width: 240),
            glanceSize: measureCard(env: env, widthMode: .regular, presentationMode: .glance, width: 340),
            headerSize: measureHeader(env: env),
            headerPresentation: headerPresentation,
            resolvedCardChrome: DashboardWidgetHostView.resolveCardChrome(
                presentation: presentation,
                customChrome: DashboardWidgetCardChrome(
                    subtitle: "api.latency · p99",
                    severity: .healthy,
                    headerStatus: nil,
                    accessibilityValue: "42 ms"
                )
            )
        )
    }

    static func hostViewSize<Content: View>(
        _ view: Content,
        frame: CGRect,
        unboundedHeight: Bool = false
    ) -> CGSize {
        let controller = UIHostingController(rootView: view)
        controller.view.frame = frame
        controller.view.layoutIfNeeded()
        let targetSize = CGSize(
            width: frame.width,
            height: unboundedHeight ? CGFloat.greatestFiniteMagnitude : frame.height
        )
        return controller.sizeThatFits(in: targetSize)
    }

    private static func measureCard(
        env: HostedRefreshEnvironment,
        widthMode: DashboardLayoutWidthMode,
        presentationMode: DashboardPresentationMode,
        width: CGFloat
    ) -> CGSize {
        let hostView = DashboardWidgetHostView(
            slot: env.slot,
            rowHeight: .compact,
            widthMode: widthMode,
            document: env.document,
            store: env.store,
            serverURL: URL(string: "https://observe.internal:8081"),
            rendererRegistry: env.registry,
            navigation: DashboardNavigationActions(),
            onReenroll: nil
        )
        .environment(\.dashboardPresentationMode, presentationMode)

        return hostViewSize(hostView, frame: CGRect(x: 0, y: 0, width: width, height: 220), unboundedHeight: true)
    }

    private static func measureHeader(env: HostedRefreshEnvironment) -> CGSize {
        let headerView = DashboardHeaderView(
            store: env.store,
            document: env.document,
            widthMode: .regular,
            serverURL: URL(string: "https://observe.internal:8081"),
            onEnterGlance: {},
            onEnterEdit: nil,
            onReenroll: nil
        )
        return hostViewSize(headerView, frame: CGRect(x: 0, y: 0, width: 900, height: 140))
    }
}
