// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Bindable Mermaid element category matching Go `mermaid.TargetKind`.
public enum DashboardMermaidTargetKind: String, Sendable, Hashable, CaseIterable, Codable {
    case node
    case edge
    case service
    case group
    case connection
    case participant
    case message
    case state
    case transition
}

/// A uniquely addressable, bindable diagram element.
public struct DashboardMermaidTarget: Sendable, Equatable, Hashable, Codable {
    public let id: String
    public let kind: DashboardMermaidTargetKind
    public let span: DashboardMermaidSpan

    public init(id: String, kind: DashboardMermaidTargetKind, span: DashboardMermaidSpan) {
        self.id = id
        self.kind = kind
        self.span = span
    }
}

/// A selector produced by two or more edges or transitions that cannot be unambiguously bound.
public struct DashboardMermaidAmbiguousTarget: Sendable, Equatable, Hashable, Codable {
    public let id: String
    public let kind: DashboardMermaidTargetKind
    public let spans: [DashboardMermaidSpan]

    public init(id: String, kind: DashboardMermaidTargetKind, spans: [DashboardMermaidSpan]) {
        self.id = id
        self.kind = kind
        self.spans = spans
    }
}

/// Deterministic bindable and ambiguous target inventory extracted from a parsed Mermaid diagram.
public struct DashboardMermaidTargetInventory: Sendable, Equatable, Hashable, Codable {
    public let bindable: [DashboardMermaidTarget]
    public let ambiguous: [DashboardMermaidAmbiguousTarget]

    public init(
        bindable: [DashboardMermaidTarget] = [],
        ambiguous: [DashboardMermaidAmbiguousTarget] = []
    ) {
        self.bindable = bindable
        self.ambiguous = ambiguous
    }

    public func lookup(_ id: String) -> DashboardMermaidTarget? {
        bindable.first { $0.id == id }
    }

    public func isAmbiguous(_ id: String) -> DashboardMermaidAmbiguousTarget? {
        ambiguous.first { $0.id == id }
    }
}

internal struct MermaidTargetBuilder {
    private struct Record {
        let id: String
        let kind: DashboardMermaidTargetKind
        var spans: [DashboardMermaidSpan]
        let sequence: Int
    }

    private var entries: [Record] = []
    private var indexByID: [String: Int] = [:]
    private var sequence = 0

    mutating func addUnique(
        id: String,
        kind: DashboardMermaidTargetKind,
        span: DashboardMermaidSpan
    ) throws {
        if let existingIndex = indexByID[id] {
            let existing = entries[existingIndex]
            throw DashboardMermaidDiagnostic(
                kind: .duplicateTargetID,
                message: "duplicate target ID \"\(id)\" (already declared as \(existing.kind.rawValue))",
                span: span,
                token: id
            )
        }
        indexByID[id] = entries.count
        entries.append(Record(id: id, kind: kind, spans: [span], sequence: sequence))
        sequence += 1
    }

    mutating func addSelectable(
        id: String,
        kind: DashboardMermaidTargetKind,
        span: DashboardMermaidSpan
    ) throws {
        if let existingIndex = indexByID[id] {
            if entries[existingIndex].kind != kind {
                throw DashboardMermaidDiagnostic(
                    kind: .duplicateTargetID,
                    message: "target ID \"\(id)\" collides with existing \(entries[existingIndex].kind.rawValue)",
                    span: span,
                    token: id
                )
            }
            entries[existingIndex].spans.append(span)
            return
        }
        indexByID[id] = entries.count
        entries.append(Record(id: id, kind: kind, spans: [span], sequence: sequence))
        sequence += 1
    }

    func build() -> DashboardMermaidTargetInventory {
        let ordered = entries.sorted { left, right in
            if left.spans[0].startOffset != right.spans[0].startOffset {
                return left.spans[0].startOffset < right.spans[0].startOffset
            }
            return left.sequence < right.sequence
        }
        var bindable: [DashboardMermaidTarget] = []
        var ambiguous: [DashboardMermaidAmbiguousTarget] = []
        for record in ordered {
            if record.spans.count == 1 {
                bindable.append(
                    DashboardMermaidTarget(id: record.id, kind: record.kind, span: record.spans[0])
                )
            } else {
                ambiguous.append(
                    DashboardMermaidAmbiguousTarget(id: record.id, kind: record.kind, spans: record.spans)
                )
            }
        }
        return DashboardMermaidTargetInventory(bindable: bindable, ambiguous: ambiguous)
    }
}
