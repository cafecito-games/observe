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
        self._store = State(
            initialValue: LogTailStore(
                logService: context.services.logs,
                initialFilter: LogFilterState(timeRange: context.timeRange),
                isScoped: false,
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
