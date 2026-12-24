// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Semantic typography scale matching the Observe mockups with Dynamic Type support.
public enum ObserveTypography: Sendable {
    #if os(macOS)
        /// Primary tab screen title ("Now", "Issues", "Logs", "Metrics").
        public static let screenTitle = Font.title.weight(.bold)

        /// Detail screen headline ("api.latency.p99", "TimeoutError", "POST /checkout").
        public static let detailTitle = Font.title2.weight(.bold)

        /// Large KPI value inside firing alert cards ("1,284").
        public static let metricHero = Font.title.weight(.semibold).monospacedDigit()

        /// Summary tile counter ("2", "1", "14").
        public static let summaryCount = Font.title2.weight(.semibold).monospacedDigit()

        /// Stat tile numeric value ("1,284 ms", "412").
        public static let statValue = Font.title3.weight(.semibold).monospacedDigit()

        /// Card and list row primary title.
        public static let cardTitle = Font.body.weight(.semibold)

        /// Primary body copy and action button label.
        public static let body = Font.body

        /// Emphasized body copy and button text.
        public static let bodySemibold = Font.body.weight(.semibold)

        /// Secondary subtitle and status line.
        public static let bodySecondary = Font.callout

        /// Metadata and inline control labels.
        public static let caption = Font.subheadline

        /// Emphasized metadata, badge text, and delta labels.
        public static let captionSemibold = Font.subheadline.weight(.semibold)

        /// Uppercase section header ("FIRING", "EVENTS PER HOUR", "CORRELATED IN THIS WINDOW").
        public static let sectionHeader = Font.subheadline.weight(.semibold)

        /// Compact uppercase micro-label for stat cards and status chips.
        public static let microLabel = Font.caption.weight(.semibold)

        /// Monospaced identifier, metric name, log message, and legend label.
        public static let code = Font.subheadline.monospaced()

        /// Compact monospaced axis tick label, timestamp, and span duration.
        public static let codeCompact = Font.caption.monospaced()

        /// Recommended tracking (in points) for uppercase section headers and micro-labels.
        public static let sectionHeaderTracking: CGFloat = 0.6
    #else
        /// Primary tab screen title ("Now", "Issues", "Logs", "Metrics").
        public static let screenTitle = Font.largeTitle.weight(.bold)

        /// Detail screen headline ("api.latency.p99", "TimeoutError", "POST /checkout").
        public static let detailTitle = Font.title2.weight(.bold)

        /// Large KPI value inside firing alert cards ("1,284").
        public static let metricHero = Font.title2.weight(.semibold).monospacedDigit()

        /// Summary tile counter ("2", "1", "14").
        public static let summaryCount = Font.title3.weight(.semibold).monospacedDigit()

        /// Stat tile numeric value ("1,284 ms", "412").
        public static let statValue = Font.headline.weight(.semibold).monospacedDigit()

        /// Card and list row primary title.
        public static let cardTitle = Font.subheadline.weight(.semibold)

        /// Primary body copy and action button label.
        public static let body = Font.subheadline

        /// Emphasized body copy and button text.
        public static let bodySemibold = Font.subheadline.weight(.semibold)

        /// Secondary subtitle and status line.
        public static let bodySecondary = Font.footnote

        /// Metadata and inline control labels.
        public static let caption = Font.caption

        /// Emphasized metadata, badge text, and delta labels.
        public static let captionSemibold = Font.caption.weight(.semibold)

        /// Uppercase section header ("FIRING", "EVENTS PER HOUR", "CORRELATED IN THIS WINDOW").
        public static let sectionHeader = Font.caption2.weight(.semibold)

        /// Compact uppercase micro-label for stat cards and status chips.
        public static let microLabel = Font.caption2.weight(.semibold)

        /// Monospaced identifier, metric name, log message, and legend label.
        public static let code = Font.caption.monospaced()

        /// Compact monospaced axis tick label, timestamp, and span duration.
        public static let codeCompact = Font.caption2.monospaced()

        /// Recommended tracking (in points) for uppercase section headers and micro-labels.
        public static let sectionHeaderTracking: CGFloat = 0.9
    #endif
}
