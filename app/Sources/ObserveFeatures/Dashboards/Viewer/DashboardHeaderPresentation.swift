// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure presentation model for one template variable picker in the dashboard header.
public struct DashboardVariablePickerPresentation: Sendable, Hashable, Identifiable {
    public var id: String {
        name
    }

    public let name: String
    public let source: DashboardVariableSource?
    public let candidates: [String]
    public let selectedValue: String?
    public let defaultValue: String?
    public let isEnabled: Bool
    public let isUsingDefault: Bool
    public let isOverridden: Bool
    public let displayValue: String
    public let emptyReason: String?
    public let accessibilityLabel: String
    public let accessibilityValue: String
    public let accessibilityHint: String

    /// Indicates whether the user can reset a manual override back to the variable's declared default.
    public var canResetToDefault: Bool {
        isEnabled && isOverridden && defaultValue != nil
    }

    /// Builds a truthful picker presentation from a compiled ``DashboardResolvedVariable``.
    public static func make(
        from variable: DashboardResolvedVariable,
        selectedOverride: String?,
        discoveryError: ObserveError?,
        isDiscovering: Bool = false
    ) -> DashboardVariablePickerPresentation {
        switch variable.status {
        case .resolved(let value) where !variable.candidates.isEmpty:
            return makeResolved(
                variable: variable,
                value: value,
                selectedOverride: selectedOverride
            )
        case .invalid(let reason):
            return makeUnavailable(
                variable: variable,
                displayValue: "Invalid",
                reason: reason,
                accessibilityValue: "Unavailable, invalid declaration"
            )
        case .unresolved,
            .resolved:
            let (displayValue, reason) = unresolvedCopy(
                for: variable,
                discoveryError: discoveryError,
                isDiscovering: isDiscovering
            )
            return makeUnavailable(
                variable: variable,
                displayValue: displayValue,
                reason: reason,
                accessibilityValue: "Unavailable, \(displayValue)"
            )
        }
    }

    /// Fallback presentation built directly from document declarations before the first plan compiles.
    public static func makeFallback(
        from declaration: DashboardVariable,
        selectedOverride: String?,
        discoveryError: ObserveError?,
        isDiscovering: Bool
    ) -> DashboardVariablePickerPresentation {
        var seen: Set<String> = []
        let explicitCandidates = declaration.values.filter { value in
            !value.isEmpty && seen.insert(value).inserted
        }

        let resolved: DashboardResolvedVariable
        if declaration.from == nil && !explicitCandidates.isEmpty {
            let chosen =
                if let selectedOverride, explicitCandidates.contains(selectedOverride) {
                    selectedOverride
                } else if let defaultValue = declaration.defaultValue, explicitCandidates.contains(defaultValue) {
                    defaultValue
                } else {
                    explicitCandidates[0]
                }
            resolved = DashboardResolvedVariable(
                name: declaration.name,
                source: nil,
                candidates: explicitCandidates,
                defaultValue: declaration.defaultValue,
                status: .resolved(chosen)
            )
        } else {
            resolved = DashboardResolvedVariable(
                name: declaration.name,
                source: declaration.from,
                candidates: [],
                defaultValue: declaration.defaultValue,
                status: .unresolved
            )
        }

        return make(
            from: resolved,
            selectedOverride: selectedOverride,
            discoveryError: discoveryError,
            isDiscovering: isDiscovering
        )
    }

    private static func makeResolved(
        variable: DashboardResolvedVariable,
        value: String,
        selectedOverride: String?
    ) -> DashboardVariablePickerPresentation {
        let isUsingDefault = variable.defaultValue == value
        let isOverridden = selectedOverride != nil && selectedOverride != variable.defaultValue
        return DashboardVariablePickerPresentation(
            name: variable.name,
            source: variable.source,
            candidates: variable.candidates,
            selectedValue: value,
            defaultValue: variable.defaultValue,
            isEnabled: true,
            isUsingDefault: isUsingDefault,
            isOverridden: isOverridden,
            displayValue: value,
            emptyReason: nil,
            accessibilityLabel: "Variable \(variable.name)",
            accessibilityValue: isUsingDefault ? "\(value), default" : value,
            accessibilityHint: "Choose a value for \(variable.name)"
        )
    }

    private static func makeUnavailable(
        variable: DashboardResolvedVariable,
        displayValue: String,
        reason: String,
        accessibilityValue: String
    ) -> DashboardVariablePickerPresentation {
        DashboardVariablePickerPresentation(
            name: variable.name,
            source: variable.source,
            candidates: [],
            selectedValue: nil,
            defaultValue: variable.defaultValue,
            isEnabled: false,
            isUsingDefault: false,
            isOverridden: false,
            displayValue: displayValue,
            emptyReason: reason,
            accessibilityLabel: "Variable \(variable.name)",
            accessibilityValue: accessibilityValue,
            accessibilityHint: reason
        )
    }

    private static func unresolvedCopy(
        for variable: DashboardResolvedVariable,
        discoveryError: ObserveError?,
        isDiscovering: Bool
    ) -> (displayValue: String, reason: String) {
        if isDiscovering && variable.source == .dimension {
            return ("Discovering…", "Discovering dimension values for $\(variable.name).")
        }
        if variable.source == .dimension && discoveryError != nil {
            return (
                "Discovery failed",
                "Unable to discover values for $\(variable.name). Refresh the board to retry discovery."
            )
        }
        if variable.source == .dimension {
            return (
                "No values discovered",
                "No dimension values were discovered for $\(variable.name) in current metrics."
            )
        }
        return (
            "No values available",
            "No candidate values are configured for $\(variable.name)."
        )
    }
}

/// Pure presentation model for the read-only dashboard viewer header.
public struct DashboardHeaderPresentation: Sendable, Hashable {
    public let title: String
    public let source: DashboardSource
    public let revisionText: String?
    public let refreshStatusText: String
    public let cadenceText: String
    public let metadataSummary: String
    public let activeRangeLabel: String
    public let defaultRangeLabel: String
    public let activeRangeOverride: TimeRange?
    public let isRefreshing: Bool
    public let isLiveUpdatesPaused: Bool
    public let isStale: Bool
    public let staleHelpText: String?
    public let showsGlanceAction: Bool
    /// `true` only on regular-width iPad when an Edit handler is supplied; always `false` on compact width.
    public let showsEditAction: Bool
    public let nonDestructiveError: ObserveError?
    public let isDocumentRefreshError: Bool
    public let variables: [DashboardVariablePickerPresentation]

    public var isRangeOverridden: Bool {
        activeRangeOverride != nil
    }

    public var rangeAccessibilityValue: String {
        if isRangeOverridden {
            return "\(activeRangeLabel), custom override"
        }
        return "\(activeRangeLabel), board default"
    }

    public var refreshAccessibilityValue: String {
        isRefreshing ? "Refreshing" : ""
    }

    @MainActor
    public static func make(
        store: DashboardStore,
        document: DashboardDocument,
        widthMode: DashboardLayoutWidthMode,
        hasGlanceAction: Bool,
        hasEditAction: Bool = false,
        referenceDate: Date
    ) -> DashboardHeaderPresentation {
        let title = resolveTitle(document: document, catalogEntry: store.catalogEntry, boardID: store.boardID)
        let revisionText = makeRevisionText(source: store.boardID.source, catalogEntry: store.catalogEntry)
        let combinedRefreshing = store.isRefreshing || store.isDocumentRefreshing
        let refreshStatusText = makeRefreshStatusText(
            isRefreshing: combinedRefreshing,
            lastRefreshedAt: store.lastRefreshedAt,
            referenceDate: referenceDate
        )
        let cadenceText = makeCadenceText(effectiveRefreshInterval: store.effectiveRefreshInterval)
        let metadataParts = [revisionText, refreshStatusText, cadenceText].compactMap { $0 }

        let (defaultRangeLabel, activeRangeLabel) = resolveRangeLabels(
            document: document,
            viewerState: store.viewerState,
            plan: store.plan
        )

        let variableModels = makeVariablePresentations(
            document: document,
            plan: store.plan,
            viewerState: store.viewerState,
            metricDiscoveryError: store.metricDiscoveryError,
            isDiscovering: combinedRefreshing && store.plan == nil
        )

        let nonDestructiveError = store.documentRefreshError ?? store.refreshError
        let isStale = Self.resolveStaleness(
            lastRefreshedAt: store.lastRefreshedAt,
            effectiveRefreshInterval: store.effectiveRefreshInterval,
            isLiveUpdatesPaused: store.isLiveUpdatesPaused,
            referenceDate: referenceDate
        )

        return DashboardHeaderPresentation(
            title: title,
            source: store.boardID.source,
            revisionText: revisionText,
            refreshStatusText: refreshStatusText,
            cadenceText: cadenceText,
            metadataSummary: metadataParts.joined(separator: " · "),
            activeRangeLabel: activeRangeLabel,
            defaultRangeLabel: defaultRangeLabel,
            activeRangeOverride: store.viewerState.rangeOverride,
            isRefreshing: combinedRefreshing,
            isLiveUpdatesPaused: store.isLiveUpdatesPaused,
            isStale: isStale,
            staleHelpText: nonDestructiveError?.localizedDescription,
            showsGlanceAction: widthMode == .regular && hasGlanceAction,
            showsEditAction: widthMode == .regular && hasEditAction,
            nonDestructiveError: nonDestructiveError,
            isDocumentRefreshError: store.documentRefreshError != nil,
            variables: variableModels
        )
    }

    /// Returns `true` when the board has exceeded `3 × cadence` since its last successful refresh
    /// while live updates are not paused (§4.5).
    internal static func resolveStaleness(
        lastRefreshedAt: Date?,
        effectiveRefreshInterval: TimeInterval?,
        isLiveUpdatesPaused: Bool,
        referenceDate: Date
    ) -> Bool {
        guard !isLiveUpdatesPaused,
            let lastRefreshedAt,
            let interval = effectiveRefreshInterval,
            interval.isFinite,
            interval > 0
        else {
            return false
        }
        return referenceDate.timeIntervalSince(lastRefreshedAt) > (interval * 3)
    }

    private static func resolveTitle(
        document: DashboardDocument,
        catalogEntry: DashboardCatalogEntry?,
        boardID: DashboardCatalogID
    ) -> String {
        let trimmed = document.title.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? (catalogEntry?.title ?? boardID.stableID) : trimmed
    }

    private static func resolveRangeLabels(
        document: DashboardDocument,
        viewerState: DashboardViewerState,
        plan: DashboardQueryPlan?
    ) -> (defaultLabel: String, activeLabel: String) {
        let trimmed = document.range.trimmingCharacters(in: .whitespacesAndNewlines)
        let defaultLabel = trimmed.isEmpty ? DashboardDocument.defaultRange : trimmed
        let activeLabel: String
        if let override = viewerState.rangeOverride {
            activeLabel = override.shortLabel
        } else if let resolved = plan?.resolvedRange {
            activeLabel = resolved.shortLabel
        } else {
            activeLabel = defaultLabel
        }
        return (defaultLabel, activeLabel)
    }

    private static func makeRevisionText(
        source: DashboardSource,
        catalogEntry: DashboardCatalogEntry?
    ) -> String? {
        switch source {
        case .published:
            return catalogEntry?.revision.map { "rev \($0)" } ?? "published"
        case .builtIn:
            return catalogEntry?.hasBuiltInOverride == true ? "local override" : "built-in"
        case .local:
            #if os(macOS)
                return "on this Mac"
            #else
                return "on this device"
            #endif
        }
    }

    private static func makeRefreshStatusText(
        isRefreshing: Bool,
        lastRefreshedAt: Date?,
        referenceDate: Date
    ) -> String {
        if isRefreshing { return "Refreshing…" }
        guard let lastRefreshedAt else { return "Not yet refreshed" }
        let relative = ObserveRelativeTimestampFormatter.format(lastRefreshedAt, relativeTo: referenceDate)
        return "Updated \(relative)"
    }

    private static func makeCadenceText(effectiveRefreshInterval: TimeInterval?) -> String {
        guard let interval = effectiveRefreshInterval, interval.isFinite, interval > 0 else {
            return "manual refresh"
        }
        return "every \(ObserveDurationFormatter.format(seconds: interval))"
    }

    private static func makeVariablePresentations(
        document: DashboardDocument,
        plan: DashboardQueryPlan?,
        viewerState: DashboardViewerState,
        metricDiscoveryError: ObserveError?,
        isDiscovering: Bool
    ) -> [DashboardVariablePickerPresentation] {
        if let plan {
            return plan.variables.map { resolved in
                DashboardVariablePickerPresentation.make(
                    from: resolved,
                    selectedOverride: viewerState.selectedVariables[resolved.name],
                    discoveryError: metricDiscoveryError,
                    isDiscovering: false
                )
            }
        }
        return document.variables.map { declaration in
            DashboardVariablePickerPresentation.makeFallback(
                from: declaration,
                selectedOverride: viewerState.selectedVariables[declaration.name],
                discoveryError: metricDiscoveryError,
                isDiscovering: isDiscovering
            )
        }
    }
}
