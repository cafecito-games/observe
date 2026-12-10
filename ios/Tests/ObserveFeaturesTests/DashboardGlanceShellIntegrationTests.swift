// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("DashboardGlance — Stage 3 Widget Registry, Scale Tokens, Drift, and Views")
@MainActor
struct DashboardGlanceShellIntegrationTests {
    @Test("Default Stage 3 renderer registry registers every recognized widget type")
    func stage3CombinedRegistryRegistersEveryWidgetType() {
        let defaultRegistry = DashboardWidgetRendererRegistry.default
        let shellRegistry = ObserveShellScreenRegistry.default

        for widgetType in DashboardWidgetType.allCases {
            #expect(
                defaultRegistry.hasRenderer(for: widgetType),
                "Missing default renderer for widget type '\(widgetType.rawValue)'"
            )
            #expect(
                shellRegistry.dashboardRendererRegistry.hasRenderer(for: widgetType),
                "Missing shell registry renderer for widget type '\(widgetType.rawValue)'"
            )
        }
        #expect(defaultRegistry.registeredTypes == Set(DashboardWidgetType.allCases))
    }

    @Test("Compact width exposes no Glance header action and refuses compact entry")
    func compactWidthExposesNoGlanceAction() async {
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(DashboardGlanceTestFixtures.makeUTCDate(hour: 12, minute: 0))
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard()
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)

        let compactHeader = DashboardHeaderPresentation.make(
            store: store,
            document: board,
            widthMode: .compact,
            hasGlanceAction: true,
            referenceDate: clock.now()
        )
        #expect(!compactHeader.showsGlanceAction)

        let regularHeader = DashboardHeaderPresentation.make(
            store: store,
            document: board,
            widthMode: .regular,
            hasGlanceAction: true,
            referenceDate: clock.now()
        )
        #expect(regularHeader.showsGlanceAction)

        let brightness = FakeDashboardBrightnessController(initialBrightness: 0.8)
        let controller = DashboardGlanceController(brightnessController: brightness)
        #expect(!controller.enter(store: store, widthMode: .compact))
        #expect(controller.entryRefusalError == .compactWidthUnsupported)
        #expect(brightness.readCount == 0)
    }

    @Test("Glance typography/spacing tokens scale 1.75–2x and pixel drift honors Reduce Motion")
    func glanceScaleTokensAndReduceMotionDrift() {
        let titleRatio =
            DashboardGlanceTokens.glanceCardTitleBasePoints / DashboardGlanceTokens.viewerCardTitleBasePoints
        let heroRatio =
            DashboardGlanceTokens.glanceMetricHeroBasePoints / DashboardGlanceTokens.viewerMetricHeroBasePoints
        let sectionRatio =
            DashboardGlanceTokens.glanceSectionHeaderBasePoints / DashboardGlanceTokens.viewerSectionHeaderBasePoints
        #expect(titleRatio >= 1.75 && titleRatio <= 2.0)
        #expect(heroRatio >= 1.75 && heroRatio <= 2.0)
        #expect(sectionRatio >= 1.75 && sectionRatio <= 2.0)
        #expect(DashboardLayoutTokens.columnSpacing(for: .glance) > DashboardLayoutTokens.columnSpacing(for: .viewer))
        #expect(DashboardLayoutTokens.rowSpacing(for: .glance) > DashboardLayoutTokens.rowSpacing(for: .viewer))
        #expect(DashboardLayoutTokens.sectionSpacing(for: .glance) > DashboardLayoutTokens.sectionSpacing(for: .viewer))

        let origin = DashboardGlanceTestFixtures.makeUTCDate(hour: 10, minute: 0)
        var nonZeroOffsets: Set<String> = []
        for step in 0..<DashboardGlancePixelDrift.pattern.count {
            #expect(DashboardGlancePixelDrift.offset(forStep: step, reduceMotion: true) == .zero)

            let allowed = DashboardGlancePixelDrift.offset(forStep: step, reduceMotion: false)
            #expect(abs(allowed.width) <= DashboardGlancePixelDrift.maxOffsetPoints)
            #expect(abs(allowed.height) <= DashboardGlancePixelDrift.maxOffsetPoints)
            if allowed != .zero {
                nonZeroOffsets.insert("\(allowed.width),\(allowed.height)")
            }
        }
        #expect(nonZeroOffsets.count >= 4)
        #expect(
            DashboardGlancePixelDrift.offset(
                at: origin.addingTimeInterval(120),
                relativeTo: origin,
                reduceMotion: true
            ) == .zero
        )
    }

    @Test("DashboardGlanceView and DashboardGlanceAlertTakeoverView construct cleanly")
    func glanceViewsConstructCleanly() async {
        let origin = DashboardGlanceTestFixtures.makeUTCDate(hour: 10, minute: 0)
        let services = FakeObserveServices()
        let clock = MutableGlanceClock(origin)
        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview"], alertTakeover: .critical)
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        let controller = DashboardGlanceController(
            brightnessController: FakeDashboardBrightnessController(),
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )
        #expect(controller.enter(store: store, widthMode: .regular))

        let glanceView = DashboardGlanceView(controller: controller)
        _ = glanceView.body

        let alert = DashboardGlanceTestFixtures.makeAlert(
            ruleID: "api/errors",
            severity: .critical,
            since: origin.addingTimeInterval(-90),
            lastEvaluatedAt: origin,
            lastValue: 42,
            lastMessage: "Error rate high"
        )
        let takeoverView = DashboardGlanceAlertTakeoverView(
            snapshot: DashboardGlanceTakeoverSnapshot(
                primaryAlert: alert,
                matchingAlerts: [alert],
                thresholdLevel: .critical
            ),
            effectiveTimeRange: .last1Hour,
            clock: { clock.now() },
            onOpenAlertDetail: { _, _ in },
            onExitGlance: { _ in }
        )
        _ = takeoverView.body
        controller.exit(reason: .userClose)
    }

    @Test("Open Alert Detail from takeover exits Glance and restores brightness before routing")
    func openAlertDetailExitsAndRestoresBeforeRouting() async {
        let services = FakeObserveServices()
        let now = DashboardGlanceTestFixtures.makeUTCDate(hour: 23, minute: 0)
        let clock = MutableGlanceClock(now)
        let brightness = FakeDashboardBrightnessController(initialBrightness: 0.85)
        let firing = DashboardGlanceTestFixtures.makeAlert(
            ruleID: "checkout/latency-p99",
            groupKey: "service=api",
            severity: .critical,
            since: now.addingTimeInterval(-240),
            lastEvaluatedAt: now
        )
        services.alerts.setResponse(.success(AlertsSnapshot(states: [firing], history: [])))

        let board = DashboardGlanceTestFixtures.makeThreeSectionBoard(
            glance: DashboardGlanceConfig(sections: ["overview"], dimAfter: "22:00", alertTakeover: .critical)
        )
        let store = await DashboardGlanceTestFixtures.makeStore(document: board, services: services, clock: clock)
        let controller = DashboardGlanceController(
            brightnessController: brightness,
            clock: { clock.now() },
            timeZoneProvider: { DashboardGlanceTestFixtures.utcTimeZone }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        await store.waitForActiveRefresh()
        controller.syncWithStoreState()
        #expect(brightness.brightness < 0.85)

        var routedRuleID: String?
        var routedRange: TimeRange?
        var brightnessAtRoute: Double?
        var presentedAtRoute: Bool?

        controller.openAlertDetail(ruleID: firing.id, timeRange: .last24Hours) { ruleID, range in
            routedRuleID = ruleID
            routedRange = range
            brightnessAtRoute = brightness.brightness
            presentedAtRoute = controller.isPresented
        }

        #expect(routedRuleID == "checkout/latency-p99:service=api")
        #expect(routedRange == .last24Hours)
        #expect(brightnessAtRoute == 0.85)
        #expect(presentedAtRoute == false)
        #expect(controller.lastExitReason == .openAlertDetail)
        #expect(brightness.restoreWriteCount(matching: 0.85) == 1)
    }
}
