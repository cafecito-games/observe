// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Inspection popover listing every deployment or incident event inside a tapped chart marker
/// cluster, together with sanitized metadata and one-tap scoped Logs drill-down.
@MainActor
internal struct TimeSeriesAnnotationPopoverView: View {
    let cluster: ObserveChartAnnotationCluster
    let timeDomain: ClosedRange<Date>
    let sourceExecutionByEventID: [String: DashboardAnnotationExecution]
    let onOpenScopedLogs: (@MainActor (LogScope) -> Void)?
    let onDismiss: () -> Void

    private static let timestampFormatter: DateFormatter = {
        let formatter = DateFormatter()
        formatter.dateFormat = "yyyy-MM-dd HH:mm:ss"
        formatter.locale = Locale(identifier: "en_US_POSIX")
        return formatter
    }()

    var body: some View {
        NavigationStack {
            List {
                ForEach(cluster.events) { event in
                    eventRow(event)
                }
            }
            .observeGroupedListStyle()
            .navigationTitle(headerTitle)
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done", action: onDismiss)
                }
            }
        }
        .frame(minWidth: 320, idealWidth: 380, minHeight: 220, idealHeight: 340)
    }

    private var headerTitle: String {
        if cluster.count == 1, let single = cluster.events.first {
            return single.kind.singularLabel
        }
        return "\(cluster.count) Events"
    }

    private func eventRow(_ event: ObserveChartAnnotationEvent) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: event.kind.systemImage)
                    .foregroundStyle(event.kind.accentColor)
                Text(event.categoryLabel)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(event.kind.accentColor)
                Spacer(minLength: ObserveSpacing.xs)
                Text(Self.timestampFormatter.string(from: event.timestamp))
                    .font(ObserveTypography.codeCompact.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            Text(event.label)
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)

            metadataBadges(for: event)

            if let onOpenScopedLogs, let execution = sourceExecutionByEventID[event.id] {
                Button {
                    let scope = TimeSeriesAnnotationBuilder.makeLogScope(
                        startTimestamp: event.timestamp,
                        endTimestamp: event.timestamp,
                        execution: execution,
                        in: timeDomain
                    )
                    onDismiss()
                    onOpenScopedLogs(scope)
                } label: {
                    Label("Open Logs", systemImage: "doc.text.magnifyingglass")
                        .font(ObserveTypography.captionSemibold)
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .accessibilityLabel("Open scoped logs for \(event.label)")
            }
        }
        .padding(.vertical, ObserveSpacing.xxs)
    }

    @ViewBuilder
    private func metadataBadges(for event: ObserveChartAnnotationEvent) -> some View {
        let items: [(String, String)] = [
            ("service", event.service),
            ("env", event.environment),
            ("release", event.release),
        ].compactMap { key, value in
            value.map { (key, $0) }
        }
        if !items.isEmpty {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: ObserveSpacing.xs) {
                    ForEach(items, id: \.0) { key, value in
                        Text("\(key): \(value)")
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .padding(.horizontal, ObserveSpacing.xs)
                            .padding(.vertical, 2)
                            .background(ObserveColors.surfaceControl, in: Capsule())
                    }
                }
            }
        }
    }
}
