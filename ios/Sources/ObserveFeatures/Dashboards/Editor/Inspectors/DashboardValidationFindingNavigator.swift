// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// Focus target identifying the exact control inside an inspector corresponding to a server
/// ``DashboardValidationFinding``, with raw field-path fallback when unrepresented.
public enum DashboardInspectorFieldTarget: Sendable, Hashable {
    case boardField(String)
    case glanceField(String)
    case variableField(id: UUID, field: String)
    case namedQueryField(id: UUID, field: String)
    case namedFormulaField(id: UUID, field: String)
    case sectionField(id: UUID, field: String)
    case rowField(id: UUID, field: String)
    case widgetField(id: UUID, field: DashboardWidgetField)
    case rawFallback(selection: DashboardEditSelection, rawFieldPath: String)

    public var selection: DashboardEditSelection {
        switch self {
        case .boardField, .glanceField:
            return .board
        case .variableField(let id, _):
            return .variable(id)
        case .namedQueryField(let id, _):
            return .namedQuery(id)
        case .namedFormulaField(let id, _):
            return .namedFormula(id)
        case .sectionField(let id, _):
            return .section(id)
        case .rowField(let id, _):
            return .row(id)
        case .widgetField(let id, _):
            return .widget(id)
        case .rawFallback(let selection, _):
            return selection
        }
    }

    public var rawFieldKey: String {
        switch self {
        case .boardField(let field): return field
        case .glanceField(let field): return "glance.\(field)"
        case .variableField(_, let field): return field
        case .namedQueryField(_, let field): return field
        case .namedFormulaField(_, let field): return field
        case .sectionField(_, let field): return field
        case .rowField(_, let field): return field
        case .widgetField(_, let field): return field.rawValue
        case .rawFallback(_, let rawFieldPath): return rawFieldPath
        }
    }
}

/// One `#240` ``DashboardValidationFinding`` resolved against the active ``DashboardDocumentDraft``.
public struct DashboardMappedValidationFinding: Sendable, Hashable, Identifiable {
    public let id: String
    public let index: Int
    public let finding: DashboardValidationFinding
    public let target: DashboardInspectorFieldTarget
    public let isRepresentedByControl: Bool

    public var selection: DashboardEditSelection { target.selection }

    public init(
        index: Int,
        finding: DashboardValidationFinding,
        target: DashboardInspectorFieldTarget,
        isRepresentedByControl: Bool
    ) {
        self.index = index
        self.finding = finding
        self.target = target
        self.isRepresentedByControl = isRepresentedByControl
        self.id = "\(index):\(finding.formattedDescription)"
    }
}

/// `@MainActor @Observable` controller that retains `#240` server dry-run findings, maps them to
/// inspector controls, and provides deterministic next/previous error navigation.
@MainActor
@Observable
public final class DashboardValidationFindingNavigator {
    public private(set) var rawFindings: [DashboardValidationFinding] = []
    public private(set) var mappedFindings: [DashboardMappedValidationFinding] = []
    public private(set) var currentIndex: Int?

    public var currentFinding: DashboardMappedValidationFinding? {
        guard let currentIndex, mappedFindings.indices.contains(currentIndex) else {
            return nil
        }
        return mappedFindings[currentIndex]
    }

    public var focusedTarget: DashboardInspectorFieldTarget? { currentFinding?.target }
    public var hasFindings: Bool { !mappedFindings.isEmpty }

    public var statusSummary: String? {
        guard let currentIndex, !mappedFindings.isEmpty else { return nil }
        return "Error \(currentIndex + 1) of \(mappedFindings.count)"
    }

    public init() {}

    /// Installs authoritative `#240` server dry-run findings and optionally selects the first finding.
    public func setFindings(
        _ findings: [DashboardValidationFinding],
        in session: DashboardEditSession,
        selectFirst: Bool = true
    ) {
        rawFindings = findings
        mappedFindings = DashboardValidationFindingMapper.mapAll(findings, in: session.draft)
        if mappedFindings.isEmpty {
            currentIndex = nil
            return
        }
        if selectFirst {
            selectFinding(at: 0, in: session)
        } else {
            currentIndex = 0
        }
    }

    /// Re-resolves stored findings after edits without clearing server errors until next dry-run.
    public func refreshMappings(against draft: DashboardDocumentDraft) {
        mappedFindings = DashboardValidationFindingMapper.mapAll(rawFindings, in: draft)
        if mappedFindings.isEmpty {
            currentIndex = nil
        } else if let current = currentIndex, !mappedFindings.indices.contains(current) {
            currentIndex = 0
        }
    }

    public func clear() {
        rawFindings = []
        mappedFindings = []
        currentIndex = nil
    }

    @discardableResult
    public func navigateNext(in session: DashboardEditSession) -> DashboardMappedValidationFinding? {
        guard !mappedFindings.isEmpty else { return nil }
        let nextIndex = currentIndex.map { ($0 + 1) % mappedFindings.count } ?? 0
        return selectFinding(at: nextIndex, in: session)
    }

    @discardableResult
    public func navigatePrevious(in session: DashboardEditSession) -> DashboardMappedValidationFinding? {
        guard !mappedFindings.isEmpty else { return nil }
        let previousIndex =
            currentIndex.map { ($0 - 1 + mappedFindings.count) % mappedFindings.count }
            ?? (mappedFindings.count - 1)
        return selectFinding(at: previousIndex, in: session)
    }

    @discardableResult
    public func selectFinding(
        at index: Int,
        in session: DashboardEditSession
    ) -> DashboardMappedValidationFinding? {
        guard mappedFindings.indices.contains(index) else { return nil }
        currentIndex = index
        let mapped = mappedFindings[index]
        if session.isSelectionValid(mapped.selection) {
            try? session.select(mapped.selection)
        }
        return mapped
    }

    public func serverDiagnostics(for selection: DashboardEditSelection) -> [DashboardInspectorDiagnostic] {
        mappedFindings
            .filter { $0.selection == selection }
            .map { mapped in
                DashboardInspectorDiagnostic(
                    source: .server,
                    severity: .error,
                    field: mapped.target.rawFieldKey,
                    message: mapped.finding.message
                )
            }
    }
}
