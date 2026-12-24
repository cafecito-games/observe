// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Cancellation-safe, debounced local formula analyzer for live editor diagnostics without network calls.
///
/// Each submitted edit supersedes any prior pending debounce wait so rapid keystrokes only emit
/// the latest local ``DashboardFormulaAnalysis`` and legal ``DashboardFormulaCompletionCandidate`` list.
public actor DashboardFormulaLiveAnalyzer {
    /// Snapshot returned after a debounced local formula analysis completes.
    public struct Snapshot: Sendable, Hashable {
        public let analysis: DashboardFormulaAnalysis
        public let completions: [DashboardFormulaCompletionCandidate]

        public init(
            analysis: DashboardFormulaAnalysis,
            completions: [DashboardFormulaCompletionCandidate]
        ) {
            self.analysis = analysis
            self.completions = completions
        }
    }

    public typealias DebounceSleep = @Sendable (Duration) async throws -> Void

    /// Default debounce interval applied while typing in a formula editor.
    public static let defaultDebounceInterval: Duration = .milliseconds(150)

    private let debounceInterval: Duration
    private let sleep: DebounceSleep
    private var latestGeneration: UInt64 = 0

    public init(
        debounceInterval: Duration = DashboardFormulaLiveAnalyzer.defaultDebounceInterval,
        sleep: @escaping DebounceSleep = { duration in try await Task.sleep(for: duration) }
    ) {
        self.debounceInterval = debounceInterval
        self.sleep = sleep
    }

    /// Runs a debounced local formula analysis and completion lookup.
    ///
    /// Returns `nil` when superseded by a newer call or when the caller's task is cancelled.
    /// Never performs network I/O or telemetry evaluation.
    public func analyzeDebounced(
        expressionText: String,
        symbols: DashboardFormulaSymbols,
        editingFormulaName: String? = nil,
        completionPrefix: String = ""
    ) async -> Snapshot? {
        latestGeneration &+= 1
        let generation = latestGeneration

        if debounceInterval > .zero {
            do {
                try await sleep(debounceInterval)
            } catch {
                return nil
            }
        }

        if Task.isCancelled || generation != latestGeneration {
            return nil
        }

        let analysis = DashboardFormulaLinter.analyze(
            expressionText,
            symbols: symbols,
            editingFormulaName: editingFormulaName
        )
        let completions = DashboardFormulaLinter.completionCandidates(
            symbols: symbols,
            editingFormulaName: editingFormulaName,
            prefix: completionPrefix
        )

        if Task.isCancelled || generation != latestGeneration {
            return nil
        }

        return Snapshot(analysis: analysis, completions: completions)
    }

    /// Cancels any pending debounced analyses by advancing the generation counter.
    public func invalidatePending() {
        latestGeneration &+= 1
    }
}
