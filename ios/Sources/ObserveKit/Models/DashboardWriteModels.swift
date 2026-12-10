// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Validates Observe dashboard storage names against the server contract (`^[a-z0-9][a-z0-9_-]{0,63}$`).
public enum DashboardNameValidator: Sendable {
    /// Reports whether `name` is a valid dashboard storage identifier.
    public static func isValid(_ name: String) -> Bool {
        let bytes = Array(name.utf8)
        guard !bytes.isEmpty, bytes.count <= 64 else {
            return false
        }
        guard isLowercaseAlphanumeric(bytes[0]) else {
            return false
        }
        for byte in bytes.dropFirst() {
            guard isLowercaseAlphanumeric(byte) || byte == UInt8(ascii: "_") || byte == UInt8(ascii: "-") else {
                return false
            }
        }
        return true
    }

    private static func isLowercaseAlphanumeric(_ byte: UInt8) -> Bool {
        (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "z"))
            || (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
    }
}

/// Explicit authoring intent for a dashboard dry-run or publish submission.
///
/// Use ``create`` when publishing a brand-new dashboard (`revision == nil`), and
/// ``update(baselineRevision:)`` when modifying an existing published dashboard so a missing or
/// non-positive baseline revision fails closed before any network request is sent.
public enum DashboardSubmissionIntent: Sendable, Hashable {
    case create
    case update(baselineRevision: Int64?)
}

/// Identifies one widget added, removed, or modified in a dashboard structural diff.
public struct DashboardWidgetChange: Sendable, Hashable {
    public let section: String
    public let row: Int
    public let widget: Int
    public let type: String?
    public let title: String?

    public init(
        section: String,
        row: Int,
        widget: Int,
        type: String? = nil,
        title: String? = nil
    ) {
        self.section = section
        self.row = row
        self.widget = widget
        self.type = type
        self.title = title
    }
}

/// Structural diff of section and widget additions, removals, and modifications returned by
/// `PUT /v1/dashboards/{name}` (both dry-run preview and persisted publish).
public struct DashboardDiff: Sendable, Hashable {
    public let sectionsAdded: [String]
    public let sectionsRemoved: [String]
    public let widgetsAdded: [DashboardWidgetChange]
    public let widgetsRemoved: [DashboardWidgetChange]
    public let widgetsChanged: [DashboardWidgetChange]

    /// Reports whether the diff contains no structural section or widget changes.
    public var isEmpty: Bool {
        sectionsAdded.isEmpty
            && sectionsRemoved.isEmpty
            && widgetsAdded.isEmpty
            && widgetsRemoved.isEmpty
            && widgetsChanged.isEmpty
    }

    public init(
        sectionsAdded: [String] = [],
        sectionsRemoved: [String] = [],
        widgetsAdded: [DashboardWidgetChange] = [],
        widgetsRemoved: [DashboardWidgetChange] = [],
        widgetsChanged: [DashboardWidgetChange] = []
    ) {
        self.sectionsAdded = sectionsAdded
        self.sectionsRemoved = sectionsRemoved
        self.widgetsAdded = widgetsAdded
        self.widgetsRemoved = widgetsRemoved
        self.widgetsChanged = widgetsChanged
    }
}

/// Outcome returned by `PUT /v1/dashboards/{name}` for either a dry-run preview or a persisted publish.
///
/// Note that a publish response carries metadata and the computed ``diff``, not the migrated stored
/// document; callers should refetch the full ``DashboardRecord`` before replacing a published baseline.
public struct DashboardSubmissionOutcome: Sendable, Hashable {
    public let name: String
    public let revision: Int64
    public let isDryRun: Bool
    public let createdAt: Date
    public let updatedAt: Date
    public let updatedBy: String
    public let diff: DashboardDiff

    public init(
        name: String,
        revision: Int64,
        isDryRun: Bool,
        createdAt: Date,
        updatedAt: Date,
        updatedBy: String,
        diff: DashboardDiff
    ) {
        self.name = name
        self.revision = revision
        self.isDryRun = isDryRun
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.updatedBy = updatedBy
        self.diff = diff
    }
}

/// Confirmation returned by `DELETE /v1/dashboards/{name}`.
public struct DashboardDeleteConfirmation: Sendable, Hashable {
    public let name: String
    public let deleted: Bool

    public init(name: String, deleted: Bool = true) {
        self.name = name
        self.deleted = deleted
    }
}

/// One structured validation finding returned by the server on HTTP `422 Unprocessable Entity`.
public struct DashboardValidationFinding: Sendable, Hashable {
    public let sectionID: String?
    public let rowIndex: Int?
    public let widgetIndex: Int?
    public let field: String?
    public let message: String

    /// Human-readable location-qualified description matching `sdk/go/client`'s `DashboardValidationIssue.String()`.
    public var formattedDescription: String {
        var locationParts: [String] = []
        if let sectionID, !sectionID.isEmpty {
            locationParts.append("section \"\(sectionID)\"")
        }
        if let rowIndex {
            locationParts.append("row \(rowIndex)")
        }
        if let widgetIndex {
            locationParts.append("widget \(widgetIndex)")
        }
        let prefix = locationParts.joined(separator: " ")
        let nonEmptyField = field?.isEmpty == false ? field : nil
        switch (prefix.isEmpty, nonEmptyField) {
        case (false, let resolvedField?):
            return "\(prefix) (\(resolvedField)): \(message)"
        case (false, nil):
            return "\(prefix): \(message)"
        case (true, let resolvedField?):
            return "\(resolvedField): \(message)"
        case (true, nil):
            return message
        }
    }

    public init(
        sectionID: String? = nil,
        rowIndex: Int? = nil,
        widgetIndex: Int? = nil,
        field: String? = nil,
        message: String
    ) {
        self.sectionID = sectionID
        self.rowIndex = rowIndex
        self.widgetIndex = widgetIndex
        self.field = field
        self.message = message
    }
}

/// Structured optimistic-concurrency conflict metadata returned on HTTP `409 Conflict`.
public struct DashboardConflictMetadata: Sendable, Hashable {
    public let message: String?
    public let currentRevision: Int64
    public let updatedAt: Date?
    public let updatedBy: String?

    public init(
        message: String? = nil,
        currentRevision: Int64,
        updatedAt: Date? = nil,
        updatedBy: String? = nil
    ) {
        self.message = message
        self.currentRevision = currentRevision
        self.updatedAt = updatedAt
        self.updatedBy = updatedBy
    }
}

/// Structured server-side validation failure returned on HTTP `422 Unprocessable Entity`.
public struct DashboardValidationFailure: Sendable, Hashable {
    public let message: String?
    public let findings: [DashboardValidationFinding]

    public init(message: String? = nil, findings: [DashboardValidationFinding]) {
        self.message = message
        self.findings = findings
    }
}
