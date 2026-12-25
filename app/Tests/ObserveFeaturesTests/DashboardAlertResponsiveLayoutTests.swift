// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import CoreText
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

@Suite("Dashboard Alert Widgets — Responsive Layout & Accessibility (#551)")
struct DashboardAlertResponsiveLayoutTests {
    private static let referenceNow = Date(timeIntervalSince1970: 1_765_324_800)

    @Test("alert_status layout resolver enforces exact macOS width thresholds")
    func alertStatusMacOSThresholds() {
        #expect(DashboardLayoutTokens.alertStatusCompactMinWidthMacOS == 168)
        #expect(DashboardLayoutTokens.alertStatusRegularMinWidthMacOS == 280)

        let cases: [(CGFloat, DashboardAlertStatusLayoutMode)] = [
            (0, .stacked), (167, .stacked), (168, .compact),
            (189, .compact), (279, .compact), (280, .regular), (640, .regular),
        ]
        for (width, expected) in cases {
            #expect(
                DashboardAlertWidgetLayout.statusMode(
                    contentWidth: width,
                    isAccessibilitySize: false,
                    platform: .macOS
                ) == expected
            )
        }
    }

    @Test("alert_status layout resolver enforces exact iOS and iPadOS width thresholds")
    func alertStatusIOSThresholds() {
        #expect(DashboardLayoutTokens.alertStatusCompactMinWidthIOS == 180)
        #expect(DashboardLayoutTokens.alertStatusRegularMinWidthIOS == 300)

        let cases: [(CGFloat, DashboardAlertStatusLayoutMode)] = [
            (0, .stacked), (179, .stacked), (180, .compact),
            (200, .compact), (299, .compact), (300, .regular), (640, .regular),
        ]
        for (width, expected) in cases {
            #expect(
                DashboardAlertWidgetLayout.statusMode(
                    contentWidth: width,
                    isAccessibilitySize: false,
                    platform: .iOS
                ) == expected
            )
        }
    }

    @Test("alert_status switches to stacked mode for any accessibility Dynamic Type size")
    func alertStatusAccessibilityDynamicTypeForcesStacked() {
        for platform in DashboardAlertLayoutPlatform.allCases {
            for width: CGFloat in [120, 168, 180, 280, 300, 640, 1_200] {
                #expect(
                    DashboardAlertWidgetLayout.statusMode(
                        contentWidth: width,
                        isAccessibilitySize: true,
                        platform: platform
                    ) == .stacked
                )
            }
        }
    }

    @Test("alert_list layout resolver enforces exact 340pt threshold on macOS and iOS")
    func alertListThresholds() {
        #expect(DashboardLayoutTokens.alertListRegularMinWidth == 340)

        for platform in DashboardAlertLayoutPlatform.allCases {
            #expect(DashboardAlertWidgetLayout.listMode(contentWidth: 0, platform: platform) == .compact)
            #expect(DashboardAlertWidgetLayout.listMode(contentWidth: 180, platform: platform) == .compact)
            #expect(DashboardAlertWidgetLayout.listMode(contentWidth: 339, platform: platform) == .compact)
            #expect(DashboardAlertWidgetLayout.listMode(contentWidth: 340, platform: platform) == .regular)
            #expect(DashboardAlertWidgetLayout.listMode(contentWidth: 640, platform: platform) == .regular)
        }
    }

    @Test("alert_status spoken labels and tooltips stay identical across regular, compact, and stacked modes")
    func alertStatusAccessibilitySnapshot() {
        let buckets = Self.makeStatusPresentation().statusBuckets
        #expect(buckets.map(\.spokenLabel) == ["Firing: 4", "Pending: 0", "Healthy: 2"])
        #expect(buckets.map(\.tooltipLabel) == ["Firing: 4 rules", "Pending: 0 rules", "Healthy: 2 rules"])
        #expect(buckets.map(\.titleCaseLabel) == ["Firing", "Pending", "Healthy"])
        #expect(buckets.map(\.uppercaseLabel) == ["FIRING", "PENDING", "HEALTHY"])

        let singular = DashboardAlertStatusBucket(
            id: "firing",
            uppercaseLabel: "FIRING",
            titleCaseLabel: "Firing",
            systemImage: "exclamationmark.triangle.fill",
            count: 1,
            accentSeverity: .critical
        )
        #expect(singular.spokenLabel == "Firing: 1")
        #expect(singular.tooltipLabel == "Firing: 1 rule")

        for bucket in buckets {
            #expect(!bucket.spokenLabel.contains("…"))
            #expect(!bucket.tooltipLabel.contains("…"))
            #expect(!bucket.titleCaseLabel.contains("…"))
            #expect(!bucket.uppercaseLabel.contains("…"))
        }
    }

    @Test("alert_list accessibility labels, tooltips, and metadata candidates preserve full severity words")
    func alertListAccessibilityAndMetadataCandidatesSnapshot() {
        let rows = Self.makeAlertListPresentation().rows
        #expect(rows.count == 3)

        let firingRow = rows[0]
        #expect(firingRow.statusTooltipLabel == "Firing")
        #expect(firingRow.severityLabel == "CRITICAL")
        #expect(
            firingRow.accessibilityLabel
                == "gameserver-tick-overrun-p99, server_id=node-1, critical severity, firing for 3m 31s, "
                + "last value 62.2, Metric game.tick.duration_ms (p99) breached threshold (> 40)"
        )
        #expect(
            DashboardAlertListMetadataCandidate.candidates(for: firingRow).map(\.displayText) == [
                "CRITICAL · 3m 31s · 62.2",
                "CRITICAL · 3m 31s",
                "CRITICAL",
            ]
        )

        let pendingRow = rows[1]
        #expect(pendingRow.statusTooltipLabel == "Pending")
        #expect(pendingRow.severityLabel == "WARNING")
        #expect(
            pendingRow.accessibilityLabel
                == "checkout-queue-lag-spike, worker=eu-west-2, warning severity, pending for 2m 15s"
        )
        #expect(
            DashboardAlertListMetadataCandidate.candidates(for: pendingRow).map(\.displayText) == [
                "WARNING · 2m 15s",
                "WARNING",
            ]
        )

        let healthyRow = rows[2]
        #expect(healthyRow.statusTooltipLabel == "OK")
        #expect(healthyRow.severityLabel == "INFO")
        #expect(healthyRow.accessibilityLabel == "edge-healthcheck, info severity, ok for 1h")
    }

    @Test("Hosted alert_status adapts across 150pt stacked, 180pt compact, 640pt regular, and accessibility sizes")
    @MainActor
    func hostedAlertStatusAdaptsToWidthAndDynamicType() throws {
        let presentation = Self.makeStatusPresentation()
        let stackedHeight = try Self.measureHostedHeight(
            DashboardAlertStatusWidgetView(presentation: presentation),
            width: 150,
            dynamicTypeSize: .medium
        )
        let compactHeight = try Self.measureHostedHeight(
            DashboardAlertStatusWidgetView(presentation: presentation),
            width: 180,
            dynamicTypeSize: .medium
        )
        let regularHeight = try Self.measureHostedHeight(
            DashboardAlertStatusWidgetView(presentation: presentation),
            width: 640,
            dynamicTypeSize: .medium
        )
        let accessibilityHeight = try Self.measureHostedHeight(
            DashboardAlertStatusWidgetView(presentation: presentation),
            width: 640,
            dynamicTypeSize: .accessibility3
        )

        #expect(stackedHeight > compactHeight)
        #expect(accessibilityHeight > regularHeight)

        let tilePadding = (ObserveSpacing.sm + ObserveSpacing.xxs) * 2
        let regularTileInnerWidth = (640 - (ObserveSpacing.sm * 2)) / 3 - tilePadding
        let stackedRowInnerWidth = 150 - tilePadding - 14 - ObserveSpacing.sm
        for bucket in presentation.statusBuckets {
            #expect(Self.measureMetadataWidth(bucket.uppercaseLabel) <= regularTileInnerWidth)
            #expect(Self.measureMetadataWidth(bucket.titleCaseLabel) <= stackedRowInnerWidth)
        }
    }

    @Test("Hosted alert_list renders without status or severity ellipses at 180pt and 640pt")
    @MainActor
    func hostedAlertListAvoidsStatusAndSeverityEllipsis() throws {
        let presentation = Self.makeAlertListPresentation()
        let compactHeight = try Self.measureHostedHeight(
            DashboardAlertListWidgetView(
                presentation: presentation,
                effectiveTimeRange: .last1Hour,
                onSelectRule: { _ in }
            ),
            width: 180,
            dynamicTypeSize: .medium
        )
        let regularHeight = try Self.measureHostedHeight(
            DashboardAlertListWidgetView(
                presentation: presentation,
                effectiveTimeRange: .last1Hour,
                onSelectRule: { _ in }
            ),
            width: 640,
            dynamicTypeSize: .medium
        )
        #expect(compactHeight > regularHeight)

        let compactRowInnerWidth: CGFloat = 180 - (ObserveSpacing.sm * 2) - 3 - ObserveSpacing.sm
        let regularRowInnerWidth: CGFloat = 640 - (ObserveSpacing.sm * 2) - 3 - ObserveSpacing.sm - 16
        for row in presentation.rows {
            #expect(!row.severityLabel.contains("…"))
            #expect(!row.statusBadgeLabel.contains("…"))
            #expect(!row.statusTooltipLabel.contains("…"))

            let candidates = DashboardAlertListMetadataCandidate.candidates(for: row)
            let chosenAt180 = try #require(
                candidates.first { Self.measureMetadataWidth($0.displayText) <= compactRowInnerWidth }
            )
            let chosenAt640 = try #require(
                candidates.first { Self.measureMetadataWidth($0.displayText) <= regularRowInnerWidth }
            )
            #expect(!chosenAt180.displayText.contains("…"))
            #expect(!chosenAt640.displayText.contains("…"))
            #expect(chosenAt180.displayText.hasPrefix(row.severityLabel))
            #expect(chosenAt640.displayText == candidates[0].displayText)
        }
    }
}

extension DashboardAlertResponsiveLayoutTests {
    fileprivate static func makeStatusPresentation() -> DashboardAlertStatusPresentation {
        let states: [AlertState] = [
            makeAlert(ruleID: "gameserver-tick-overrun-p99", status: .firing, severity: .critical, sinceOffset: -211),
            makeAlert(ruleID: "gameserver-new-issue", status: .firing, severity: .warning, sinceOffset: -2_300),
            makeAlert(ruleID: "gameserver-warn-log-rate", status: .firing, severity: .warning, sinceOffset: -238),
            makeAlert(ruleID: "gameserver-mem-drift", status: .firing, severity: .warning, sinceOffset: -420),
            makeAlert(ruleID: "gameserver-health-a", status: .ok, severity: .info, sinceOffset: -3_600),
            makeAlert(ruleID: "gameserver-health-b", status: .ok, severity: .info, sinceOffset: -3_600),
        ]
        return DashboardAlertStatusPresentation.build(
            snapshot: AlertsSnapshot(states: states, history: []),
            filter: DashboardAlertFilter()
        )
    }

    fileprivate static func makeAlertListPresentation() -> DashboardAlertListPresentation {
        let states: [AlertState] = [
            AlertState(
                ruleID: "gameserver-tick-overrun-p99",
                groupKey: "server_id=node-1",
                status: .firing,
                severity: .critical,
                since: referenceNow.addingTimeInterval(-211),
                lastEvaluatedAt: referenceNow,
                lastValue: 62.2,
                lastMessage: "Metric game.tick.duration_ms (p99) breached threshold (> 40)"
            ),
            AlertState(
                ruleID: "checkout-queue-lag-spike",
                groupKey: "worker=eu-west-2",
                status: .pending,
                severity: .warning,
                since: referenceNow.addingTimeInterval(-135),
                lastEvaluatedAt: referenceNow,
                lastValue: nil,
                lastMessage: nil
            ),
            AlertState(
                ruleID: "edge-healthcheck",
                groupKey: nil,
                status: .ok,
                severity: .info,
                since: referenceNow.addingTimeInterval(-3_600),
                lastEvaluatedAt: referenceNow,
                lastValue: nil,
                lastMessage: nil
            ),
        ]
        return DashboardAlertListPresentation.build(
            snapshot: AlertsSnapshot(states: states, history: []),
            filter: DashboardAlertFilter(),
            now: referenceNow
        )
    }

    fileprivate static func makeAlert(
        ruleID: String,
        status: AlertStatus,
        severity: AlertSeverity,
        sinceOffset: TimeInterval
    ) -> AlertState {
        AlertState(
            ruleID: ruleID,
            status: status,
            severity: severity,
            since: referenceNow.addingTimeInterval(sinceOffset),
            lastEvaluatedAt: referenceNow
        )
    }

    fileprivate static func measureMetadataWidth(_ text: String) -> CGFloat {
        #if os(macOS)
            let font =
                CTFontCreateUIFontForLanguage(.smallSystem, 11, nil)
                ?? CTFontCreateWithName("HelveticaNeue-Medium" as CFString, 11, nil)
        #else
            let font = CTFontCreateWithName("SFUI-Semibold" as CFString, 11, nil)
        #endif
        let attributes: [NSAttributedString.Key: Any] = [
            NSAttributedString.Key(kCTFontAttributeName as String): font
        ]
        let line = CTLineCreateWithAttributedString(NSAttributedString(string: text, attributes: attributes))
        return CGFloat(CTLineGetTypographicBounds(line, nil, nil, nil))
    }

    @MainActor
    fileprivate static func measureHostedHeight<Content: View>(
        _ content: Content,
        width: CGFloat,
        dynamicTypeSize: DynamicTypeSize
    ) throws -> CGFloat {
        let wrapped =
            content
            .fixedSize(horizontal: false, vertical: true)
            .frame(width: width, alignment: .topLeading)
            .environment(\.dynamicTypeSize, dynamicTypeSize)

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
