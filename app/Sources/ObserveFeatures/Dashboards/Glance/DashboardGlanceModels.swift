// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Local 24-hour wall-clock time (`HH:MM`) parsed strictly from `glance.dim_after`.
public struct DashboardLocalClockTime: Sendable, Hashable, Comparable, CustomStringConvertible {
    public let hour: Int
    public let minute: Int

    /// Total minutes elapsed since local midnight (`0...1439`).
    public var minutesSinceMidnight: Int {
        hour * 60 + minute
    }

    /// Canonical zero-padded 24-hour string (`HH:MM`).
    public var formatted: String {
        String(format: "%02d:%02d", hour, minute)
    }

    public var description: String {
        formatted
    }

    public init?(hour: Int, minute: Int) {
        guard (0...23).contains(hour), (0...59).contains(minute) else {
            return nil
        }
        self.hour = hour
        self.minute = minute
    }

    /// Strictly parses a 5-character 24-hour ASCII `HH:MM` timestamp (`00:00` through `23:59`).
    public static func parse(_ rawValue: String) -> DashboardLocalClockTime? {
        let bytes = Array(rawValue.utf8)
        guard bytes.count == 5, bytes[2] == UInt8(ascii: ":") else {
            return nil
        }
        let asciiZero = UInt8(ascii: "0")
        let asciiNine = UInt8(ascii: "9")
        for index in [0, 1, 3, 4] {
            guard bytes[index] >= asciiZero && bytes[index] <= asciiNine else {
                return nil
            }
        }
        let hour = Int(bytes[0] - asciiZero) * 10 + Int(bytes[1] - asciiZero)
        let minute = Int(bytes[3] - asciiZero) * 10 + Int(bytes[4] - asciiZero)
        return DashboardLocalClockTime(hour: hour, minute: minute)
    }

    public static func < (lhs: DashboardLocalClockTime, rhs: DashboardLocalClockTime) -> Bool {
        lhs.minutesSinceMidnight < rhs.minutesSinceMidnight
    }
}

/// Fail-closed validation failure returned when a dashboard document cannot safely enter Glance mode.
public enum DashboardGlanceValidationError: Error, LocalizedError, Sendable, Hashable {
    case missingDocument
    case compactWidthUnsupported
    case emptySectionID
    case unknownSectionIDs([String])
    case duplicateSectionIDs([String])
    case invalidDimAfter(String)
    case invalidAlertTakeover(String)

    public var errorDescription: String? {
        switch self {
        case .missingDocument:
            return "Cannot enter Glance mode until the dashboard document has finished loading."
        case .compactWidthUnsupported:
            return "Glance mode is available only on regular-width iPad layouts."
        case .emptySectionID:
            return "Cannot enter Glance mode: glance.sections contains an empty section identifier."
        case .unknownSectionIDs(let ids):
            let formatted = ids.joined(separator: ", ")
            return "Cannot enter Glance mode: glance.sections references unknown section ID(s): \(formatted)."
        case .duplicateSectionIDs(let ids):
            let formatted = ids.joined(separator: ", ")
            return "Cannot enter Glance mode: glance.sections lists duplicate section ID(s): \(formatted)."
        case .invalidDimAfter(let rawValue):
            return
                "Cannot enter Glance mode: invalid glance.dim_after '\(rawValue)' "
                + "(expected 24-hour local time HH:MM)."
        case .invalidAlertTakeover(let rawValue):
            return
                "Cannot enter Glance mode: invalid glance.alert_takeover '\(rawValue)' "
                + "(expected none, info, warning, or critical)."
        }
    }
}

/// Validated, fail-closed Glance presentation plan derived from a ``DashboardDocument``.
public struct DashboardGlancePlan: Sendable, Hashable {
    public let dashboardID: String
    /// Selected section IDs in document order.
    public let orderedSectionIDs: [String]
    /// Allowlist set passed to ``DashboardStore`` and ``DashboardLayoutResolver``.
    public let visibleSectionIDs: Set<String>
    /// Optional local wall-clock threshold after which brightness and refresh cadence dim.
    public let dimAfter: DashboardLocalClockTime?
    /// Minimum alert severity triggering full-screen takeover (`.none` disables takeover).
    public let alertTakeover: DashboardAlertTakeoverLevel

    /// `true` when `alert_takeover` requires live `GET /v1/alerts` evidence during Glance.
    public var requiresAlertsEvidence: Bool {
        alertTakeover != .none
    }

    public init(
        dashboardID: String,
        orderedSectionIDs: [String],
        dimAfter: DashboardLocalClockTime?,
        alertTakeover: DashboardAlertTakeoverLevel
    ) {
        self.dashboardID = dashboardID
        self.orderedSectionIDs = orderedSectionIDs
        self.visibleSectionIDs = Set(orderedSectionIDs)
        self.dimAfter = dimAfter
        self.alertTakeover = alertTakeover
    }

    /// Validates `document`'s optional `glance` block fail-closed and builds a ``DashboardGlancePlan``.
    ///
    /// - Absent `glance` config allows Glance with all sections in document order, no dimming, and no takeover.
    /// - Non-empty `glance.sections` must reference existing unique section IDs and preserves document order.
    /// - Invalid `glance.sections`, `glance.dim_after`, or `glance.alert_takeover` (including corrupt raw JSON)
    ///   refuses Glance entry with a descriptive ``DashboardGlanceValidationError``.
    public static func validate(
        document: DashboardDocument
    ) -> Result<DashboardGlancePlan, DashboardGlanceValidationError> {
        if let rawError = validateRawGlanceFields(in: document.rawJSON) {
            return .failure(rawError)
        }

        let documentSectionIDs = document.sections.map(\.id)
        let documentSectionIDSet = Set(documentSectionIDs)

        guard let glance = document.glance else {
            return .success(
                DashboardGlancePlan(
                    dashboardID: document.dashboard,
                    orderedSectionIDs: documentSectionIDs,
                    dimAfter: nil,
                    alertTakeover: .none
                )
            )
        }

        let selectedOrderedIDs: [String]
        switch validateSections(
            configured: glance.sections,
            documentOrder: documentSectionIDs,
            documentSet: documentSectionIDSet
        ) {
        case .success(let ids):
            selectedOrderedIDs = ids
        case .failure(let error):
            return .failure(error)
        }

        let parsedDimAfter: DashboardLocalClockTime?
        if let rawDimAfter = glance.dimAfter, !rawDimAfter.isEmpty {
            guard let parsed = DashboardLocalClockTime.parse(rawDimAfter) else {
                return .failure(.invalidDimAfter(rawDimAfter))
            }
            parsedDimAfter = parsed
        } else {
            parsedDimAfter = nil
        }

        return .success(
            DashboardGlancePlan(
                dashboardID: document.dashboard,
                orderedSectionIDs: selectedOrderedIDs,
                dimAfter: parsedDimAfter,
                alertTakeover: glance.alertTakeover ?? .none
            )
        )
    }

    private static func validateSections(
        configured: [String],
        documentOrder: [String],
        documentSet: Set<String>
    ) -> Result<[String], DashboardGlanceValidationError> {
        if configured.isEmpty {
            return .success(documentOrder)
        }

        var seen: Set<String> = []
        var duplicates: [String] = []
        var unknown: [String] = []

        for sectionID in configured {
            if sectionID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                return .failure(.emptySectionID)
            }
            if !documentSet.contains(sectionID) {
                if !unknown.contains(sectionID) {
                    unknown.append(sectionID)
                }
                continue
            }
            if !seen.insert(sectionID).inserted && !duplicates.contains(sectionID) {
                duplicates.append(sectionID)
            }
        }

        if !unknown.isEmpty {
            return .failure(.unknownSectionIDs(unknown))
        }
        if !duplicates.isEmpty {
            return .failure(.duplicateSectionIDs(duplicates))
        }

        // Preserve canonical document section order regardless of the order listed in glance.sections.
        let orderedSelection = documentOrder.filter { seen.contains($0) }
        return .success(orderedSelection)
    }

    /// Inspects lossless raw JSON bytes so corrupt local documents carrying invalid `alert_takeover`
    /// or `dim_after` values fail closed even when decoded or constructed with raw JSON preserved.
    private static func validateRawGlanceFields(in rawJSON: Data) -> DashboardGlanceValidationError? {
        guard !rawJSON.isEmpty,
            let root = try? JSONDecoder().decode(JSONValue.self, from: rawJSON),
            case .object(let documentObject) = root,
            let rawGlance = documentObject["glance"],
            rawGlance != .null
        else {
            return nil
        }

        guard case .object(let glanceObject) = rawGlance else {
            return .invalidAlertTakeover("glance block must be a JSON object")
        }

        if let rawTakeover = glanceObject["alert_takeover"], rawTakeover != .null {
            guard case .string(let rawString) = rawTakeover else {
                return .invalidAlertTakeover(String(describing: rawTakeover))
            }
            if !rawString.isEmpty {
                let trimmed = rawString.trimmingCharacters(in: .whitespacesAndNewlines)
                guard rawString == trimmed, DashboardAlertTakeoverLevel(rawValue: rawString) != nil else {
                    return .invalidAlertTakeover(rawString)
                }
            }
        }

        if let rawDimAfter = glanceObject["dim_after"], rawDimAfter != .null {
            guard case .string(let rawString) = rawDimAfter else {
                return .invalidDimAfter(String(describing: rawDimAfter))
            }
            if !rawString.isEmpty && DashboardLocalClockTime.parse(rawString) == nil {
                return .invalidDimAfter(rawString)
            }
        }

        return nil
    }
}

/// Explicit Glance session lifecycle states modeling brightness, cadence, and takeover transitions.
public enum DashboardGlanceLifecyclePhase: Sendable, Equatable {
    /// Glance mode is not active.
    case inactive
    /// Active wall display operating at normal brightness and board refresh cadence.
    case normal
    /// Active wall display after `dim_after` crossed: conservative brightness and dimmed cadence.
    case dimmed
    /// Full-screen alert takeover superseding the board while qualifying firing alerts remain active.
    case takeover(DashboardGlanceTakeoverSnapshot)
    /// App is inactive or backgrounded: brightness restored, dim timer cancelled, store suspended.
    case backgrounded
    /// Terminal transition cleaning up timers, brightness, and store overrides.
    case exiting
}

/// Categorized cause for terminating an active Glance session.
public enum DashboardGlanceExitReason: String, Sendable, Hashable {
    case userClose
    case keyboardEscape
    case backgroundTap
    case openAlertDetail
    case widgetNavigation
    case boardSwitch
    case serverSwitch
    case compactWidthTransition
    case documentInvalidated
    case viewTeardown
    case error
}
