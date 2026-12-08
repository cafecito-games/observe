// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Placeholder root screen for the **Logs** tab, replaced by the live log tail in issue #101.
@MainActor
public struct LogsTabPlaceholderView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    public var body: some View {
        ObserveEmptyStateView(
            systemImage: ObserveTab.logs.systemImage,
            title: "Logs",
            subtitle:
                "Connected to \(context.activeServer.displayName) (\(context.timeRange.shortLabel) window). "
                + "Live SSE log tailing and structured filters will appear here."
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(ObserveTab.logs.title)
    }
}

/// Placeholder destination for ``LogsRoute/scoped(_:)``, replaced in issue #101.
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
        ObserveEmptyStateView(
            systemImage: "line.3.horizontal.decrease.circle",
            title: "Scoped Logs",
            subtitle: scopeSummary
        )
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle("Scoped Logs")
        .navigationBarTitleDisplayMode(.inline)
    }

    private var scopeSummary: String {
        var parts = [
            context.activeServer.displayName,
            "\(scope.timeRange.shortLabel) window",
        ]
        if let service = scope.service, !service.isEmpty {
            parts.append("service=\(service)")
        }
        if let environment = scope.environment, !environment.isEmpty {
            parts.append("env=\(environment)")
        }
        if !scope.levels.isEmpty {
            parts.append("levels=\(scope.levels.map(\.rawValue).joined(separator: ","))")
        }
        if let traceID = scope.traceID, !traceID.isEmpty {
            parts.append("trace=\(traceID)")
        }
        if let issueGroupID = scope.issueGroupID, !issueGroupID.isEmpty {
            parts.append("issue=\(issueGroupID)")
        }
        if let query = scope.query, !query.isEmpty {
            parts.append("query=\"\(query)\"")
        }
        return parts.joined(separator: " · ")
    }
}
