// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

extension TraceFilterEditorSheet {
    internal var scopeSection: some View {
        Section("Scope") {
            serviceScopeRow
            environmentScopeRow
            operationScopeRow
            releaseScopeRow
            serverScopeRow
        }
    }

    internal var tagsSection: some View {
        Section {
            ForEach(draft.tags) { tag in
                HStack(spacing: ObserveSpacing.sm) {
                    Text(tag.wireValue)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .frame(maxWidth: .infinity, alignment: .leading)

                    Button(role: .destructive) {
                        draft.tags.removeAll { $0 == tag }
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .foregroundStyle(ObserveColors.textMuted)
                            .frame(
                                minWidth: ObserveFilterMetrics.minimumTouchTarget,
                                minHeight: ObserveFilterMetrics.minimumTouchTarget
                            )
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Remove tag filter \(tag.key) equals \(tag.value)")
                }
            }

            NavigationLink {
                TraceTagFilterComposerView(
                    facetState: store.facets,
                    tags: $draft.tags,
                    onRetryFacets: { Task { await store.retryFacets() } }
                )
            } label: {
                ObserveFilterRow(
                    title: "Add tag filter",
                    subtitle: "Region, route, customer tier…",
                    accessory: .add
                )
            }
        } header: {
            Text("Tags")
        } footer: {
            if let tagError = draftValidation.tagError {
                Text(tagError)
                    .foregroundStyle(ObserveSeverity.critical.color)
            }
        }
    }

    private var serviceScopeRow: some View {
        NavigationLink {
            TraceMultiValueFacetPickerView(
                title: "Service",
                valuePlaceholder: "Service name…",
                facetField: store.facets.promotedField(.service),
                facetState: store.facets,
                selectedValues: $draft.services,
                onRetryFacets: { Task { await store.retryFacets() } }
            )
        } label: {
            ObserveFilterRow(
                title: "Service",
                value: draft.services.isEmpty ? "Any service" : draft.services.joined(separator: ", "),
                countText: TraceListPresentation.scopeRowCountText(
                    selectedValues: draft.services,
                    facetField: store.facets.promotedField(.service)
                ),
                isValueMonospaced: !draft.services.isEmpty
            )
        }
    }

    private var environmentScopeRow: some View {
        NavigationLink {
            TraceSingleValueFacetPickerView(
                title: "Environment",
                anyLabel: "Any environment",
                valuePlaceholder: "Environment name…",
                facetField: store.facets.promotedField(.environment),
                facetState: store.facets,
                selectedValue: $draft.environment,
                onRetryFacets: { Task { await store.retryFacets() } }
            )
        } label: {
            ObserveFilterRow(
                title: "Environment",
                value: draft.environment ?? "Any environment",
                countText: TraceListPresentation.scopeRowCountText(
                    selectedValues: draft.environment.map { [$0] } ?? [],
                    facetField: store.facets.promotedField(.environment)
                ),
                isValueMonospaced: draft.environment != nil
            )
        }
    }

    private var operationScopeRow: some View {
        NavigationLink {
            TraceMultiValueFacetPickerView(
                title: "Operation",
                valuePlaceholder: "Operation (for example, http.server)…",
                facetField: store.facets.promotedField(.operation),
                facetState: store.facets,
                selectedValues: $draft.operations,
                onRetryFacets: { Task { await store.retryFacets() } }
            )
        } label: {
            ObserveFilterRow(
                title: "Operation",
                value: draft.operations.isEmpty ? "Any operation" : draft.operations.joined(separator: ", "),
                countText: TraceListPresentation.scopeRowCountText(
                    selectedValues: draft.operations,
                    facetField: store.facets.promotedField(.operation)
                ),
                isValueMonospaced: !draft.operations.isEmpty
            )
        }
    }

    private var releaseScopeRow: some View {
        NavigationLink {
            TraceSingleValueFacetPickerView(
                title: "Release",
                anyLabel: "Any release",
                valuePlaceholder: "Release version…",
                facetField: store.facets.promotedField(.release),
                facetState: store.facets,
                selectedValue: $draft.release,
                onRetryFacets: { Task { await store.retryFacets() } }
            )
        } label: {
            ObserveFilterRow(
                title: "Release",
                value: draft.release ?? "Any release",
                countText: TraceListPresentation.scopeRowCountText(
                    selectedValues: draft.release.map { [$0] } ?? [],
                    facetField: store.facets.promotedField(.release)
                ),
                isValueMonospaced: draft.release != nil
            )
        }
    }

    private var serverScopeRow: some View {
        NavigationLink {
            TraceSingleValueFacetPickerView(
                title: "Server",
                anyLabel: "Any server",
                valuePlaceholder: "Server identifier…",
                facetField: store.facets.promotedField(.serverID),
                facetState: store.facets,
                selectedValue: $draft.serverID,
                onRetryFacets: { Task { await store.retryFacets() } }
            )
        } label: {
            ObserveFilterRow(
                title: "Server",
                value: draft.serverID ?? "Any server",
                countText: TraceListPresentation.scopeRowCountText(
                    selectedValues: draft.serverID.map { [$0] } ?? [],
                    facetField: store.facets.promotedField(.serverID)
                ),
                isValueMonospaced: draft.serverID != nil
            )
        }
    }

    internal func applyDurationPreset(_ preset: TraceDurationPreset) {
        draft.minimumDurationMilliseconds = preset.minimumDurationMilliseconds
        draft.maximumDurationMilliseconds = nil
        minDurationText = TraceListPresentation.editableDurationText(
            milliseconds: preset.minimumDurationMilliseconds
        )
        maxDurationText = ""
        minDurationParseError = nil
        maxDurationParseError = nil
        serverValidationError = nil
    }

    internal func updateMinimumDuration(from raw: String) {
        serverValidationError = nil
        switch TraceFilterState.parseDurationMilliseconds(raw) {
        case .success(let value):
            draft.minimumDurationMilliseconds = value
            minDurationParseError = nil
        case .failure(let error):
            minDurationParseError = error.localizedDescription
        }
    }

    internal func updateMaximumDuration(from raw: String) {
        serverValidationError = nil
        switch TraceFilterState.parseDurationMilliseconds(raw) {
        case .success(let value):
            draft.maximumDurationMilliseconds = value
            maxDurationParseError = nil
        case .failure(let error):
            maxDurationParseError = error.localizedDescription
        }
    }

    internal func resetDraft() {
        let preservedQuery = draft.queryText
        draft = TraceFilterState(timeRange: draft.timeRange, queryText: preservedQuery)
        minDurationText = ""
        maxDurationText = ""
        minDurationParseError = nil
        maxDurationParseError = nil
        serverValidationError = nil
    }

    internal func applyDraft() {
        guard canApply else {
            return
        }
        let snapshot = draft
        Task {
            let validation = await store.applyDraft(snapshot)
            if validation.isValid {
                dismiss()
            } else {
                serverValidationError = validation.firstErrorMessage
            }
        }
    }
}
