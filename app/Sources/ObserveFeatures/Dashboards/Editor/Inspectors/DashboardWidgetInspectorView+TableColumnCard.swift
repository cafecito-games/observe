// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func tableColumnCard(
        column: DashboardTableColumnDraft,
        index: Int,
        totalCount: Int,
        widget: DashboardWidgetDraft
    ) -> some View {
        let isFormula = column.formula != nil
        return VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            tableColumnCardHeader(column: column, index: index, totalCount: totalCount, widget: widget)
            tableColumnIdentityFields(column: column, index: index, widget: widget)
            tableColumnSourceControls(column: column, index: index, isFormula: isFormula, widget: widget)
            tableColumnOptionControls(column: column, index: index, widget: widget)
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.surfaceControl, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
    }

    private func tableColumnCardHeader(
        column: DashboardTableColumnDraft,
        index: Int,
        totalCount: Int,
        widget: DashboardWidgetDraft
    ) -> some View {
        HStack {
            Text("Column \(index + 1)")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textSecondary)
            Spacer()
            Button {
                moveTableColumn(in: widget, from: index, delta: -1)
            } label: {
                Image(systemName: "arrow.up")
            }
            .disabled(index == 0)
            .accessibilityLabel("Move column \(column.columnID) up")

            Button {
                moveTableColumn(in: widget, from: index, delta: 1)
            } label: {
                Image(systemName: "arrow.down")
            }
            .disabled(index + 1 >= totalCount)
            .accessibilityLabel("Move column \(column.columnID) down")

            Button(role: .destructive) {
                removeTableColumn(in: widget, at: index)
            } label: {
                Image(systemName: "trash")
            }
            .accessibilityLabel("Remove column \(column.columnID)")
        }
        .buttonStyle(.borderless)
    }

    @ViewBuilder
    private func tableColumnIdentityFields(
        column: DashboardTableColumnDraft,
        index: Int,
        widget: DashboardWidgetDraft
    ) -> some View {
        TextField(
            "Column ID",
            text: Binding(
                get: { column.columnID },
                set: { newValue in
                    updateTableColumn(in: widget, at: index) { col in
                        col.columnID = newValue.trimmingCharacters(in: .whitespacesAndNewlines)
                    }
                }
            )
        )
        .font(ObserveTypography.codeCompact)
        .textFieldStyle(.roundedBorder)
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)

        TextField(
            "Heading label (optional)",
            text: Binding(
                get: { column.label ?? "" },
                set: { newValue in
                    updateTableColumn(in: widget, at: index) { col in
                        col.label = DashboardEditValidation.normalizeOptionalString(newValue)
                    }
                }
            )
        )
        .font(ObserveTypography.body)
        .textFieldStyle(.roundedBorder)
    }

    @ViewBuilder
    private func tableColumnSourceControls(
        column: DashboardTableColumnDraft,
        index: Int,
        isFormula: Bool,
        widget: DashboardWidgetDraft
    ) -> some View {
        Picker(
            "Source",
            selection: Binding<Bool>(
                get: { isFormula },
                set: { useFormula in
                    setTableColumnFormulaMode(in: widget, at: index, useFormula: useFormula)
                }
            )
        ) {
            Text("Query").tag(false)
            Text("Formula").tag(true)
        }
        .pickerStyle(.segmented)

        if isFormula {
            tableColumnFormulaFields(column: column, index: index, widget: widget)
        } else {
            tableQueryPicker(column: column, index: index, widget: widget)
        }
    }

    @ViewBuilder
    private func tableColumnFormulaFields(
        column: DashboardTableColumnDraft,
        index: Int,
        widget: DashboardWidgetDraft
    ) -> some View {
        TextField(
            "Formula name or expression",
            text: Binding(
                get: { column.formula ?? "" },
                set: { newValue in
                    setTableColumnFormulaText(in: widget, at: index, text: newValue)
                }
            )
        )
        .font(ObserveTypography.codeCompact)
        .textFieldStyle(.roundedBorder)
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)

        Picker(
            "Aggregation Order",
            selection: Binding<DashboardAggregationOrder?>(
                get: { column.aggregationOrder },
                set: { newOrder in
                    updateTableColumn(in: widget, at: index) { col in
                        col.aggregationOrder = newOrder
                    }
                }
            )
        ) {
            Text("Before (default)").tag(DashboardAggregationOrder?.none)
            Text("Before").tag(DashboardAggregationOrder?.some(.before))
            Text("After").tag(DashboardAggregationOrder?.some(.after))
        }
    }

    private func tableQueryPicker(
        column: DashboardTableColumnDraft,
        index: Int,
        widget: DashboardWidgetDraft
    ) -> some View {
        let metricQueries = session.draft.queries
            .filter { ($0.source ?? .metrics) == .metrics }
            .sorted { $0.name < $1.name }

        return Picker(
            "Named Query",
            selection: Binding<String>(
                get: { column.query ?? "" },
                set: { newName in
                    updateTableColumn(in: widget, at: index) { col in
                        col.query = DashboardEditValidation.normalizeOptionalString(newName)
                    }
                }
            )
        ) {
            Text("Select query…").tag("")
            ForEach(metricQueries) { query in
                Text(query.name).tag(query.name)
            }
        }
    }

    @ViewBuilder
    private func tableColumnOptionControls(
        column: DashboardTableColumnDraft,
        index: Int,
        widget: DashboardWidgetDraft
    ) -> some View {
        Picker(
            "Aggregation",
            selection: Binding<MetricAggregation?>(
                get: { column.aggregation },
                set: { newAgg in
                    updateTableColumn(in: widget, at: index) { col in col.aggregation = newAgg }
                }
            )
        ) {
            Text("Query Default").tag(MetricAggregation?.none)
            ForEach(DashboardInspectorValidation.canonicalMetricAggregations, id: \.self) { agg in
                Text(agg.rawValue).tag(MetricAggregation?.some(agg))
            }
        }

        TextField(
            "Unit (e.g. ms, %, req/s)",
            text: Binding(
                get: { column.unit ?? "" },
                set: { newUnit in
                    updateTableColumn(in: widget, at: index) { col in
                        col.unit = DashboardEditValidation.normalizeOptionalString(newUnit)
                    }
                }
            )
        )
        .font(ObserveTypography.codeCompact)
        .textFieldStyle(.roundedBorder)
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)

        Toggle(
            "Show cell sparkline",
            isOn: Binding(
                get: { column.sparkline },
                set: { enabled in
                    updateTableColumn(in: widget, at: index) { col in col.sparkline = enabled }
                }
            )
        )
        .font(ObserveTypography.body)

        tableColumnThresholdsControl(column: column, index: index, widget: widget)
    }

    private func tableColumnThresholdsControl(
        column: DashboardTableColumnDraft,
        index: Int,
        widget: DashboardWidgetDraft
    ) -> some View {
        DashboardInspectorColourThresholdsEditor(
            thresholds: column.colourBy,
            onUpdate: { updated in
                setTableColumnThresholds(in: widget, at: index, thresholds: updated)
            },
            onValidationStateChanged: nil
        )
    }
}
