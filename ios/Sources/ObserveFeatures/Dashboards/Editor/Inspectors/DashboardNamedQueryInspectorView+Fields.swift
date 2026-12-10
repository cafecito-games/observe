// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardNamedQueryInspectorView {
    internal func detailCard(
        for query: DashboardNamedQueryDraft,
        referenceIndex: DashboardInspectorReferenceIndex
    ) -> some View {
        let localDiagnostics = DashboardInspectorValidation.validateNamedQuery(
            query,
            in: session.draft,
            referenceIndex: referenceIndex
        )
        let allDiagnostics = serverDiagnostics + localDiagnostics
        let effectiveSource = query.source ?? .metrics
        let impact = session.namedQueryRefactorImpact(id: query.id)

        return DashboardInspectorSectionCard(
            title: "Query: \(query.name)",
            subtitle: "Shared namespace with named formulas."
        ) {
            renameAndSourceControls(
                query: query,
                effectiveSource: effectiveSource,
                impact: impact,
                allDiagnostics: allDiagnostics
            )
            if effectiveSource == .metrics {
                metricNameAndAggControls(for: query, allDiagnostics: allDiagnostics)
                metricGroupAndTopControls(
                    for: query,
                    allDiagnostics: allDiagnostics,
                    referenceIndex: referenceIndex
                )
            } else {
                logQueryControls(for: query, allDiagnostics: allDiagnostics)
            }
            commonProjectAndWhereControls(for: query, allDiagnostics: allDiagnostics)
            commonDurationControls(for: query, allDiagnostics: allDiagnostics)
            DashboardInspectorUnknownFieldsBanner(keys: query.unknownFields.keys.sorted())
        }
    }

    @ViewBuilder
    private func renameAndSourceControls(
        query: DashboardNamedQueryDraft,
        effectiveSource: DashboardQuerySource,
        impact: DashboardRefactorImpact?,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Query Name",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "name"),
            diagnostics: diagnostics(for: "name", in: allDiagnostics)
                + (renameError.map { [DashboardInspectorDiagnostic(field: "name", message: $0)] } ?? [])
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                TextField("Query name", text: $renameDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("Named query name")
                    .onSubmit { applyRename(for: query) }

                Button("Rename") { applyRename(for: query) }
                    .buttonStyle(.bordered)
                    .disabled(renameDraft == query.name || renameDraft.isEmpty)
                    .accessibilityLabel("Apply query rename")
            }
        }

        if let impact, impact.hasReferences || impact.isBlockedByUnparsableFormulas {
            queryImpactSummary(impact)
        }

        DashboardInspectorFieldRow(
            label: "Source",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "source"),
            diagnostics: diagnostics(for: "source", in: allDiagnostics)
        ) {
            Picker(
                "Source",
                selection: Binding(
                    get: { effectiveSource },
                    set: { requestSourceSwitch(for: query.id, to: $0) }
                )
            ) {
                Text("Metrics").tag(DashboardQuerySource.metrics)
                Text("Logs").tag(DashboardQuerySource.logs)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Query data source")
        }
    }

    @ViewBuilder
    private func metricNameAndAggControls(
        for query: DashboardNamedQueryDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Metric",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "metric"),
            diagnostics: diagnostics(for: "metric", in: allDiagnostics)
        ) {
            TextField(
                "e.g. http.server.duration",
                text: Binding(
                    get: { query.metric ?? "" },
                    set: { newMetric in
                        try? session.updateNamedQuery(id: query.id) { $0.setMetric(newMetric) }
                        onSessionMutated?()
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Metric name")
        }

        DashboardInspectorFieldRow(
            label: "Aggregation",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "agg"),
            diagnostics: diagnostics(for: "agg", in: allDiagnostics)
        ) {
            Picker(
                "Aggregation",
                selection: Binding(
                    get: { query.aggregation },
                    set: { newAgg in
                        try? session.updateNamedQuery(id: query.id) { $0.setAggregation(newAgg) }
                        onSessionMutated?()
                    }
                )
            ) {
                Text("Default (Widget decides)").tag(MetricAggregation?.none)
                ForEach(DashboardInspectorValidation.canonicalMetricAggregations, id: \.self) { agg in
                    Text(agg.rawValue).tag(Optional(agg))
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Metric aggregation")
        }
    }

    @ViewBuilder
    private func metricGroupAndTopControls(
        for query: DashboardNamedQueryDraft,
        allDiagnostics: [DashboardInspectorDiagnostic],
        referenceIndex: DashboardInspectorReferenceIndex
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Group By",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "group_by"),
            diagnostics: diagnostics(matchingPrefix: "group_by", in: allDiagnostics)
        ) {
            DashboardInspectorTokenListControl(
                label: "Group By",
                addPlaceholder: "Add dimension",
                items: query.groupBy
            ) { updated in
                try? session.updateNamedQuery(id: query.id) { $0.setGroupBy(updated) }
                onSessionMutated?()
            }
        }

        let usedInFormula = referenceIndex.isQueryUsedInAnyFormula(query.name)
        DashboardInspectorFieldRow(
            label: "Top N Series",
            hint: usedInFormula
                ? "Formula operands cannot set top; set top on the widget instead."
                : "Optional limit for grouped metric series.",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "top"),
            diagnostics: diagnostics(for: "top", in: allDiagnostics)
        ) {
            DashboardInspectorNonNegativeIntField(
                label: "Top N",
                placeholder: "Unlimited",
                value: query.top,
                onCommit: { newTop in
                    try? session.updateNamedQuery(id: query.id) { try $0.setTop(newTop) }
                    onSessionMutated?()
                }
            )
        }
    }

    @ViewBuilder
    private func logQueryControls(
        for query: DashboardNamedQueryDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Log Search (q)",
            hint: "Optional full-text query; supports $variable interpolation.",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "q"),
            diagnostics: diagnostics(for: "q", in: allDiagnostics)
        ) {
            TextField(
                "Search query",
                text: Binding(
                    get: { query.search ?? "" },
                    set: { newSearch in
                        try? session.updateNamedQuery(id: query.id) { $0.setSearch(newSearch) }
                        onSessionMutated?()
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Log search query")
        }

        DashboardInspectorFieldRow(
            label: "Log Levels",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "levels"),
            diagnostics: diagnostics(matchingPrefix: "levels", in: allDiagnostics)
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                ForEach(DashboardInspectorValidation.canonicalLogLevels, id: \.self) { level in
                    let isSelected = query.levels.contains(level)
                    Button(level.rawValue) {
                        var next = query.levels
                        if isSelected { next.removeAll { $0 == level } } else { next.append(level) }
                        try? session.updateNamedQuery(id: query.id) { $0.setLevels(next) }
                        onSessionMutated?()
                    }
                    .font(ObserveTypography.codeCompact)
                    .padding(.horizontal, ObserveSpacing.xs)
                    .padding(.vertical, ObserveSpacing.xxs)
                    .background(
                        isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl,
                        in: Capsule()
                    )
                    .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                    .buttonStyle(.plain)
                    .accessibilityLabel("Toggle log level \(level.rawValue)")
                }
            }
        }
    }

    @ViewBuilder
    private func commonProjectAndWhereControls(
        for query: DashboardNamedQueryDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Project Override",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "project"),
            diagnostics: diagnostics(for: "project", in: allDiagnostics)
        ) {
            TextField(
                "Inherit board project",
                text: Binding(
                    get: { query.project ?? "" },
                    set: { newProject in
                        try? session.updateNamedQuery(id: query.id) { $0.setProject(newProject) }
                        onSessionMutated?()
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Query project override")
        }

        DashboardInspectorFieldRow(
            label: "Where Filters",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "where"),
            diagnostics: diagnostics(matchingPrefix: "where", in: allDiagnostics)
        ) {
            DashboardInspectorKeyValueEditor(label: "where", filters: query.whereFilters) { updated in
                try? session.updateNamedQuery(id: query.id) { $0.setWhereFilters(updated) }
                onSessionMutated?()
            }
        }
    }

    @ViewBuilder
    private func commonDurationControls(
        for query: DashboardNamedQueryDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Step Override",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "step"),
            diagnostics: diagnostics(for: "step", in: allDiagnostics)
                + (stepError.map { [DashboardInspectorDiagnostic(field: "step", message: $0)] } ?? [])
        ) {
            TextField("e.g. 1m", text: $stepDraft)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Query step override")
                .onChange(of: stepDraft) { _, newValue in
                    commitDuration(newValue, errorBinding: $stepError) { normalized in
                        try? session.updateNamedQuery(id: query.id) { $0.setStep(normalized) }
                    }
                }
        }

        DashboardInspectorFieldRow(
            label: "Range Override",
            isHighlighted: focusedTarget == .namedQueryField(id: query.id, field: "range"),
            diagnostics: diagnostics(for: "range", in: allDiagnostics)
                + (rangeError.map { [DashboardInspectorDiagnostic(field: "range", message: $0)] } ?? [])
        ) {
            TextField("Inherit board range", text: $rangeDraft)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Query range override")
                .onChange(of: rangeDraft) { _, newValue in
                    commitDuration(newValue, errorBinding: $rangeError) { normalized in
                        try? session.updateNamedQuery(id: query.id) { $0.setRange(normalized) }
                    }
                }
        }
    }

    private func queryImpactSummary(_ impact: DashboardRefactorImpact) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            if !impact.references.isEmpty {
                Text("Referenced by \(impact.references.count) consumer(s)")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            if impact.isBlockedByUnparsableFormulas {
                Text("Rename blocked: fix unparsable formulas first.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.severityCritical)
            }
        }
        .padding(ObserveSpacing.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceRecessed, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
    }

    private func diagnostics(
        for field: String,
        in list: [DashboardInspectorDiagnostic]
    ) -> [DashboardInspectorDiagnostic] {
        list.filter { $0.field == field }
    }

    private func diagnostics(
        matchingPrefix prefix: String,
        in list: [DashboardInspectorDiagnostic]
    ) -> [DashboardInspectorDiagnostic] {
        list.filter { $0.field?.hasPrefix(prefix) == true }
    }
}
