// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Pure syntax highlighter and rune-span diagnostic decorator for dashboard formula expressions.
///
/// Uses `#238` ``DashboardFormulaParser`` and ``DashboardFormulaAnalysis`` only — never performs
/// client-side formula evaluation.
public enum DashboardFormulaSyntaxHighlighter: Sendable {
    /// Builds an ``AttributedString`` highlighting identifiers, numeric literals, operators,
    /// and underlining every `#238` diagnostic's Unicode-scalar span.
    public static func highlight(
        _ expression: String,
        analysis: DashboardFormulaAnalysis,
        symbols: DashboardFormulaSymbols
    ) -> AttributedString {
        var attributed = AttributedString(expression)
        guard !expression.isEmpty else {
            return attributed
        }

        if let parsed = analysis.parsedExpression {
            applyTokenColors(in: expression, parsed: parsed, symbols: symbols, to: &attributed)
        }

        for diagnostic in analysis.diagnostics {
            guard let stringRange = diagnostic.stringRange(in: expression),
                let attributedRange = Range(stringRange, in: attributed)
            else {
                continue
            }
            attributed[attributedRange].underlineStyle = .single
            attributed[attributedRange].underlineColor = .systemRed
            attributed[attributedRange].foregroundColor = ObserveColors.severityCritical
        }
        return attributed
    }

    /// Extracts the active identifier prefix at the end of `expression` for completion filtering.
    public static func trailingCompletionPrefix(in expression: String) -> String {
        let bytes = Array(expression.utf8)
        guard !bytes.isEmpty else { return "" }
        var start = bytes.count
        while start > 0 {
            let byte = bytes[start - 1]
            let isContinue =
                (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "z"))
                || (byte >= UInt8(ascii: "A") && byte <= UInt8(ascii: "Z"))
                || (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
                || byte == UInt8(ascii: "_")
            if !isContinue {
                break
            }
            start -= 1
        }
        guard start < bytes.count else { return "" }
        let first = bytes[start]
        let isStart =
            (first >= UInt8(ascii: "a") && first <= UInt8(ascii: "z"))
            || (first >= UInt8(ascii: "A") && first <= UInt8(ascii: "Z"))
            || first == UInt8(ascii: "_")
        guard isStart else { return "" }
        return String(bytes: bytes[start..<bytes.count], encoding: .utf8) ?? ""
    }

    /// Inserts `candidateName` by replacing any active trailing identifier prefix or appending
    /// cleanly with spacing if needed.
    public static func applyCompletion(
        _ candidateName: String,
        to expression: String
    ) -> String {
        let prefix = trailingCompletionPrefix(in: expression)
        if !prefix.isEmpty {
            let trimmedEnd = expression.dropLast(prefix.count)
            return String(trimmedEnd) + candidateName
        }
        if expression.isEmpty || expression.last == " " || expression.last == "(" {
            return expression + candidateName
        }
        return expression + " " + candidateName
    }

    private static func applyTokenColors(
        in expression: String,
        parsed: DashboardFormulaExpression,
        symbols: DashboardFormulaSymbols,
        to attributed: inout AttributedString
    ) {
        for occurrence in parsed.identifierOccurrences {
            guard let stringRange = occurrence.span.stringRange(in: expression),
                let attributedRange = Range(stringRange, in: attributed)
            else {
                continue
            }
            if symbols.queries.contains(occurrence.name) {
                attributed[attributedRange].foregroundColor = ObserveColors.accentText
            } else if symbols.formulas[occurrence.name] != nil {
                attributed[attributedRange].foregroundColor = ObserveColors.severityHealthy
            } else {
                attributed[attributedRange].foregroundColor = ObserveColors.severityCritical
            }
        }
    }
}

/// Reusable SwiftUI formula authoring control with `#238` debounced live analysis, syntax/span
/// highlighting, cycle-safe completions, dependency/cycle summaries, and clear Local Hint vs.
/// Server Validation provenance.
@MainActor
public struct DashboardFormulaEditorView: View {
    public let label: String
    public let expression: String
    public let symbols: DashboardFormulaSymbols
    public let editingFormulaName: String?
    public let serverDiagnostics: [DashboardInspectorDiagnostic]
    public let isHighlighted: Bool
    public let onCommitExpression: (String) -> Void

    @State private var draftExpression: String
    @State private var liveAnalysis: DashboardFormulaAnalysis
    @State private var completions: [DashboardFormulaCompletionCandidate]
    @State private var analyzer = DashboardFormulaLiveAnalyzer()
    @State private var analysisTask: Task<Void, Never>?

    public init(
        label: String = "Formula Expression",
        expression: String,
        symbols: DashboardFormulaSymbols,
        editingFormulaName: String? = nil,
        serverDiagnostics: [DashboardInspectorDiagnostic] = [],
        isHighlighted: Bool = false,
        onCommitExpression: @escaping (String) -> Void
    ) {
        self.label = label
        self.expression = expression
        self.symbols = symbols
        self.editingFormulaName = editingFormulaName
        self.serverDiagnostics = serverDiagnostics
        self.isHighlighted = isHighlighted
        self.onCommitExpression = onCommitExpression
        let initialAnalysis = DashboardFormulaLinter.analyze(
            expression,
            symbols: symbols,
            editingFormulaName: editingFormulaName
        )
        let prefix = DashboardFormulaSyntaxHighlighter.trailingCompletionPrefix(in: expression)
        let initialCompletions = DashboardFormulaLinter.completionCandidates(
            symbols: symbols,
            editingFormulaName: editingFormulaName,
            prefix: prefix
        )
        _draftExpression = State(initialValue: expression)
        _liveAnalysis = State(initialValue: initialAnalysis)
        _completions = State(initialValue: initialCompletions)
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            formulaInputField

            if !draftExpression.isEmpty {
                syntaxPreview
            }

            if !completions.isEmpty {
                completionStrip
            }

            dependencyAndCycleSummary

            diagnosticsSection
        }
        .padding(isHighlighted ? ObserveSpacing.xs : 0)
        .background(
            isHighlighted ? ObserveColors.severityCriticalSurface : Color.clear,
            in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(isHighlighted ? ObserveColors.severityCriticalBorder : Color.clear, lineWidth: 1.5)
        )
        .onDisappear {
            analysisTask?.cancel()
            analysisTask = nil
        }
    }

    private var syntaxPreview: some View {
        let highlighted = DashboardFormulaSyntaxHighlighter.highlight(
            draftExpression,
            analysis: liveAnalysis,
            symbols: symbols
        )
        return VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text("Syntax preview")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textTertiary)
            Text(highlighted)
                .font(ObserveTypography.code)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(ObserveSpacing.xs)
                .background(ObserveColors.surfaceRecessed, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
                .accessibilityLabel("Formula syntax preview: \(draftExpression)")
        }
    }

    private var completionStrip: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text("Insert query or formula")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textTertiary)

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: ObserveSpacing.xs) {
                    ForEach(completions) { candidate in
                        Button {
                            let updated = DashboardFormulaSyntaxHighlighter.applyCompletion(
                                candidate.name,
                                to: draftExpression
                            )
                            draftExpression = updated
                        } label: {
                            HStack(spacing: ObserveSpacing.xxs) {
                                Text(candidate.kind == .query ? "Q" : "F")
                                    .font(ObserveTypography.microLabel)
                                    .foregroundStyle(
                                        candidate.kind == .query
                                            ? ObserveColors.accentText
                                            : ObserveColors.severityHealthy
                                    )
                                Text(candidate.name)
                                    .font(ObserveTypography.code)
                                    .foregroundStyle(ObserveColors.textPrimary)
                            }
                            .padding(.horizontal, ObserveSpacing.sm)
                            .padding(.vertical, ObserveSpacing.xs)
                            .background(
                                ObserveColors.surfaceControl,
                                in: Capsule()
                            )
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(
                            "Insert \(candidate.kind == .query ? "query" : "formula") \(candidate.name)"
                        )
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var dependencyAndCycleSummary: some View {
        let cyclePaths = liveAnalysis.diagnostics.compactMap(\.cyclePath)
        if !cyclePaths.isEmpty {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                ForEach(Array(cyclePaths.enumerated()), id: \.offset) { _, path in
                    Text("Cycle: \(path.joined(separator: " -> "))")
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.severityCritical)
                }
            }
            .padding(ObserveSpacing.xs)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                ObserveColors.severityCriticalSurface,
                in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
            )
        }

        let hasDependencies =
            !liveAnalysis.directQueryReferences.isEmpty
            || !liveAnalysis.directFormulaReferences.isEmpty
            || !liveAnalysis.resolvedLeafQueries.isEmpty
        if hasDependencies {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                if !liveAnalysis.directQueryReferences.isEmpty {
                    Text("Queries: \(liveAnalysis.directQueryReferences.joined(separator: ", "))")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                if !liveAnalysis.directFormulaReferences.isEmpty {
                    Text("Formulas: \(liveAnalysis.directFormulaReferences.joined(separator: ", "))")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                if !liveAnalysis.resolvedLeafQueries.isEmpty {
                    Text("Leaf queries: \(liveAnalysis.resolvedLeafQueries.joined(separator: ", "))")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }
        }
    }

    @ViewBuilder
    private var diagnosticsSection: some View {
        let localDiagnostics = liveAnalysis.diagnostics.map { diagnostic in
            let locationSuffix =
                diagnostic.span.map { " (pos \($0.runeOffset))" } ?? ""
            return DashboardInspectorDiagnostic(
                source: .local,
                severity: .error,
                field: "formula",
                message: "\(diagnostic.message)\(locationSuffix)"
            )
        }

        if !serverDiagnostics.isEmpty {
            DashboardInspectorDiagnosticListView(diagnostics: serverDiagnostics)
        }

        if !localDiagnostics.isEmpty {
            DashboardInspectorDiagnosticListView(diagnostics: localDiagnostics)
        } else if serverDiagnostics.isEmpty && !draftExpression.isEmpty {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "checkmark.circle")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.severityHealthy)
                    .accessibilityHidden(true)
                Text("Local syntax check passed — server dry-run validates final acceptance.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .combine)
        }
    }

    private func scheduleLiveAnalysis(for text: String) {
        analysisTask?.cancel()
        let currentSymbols = symbols
        let currentEditingName = editingFormulaName
        let prefix = DashboardFormulaSyntaxHighlighter.trailingCompletionPrefix(in: text)
        let currentAnalyzer = analyzer

        analysisTask = Task {
            if let snapshot = await currentAnalyzer.analyzeDebounced(
                expressionText: text,
                symbols: currentSymbols,
                editingFormulaName: currentEditingName,
                completionPrefix: prefix
            ) {
                await MainActor.run {
                    self.liveAnalysis = snapshot.analysis
                    self.completions = snapshot.completions
                }
            }
        }
    }
}

extension DashboardFormulaEditorView {
    private var formulaInputField: some View {
        Group {
            #if canImport(AppKit) && !canImport(UIKit)
                ObserveASCIITextField(
                    placeholder: "e.g. errors / total * 100",
                    text: $draftExpression,
                    isMonospaced: true,
                    isMultiline: true,
                    fontSize: 12,
                    accessibilityLabelText: label,
                    accessibilityHintText: "Arithmetic expression referencing declared queries or formulas."
                )
                .frame(minHeight: 44)
            #else
                TextField("e.g. errors / total * 100", text: $draftExpression, axis: .vertical)
                    .lineLimit(2...5)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .observePlainTextEntry()
                    .accessibilityLabel(label)
                    .accessibilityHint("Arithmetic expression referencing declared queries or formulas.")
            #endif
        }
        .onChange(of: draftExpression) { _, newValue in
            onCommitExpression(newValue)
            scheduleLiveAnalysis(for: newValue)
        }
        .onChange(of: expression) { _, externalValue in
            if externalValue != draftExpression {
                draftExpression = externalValue
                scheduleLiveAnalysis(for: externalValue)
            }
        }
        .onChange(of: symbols) { _, _ in
            scheduleLiveAnalysis(for: draftExpression)
        }
    }
}
