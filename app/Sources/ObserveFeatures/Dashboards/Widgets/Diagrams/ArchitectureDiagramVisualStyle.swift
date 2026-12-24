// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Pure visual presentation state for an architecture group container, explicitly separating
/// opt-in group bindings from child service health (no implicit roll-up).
public enum ArchitectureGroupVisualState: Sendable, Equatable {
    case unboundNeutral
    case bound(effectiveSeverity: ObserveSeverity, isStaleOrUnknownOnly: Bool)

    public var showsHealthBadge: Bool {
        if case .bound = self {
            return true
        }
        return false
    }
}

/// Pure visual presentation state for an architecture service card or connection.
public enum ArchitectureTargetVisualState: Sendable, Equatable {
    case unboundNeutral
    case bound(effectiveSeverity: ObserveSeverity, isStaleOrUnknownOnly: Bool)
}

/// Pure semantic style resolver translating diagram overlay state into `ObserveColors` /
/// `ObserveSeverity` tokens with zero hardcoded colors and strict stale/unknown isolation.
public enum ArchitectureDiagramVisualStyle: Sendable {
    /// Resolves group container state strictly from an explicit binding on `groupID`.
    /// Child service severities NEVER roll up onto an unbound group.
    public static func groupState(
        for groupID: String,
        in overlay: DashboardDiagramOverlayModel
    ) -> ArchitectureGroupVisualState {
        guard let targetOverlay = overlay.overlaysByTarget[groupID] else {
            return .unboundNeutral
        }
        let resolved = effectiveBoundSeverity(for: targetOverlay)
        return .bound(
            effectiveSeverity: resolved.severity,
            isStaleOrUnknownOnly: resolved.isStaleOrUnknownOnly
        )
    }

    /// Resolves service card or connection visual state strictly from its own target overlay.
    public static func targetState(
        for targetID: String,
        in overlay: DashboardDiagramOverlayModel
    ) -> ArchitectureTargetVisualState {
        guard let targetOverlay = overlay.overlaysByTarget[targetID] else {
            return .unboundNeutral
        }
        let resolved = effectiveBoundSeverity(for: targetOverlay)
        return .bound(
            effectiveSeverity: resolved.severity,
            isStaleOrUnknownOnly: resolved.isStaleOrUnknownOnly
        )
    }

    /// Computes effective visual severity, ensuring targets with only stale, missing, ambiguous,
    /// failed, or loading readings are never rendered as falsely healthy green.
    public static func effectiveBoundSeverity(
        for targetOverlay: DashboardDiagramTargetOverlay
    ) -> (severity: ObserveSeverity, isStaleOrUnknownOnly: Bool) {
        let hasFreshValue = targetOverlay.readings.contains { reading in
            if case .value(_, _, _, let isStale, _) = reading.status {
                return !isStale
            }
            return false
        }
        guard hasFreshValue else {
            return (.neutral, true)
        }
        return (targetOverlay.worstKnownSeverity, false)
    }

    // MARK: - Group Container Colors

    public static func groupFillColor(for state: ArchitectureGroupVisualState) -> Color {
        switch state {
        case .unboundNeutral:
            return ObserveColors.surfaceRecessed.opacity(0.68)
        case .bound(let severity, let isStaleOrUnknownOnly):
            if isStaleOrUnknownOnly || severity == .neutral {
                return ObserveColors.surfaceRecessed.opacity(0.75)
            }
            return severity.surfaceColor.opacity(0.32)
        }
    }

    public static func groupBorderColor(for state: ArchitectureGroupVisualState) -> Color {
        switch state {
        case .unboundNeutral:
            return ObserveColors.borderDefault
        case .bound(let severity, let isStaleOrUnknownOnly):
            if isStaleOrUnknownOnly {
                return ObserveColors.borderStrong
            }
            return severity == .neutral ? ObserveColors.accentBorder : severity.borderColor
        }
    }

    // MARK: - Service Card Colors

    public static func serviceFillColor(for state: ArchitectureTargetVisualState) -> Color {
        switch state {
        case .unboundNeutral:
            return ObserveColors.surfaceCard
        case .bound(let severity, let isStaleOrUnknownOnly):
            if isStaleOrUnknownOnly || severity == .neutral {
                return ObserveColors.surfaceElevated
            }
            return severity.surfaceColor
        }
    }

    public static func serviceBorderColor(for state: ArchitectureTargetVisualState) -> Color {
        switch state {
        case .unboundNeutral:
            return ObserveColors.borderDefault
        case .bound(let severity, let isStaleOrUnknownOnly):
            if isStaleOrUnknownOnly {
                return ObserveColors.borderStrong
            }
            return severity == .neutral ? ObserveColors.accentBorder : severity.borderColor
        }
    }

    // MARK: - Connection Colors

    public static func connectionStrokeColor(for state: ArchitectureTargetVisualState) -> Color {
        switch state {
        case .unboundNeutral:
            return ObserveColors.borderStrong
        case .bound(let severity, let isStaleOrUnknownOnly):
            if isStaleOrUnknownOnly {
                return ObserveColors.severityNeutral
            }
            return severity == .neutral ? ObserveColors.accent : severity.color
        }
    }

    // MARK: - Pill Colors

    public static func pillForegroundColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        let resolved = effectiveBoundSeverity(for: targetOverlay)
        if resolved.isStaleOrUnknownOnly {
            return ObserveColors.textSecondary
        }
        switch resolved.severity {
        case .critical: return ObserveColors.severityCritical
        case .warning: return ObserveColors.severityWarning
        case .healthy: return ObserveColors.severityHealthy
        case .neutral: return ObserveColors.textPrimary
        }
    }

    public static func pillBackgroundColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        let resolved = effectiveBoundSeverity(for: targetOverlay)
        if resolved.isStaleOrUnknownOnly || resolved.severity == .neutral {
            return ObserveColors.surfaceElevated
        }
        return resolved.severity.surfaceColor
    }

    public static func pillBorderColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        let resolved = effectiveBoundSeverity(for: targetOverlay)
        if resolved.isStaleOrUnknownOnly {
            return ObserveColors.borderDefault
        }
        return resolved.severity == .neutral ? ObserveColors.borderDefault : resolved.severity.borderColor
    }

    public static func statusDotColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        let resolved = effectiveBoundSeverity(for: targetOverlay)
        if resolved.isStaleOrUnknownOnly {
            return ObserveColors.severityNeutral
        }
        return resolved.severity.color
    }
}
