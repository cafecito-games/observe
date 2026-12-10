// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Step 1 of the progressive log filter builder: search and browse eligible promoted fields and
/// discovered structured attributes backed by `GET /v1/logs/facets`, plus manual custom attribute
/// entry when facets are empty, truncated, failing, or unsupported.
@MainActor
internal struct LogFilterDiscoverView: View {
    @Bindable var store: LogTailStore
    @Binding var navigationPath: [LogPredicateField]
    let serverURL: URL?
    let onDismiss: () -> Void
    let onReenroll: (ObserveError) -> Void

    @State private var fieldSearchText = ""
    @State private var customAttributeKey = ""
    @State private var customAttributeError: String?

    var body: some View {
        List {
            searchSection
            statusBannersSection

            if store.facetDiscovery.isInitialLoading {
                Section {
                    ObserveLoadingView(title: "Discovering fields…")
                        .frame(maxWidth: .infinity, minHeight: 120)
                        .listRowBackground(ObserveColors.surfaceCard)
                }
            } else {
                promotedFieldsSection
                discoveredAttributesSection
                emptyEligibilitySection
            }

            if !store.filter.canonicalPredicates.isEmpty {
                activePredicatesSection
            }

            customAttributeSection
        }
        .listStyle(.insetGrouped)
        .scrollContentBackground(.hidden)
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle("Add Filter")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                Button("Cancel", action: onDismiss)
            }
        }
        .onAppear {
            store.loadFacetsIfNeeded(for: store.filter, excludingField: nil)
        }
    }
}

extension LogFilterDiscoverView {
    private var searchSection: some View {
        Section {
            ObserveTelemetrySearchField(
                text: $fieldSearchText,
                prompt: "Search fields or attributes…",
                isMonospaced: true,
                submitLabel: .search,
                accessibilityLabel: "Search log filter fields",
                clearAccessibilityLabel: "Clear field search",
                onSubmit: {},
                onClear: { fieldSearchText = "" }
            )
            .listRowInsets(EdgeInsets(top: 6, leading: 0, bottom: 6, trailing: 0))
            .listRowBackground(Color.clear)
        }
    }

    @ViewBuilder
    private var statusBannersSection: some View {
        if store.facetDiscovery.isRefreshing {
            Section {
                HStack(spacing: ObserveSpacing.sm) {
                    ProgressView().controlSize(.small)
                    Text("Refreshing field counts for active filters… Previous counts may be stale.")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                .listRowBackground(ObserveColors.surfaceControl)
            }
        }

        switch store.facetDiscovery.status {
        case .unsupportedServer(let message):
            unsupportedBanner(message: message)
        case .failed(let error):
            failureBanner(error: error)
        case .loaded:
            if let result = store.facetDiscovery.lastResult, result.fieldsTruncated {
                truncatedFieldsBanner(count: result.fields.count)
            }
        case .idle, .loading:
            EmptyView()
        }
    }

    private func unsupportedBanner(message: String) -> some View {
        Section {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Label("Guided discovery unavailable", systemImage: "info.circle")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveSeverity.warning.color)
                Text(message)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            .padding(.vertical, ObserveSpacing.xxs)
            .listRowBackground(ObserveSeverity.warning.surfaceColor)
        }
    }

    private func failureBanner(error: ObserveError) -> some View {
        let guidance = error.presentationGuidance(
            serverURL: serverURL,
            context: .authenticatedRequest
        )
        let suffix =
            store.facetDiscovery.isShowingStaleResults
            ? "Showing previous counts (stale). Enter a custom value or retry."
            : "You can retry or enter a field manually below."
        return Section {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                Label(guidance.title, systemImage: "exclamationmark.triangle")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveSeverity.critical.color)
                Text("\(guidance.message) \(suffix)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                HStack(spacing: ObserveSpacing.md) {
                    Button("Retry") {
                        store.loadFacets(for: store.filter, excludingField: nil)
                    }
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)

                    if error.requiresReenrollment {
                        Button("Re-enrol") {
                            onDismiss()
                            onReenroll(error)
                        }
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveSeverity.critical.color)
                    }
                }
            }
            .padding(.vertical, ObserveSpacing.xxs)
            .listRowBackground(ObserveSeverity.critical.surfaceColor)
        }
    }

    private func truncatedFieldsBanner(count: Int) -> some View {
        let message =
            "Showing the top \(count) fields. "
            + "Enter a custom attribute key below if yours isn't listed."
        return Section {
            Label(message, systemImage: "line.3.horizontal.decrease.circle")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .listRowBackground(ObserveColors.surfaceControl)
        }
    }

    @ViewBuilder
    private var promotedFieldsSection: some View {
        if !eligiblePromotedFields.isEmpty {
            Section {
                ForEach(eligiblePromotedFields) { option in
                    NavigationLink(value: option.field) {
                        ObserveFilterRow(
                            title: option.field.displayKey,
                            subtitle: previewSubtitle(for: option),
                            countText: countLabel(for: option),
                            accessory: .none
                        )
                    }
                    .listRowBackground(ObserveColors.surfaceCard)
                }
            } header: {
                Text("Promoted Fields")
            } footer: {
                if store.facetDiscovery.isShowingStaleResults {
                    Text("Counts shown are from the previous discovery snapshot.")
                }
            }
        }
    }

    @ViewBuilder
    private var discoveredAttributesSection: some View {
        if !eligibleAttributeFields.isEmpty {
            Section("Discovered Attributes") {
                ForEach(eligibleAttributeFields) { option in
                    NavigationLink(value: option.field) {
                        ObserveFilterRow(
                            title: option.field.displayKey,
                            subtitle: previewSubtitle(for: option),
                            countText: countLabel(for: option),
                            accessory: .none
                        )
                    }
                    .listRowBackground(ObserveColors.surfaceCard)
                }
            }
        }
    }

    @ViewBuilder
    private var emptyEligibilitySection: some View {
        if eligiblePromotedFields.isEmpty && eligibleAttributeFields.isEmpty {
            Section {
                let copy = emptyEligibilityCopy
                ObserveEmptyStateView(
                    systemImage: "line.3.horizontal.decrease.circle",
                    title: copy.title,
                    subtitle: copy.subtitle
                )
                .listRowBackground(ObserveColors.surfaceCard)
            }
        }
    }

    private var activePredicatesSection: some View {
        Section("Active Filters (Tap to Edit)") {
            ForEach(store.filter.canonicalPredicates) { predicate in
                NavigationLink(value: predicate.field) {
                    ObserveFilterRow(
                        title: predicate.field.displayKey,
                        value: predicate.displayText,
                        isValueMonospaced: true,
                        accessory: .none
                    )
                }
                .listRowBackground(ObserveColors.surfaceCard)
            }
        }
    }

    private var customAttributeSection: some View {
        Section {
            HStack(spacing: ObserveSpacing.sm) {
                TextField("Custom attribute key (e.g. region)", text: $customAttributeKey)
                    .font(ObserveTypography.code)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.next)
                    .onSubmit { openCustomAttributeComposer() }
                    .onChange(of: customAttributeKey) { _, _ in
                        customAttributeError = nil
                    }

                Button("Next") { openCustomAttributeComposer() }
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .disabled(customAttributeKey.isEmpty)
            }
            .listRowBackground(ObserveColors.surfaceCard)

            if let customAttributeError {
                Text(customAttributeError)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveSeverity.critical.color)
                    .listRowBackground(ObserveColors.surfaceCard)
            }
        } header: {
            Text("Custom Attribute")
        } footer: {
            Text("Enter any attribute key even if it did not appear in the current window or was truncated.")
        }
    }

    private var eligiblePromotedFields: [DiscoverFieldOption] {
        let query = fieldSearchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let facetsByField = discoveredFieldsByKey

        return LogPromotedField.discoverableFields.compactMap { promoted -> DiscoverFieldOption? in
            let field = LogPredicateField.promoted(promoted)
            guard !store.filter.hasPredicate(for: field) else {
                return nil
            }
            let matchesQuery =
                query.isEmpty
                || promoted.rawValue.lowercased().contains(query)
                || promoted.accessibleName.lowercased().contains(query)
            guard matchesQuery else {
                return nil
            }
            return DiscoverFieldOption(field: field, facet: facetsByField[field])
        }
    }

    private var eligibleAttributeFields: [DiscoverFieldOption] {
        guard let result = store.facetDiscovery.lastResult else {
            return []
        }
        let query = fieldSearchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return result.attributeFields.compactMap { facetField -> DiscoverFieldOption? in
            guard !store.filter.hasPredicate(for: facetField.field) else {
                return nil
            }
            let matchesQuery =
                query.isEmpty
                || facetField.key.lowercased().contains(query)
                || facetField.field.canonicalKey.lowercased().contains(query)
            guard matchesQuery else {
                return nil
            }
            return DiscoverFieldOption(field: facetField.field, facet: facetField)
        }
    }

    private var discoveredFieldsByKey: [LogPredicateField: LogFacetField] {
        guard let result = store.facetDiscovery.lastResult else {
            return [:]
        }
        return Dictionary(uniqueKeysWithValues: result.fields.map { ($0.field, $0) })
    }

    private var emptyEligibilityCopy: (title: String, subtitle: String) {
        if !fieldSearchText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return (
                title: "No matching fields",
                subtitle: "No discovered fields matched \"\(fieldSearchText)\". "
                    + "Clear search or enter a custom attribute below."
            )
        }
        if (store.facetDiscovery.lastResult?.matchingLogs ?? -1) == 0 {
            return (
                title: "No logs in active window",
                subtitle: "No logs matched the active time window and filters. "
                    + "You can still add a manual attribute filter below."
            )
        }
        return (
            title: "All discovered fields are active",
            subtitle: "Edit an active filter below or enter a custom attribute key."
        )
    }

    private func openCustomAttributeComposer() {
        if let validationError = LogFilterBuilderValidation.validateCustomAttributeKey(customAttributeKey) {
            customAttributeError = validationError.localizedDescription
            return
        }
        customAttributeError = nil
        navigationPath.append(.attribute(customAttributeKey))
    }

    private func previewSubtitle(for option: DiscoverFieldOption) -> String? {
        guard let facet = option.facet else {
            return "Enter a value manually"
        }
        if facet.values.isEmpty {
            return "No reported values in window"
        }
        let previewValues = facet.values.prefix(3).map(\.value).joined(separator: ", ")
        return (facet.valuesTruncated || facet.values.count > 3) ? "\(previewValues)…" : previewValues
    }

    private func countLabel(for option: DiscoverFieldOption) -> String? {
        guard let facet = option.facet else {
            return nil
        }
        return store.facetDiscovery.isShowingStaleResults
            ? "\(facet.matchingLogs) (stale)"
            : "\(facet.matchingLogs)"
    }
}

private struct DiscoverFieldOption: Identifiable {
    let field: LogPredicateField
    let facet: LogFacetField?

    var id: String { field.canonicalKey }
}
