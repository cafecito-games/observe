// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI
import Testing
import UIKit

@testable import ObserveUI

@Suite("ObserveStateTimeline Geometry, Chart & Accessibility")
struct ObserveStateTimelineTests {
    private static let baseDate = Date(timeIntervalSince1970: 1_700_000_000)
    private static let probeMappings: [ObserveStateTimelineMappingRule] = [
        ObserveStateTimelineMappingRule(label: "Healthy", tone: .healthy, value: 1),
        ObserveStateTimelineMappingRule(label: "Maintenance", tone: .info, value: 2),
        ObserveStateTimelineMappingRule(label: "Down", tone: .critical, value: 0),
    ]

    @Test("Merges adjacent equal states and preserves interior missing-data gap over 4-bucket window")
    func mergesAdjacentAndPreservesGap() throws {
        let step: TimeInterval = 60
        let t0 = Self.baseDate
        let window = t0...t0.addingTimeInterval(4 * step)
        let samples = [
            ObserveStateTimelineSample(timestamp: t0, value: 1),
            ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(step), value: 1),
            ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(3 * step), value: 0),
        ]

        let intervals = try ObserveStateTimelineGeometry.buildIntervals(
            samples: samples,
            window: window,
            step: step,
            mappings: Self.probeMappings,
            rowIndex: 0,
            rowLabel: "checkout-api"
        )

        #expect(intervals.count == 3)
        #expect(intervals[0].stateKind == .mapped(mappingIndex: 0, label: "Healthy", tone: .healthy))
        #expect(intervals[0].start == t0)
        #expect(intervals[0].end == t0.addingTimeInterval(2 * step))
        #expect(intervals[0].duration == 120)
        #expect(intervals[0].sampleCount == 2)

        #expect(intervals[1].stateKind == .gap)
        #expect(intervals[1].start == t0.addingTimeInterval(2 * step))
        #expect(intervals[1].end == t0.addingTimeInterval(3 * step))
        #expect(intervals[1].duration == 60)
        #expect(intervals[1].formattedObservedValue == nil)

        #expect(intervals[2].stateKind == .mapped(mappingIndex: 2, label: "Down", tone: .critical))
        #expect(intervals[2].start == t0.addingTimeInterval(3 * step))
        #expect(intervals[2].end == t0.addingTimeInterval(4 * step))
        #expect(intervals[2].duration == 60)
        #expect(intervals[2].sampleCount == 1)

        let totalDuration = intervals.reduce(0.0) { $0 + $1.duration }
        #expect(totalDuration == window.upperBound.timeIntervalSince(window.lowerBound))
    }

    @Test("Clips leading and trailing mid-bucket intervals accurately to window bounds")
    func clipsPartialWindowEndpoints() throws {
        let step: TimeInterval = 60
        let t0 = Self.baseDate
        let window = t0.addingTimeInterval(30)...t0.addingTimeInterval(3 * step + 30)
        let samples = [
            ObserveStateTimelineSample(timestamp: t0, value: 1),
            ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(step), value: 1),
            ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(3 * step), value: 0),
        ]

        let intervals = try ObserveStateTimelineGeometry.buildIntervals(
            samples: samples,
            window: window,
            step: step,
            mappings: Self.probeMappings,
            rowLabel: "checkout-api"
        )

        #expect(intervals.count == 3)
        #expect(intervals[0].start == window.lowerBound)
        #expect(intervals[0].end == t0.addingTimeInterval(2 * step))
        #expect(intervals[0].duration == 90)

        #expect(intervals[1].stateKind == .gap)
        #expect(intervals[1].duration == 60)

        #expect(intervals[2].start == t0.addingTimeInterval(3 * step))
        #expect(intervals[2].end == window.upperBound)
        #expect(intervals[2].duration == 30)

        let totalDuration = intervals.reduce(0.0) { $0 + $1.duration }
        #expect(totalDuration == window.upperBound.timeIntervalSince(window.lowerBound))
    }

    @Test("Preserves leading/trailing gaps, formula nil gaps, and distinct unknown codes")
    func handlesLeadingTrailingGapsAndUnknownCodes() throws {
        let step: TimeInterval = 60
        let t0 = Self.baseDate
        let window = t0...t0.addingTimeInterval(6 * step)
        let samples = [
            // Leading gap at t0..t0+60
            ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(step), value: 99),
            ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(2 * step), value: 99),
            ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(3 * step), value: 42),
            // Explicit formula nil gap at t0+4*step
            ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(4 * step), value: nil),
            // Trailing gap at t0+4*step..t0+6*step
        ]

        let intervals = try ObserveStateTimelineGeometry.buildIntervals(
            samples: samples,
            window: window,
            step: step,
            mappings: Self.probeMappings,
            rowLabel: "billing-api"
        )

        #expect(intervals.count == 4)
        #expect(intervals[0].stateKind == .gap)
        #expect(intervals[0].duration == 60)

        // Adjacent equal unknown codes merge into one interval.
        #expect(intervals[1].stateKind == .unknown(rawValue: 99))
        #expect(intervals[1].duration == 120)
        #expect(intervals[1].sampleCount == 2)
        #expect(intervals[1].formattedObservedValue == "99")

        // Distinct unknown code stays separate.
        #expect(intervals[2].stateKind == .unknown(rawValue: 42))
        #expect(intervals[2].duration == 60)
        #expect(intervals[2].formattedObservedValue == "42")

        // Trailing gap spans remaining 2 buckets.
        #expect(intervals[3].stateKind == .gap)
        #expect(intervals[3].duration == 120)
    }

    @Test("Fails closed on non-finite sample values")
    func failsClosedOnNonFiniteSamples() {
        let t0 = Self.baseDate
        let window = t0...t0.addingTimeInterval(120)
        for badValue in [Double.nan, Double.infinity, -Double.infinity] {
            let samples = [ObserveStateTimelineSample(timestamp: t0, value: badValue)]
            #expect(throws: ObserveStateTimelineGeometry.BuildError.nonFiniteSample(timestamp: t0)) {
                try ObserveStateTimelineGeometry.buildIntervals(
                    samples: samples,
                    window: window,
                    step: 60,
                    mappings: Self.probeMappings
                )
            }
        }
    }

    @Test("Caps rows and intervals deterministically with clear truncation notice")
    func capsRowsAndIntervalsWithNotice() throws {
        let t0 = Self.baseDate
        let window = t0...t0.addingTimeInterval(180)
        let rows = (0..<5).map { rowIndex in
            ObserveStateTimelineGeometry.SeriesInput(
                label: "service-\(rowIndex)",
                samples: [
                    ObserveStateTimelineSample(timestamp: t0, value: 1),
                    ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(60), value: 0),
                    ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(120), value: 1),
                ]
            )
        }

        let rowCapped = try ObserveStateTimelineGeometry.buildModel(
            seriesRows: rows,
            window: window,
            step: 60,
            mappings: Self.probeMappings,
            maxRows: 3,
            maxIntervals: 100
        )
        #expect(rowCapped.rows.count == 3)
        #expect(rowCapped.totalRowCount == 5)
        #expect(rowCapped.wasTruncated)
        #expect(rowCapped.truncationNotice?.contains("3 of 5") == true)

        let intervalCapped = try ObserveStateTimelineGeometry.buildModel(
            seriesRows: rows,
            window: window,
            step: 60,
            mappings: Self.probeMappings,
            maxRows: 64,
            maxIntervals: 6
        )
        #expect(intervalCapped.rows.count == 2)
        #expect(intervalCapped.renderedIntervalCount == 6)
        #expect(intervalCapped.wasTruncated)
        #expect(intervalCapped.truncationNotice?.contains("limit 6") == true)
    }

    @Test("Selection readout and non-color tone/unknown/gap cues")
    func selectionReadoutAndNonColorCues() throws {
        let step: TimeInterval = 60
        let t0 = Self.baseDate
        let window = t0...t0.addingTimeInterval(4 * step)
        let utc = try #require(TimeZone(secondsFromGMT: 0))

        let model = try ObserveStateTimelineGeometry.buildModel(
            seriesRows: [
                ObserveStateTimelineGeometry.SeriesInput(
                    label: "checkout-api",
                    samples: [
                        ObserveStateTimelineSample(timestamp: t0, value: 1),
                        ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(step), value: 7),
                        ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(3 * step), value: 0),
                    ]
                )
            ],
            window: window,
            step: step,
            mappings: Self.probeMappings
        )

        let toneGlyphs = Set(ObserveStateTimelineTone.allCases.map(\.indicatorGlyph))
        #expect(toneGlyphs.count == ObserveStateTimelineTone.allCases.count)
        let unknownGlyph = ObserveStateTimelineStateKind.unknown(rawValue: 7).indicatorGlyph
        let gapGlyph = ObserveStateTimelineStateKind.gap.indicatorGlyph
        #expect(!toneGlyphs.contains(unknownGlyph) && !toneGlyphs.contains(gapGlyph) && unknownGlyph != gapGlyph)

        let intervals = try #require(model.rows.first?.intervals)
        #expect(intervals.count == 4)

        let mappedReadout = ObserveStateTimelineSelectionReadout.make(for: intervals[0], in: window, timeZone: utc)
        #expect(mappedReadout.rowLabel == "checkout-api" && mappedReadout.stateLabel == "Healthy")
        #expect(mappedReadout.durationText == "1m" && mappedReadout.observedValueText == "1")

        let unknownReadout = ObserveStateTimelineSelectionReadout.make(for: intervals[1], in: window, timeZone: utc)
        #expect(unknownReadout.stateLabel == "Unknown (7)" && unknownReadout.observedValueText == "7")

        let gapReadout = ObserveStateTimelineSelectionReadout.make(for: intervals[2], in: window, timeZone: utc)
        #expect(gapReadout.stateLabel == "No data" && gapReadout.observedValueText == nil)
    }
}

extension ObserveStateTimelineTests {
    @Test("Compact and regular SwiftUI hosting, VoiceOver labels, and AXChartDescriptor")
    @MainActor
    func voiceOverAXDescriptorAndHosting() throws {
        let step: TimeInterval = 60
        let t0 = Self.baseDate
        let window = t0...t0.addingTimeInterval(4 * step)
        let utc = try #require(TimeZone(secondsFromGMT: 0))
        let model = try ObserveStateTimelineGeometry.buildModel(
            seriesRows: [
                ObserveStateTimelineGeometry.SeriesInput(
                    label: "checkout-api",
                    samples: [
                        ObserveStateTimelineSample(timestamp: t0, value: 1),
                        ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(step), value: 7),
                        ObserveStateTimelineSample(timestamp: t0.addingTimeInterval(3 * step), value: 0),
                    ]
                )
            ],
            window: window,
            step: step,
            mappings: Self.probeMappings
        )

        let intervals = try #require(model.rows.first?.intervals)
        let chart = ObserveStateTimelineChart(
            model: model,
            isCompact: false,
            accessibilityTitle: "Service availability",
            timeZone: utc
        )
        let descriptor = chart.makeAccessibilityDescriptor(timeZone: utc)
        #expect(descriptor.title == "Service availability")
        #expect(descriptor.series.count == 1 && descriptor.series.first?.dataPoints.count == 4)
        #expect(intervals[1].accessibilityLabel(in: window, timeZone: utc).contains("Unknown state code 7"))
        #expect(intervals[2].accessibilityLabel(in: window, timeZone: utc).contains("No data"))

        for compact in [true, false] {
            let host = UIHostingController(
                rootView: ObserveStateTimelineChart(
                    model: model,
                    isCompact: compact,
                    accessibilityTitle: "Service availability",
                    timeZone: utc
                )
            )
            host.view.frame = CGRect(x: 0, y: 0, width: compact ? 320 : 680, height: compact ? 140 : 280)
            host.view.layoutIfNeeded()
            #expect(host.view.bounds.width > 0)
        }
    }

    @Test("Preserves distinct labels for close unmapped numeric codes and fractional clipped bounds")
    func preservesDistinctUnmappedCodesAndFractionalBounds() throws {
        let utc = try #require(TimeZone(secondsFromGMT: 0))
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = utc
        let start = try #require(
            calendar.date(from: DateComponents(year: 2026, month: 4, day: 1, hour: 12, minute: 0, second: 0))
        )
        let windowEnd = start.addingTimeInterval(90.75)
        let window = start...windowEnd

        let intervals = try ObserveStateTimelineGeometry.buildIntervals(
            samples: [
                ObserveStateTimelineSample(timestamp: start, value: 0.99991),
                ObserveStateTimelineSample(timestamp: start.addingTimeInterval(30), value: 0.99992),
                ObserveStateTimelineSample(timestamp: start.addingTimeInterval(60), value: 1),
            ],
            window: window,
            step: 60,
            mappings: Self.probeMappings,
            rowLabel: "checkout-api"
        )

        #expect(intervals.count == 3)

        let firstReadout = ObserveStateTimelineSelectionReadout.make(for: intervals[0], in: window, timeZone: utc)
        let secondReadout = ObserveStateTimelineSelectionReadout.make(for: intervals[1], in: window, timeZone: utc)
        #expect(firstReadout.stateLabel == "Unknown (0.99991)")
        #expect(secondReadout.stateLabel == "Unknown (0.99992)")
        #expect(firstReadout.observedValueText == "0.99991")
        #expect(secondReadout.observedValueText == "0.99992")

        let firstAX = intervals[0].accessibilityLabel(in: window, timeZone: utc)
        let secondAX = intervals[1].accessibilityLabel(in: window, timeZone: utc)
        #expect(firstAX != secondAX)
        #expect(firstAX.contains("0.99991") && secondAX.contains("0.99992"))

        let clippedReadout = ObserveStateTimelineSelectionReadout.make(for: intervals[2], in: window, timeZone: utc)
        #expect(clippedReadout.startText == "12:01:00")
        #expect(clippedReadout.endText == "12:01:30.750")
        #expect(clippedReadout.durationText == "30.75s")
        let clippedAX = intervals[2].accessibilityLabel(in: window, timeZone: utc)
        #expect(clippedAX.contains("12:01:30.750") && clippedAX.contains("30.75s"))
    }
}
