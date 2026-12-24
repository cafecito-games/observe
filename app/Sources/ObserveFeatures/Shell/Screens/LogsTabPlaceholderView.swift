// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

/// Root screen for the **Logs** tab wired into ``ObserveShellScreenRegistry``.
@MainActor
public struct LogsTabPlaceholderView: View {
    private let context: ObserveShellContext
    @State private var store: LogTailStore

    public init(context: ObserveShellContext) {
        self.context = context
        let savedFilterStore = Self.makeDurableSavedFilterStore()
        self._store = State(
            initialValue: LogTailStore(
                logService: context.services.logs,
                initialFilter: LogFilterState(timeRange: context.timeRange),
                isScoped: false,
                serverID: context.activeServer.id,
                savedFilterStore: savedFilterStore,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                }
            )
        )
    }

    private static func makeDurableSavedFilterStore() -> any SavedLogFilterStoring {
        do {
            return try SwiftDataSavedLogFilterStore.openSharedPersistent()
        } catch {
            return FailingSavedLogFilterStore(
                message: "Unable to open durable saved log filters store: \(error.localizedDescription)"
            )
        }
    }

    public var body: some View {
        LogsView(
            store: store,
            context: context,
            title: ObserveTab.logs.title
        )
    }
}

/// Destination for ``LogsRoute/scoped(_:)`` wired into ``ObserveShellScreenRegistry``.
@MainActor
public struct ScopedLogsPlaceholderView: View {
    public let scope: LogScope
    private let context: ObserveShellContext

    public init(
        scope: LogScope,
        context: ObserveShellContext
    ) {
        self.scope = scope
        self.context = context
    }

    public var body: some View {
        ScopedLogsView(scope: scope, context: context)
    }
}
