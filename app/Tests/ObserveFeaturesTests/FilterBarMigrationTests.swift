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

@Suite("Logs & Issues Filter Bar Migration Regression")
@MainActor
struct FilterBarMigrationTests {
    @Test("LogFilterBarView hosts cleanly with active filters across dark/light and accessibility Dynamic Type")
    func logFilterBarHostsCleanlyAcrossConfigurations() {
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false))
        )
        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(
                timeRange: .last15Minutes,
                project: "payments",
                queryText: "timeout",
                selectedLevels: [.error, .warn, .info],
                service: "checkout-api",
                environment: "production",
                attributes: ["region": "eu-west-1", "db.pool": "exhausted"],
                traceID: "4b249cf4dce705a954ec4af56d2cf106",
                issueGroupID: "grp_timeout_1"
            )
        )
        defer { store.stop() }

        let configs: [(ColorScheme, DynamicTypeSize)] = [
            (.dark, .large),
            (.light, .large),
            (.dark, .accessibility5),
        ]

        for (scheme, dynamicTypeSize) in configs {
            let bar = LogFilterBarView(store: store, system: FakeSystemService())
                .padding(.horizontal, ObserveSpacing.xl)
                .preferredColorScheme(scheme)
                .environment(\.dynamicTypeSize, dynamicTypeSize)

            let controller = UIHostingController(rootView: bar)
            controller.overrideUserInterfaceStyle = scheme == .dark ? .dark : .light
            controller.view.frame = CGRect(x: 0, y: 0, width: 390, height: 400)
            controller.view.layoutIfNeeded()

            let fitted = controller.sizeThatFits(in: CGSize(width: 390, height: CGFloat.greatestFiniteMagnitude))
            #expect(fitted.width > 0)
            #expect(fitted.height >= ObserveFilterMetrics.minimumTouchTarget * 2)
        }

        // Rendering the filter bar must never trigger store network fetches on its own.
        #expect(fakeLogs.fetchLogsCallCount == 0)
        #expect(fakeLogs.tailLogsCallCount == 0)
    }

    private struct IssueBarTestCase {
        let level: EventLevel?
        let service: String?
        let hasActiveFilters: Bool
        let scheme: ColorScheme
        let dynamicTypeSize: DynamicTypeSize
    }

    @Test("IssueFilterChipsBar hosts cleanly in active and inactive states without triggering callbacks on render")
    func issueFilterChipsBarHostsCleanlyWithoutSideEffects() {
        var callbackCount = 0

        let states = [
            IssueBarTestCase(
                level: nil,
                service: nil,
                hasActiveFilters: false,
                scheme: .dark,
                dynamicTypeSize: .large
            ),
            IssueBarTestCase(
                level: .error,
                service: "checkout-api",
                hasActiveFilters: true,
                scheme: .dark,
                dynamicTypeSize: .large
            ),
            IssueBarTestCase(
                level: .warning,
                service: "payments-api",
                hasActiveFilters: true,
                scheme: .light,
                dynamicTypeSize: .accessibility5
            ),
        ]

        for state in states {
            let bar = IssueFilterChipsBar(
                selectedLevel: state.level,
                selectedService: state.service,
                availableServices: ["checkout-api", "payments-api", "auth-service"],
                selectedTimeRange: .last1Hour,
                hasActiveFilters: state.hasActiveFilters,
                onSelectLevel: { _ in callbackCount += 1 },
                onSelectService: { _ in callbackCount += 1 },
                onSelectTimeRange: { _ in callbackCount += 1 },
                onClearFilters: { callbackCount += 1 }
            )
            .preferredColorScheme(state.scheme)
            .environment(\.dynamicTypeSize, state.dynamicTypeSize)

            let controller = UIHostingController(rootView: bar)
            controller.overrideUserInterfaceStyle = state.scheme == .dark ? .dark : .light
            controller.view.frame = CGRect(x: 0, y: 0, width: 390, height: 200)
            controller.view.layoutIfNeeded()

            let fitted = controller.sizeThatFits(in: CGSize(width: 390, height: CGFloat.greatestFiniteMagnitude))
            #expect(fitted.width > 0)
            #expect(fitted.height >= ObserveFilterMetrics.minimumTouchTarget)
        }

        #expect(callbackCount == 0)
    }
}
