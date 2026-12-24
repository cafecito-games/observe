// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI
import Testing

@testable import ObserveUI

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

@Suite("Observe Chart Event Annotations, Clustering & Accessibility")
struct ObserveChartAnnotationsTests {
    private static let baseDate = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Clusters two simultaneous events (same and mixed kinds) cleanly without losing either")
    func clustersSimultaneousEventsCleanly() {
        let domain = Self.baseDate...Self.baseDate.addingTimeInterval(3_600)
        let eventTime = Self.baseDate.addingTimeInterval(1_200)

        let sameKind = [
            ObserveChartAnnotationEvent(id: "d2", timestamp: eventTime, kind: .deployment, label: "v2.1.1"),
            ObserveChartAnnotationEvent(id: "d1", timestamp: eventTime, kind: .deployment, label: "v2.1.0"),
        ]
        let sameClusters = ObserveChartAnnotationClusterer.cluster(events: sameKind, in: domain)
        #expect(sameClusters.count == 1)
        #expect(sameClusters[0].count == 2)
        #expect(sameClusters[0].dominantKind == .deployment)
        #expect(!sameClusters[0].isMixed)
        #expect(sameClusters[0].events.map(\.id) == ["d1", "d2"])

        let mixed = [
            ObserveChartAnnotationEvent(id: "dep-1", timestamp: eventTime, kind: .deployment, label: "v2.2.0"),
            ObserveChartAnnotationEvent(id: "inc-1", timestamp: eventTime, kind: .incident, label: "DB timeout"),
        ]
        let mixedClusters = ObserveChartAnnotationClusterer.cluster(events: mixed, in: domain)
        #expect(mixedClusters.count == 1)
        #expect(mixedClusters[0].count == 2)
        #expect(mixedClusters[0].dominantKind == .incident)
        #expect(mixedClusters[0].isMixed)
        #expect(mixedClusters[0].incidentCount == 1)
        #expect(mixedClusters[0].deploymentCount == 1)
        #expect(mixedClusters[0].events.first?.id == "inc-1")
    }

    @Test("Dense events cluster more aggressively in compact (0.08) than regular (0.04) layout")
    func denseEventsClusterDifferentlyInCompactVsRegular() {
        let domain = Self.baseDate...Self.baseDate.addingTimeInterval(1_000)
        let events = [
            ObserveChartAnnotationEvent(
                id: "e1",
                timestamp: Self.baseDate.addingTimeInterval(100),
                kind: .deployment,
                label: "v1"
            ),
            ObserveChartAnnotationEvent(
                id: "e2",
                timestamp: Self.baseDate.addingTimeInterval(160),
                kind: .deployment,
                label: "v2"
            ),
        ]

        let regularClusters = ObserveChartAnnotationClusterer.cluster(
            events: events,
            in: domain,
            minimumSeparationRatio: ObserveChartAnnotationClusterer.regularSeparationRatio
        )
        let compactClusters = ObserveChartAnnotationClusterer.cluster(
            events: events,
            in: domain,
            minimumSeparationRatio: ObserveChartAnnotationClusterer.compactSeparationRatio
        )
        #expect(regularClusters.count == 2)
        #expect(compactClusters.count == 1)
        #expect(compactClusters[0].count == 2)
    }

    @Test("Exact from/to window boundaries are included with edge alignment and out-of-window events excluded")
    func boundaryInclusionEdgeAlignmentAndOutOfWindowExclusion() {
        let from = Self.baseDate
        let to = Self.baseDate.addingTimeInterval(1_000)
        let domain = from...to

        let events = [
            ObserveChartAnnotationEvent(
                id: "before", timestamp: from.addingTimeInterval(-1), kind: .deployment, label: "old"),
            ObserveChartAnnotationEvent(id: "at-from", timestamp: from, kind: .deployment, label: "start"),
            ObserveChartAnnotationEvent(
                id: "middle", timestamp: from.addingTimeInterval(500), kind: .incident, label: "mid"),
            ObserveChartAnnotationEvent(id: "at-to", timestamp: to, kind: .deployment, label: "end"),
            ObserveChartAnnotationEvent(
                id: "after", timestamp: to.addingTimeInterval(1), kind: .incident, label: "future"),
        ]

        let clusters = ObserveChartAnnotationClusterer.cluster(events: events, in: domain)
        #expect(clusters.count == 3)
        #expect(clusters.map(\.primaryLabel) == ["start", "mid", "end"])
        #expect(ObserveSegmentedTimeSeriesChart.markerAlignment(for: clusters[0], in: domain) == .leading)
        #expect(ObserveSegmentedTimeSeriesChart.markerAlignment(for: clusters[1], in: domain) == .center)
        #expect(ObserveSegmentedTimeSeriesChart.markerAlignment(for: clusters[2], in: domain) == .trailing)
    }

    @Test("Deployment and incident kinds have distinct icons, dash patterns, and unavailable badge formatting")
    func distinctKindStylesAndUnavailableBadgeText() {
        #expect(ObserveChartAnnotationKind.deployment.systemImage == "arrow.up.circle.fill")
        #expect(ObserveChartAnnotationKind.incident.systemImage == "exclamationmark.triangle.fill")
        #expect(ObserveChartAnnotationKind.deployment.systemImage != ObserveChartAnnotationKind.incident.systemImage)
        #expect(
            ObserveChartAnnotationKind.deployment.ruleStrokeStyle.dash
                != ObserveChartAnnotationKind.incident.ruleStrokeStyle.dash
        )
        #expect(
            ObserveChartAnnotationKind.deployment.ruleStrokeStyle.lineWidth
                != ObserveChartAnnotationKind.incident.ruleStrokeStyle.lineWidth
        )

        #expect(
            ObserveSegmentedTimeSeriesChart.unavailableBadgeText(for: ["Incidents"], compact: false)
                == "Incidents unavailable"
        )
        #expect(
            ObserveSegmentedTimeSeriesChart.unavailableBadgeText(for: ["Incidents"], compact: true) == "Incidents N/A"
        )
        #expect(
            ObserveSegmentedTimeSeriesChart.unavailableBadgeText(for: ["Deployments", "Incidents"], compact: false)
                == "Annotations unavailable"
        )
    }

    @Test("VoiceOver summary and AXChartDescriptor are byte-for-byte unchanged when empty and enriched when populated")
    func voiceOverSummaryAndDescriptorParity() {
        let domain = Self.baseDate...Self.baseDate.addingTimeInterval(600)
        let series = Self.makeLatencySeries(endOffset: 300)
        let utc = TimeZone(secondsFromGMT: 0) ?? .current

        let baselineModel = ObserveSegmentedChartAXModel(
            title: "Latency",
            series: series,
            unit: .milliseconds,
            xDomain: domain,
            yDomain: 0...100,
            timeZone: utc
        )
        let baselineSummary = baselineModel.makeSummary()
        #expect(!baselineSummary.contains("Annotations"))
        #expect(baselineModel.makeChartDescriptor().series.count == 1)

        let clusters = ObserveChartAnnotationClusterer.cluster(
            events: [
                ObserveChartAnnotationEvent(
                    id: "d1", timestamp: Self.baseDate.addingTimeInterval(120), kind: .deployment, label: "v2.4.0"),
                ObserveChartAnnotationEvent(
                    id: "i1", timestamp: Self.baseDate.addingTimeInterval(420), kind: .incident, label: "Cache outage"),
            ],
            in: domain
        )

        let annotatedModel = ObserveSegmentedChartAXModel(
            title: "Latency",
            series: series,
            unit: .milliseconds,
            xDomain: domain,
            yDomain: 0...100,
            annotations: clusters,
            unavailableAnnotationLabels: ["Rollbacks"],
            timeZone: utc
        )
        let annotatedSummary = annotatedModel.makeSummary()
        let annotatedDescriptor = annotatedModel.makeChartDescriptor()
        #expect(annotatedSummary.hasPrefix(baselineSummary))
        #expect(annotatedSummary.contains("1 deployment"))
        #expect(annotatedSummary.contains("1 incident"))
        #expect(annotatedSummary.contains("Rollbacks unavailable"))
        #expect(annotatedDescriptor.series.count == 2)
        #expect(annotatedDescriptor.series.last?.name == "Annotations")
    }

    @MainActor
    @Test("Segmented time series chart hosts cleanly in compact, regular, and Glance layouts")
    func hostsChartInCompactRegularAndGlanceModes() {
        let domain = Self.baseDate...Self.baseDate.addingTimeInterval(600)
        let series = Self.makeLatencySeries(endOffset: 600)
        let clusters = ObserveChartAnnotationClusterer.cluster(
            events: [
                ObserveChartAnnotationEvent(
                    id: "d1", timestamp: Self.baseDate.addingTimeInterval(200), kind: .deployment, label: "v3.0.0")
            ],
            in: domain
        )

        for (compact, interactive) in [(false, true), (true, true), (false, false)] {
            let selectHandler: (@MainActor (ObserveChartAnnotationCluster) -> Void)?
            if interactive {
                selectHandler = { _ in }
            } else {
                selectHandler = nil
            }
            let view = ObserveSegmentedTimeSeriesChart(
                series: series,
                unit: .milliseconds,
                timeRange: domain,
                annotations: clusters,
                unavailableAnnotationLabels: ["Incidents"],
                isAnnotationTruncated: true,
                isCompactLayout: compact,
                onSelectAnnotationCluster: selectHandler,
                accessibilityTitle: "API Latency",
                height: compact ? 96 : 160
            )
            let fitted = ObserveUITestHost.sizeThatFits(
                view,
                in: CGSize(width: compact ? 220 : 480, height: 400),
                layoutSize: CGSize(width: compact ? 220 : 480, height: 260)
            )
            #expect(fitted.height > 0)
        }
    }

    @MainActor
    @Test("Unavailable and truncation notices stay rendered outside horizontal chip scroll view with dense clusters")
    func statusNoticesRemainOutsideChipScrollViewWithDenseClusters() {
        let domain = Self.baseDate...Self.baseDate.addingTimeInterval(3_600)
        let series = Self.makeLatencySeries(endOffset: 3_600)
        let denseClusters = Self.makeDenseClusters(count: 14, in: domain)
        let width: CGFloat = 240

        let chipsOnlyChart = ObserveSegmentedTimeSeriesChart(
            series: series,
            unit: .milliseconds,
            timeRange: domain,
            annotations: denseClusters,
            unavailableAnnotationLabels: [],
            isAnnotationTruncated: false,
            isCompactLayout: false,
            accessibilityTitle: "API Latency"
        )
        #expect(!chipsOnlyChart.hasAnnotationStatusBadges)

        let withNoticesChart = ObserveSegmentedTimeSeriesChart(
            series: series,
            unit: .milliseconds,
            timeRange: domain,
            annotations: denseClusters,
            unavailableAnnotationLabels: ["Incidents"],
            isAnnotationTruncated: true,
            isCompactLayout: false,
            accessibilityTitle: "API Latency"
        )
        #expect(withNoticesChart.hasAnnotationStatusBadges)

        let chipsOnlyLayout = Self.hostFooter(chipsOnlyChart.annotationFooterView(xDomain: domain), width: width)
        let withNoticesLayout = Self.hostFooter(withNoticesChart.annotationFooterView(xDomain: domain), width: width)

        #expect(withNoticesLayout.fittedHeight > chipsOnlyLayout.fittedHeight)
        #expect(withNoticesLayout.scrollViewMinY > chipsOnlyLayout.scrollViewMinY)
        #expect(withNoticesLayout.scrollViewContentWidth > width)
    }
}

extension ObserveChartAnnotationsTests {
    private struct HostedFooterLayout {
        let fittedHeight: CGFloat
        let scrollViewMinY: CGFloat
        let scrollViewContentWidth: CGFloat
    }

    @MainActor
    private static func hostFooter<Content: View>(
        _ view: Content,
        width: CGFloat
    ) -> HostedFooterLayout {
        #if canImport(UIKit)
            let window = UIWindow(frame: CGRect(x: 0, y: 0, width: width, height: 240))
            let controller = UIHostingController(rootView: view)
            window.rootViewController = controller
            window.makeKeyAndVisible()
            let fitted = controller.sizeThatFits(in: CGSize(width: width, height: 240))
            controller.view.frame = CGRect(x: 0, y: 0, width: width, height: fitted.height)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            let scrollView = Self.findFirstScrollView(in: controller.view)
            let minY = scrollView.map { $0.convert($0.bounds, to: controller.view).minY } ?? 0
            let contentWidth = scrollView?.contentSize.width ?? 0
            return HostedFooterLayout(
                fittedHeight: fitted.height,
                scrollViewMinY: minY,
                scrollViewContentWidth: contentWidth
            )
        #elseif canImport(AppKit)
            _ = NSApplication.shared
            let controller = NSHostingController(rootView: view)
            let fitted = controller.sizeThatFits(in: CGSize(width: width, height: 240))
            let frame = CGRect(x: 0, y: 0, width: width, height: fitted.height)
            let window = NSWindow(
                contentRect: frame,
                styleMask: [.borderless],
                backing: .buffered,
                defer: false
            )
            window.contentViewController = controller
            controller.view.frame = frame
            controller.view.needsLayout = true
            controller.view.layoutSubtreeIfNeeded()
            let scrollView = Self.findFirstScrollView(in: controller.view)
            let minY = scrollView.map { $0.convert($0.bounds, to: controller.view).minY } ?? 0
            let contentWidth = scrollView?.documentView?.frame.width ?? 0
            return HostedFooterLayout(
                fittedHeight: fitted.height,
                scrollViewMinY: minY,
                scrollViewContentWidth: contentWidth
            )
        #endif
    }

    #if canImport(UIKit)
        @MainActor
        private static func findFirstScrollView(in root: UIView) -> UIScrollView? {
            if let scrollView = root as? UIScrollView {
                return scrollView
            }
            for subview in root.subviews {
                if let found = findFirstScrollView(in: subview) {
                    return found
                }
            }
            return nil
        }
    #elseif canImport(AppKit)
        @MainActor
        private static func findFirstScrollView(in root: NSView) -> NSScrollView? {
            if let scrollView = root as? NSScrollView {
                return scrollView
            }
            for subview in root.subviews {
                if let found = findFirstScrollView(in: subview) {
                    return found
                }
            }
            return nil
        }
    #endif

    private static func makeDenseClusters(
        count: Int,
        in domain: ClosedRange<Date>
    ) -> [ObserveChartAnnotationCluster] {
        (0..<count).map { index in
            let timestamp = domain.lowerBound.addingTimeInterval(Double(index + 1) * 200)
            let event = ObserveChartAnnotationEvent(
                id: "dense-\(index)",
                timestamp: timestamp,
                kind: index.isMultiple(of: 2) ? .deployment : .incident,
                label: "production-release-v2.\(index).0"
            )
            return ObserveChartAnnotationCluster(
                id: "cluster-\(index)",
                startTimestamp: timestamp,
                endTimestamp: timestamp,
                anchorTimestamp: timestamp,
                events: [event]
            )
        }
    }

    private static func makeLatencySeries(endOffset: TimeInterval) -> [ObserveSegmentedChartSeries] {
        [
            ObserveSegmentedChartSeries(
                id: "latency",
                name: "p99",
                segments: [
                    ObserveChartLineSegment(
                        id: "seg-0",
                        points: [
                            ObserveChartPoint(timestamp: baseDate, value: 40),
                            ObserveChartPoint(timestamp: baseDate.addingTimeInterval(endOffset), value: 85),
                        ]
                    )
                ]
            )
        ]
    }
}
