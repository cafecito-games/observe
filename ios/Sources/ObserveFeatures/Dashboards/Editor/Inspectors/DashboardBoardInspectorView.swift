// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Persistent right-inspector view for board-scoped metadata, defaults, and glance settings.
@MainActor
public struct DashboardBoardInspectorView: View {
    public let session: DashboardEditSession
    public let focusedTarget: DashboardInspectorFieldTarget?
    public let serverDiagnostics: [DashboardInspectorDiagnostic]
    public let onSessionMutated: (() -> Void)?

    @State internal var titleDraft: String = ""
    @State internal var titleError: String?
    @State internal var projectDraft: String = ""
    @State internal var rangeDraft: String = ""
    @State internal var rangeError: String?
    @State internal var refreshDraft: String = ""
    @State internal var refreshError: String?
    @State internal var dimAfterDraft: String = ""
    @State internal var dimAfterError: String?

    internal static let rangePresets = ["15m", "1h", "6h", "24h", "7d"]
    internal static let refreshPresets = ["10s", "30s", "1m", "5m"]

    public init(
        session: DashboardEditSession,
        focusedTarget: DashboardInspectorFieldTarget? = nil,
        serverDiagnostics: [DashboardInspectorDiagnostic] = [],
        onSessionMutated: (() -> Void)? = nil
    ) {
        self.session = session
        self.focusedTarget = focusedTarget
        self.serverDiagnostics = serverDiagnostics
        self.onSessionMutated = onSessionMutated
    }

    public var body: some View {
        let localDiagnostics = DashboardInspectorValidation.validateBoard(session.draft)
        let allDiagnostics = serverDiagnostics + localDiagnostics

        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            identityCard(allDiagnostics: allDiagnostics)
            defaultsCard(allDiagnostics: allDiagnostics)
            glanceCard(allDiagnostics: allDiagnostics)

            DashboardInspectorUnknownFieldsBanner(
                keys: session.draft.unknownFields.keys.sorted()
            )
            if let glance = session.draft.glance {
                DashboardInspectorUnknownFieldsBanner(
                    keys: glance.unknownFields.keys.sorted().map { "glance.\($0)" }
                )
            }
        }
        .onAppear { syncFromDraft() }
        .onChange(of: session.draft) { _, _ in syncFromDraft() }
    }

    // MARK: - Draft Sync & Validated Commits

    internal func syncFromDraft() {
        if titleError == nil && titleDraft != session.draft.title {
            titleDraft = session.draft.title
        }
        let externalProject = session.draft.project ?? ""
        if projectDraft != externalProject {
            projectDraft = externalProject
        }
        let externalRange = session.draft.range ?? ""
        if rangeError == nil && rangeDraft != externalRange {
            rangeDraft = externalRange
        }
        let externalRefresh = session.draft.refresh ?? ""
        if refreshError == nil && refreshDraft != externalRefresh {
            refreshDraft = externalRefresh
        }
        let externalDimAfter = session.draft.glance?.dimAfter ?? ""
        if dimAfterError == nil && dimAfterDraft != externalDimAfter {
            dimAfterDraft = externalDimAfter
        }
    }

    internal func commitTitle(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            titleError = "Board title is required."
            return
        }
        titleError = nil
        try? session.setTitle(trimmed)
        onSessionMutated?()
    }

    internal func commitRange(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            rangeError = nil
            try? session.setRange(nil)
            onSessionMutated?()
            return
        }
        guard DashboardInspectorValidation.isValidPositiveDuration(trimmed) else {
            rangeError = "Must be a positive Go duration (for example, 1h or 30m)."
            return
        }
        rangeError = nil
        try? session.setRange(trimmed)
        onSessionMutated?()
    }

    internal func commitRefresh(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            refreshError = nil
            try? session.setRefresh(nil)
            onSessionMutated?()
            return
        }
        guard DashboardInspectorValidation.isValidPositiveDuration(trimmed) else {
            refreshError = "Must be a positive Go duration (for example, 30s or 5m)."
            return
        }
        refreshError = nil
        try? session.setRefresh(trimmed)
        onSessionMutated?()
    }

    internal func commitDimAfter(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            dimAfterError = nil
            try? session.updateGlance { $0.setDimAfter(nil) }
            onSessionMutated?()
            return
        }
        guard DashboardInspectorValidation.isValidClockTime(trimmed) else {
            dimAfterError = "Must be 24-hour HH:MM (00:00 through 23:59)."
            return
        }
        dimAfterError = nil
        try? session.updateGlance { $0.setDimAfter(trimmed) }
        onSessionMutated?()
    }

    internal func toggleGlanceSection(_ sectionID: String, selected: Bool) {
        let existing = session.draft.glance?.sections ?? []
        var next = existing.filter { $0 != sectionID }
        if selected {
            next.append(sectionID)
            let orderMap = Dictionary(
                uniqueKeysWithValues: session.draft.sections.enumerated().map { ($1.sectionID, $0) }
            )
            next.sort { (orderMap[$0] ?? Int.max) < (orderMap[$1] ?? Int.max) }
        }
        try? session.updateGlance { $0.setSections(next) }
        onSessionMutated?()
    }

    internal func diagnostics(
        for field: String,
        in list: [DashboardInspectorDiagnostic]
    ) -> [DashboardInspectorDiagnostic] {
        list.filter { $0.field == field }
    }

    internal func diagnostics(
        matchingPrefix prefix: String,
        in list: [DashboardInspectorDiagnostic]
    ) -> [DashboardInspectorDiagnostic] {
        list.filter { $0.field?.hasPrefix(prefix) == true }
    }
}
