// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

#if canImport(AppKit) && !canImport(UIKit)
    import AppKit
#elseif canImport(UIKit)
    import UIKit
#endif

@Suite("Dashboard Alert Status — Stacked Row Narrow Width Fallback (#511/#551)")
struct DashboardAlertStackedRowTests {
    @Test("stacked alert_status rows keep single-line labels at >= 96pt and drop labels below 96pt")
    @MainActor
    func stackedAlertStatusRowLabelThresholdAndSingleLineHeight() throws {
        #expect(DashboardLayoutTokens.alertStatusStackedLabelMinWidth == 96)
        #expect(!DashboardAlertWidgetLayout.showsStackedRowLabel(contentWidth: 0))
        #expect(!DashboardAlertWidgetLayout.showsStackedRowLabel(contentWidth: 95))
        #expect(DashboardAlertWidgetLayout.showsStackedRowLabel(contentWidth: 96))
        #expect(DashboardAlertWidgetLayout.showsStackedRowLabel(contentWidth: 134))

        let presentation = AlertWidgetsVisualFixtures.makeStandardStatusPresentation()
        let heightAt150 = try Self.measureHeight(
            DashboardAlertStatusWidgetView(presentation: presentation),
            width: 150
        )
        let heightAt134 = try Self.measureHeight(
            DashboardAlertStatusWidgetView(presentation: presentation),
            width: 134
        )
        let heightAt84 = try Self.measureHeight(
            DashboardAlertStatusWidgetView(presentation: presentation),
            width: 84
        )

        // Single-line non-wrapping labels keep row height consistent across 150pt and 134pt, and
        // ultra-narrow (<96pt) icon+count rows remain compact without wrapping.
        #expect(abs(heightAt134 - heightAt150) < 20)
        #expect(heightAt84 > 0 && heightAt84 <= heightAt134 + 24)
    }

    @MainActor
    private static func measureHeight<Content: View>(
        _ content: Content,
        width: CGFloat
    ) throws -> CGFloat {
        let wrapped =
            content
            .fixedSize(horizontal: false, vertical: true)
            .frame(width: width, alignment: .topLeading)
            .environment(\.dynamicTypeSize, .medium)

        #if os(macOS)
            _ = NSApplication.shared
            let hostingView = NSHostingView(rootView: wrapped)
            hostingView.frame = CGRect(x: 0, y: 0, width: width, height: 800)
            let window = NSWindow(
                contentRect: CGRect(x: 0, y: 0, width: width, height: 800),
                styleMask: [.borderless],
                backing: .buffered,
                defer: false
            )
            window.contentView = hostingView
            window.layoutIfNeeded()
            hostingView.layoutSubtreeIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(0.12))
            hostingView.layoutSubtreeIfNeeded()
            let measuredHeight = hostingView.fittingSize.height
            window.orderOut(nil)
            window.contentView = nil
            #expect(measuredHeight > 0)
            return measuredHeight
        #elseif os(iOS)
            let controller = UIHostingController(rootView: wrapped)
            let window = UIWindow(frame: CGRect(x: 0, y: 0, width: width, height: 800))
            window.rootViewController = controller
            window.isHidden = false
            controller.view.frame = CGRect(x: 0, y: 0, width: width, height: 800)
            window.layoutIfNeeded()
            controller.view.layoutIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(0.12))
            controller.view.layoutIfNeeded()
            let measuredHeight = controller.sizeThatFits(in: CGSize(width: width, height: 800)).height
            window.isHidden = true
            window.rootViewController = nil
            #expect(measuredHeight > 0)
            return measuredHeight
        #endif
    }
}
