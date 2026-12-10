// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Distinguishes local YAML/schema/formula diagnostics from authoritative server dry-run findings.
public enum DashboardPasteFindingSource: String, Sendable, Hashable, CaseIterable {
    /// Local YAML syntax, safety-limit, or shape error produced before decoding.
    case localYAML = "local_yaml"
    /// Local lossless dashboard decode or immutable storage-name identity error.
    case localSchema = "local_schema"
    /// Local formula parser, constant-folder, or reference-graph hint from `#238`.
    case localFormula = "local_formula"
    /// Authoritative server `dry_run` validation finding (HTTP 422).
    case serverValidation = "server_validation"

    /// Human-readable banner/badge label separating local checks from server validation.
    public var displayTitle: String {
        switch self {
        case .localYAML:
            return "Local YAML check"
        case .localSchema:
            return "Local dashboard structure check"
        case .localFormula:
            return "Local formula check"
        case .serverValidation:
            return "Server validation"
        }
    }

    /// Indicates whether this finding originated on-device rather than from the server.
    public var isLocal: Bool {
        self != .serverValidation
    }
}

/// One diagnostic finding surfaced during atomic Paste YAML validation.
///
/// Descriptions never echo raw pasted YAML content so sensitive filters and notes are never logged.
public struct DashboardPasteFinding: Sendable, Hashable, Identifiable {
    public let id: String
    public let source: DashboardPasteFindingSource
    public let locationLabel: String?
    public let line: Int?
    public let column: Int?
    public let field: String?
    public let message: String
    public let formulaSpan: DashboardFormulaSpan?

    public var formattedDescription: String {
        var prefixParts: [String] = []
        if let line, let column {
            prefixParts.append("line \(line), column \(column)")
        } else if let locationLabel, !locationLabel.isEmpty {
            prefixParts.append(locationLabel)
        }
        if let field, !field.isEmpty {
            prefixParts.append(field)
        }
        if prefixParts.isEmpty {
            return message
        }
        return "\(prefixParts.joined(separator: " • ")): \(message)"
    }

    public init(
        id: String? = nil,
        source: DashboardPasteFindingSource,
        locationLabel: String? = nil,
        line: Int? = nil,
        column: Int? = nil,
        field: String? = nil,
        message: String,
        formulaSpan: DashboardFormulaSpan? = nil
    ) {
        self.source = source
        self.locationLabel = locationLabel
        self.line = line
        self.column = column
        self.field = field
        self.message = message
        self.formulaSpan = formulaSpan
        self.id =
            id
            ?? "\(source.rawValue)|\(locationLabel ?? "")|\(line ?? 0)|\(column ?? 0)|\(field ?? "")|\(message)"
    }
}

extension DashboardPasteFinding: CustomStringConvertible, CustomDebugStringConvertible {
    public var description: String {
        "[\(source.displayTitle)] \(formattedDescription)"
    }

    public var debugDescription: String {
        "DashboardPasteFinding(source: \(source.rawValue), location: \(locationLabel ?? "none"), "
            + "line: \(line.map(String.init) ?? "none"), column: \(column.map(String.init) ?? "none"), "
            + "field: \(field ?? "none"))"
    }
}

/// Server-validated Paste YAML candidate ready for explicit atomic Replace confirmation.
///
/// Retains the lossless submitted JSON bytes under the current server dry-run response contract
/// without mutating the active ``DashboardEditSession``.
public struct DashboardPasteValidatedCandidate: Sendable, Hashable {
    public let pastedText: String
    public let canonicalJSON: Data
    public let document: DashboardDocument
    public let dryRunOutcome: DashboardSubmissionOutcome
    public let validatedBaselineRevision: Int64?

    public init(
        pastedText: String,
        canonicalJSON: Data,
        document: DashboardDocument,
        dryRunOutcome: DashboardSubmissionOutcome,
        validatedBaselineRevision: Int64?
    ) {
        self.pastedText = pastedText
        self.canonicalJSON = canonicalJSON
        self.document = document
        self.dryRunOutcome = dryRunOutcome
        self.validatedBaselineRevision = validatedBaselineRevision
    }
}

extension DashboardPasteValidatedCandidate: CustomStringConvertible, CustomDebugStringConvertible {
    public var description: String {
        "DashboardPasteValidatedCandidate(dashboard: \(document.dashboard), "
            + "pastedBytes: \(pastedText.utf8.count), canonicalBytes: \(canonicalJSON.count), "
            + "dryRunRevision: \(dryRunOutcome.revision))"
    }

    public var debugDescription: String {
        description
    }
}

/// Lifecycle state machine for the atomic Paste YAML flow.
public enum DashboardPastePhase: Sendable, Hashable {
    case idle
    case validating
    case localFailure(source: DashboardPasteFindingSource, summary: String, findings: [DashboardPasteFinding])
    case serverValidationFailure(summary: String, findings: [DashboardPasteFinding])
    case serverConflict(DashboardConflictMetadata)
    case serverAuthFailure(message: String, requiresReenrollment: Bool)
    case serverConnectivityFailure(message: String)
    case serverFailure(message: String)
    case validated(DashboardPasteValidatedCandidate)

    /// Returns the validated candidate when the phase is `.validated`.
    public var validatedCandidate: DashboardPasteValidatedCandidate? {
        if case .validated(let candidate) = self {
            return candidate
        }
        return nil
    }

    /// Returns all structured findings when in a local or server validation failure phase.
    public var findings: [DashboardPasteFinding] {
        switch self {
        case .localFailure(_, _, let findings), .serverValidationFailure(_, let findings):
            return findings
        default:
            return []
        }
    }

    /// Indicates whether a dry-run validation request is currently in flight.
    public var isValidating: Bool {
        if case .validating = self {
            return true
        }
        return false
    }
}
