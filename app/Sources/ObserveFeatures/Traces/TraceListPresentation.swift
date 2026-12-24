// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Declarative descriptor for a removable active trace filter chip rendered in ``TracesTabView``.
public struct TraceFilterChipDescriptor: Sendable, Hashable, Identifiable {
    public enum Kind: Sendable, Hashable {
        case errorsOnly
        case duration
        case service(String)
        case environment(String)
        case operation(String)
        case release(String)
        case serverID(String)
        case tag(TraceTagPredicate)
    }

    public let id: String
    public let kind: Kind
    public let title: String
    public let tone: ObserveFilterChipTone
    public let isMonospaced: Bool
    public let removeAccessibilityLabel: String

    public init(
        id: String,
        kind: Kind,
        title: String,
        tone: ObserveFilterChipTone,
        isMonospaced: Bool,
        removeAccessibilityLabel: String
    ) {
        self.id = id
        self.kind = kind
        self.title = title
        self.tone = tone
        self.isMonospaced = isMonospaced
        self.removeAccessibilityLabel = removeAccessibilityLabel
    }
}

/// Pure formatting, chip-ordering, copy, and accessibility helpers shared by Traces UI views
/// and verified directly in unit tests.
public enum TraceListPresentation: Sendable {
    /// Builds active removable chip descriptors in canonical display order:
    /// outcome, duration, services, environment, operations, release, server, and transaction tags.
    public static func activeChips(for filter: TraceFilterState) -> [TraceFilterChipDescriptor] {
        let canonical = filter.normalized()
        return commonChips(for: canonical) + sheetOnlyChips(for: canonical)
    }

    /// Title for the `+ Filter` chip including a compact count when sheet-only filters are active.
    public static func filterButtonTitle(for filter: TraceFilterState) -> String {
        let count = filter.sheetOnlyActiveFilterCount
        return count > 0 ? "Filter · \(count)" : "Filter"
    }

    /// Accessibility label for the `+ Filter` chip.
    public static func filterButtonAccessibilityLabel(for filter: TraceFilterState) -> String {
        let count = filter.activeNonSearchFilterCount
        if count == 0 {
            return "Open trace filters"
        }
        return "Open trace filters, \(count) active"
    }

    /// Formats duration bounds for a chip title and complete VoiceOver removal label.
    public static func formatDurationChip(
        minimumMilliseconds: Double?,
        maximumMilliseconds: Double?
    ) -> (title: String, removeAccessibilityLabel: String)? {
        switch (minimumMilliseconds, maximumMilliseconds) {
        case (let minValue?, let maxValue?):
            let minText = formatDuration(milliseconds: minValue)
            let maxText = formatDuration(milliseconds: maxValue)
            return (
                title: "\(minText)–\(maxText)",
                removeAccessibilityLabel: "Remove filter duration between \(minText) and \(maxText)"
            )
        case (let minValue?, nil):
            let minText = formatDuration(milliseconds: minValue)
            return (
                title: "≥ \(minText)",
                removeAccessibilityLabel: "Remove filter duration at least \(minText)"
            )
        case (nil, let maxValue?):
            let maxText = formatDuration(milliseconds: maxValue)
            return (
                title: "≤ \(maxText)",
                removeAccessibilityLabel: "Remove filter duration at most \(maxText)"
            )
        case (nil, nil):
            return nil
        }
    }

    private static func commonChips(for canonical: TraceFilterState) -> [TraceFilterChipDescriptor] {
        var chips: [TraceFilterChipDescriptor] = []

        if canonical.errorsOnly {
            chips.append(
                TraceFilterChipDescriptor(
                    id: "errors",
                    kind: .errorsOnly,
                    title: "errors",
                    tone: .severity(.critical),
                    isMonospaced: false,
                    removeAccessibilityLabel: "Remove filter errors only"
                )
            )
        }

        if let durationChip = formatDurationChip(
            minimumMilliseconds: canonical.minimumDurationMilliseconds,
            maximumMilliseconds: canonical.maximumDurationMilliseconds
        ) {
            chips.append(
                TraceFilterChipDescriptor(
                    id: "duration",
                    kind: .duration,
                    title: durationChip.title,
                    tone: .severity(.warning),
                    isMonospaced: false,
                    removeAccessibilityLabel: durationChip.removeAccessibilityLabel
                )
            )
        }

        for service in canonical.services where !service.isEmpty {
            chips.append(
                neutralChip(
                    id: "service:\(service)",
                    kind: .service(service),
                    title: "service=\(service)",
                    removeLabel: "Remove filter service equals \(service)"
                )
            )
        }

        if let environment = canonical.environment {
            chips.append(
                neutralChip(
                    id: "env:\(environment)",
                    kind: .environment(environment),
                    title: "env=\(environment)",
                    removeLabel: "Remove filter environment equals \(environment)"
                )
            )
        }

        return chips
    }

    private static func neutralChip(
        id: String,
        kind: TraceFilterChipDescriptor.Kind,
        title: String,
        removeLabel: String
    ) -> TraceFilterChipDescriptor {
        TraceFilterChipDescriptor(
            id: id,
            kind: kind,
            title: title,
            tone: .neutral,
            isMonospaced: true,
            removeAccessibilityLabel: removeLabel
        )
    }

    private static func sheetOnlyChips(for canonical: TraceFilterState) -> [TraceFilterChipDescriptor] {
        var chips: [TraceFilterChipDescriptor] = []

        for operation in canonical.operations where !operation.isEmpty {
            chips.append(
                TraceFilterChipDescriptor(
                    id: "op:\(operation)",
                    kind: .operation(operation),
                    title: "op=\(operation)",
                    tone: .neutral,
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter operation equals \(operation)"
                )
            )
        }

        if let release = canonical.release {
            chips.append(
                TraceFilterChipDescriptor(
                    id: "release:\(release)",
                    kind: .release(release),
                    title: "release=\(release)",
                    tone: .neutral,
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter release equals \(release)"
                )
            )
        }

        if let serverID = canonical.serverID {
            chips.append(
                TraceFilterChipDescriptor(
                    id: "server:\(serverID)",
                    kind: .serverID(serverID),
                    title: "server=\(serverID)",
                    tone: .neutral,
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter server equals \(serverID)"
                )
            )
        }

        for tag in canonical.tags where !tag.key.isEmpty && !tag.value.isEmpty {
            chips.append(
                TraceFilterChipDescriptor(
                    id: "tag:\(tag.id)",
                    kind: .tag(tag),
                    title: tag.wireValue,
                    tone: .neutral,
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter tag \(tag.key) equals \(tag.value)"
                )
            )
        }

        return chips
    }
}
