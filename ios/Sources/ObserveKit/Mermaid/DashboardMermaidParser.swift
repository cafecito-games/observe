// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Pure, stateless, fail-closed Mermaid parser matching Go `sdk/go/dashboard/mermaid`.
public enum DashboardMermaidParser {
    /// Detects the Mermaid diagram syntax and matched header keyword from `source`.
    public static func detect(_ source: String) throws -> (syntax: DashboardMermaidSyntax, headerKeyword: String) {
        let prep = try MermaidPreprocessor.preprocess(source, limits: .default)
        let detected = try MermaidPreprocessor.detect(from: prep)
        return (detected.syntax, detected.keyword)
    }

    /// Parses a Mermaid diagram into a typed `DashboardMermaidDocument` and stable `DashboardMermaidTargetInventory`.
    public static func parse(
        _ source: String,
        options: DashboardMermaidOptions = .default
    ) throws -> DashboardMermaidDocument {
        let limits = options.limits.clampedToDefaults()
        let prep = try MermaidPreprocessor.preprocess(source, limits: limits)
        let detected = try MermaidPreprocessor.detect(from: prep)
        return try parseDetected(prep: prep, detected: detected, limits: limits)
    }

    private static func parseDetected(
        prep: MermaidPreprocessedSource,
        detected: MermaidDetectedHeader,
        limits: DashboardMermaidLimits
    ) throws -> DashboardMermaidDocument {
        switch detected.syntax {
        case .flowchart:
            try MermaidPreprocessor.checkNoObserveIDComments(prep)
            let (model, targets) = try MermaidFlowchartParser.parse(
                prep: prep, headerEnd: detected.headerEnd, limits: limits)
            return DashboardMermaidDocument(
                syntax: .flowchart, headerKeyword: detected.keyword, flowchart: model, targets: targets)
        case .architecture:
            try MermaidPreprocessor.checkNoObserveIDComments(prep)
            let (model, targets) = try MermaidArchitectureParser.parse(
                prep: prep, headerEnd: detected.headerEnd, limits: limits)
            return DashboardMermaidDocument(
                syntax: .architecture, headerKeyword: detected.keyword, architecture: model, targets: targets)
        case .sequence:
            let (model, targets) = try MermaidSequenceParser.parse(
                prep: prep, headerEnd: detected.headerEnd, limits: limits)
            return DashboardMermaidDocument(
                syntax: .sequence, headerKeyword: detected.keyword, sequence: model, targets: targets)
        case .state:
            try MermaidPreprocessor.checkNoObserveIDComments(prep)
            let (model, targets) = try MermaidStateParser.parse(
                prep: prep, headerEnd: detected.headerEnd, limits: limits)
            return DashboardMermaidDocument(
                syntax: .state, headerKeyword: detected.keyword, state: model, targets: targets)
        }
    }
}
