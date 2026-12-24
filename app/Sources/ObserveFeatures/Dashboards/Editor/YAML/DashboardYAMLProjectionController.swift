// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation

/// Active authoring surface tab in iPad dashboard edit mode (`Board` canvas vs read-only `YAML`).
public enum DashboardEditTab: String, Sendable, Hashable, CaseIterable, Identifiable {
    case board
    case yaml

    public var id: String {
        rawValue
    }

    public var title: String {
        switch self {
        case .board:
            return "Board"
        case .yaml:
            return "YAML"
        }
    }
}

/// Pure result of projecting the active edit session's lossless JSON into read-only YAML.
///
/// Failures never emit partial YAML text so the Board tab remains usable while surfacing a clear
/// localized projection diagnostic.
public enum DashboardYAMLProjectionState: Sendable, Hashable {
    case projected(yaml: String, sourceCanonicalJSON: Data)
    case failed(message: String)

    public var yamlText: String? {
        if case .projected(let yaml, _) = self {
            return yaml
        }
        return nil
    }

    public var errorMessage: String? {
        if case .failed(let message) = self {
            return message
        }
        return nil
    }
}

/// `@MainActor @Observable` read-only Board/YAML tab projection controller backed by
/// ``DashboardEditSession``.
///
/// Automatically tracks live edits via Observation, projects the session's current lossless
/// canonical JSON deterministically without network access, exposes unsaved-change counts,
/// and supports copying without ever permitting direct YAML editing.
@MainActor
@Observable
public final class DashboardYAMLProjectionController {
    public typealias YAMLProjector = @Sendable (Data) throws -> String
    public typealias ClipboardWriter = @MainActor (String) -> Void

    private let session: DashboardEditSession
    @ObservationIgnored private let projector: YAMLProjector
    @ObservationIgnored private let clipboardWriter: ClipboardWriter

    @ObservationIgnored private var cachedCanonicalJSON: Data?
    @ObservationIgnored private var cachedProjection: DashboardYAMLProjectionState?

    /// Whether the most recent copy action succeeded (for transient UI confirmation).
    public private(set) var didRecentlyCopy: Bool = false

    /// Whether the active edit session has unsaved modifications relative to its baseline.
    public var isDirty: Bool {
        session.isDirty
    }

    /// Count of modified entities in the active edit session.
    public var changedItemCount: Int {
        session.changedItemCount
    }

    /// Formatted badge text displaying unpublished edit count (`"3 UNSAVED"` or `"SAVED"`).
    public var unsavedBadgeText: String {
        if session.isDirty {
            let count = max(1, session.changedItemCount)
            return "\(count) UNSAVED"
        }
        return "SAVED"
    }

    /// Live deterministic read-only projection state derived from ``DashboardEditSession``.
    public var projectionState: DashboardYAMLProjectionState {
        if let compilationError = session.lastCompilationError {
            return .failed(
                message:
                    "Unable to project YAML because the current board cannot be compiled: "
                    + "\(compilationError.localizedDescription)"
            )
        }

        let canonicalJSON = session.lastCompiledSnapshot.canonicalJSON
        if cachedCanonicalJSON == canonicalJSON, let cachedProjection {
            return cachedProjection
        }

        let nextState: DashboardYAMLProjectionState
        do {
            let yaml = try projector(canonicalJSON)
            nextState = .projected(yaml: yaml, sourceCanonicalJSON: canonicalJSON)
        } catch {
            nextState = .failed(
                message: "Unable to project dashboard YAML: \(error.localizedDescription)"
            )
        }
        cachedCanonicalJSON = canonicalJSON
        cachedProjection = nextState
        return nextState
    }

    /// Projected read-only YAML text when projection succeeds, or `nil` on error (never partial).
    public var yamlText: String? {
        projectionState.yamlText
    }

    /// Localized YAML projection error when projection fails, or `nil` when projection succeeds.
    public var projectionError: String? {
        projectionState.errorMessage
    }

    /// `true` when complete, valid YAML text is available to copy.
    public var canCopy: Bool {
        yamlText != nil
    }

    public init(
        session: DashboardEditSession,
        limits: DashboardYAMLLimits = .default,
        projector: YAMLProjector? = nil,
        clipboardWriter: ClipboardWriter? = nil
    ) {
        self.session = session
        self.projector =
            projector
            ?? { canonicalJSON in
                try DashboardYAMLCodec.emitYAML(fromJSONData: canonicalJSON, limits: limits)
            }
        self.clipboardWriter =
            clipboardWriter
            ?? { text in
                SystemObservePasteboard.shared.writeString(text)
            }
    }

    /// Copies the complete projected YAML text to the clipboard. Returns `false` if projection failed.
    @discardableResult
    public func copyYAML() -> Bool {
        guard let yamlText else {
            didRecentlyCopy = false
            return false
        }
        clipboardWriter(yamlText)
        didRecentlyCopy = true
        return true
    }

    /// Clears the transient copied confirmation flag.
    public func clearCopiedIndicator() {
        didRecentlyCopy = false
    }
}
