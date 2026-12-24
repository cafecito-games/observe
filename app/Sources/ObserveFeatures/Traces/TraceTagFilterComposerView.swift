// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Contextual transaction-tag picker and exact `key=value` composer for the filter editor.
@MainActor
internal struct TraceTagFilterComposerView: View {
    @Environment(\.dismiss) private var dismiss

    let facetState: TraceFacetDiscoveryState
    @Binding var tags: [TraceTagPredicate]
    let onRetryFacets: () -> Void

    @State private var tagKey: String = ""
    @State private var tagValue: String = ""
    @State private var validationMessage: String?

    private var selectedDiscoveredField: TraceFacetField? {
        let trimmedKey = tagKey.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty else {
            return nil
        }
        return facetState.tagFields.first(where: { $0.key == trimmedKey })
    }

    internal var body: some View {
        Form {
            TraceFacetInlineStatusSection(
                facetState: facetState,
                valuesTruncated: facetState.isFieldsTruncated
                    || (selectedDiscoveredField?.valuesTruncated ?? false),
                onRetry: onRetryFacets
            )

            Section {
                TextField("Tag key (for example, region)", text: $tagKey)
                    .font(ObserveTypography.code)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .onChange(of: tagKey) { _, _ in validationMessage = nil }

                TextField("Exact value (for example, us-east)", text: $tagValue)
                    .font(ObserveTypography.code)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.done)
                    .onSubmit(addTag)
                    .onChange(of: tagValue) { _, _ in validationMessage = nil }

                Button("Add tag filter", action: addTag)
                    .font(ObserveTypography.bodySemibold)
            } header: {
                Text("Exact tag predicate")
            } footer: {
                if let validationMessage {
                    Text(validationMessage)
                        .foregroundStyle(ObserveSeverity.critical.color)
                } else {
                    Text("Matches traces containing a transaction with this exact key and value.")
                }
            }

            if let selectedField = selectedDiscoveredField, !selectedField.values.isEmpty {
                Section("Values for \(selectedField.key)") {
                    ForEach(selectedField.values) { item in
                        ObserveFilterRow(
                            title: item.value,
                            countText: TraceListPresentation.formattedCount(item.count),
                            accessory: .add,
                            action: {
                                tagKey = selectedField.key
                                tagValue = item.value
                                addTag()
                            }
                        )
                    }
                }
            }

            if !facetState.tagFields.isEmpty {
                Section("Discovered tags") {
                    ForEach(facetState.tagFields) { field in
                        ObserveFilterRow(
                            title: field.key,
                            value: field.values.prefix(3).map(\.value).joined(separator: ", "),
                            countText: TraceListPresentation.formattedCount(field.matchingTraces),
                            isValueMonospaced: true,
                            accessory: .checkmark(isSelected: tagKey == field.key),
                            action: {
                                tagKey = field.key
                                validationMessage = nil
                            }
                        )
                    }
                }
            }
        }
        .navigationTitle("Add Tag Filter")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func addTag() {
        let candidate = TraceTagPredicate(key: tagKey, value: tagValue)
        guard !candidate.key.isEmpty else {
            validationMessage = "Enter a tag key."
            return
        }
        guard !candidate.key.contains("=") else {
            validationMessage = "Tag key cannot contain '='."
            return
        }
        guard !candidate.value.isEmpty else {
            validationMessage = "Enter an exact tag value."
            return
        }
        if let existing = tags.first(where: { $0.key == candidate.key }), existing.value != candidate.value {
            validationMessage = "Tag '\(candidate.key)' is already set to '\(existing.value)'."
            return
        }
        if !tags.contains(candidate) {
            tags.append(candidate)
            tags.sort()
        }
        dismiss()
    }
}

/// Shared contextual facet status section rendered inside the filter editor and its pickers.
///
/// Keeps loading/stale, failed, partial-coverage, and truncated facet states visually and
/// semantically distinct so none masks another.
@MainActor
internal struct TraceFacetInlineStatusSection: View {
    @Environment(\.locale) private var locale
    @Environment(\.timeZone) private var timeZone

    let facetState: TraceFacetDiscoveryState
    let valuesTruncated: Bool
    let onRetry: () -> Void

    private var partialCoverageNotice: TraceCoverageNoticePresentation? {
        guard let coverage = facetState.coverage else {
            return nil
        }
        return TraceCoveragePresentation.notice(
            for: coverage,
            scope: .facets,
            locale: locale,
            timeZone: timeZone
        )
    }

    internal var body: some View {
        if facetState.isInitialLoading {
            Section {
                HStack(spacing: ObserveSpacing.sm) {
                    ProgressView()
                        .controlSize(.small)
                    Text("Loading contextual filter values…")
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
            }
        } else if let unsupported = facetState.status.unsupportedMessage {
            Section {
                Label(unsupported, systemImage: "info.circle")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        } else {
            if facetState.isRefreshing {
                Section {
                    HStack(spacing: ObserveSpacing.sm) {
                        ProgressView()
                            .controlSize(.small)
                        Text("Refreshing contextual counts… Showing previous snapshot.")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityIdentifier("trace-facets-stale-refreshing-notice")
                }
            } else if let error = facetState.status.error {
                Section {
                    let errorMessage =
                        facetState.isShowingStaleResults
                        ? "Contextual counts failed to refresh: \(error.localizedDescription). "
                            + "Showing previous counts."
                        : "Contextual counts failed to load: \(error.localizedDescription)"
                    VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                        Label(errorMessage, systemImage: "exclamationmark.triangle")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveSeverity.warning.color)
                            .fixedSize(horizontal: false, vertical: true)

                        Button("Retry facets", action: onRetry)
                            .font(ObserveTypography.captionSemibold)
                    }
                    .accessibilityIdentifier("trace-facets-error-notice")
                }
            } else if facetState.isShowingStaleResults {
                Section {
                    Label(
                        "Showing previous contextual counts while filters update.",
                        systemImage: "clock.arrow.circlepath"
                    )
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("trace-facets-stale-notice")
                }
            }

            if let notice = partialCoverageNotice {
                Section {
                    VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                        Label(notice.headline, systemImage: "clock.badge.exclamationmark")
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.textPrimary)
                            .fixedSize(horizontal: false, vertical: true)

                        Text(notice.message)
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .fixedSize(horizontal: false, vertical: true)

                        if let intervalDetail = notice.intervalDetail {
                            Text(intervalDetail)
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textSecondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel(notice.accessibilityLabel)
                    .accessibilityIdentifier("trace-facets-partial-coverage-notice")
                }
            }

            if valuesTruncated {
                let truncatedMessage =
                    facetState.isPartialCoverage
                    ? "Showing top contextual values from the searched interval. "
                        + "Enter a custom value if yours is not listed."
                    : "Showing top contextual values for this time window. "
                        + "Enter a custom value if yours is not listed."
                Section {
                    Label(
                        truncatedMessage,
                        systemImage: "line.3.horizontal.decrease.circle"
                    )
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("trace-facets-truncated-notice")
                }
            }
        }
    }
}
