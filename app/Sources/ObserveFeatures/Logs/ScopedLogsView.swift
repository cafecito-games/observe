// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

/// Scoped entry point for ``LogsRoute/scoped(_:)`` (invoked from Alert detail, Issue detail, or
/// Trace span drill-downs).
///
/// Owns an isolated ``LogTailStore`` initialized strictly from ``scope`` so scoped drill-downs
/// never overwrite or inherit the root **Logs** tab's filter state.
@MainActor
public struct ScopedLogsView: View {
    public let scope: LogScope
    private let context: ObserveShellContext
    @State private var store: LogTailStore

    public init(
        scope: LogScope,
        context: ObserveShellContext
    ) {
        self.scope = scope
        self.context = context
        self._store = State(
            initialValue: LogTailStore(
                logService: context.services.logs,
                scope: scope,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                }
            )
        )
    }

    public var body: some View {
        LogsView(
            store: store,
            context: context,
            title: scopedTitle
        )
    }

    private var scopedTitle: String {
        if let service = scope.service?.trimmingCharacters(in: .whitespacesAndNewlines), !service.isEmpty {
            return "\(service) Logs"
        }
        if let traceID = scope.traceID?.trimmingCharacters(in: .whitespacesAndNewlines), !traceID.isEmpty {
            return "Trace \(LogRecordDisplayHelper.abbreviatedTraceID(traceID))"
        }
        return "Scoped Logs"
    }
}
