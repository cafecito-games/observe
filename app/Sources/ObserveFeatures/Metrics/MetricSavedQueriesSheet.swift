// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Sheet listing SwiftData-persisted saved queries for recall and deletion.
@MainActor
internal struct MetricSavedQueriesSheet: View {
    let savedQueries: [SavedMetricQueryRecord]
    let onRecall: (SavedMetricQueryRecord) -> Void
    let onDelete: (String) -> Void

    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Group {
                if savedQueries.isEmpty {
                    ObserveEmptyStateView(
                        systemImage: "bookmark",
                        title: "No saved queries",
                        subtitle: "Tap \"Save query\" on the Metrics screen to store a query for quick recall."
                    )
                } else {
                    List {
                        ForEach(savedQueries) { record in
                            Button {
                                onRecall(record)
                                dismiss()
                            } label: {
                                savedQueryRow(record)
                            }
                            .buttonStyle(.plain)
                            .listRowBackground(ObserveColors.surfaceCard)
                            .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                                Button(role: .destructive) {
                                    onDelete(record.id)
                                } label: {
                                    Label("Delete", systemImage: "trash")
                                }
                            }
                            .contextMenu {
                                Button(role: .destructive) {
                                    onDelete(record.id)
                                } label: {
                                    Label("Delete", systemImage: "trash")
                                }
                            }
                        }
                    }
                    .observeGroupedListStyle()
                    .scrollContentBackground(.hidden)
                }
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Saved Queries")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") {
                        dismiss()
                    }
                }
            }
        }
    }

    private func savedQueryRow(_ record: SavedMetricQueryRecord) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(record.title)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            Text(record.query.metricName)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.accentText)

            Text(querySummaryLine(for: record.query))
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(2)
        }
        .padding(.vertical, ObserveSpacing.xxs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }

    private func querySummaryLine(for query: MetricExplorerQuery) -> String {
        var segments: [String] = [
            query.aggregations.map(\.rawValue).joined(separator: ", "),
            "\(query.timeRange.shortLabel) window",
        ]
        if !query.groupBy.isEmpty {
            segments.append("by \(query.groupBy.joined(separator: ", "))")
        }
        if !query.whereFilters.isEmpty {
            let filters = query.whereFilters.keys.sorted().compactMap { key in
                query.whereFilters[key].map { "\(key)=\($0)" }
            }
            segments.append(filters.joined(separator: ", "))
        }
        if let topK = query.topK {
            segments.append("top \(topK)")
        }
        if !query.isUsingDefaultStep {
            segments.append("step \(query.effectiveStepLabel)")
        }
        return segments.joined(separator: " · ")
    }
}

/// Sheet prompting for a name before persisting the active canonical query via SwiftData.
@MainActor
internal struct MetricSaveQuerySheet: View {
    let query: MetricExplorerQuery
    let defaultTitle: String
    let onSave: (String) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var title: String

    init(
        query: MetricExplorerQuery,
        defaultTitle: String,
        onSave: @escaping (String) -> Void
    ) {
        self.query = query
        self.defaultTitle = defaultTitle
        self.onSave = onSave
        _title = State(initialValue: defaultTitle)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("Query name") {
                    TextField("Name this query", text: $title)
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.textPrimary)
                }
                .listRowBackground(ObserveColors.surfaceCard)

                Section("Query snapshot") {
                    snapshotRow("Metric", value: query.metricName)
                    snapshotRow(
                        "Aggregations",
                        value: query.aggregations.map(\.rawValue).joined(separator: ", ")
                    )
                    if !query.groupBy.isEmpty {
                        snapshotRow("Group by", value: query.groupBy.joined(separator: ", "))
                    }
                    if !query.whereFilters.isEmpty {
                        let rendered = query.whereFilters.keys.sorted().compactMap { key in
                            query.whereFilters[key].map { "\(key)=\($0)" }
                        }.joined(separator: ", ")
                        snapshotRow("Where", value: rendered)
                    }
                    snapshotRow(
                        "Window · Step",
                        value: "\(query.timeRange.shortLabel) · \(query.effectiveStepLabel)"
                    )
                }
                .listRowBackground(ObserveColors.surfaceCard)
            }
            .scrollContentBackground(.hidden)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Save Query")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        dismiss()
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        onSave(title)
                        dismiss()
                    }
                    .fontWeight(.semibold)
                }
            }
        }
    }

    private func snapshotRow(_ label: String, value: String) -> some View {
        HStack {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
            Spacer()
            Text(value)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .multilineTextAlignment(.trailing)
        }
    }
}
