// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for the `transactions` dashboard widget.
///
/// Renders ranked transaction groups with nearest-rank p99 latency, sample throughput, non-color
/// error-rate cues, honest returned-sample captions, long-name expansion, and tap-to-trace
/// navigation by representative `traceID`.
@MainActor
public struct DashboardTransactionsWidgetView: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    public let presentation: DashboardTransactionsPresentation
    public let onOpenTrace: ((String) -> Void)?

    @State private var expandedRowIDs: Set<String> = []

    public init(
        presentation: DashboardTransactionsPresentation,
        onOpenTrace: ((String) -> Void)? = nil
    ) {
        self.presentation = presentation
        self.onOpenTrace = onOpenTrace
    }

    public var body: some View {
        if presentation.hasOnlyInvalidRecords {
            DashboardWidgetFailureView(
                title: "Invalid transaction data",
                message: presentation.sampleCaption,
                severity: .warning
            )
        } else if presentation.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: "point.3.connected.trianglepath.dotted",
                title: "No transactions",
                subtitle: "No performance transactions matched this query in the selected time range."
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                if !dynamicTypeSize.isAccessibilitySize {
                    tableColumnHeader
                }

                VStack(alignment: .leading, spacing: 0) {
                    ForEach(presentation.rows) { row in
                        transactionRow(row)
                    }
                }
                .background(ObserveColors.surfaceRecessed)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                        .stroke(ObserveColors.borderSubtle, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))

                sampleFooter
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .onChange(of: presentation.rows.map(\.id)) { _, ids in
                let validIDs = Set(ids)
                expandedRowIDs = expandedRowIDs.intersection(validIDs)
            }
        }
    }

    private var tableColumnHeader: some View {
        HStack(spacing: ObserveSpacing.sm) {
            Text("TRANSACTION")
                .frame(maxWidth: .infinity, alignment: .leading)
            Text("P99")
                .frame(minWidth: 58, alignment: .trailing)
            Text("RATE")
                .frame(minWidth: 58, alignment: .trailing)
            Text("ERR")
                .frame(minWidth: 56, alignment: .trailing)
        }
        .font(ObserveTypography.microLabel)
        .tracking(ObserveTypography.sectionHeaderTracking)
        .foregroundStyle(ObserveColors.textTertiary)
        .padding(.horizontal, ObserveSpacing.sm)
        .accessibilityHidden(true)
    }

    @ViewBuilder
    private func transactionRow(_ row: DashboardTransactionSummaryRow) -> some View {
        let isExpanded = expandedRowIDs.contains(row.id)
        let canOpenTrace = row.representativeTraceID != nil && onOpenTrace != nil

        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            rowPrimaryAction(row: row, isExpanded: isExpanded)
            rowExpansionFooter(row: row, isExpanded: isExpanded, canOpenTrace: canOpenTrace)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .overlay(alignment: .bottom) {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
        }
    }
}

extension DashboardTransactionsWidgetView {
    @ViewBuilder
    private func rowPrimaryAction(
        row: DashboardTransactionSummaryRow,
        isExpanded: Bool
    ) -> some View {
        if let traceID = row.representativeTraceID, let onOpenTrace {
            Button {
                onOpenTrace(traceID)
            } label: {
                rowContent(row: row, isExpanded: isExpanded, showsChevron: true)
                    .frame(
                        maxWidth: .infinity,
                        minHeight: DashboardLayoutTokens.minimumTouchTarget,
                        alignment: .leading
                    )
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(row.accessibilityLabel)
            .accessibilityHint("Opens Trace Detail for representative trace \(traceID).")
        } else {
            rowContent(row: row, isExpanded: isExpanded, showsChevron: false)
                .frame(
                    maxWidth: .infinity,
                    minHeight: DashboardLayoutTokens.minimumTouchTarget,
                    alignment: .leading
                )
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(row.accessibilityLabel)
        }
    }

    @ViewBuilder
    private func rowExpansionFooter(
        row: DashboardTransactionSummaryRow,
        isExpanded: Bool,
        canOpenTrace: Bool
    ) -> some View {
        if row.name.count > 44 && !dynamicTypeSize.isAccessibilitySize {
            Button {
                if isExpanded {
                    expandedRowIDs.remove(row.id)
                } else {
                    expandedRowIDs.insert(row.id)
                }
            } label: {
                Text(isExpanded ? "Collapse name" : "Show full name")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.accentText)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(isExpanded ? "Collapse transaction name" : "Show full transaction name")
        }

        if canOpenTrace && isExpanded, let traceID = row.representativeTraceID {
            Text("Representative trace \(LogRecordDisplayHelper.abbreviatedTraceID(traceID))")
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textTertiary)
        }
    }

    @ViewBuilder
    private func rowContent(
        row: DashboardTransactionSummaryRow,
        isExpanded: Bool,
        showsChevron: Bool
    ) -> some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                HStack(alignment: .top, spacing: ObserveSpacing.xs) {
                    nameAndOperation(row: row, lineLimit: nil)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if showsChevron {
                        chevronIcon
                    }
                }
                ObserveFlowLayout(horizontalSpacing: ObserveSpacing.md, verticalSpacing: ObserveSpacing.xs) {
                    metricChip(label: "p99", value: row.formattedP99)
                    metricChip(label: "rate", value: row.formattedThroughput)
                    errorBadge(row: row)
                    metricChip(
                        label: "samples",
                        value: DashboardTelemetryFormatting.formatCount(row.sampleCount)
                    )
                }
            }
        } else {
            HStack(alignment: .center, spacing: ObserveSpacing.sm) {
                nameAndOperation(row: row, lineLimit: isExpanded ? nil : 1)
                    .frame(maxWidth: .infinity, alignment: .leading)

                Text(row.formattedP99)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .monospacedDigit()
                    .frame(minWidth: 58, alignment: .trailing)

                Text(row.formattedThroughput)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .monospacedDigit()
                    .frame(minWidth: 58, alignment: .trailing)

                errorBadge(row: row)
                    .frame(minWidth: 56, alignment: .trailing)

                if showsChevron {
                    chevronIcon
                }
            }
        }
    }

    private func nameAndOperation(row: DashboardTransactionSummaryRow, lineLimit: Int?) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(row.name)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(lineLimit)
                .fixedSize(horizontal: false, vertical: true)

            HStack(spacing: ObserveSpacing.xs) {
                if let operation = row.operation {
                    Text(operation)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                }
                Text("\(DashboardTelemetryFormatting.formatCount(row.sampleCount)) samples")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
                    .lineLimit(1)
            }
        }
    }

    private func metricChip(label: String, value: String) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
            Text(value)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textPrimary)
                .monospacedDigit()
        }
    }

    private func errorBadge(row: DashboardTransactionSummaryRow) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: errorSymbolName(for: row.errorSeverity))
                .font(ObserveTypography.microLabel)
                .accessibilityHidden(true)
            Text(row.formattedErrorRate)
                .font(ObserveTypography.codeCompact)
                .monospacedDigit()
        }
        .foregroundStyle(errorForegroundColor(for: row.errorSeverity))
    }

    private var chevronIcon: some View {
        Image(systemName: "chevron.right")
            .font(ObserveTypography.microLabel)
            .foregroundStyle(ObserveColors.textTertiary)
            .accessibilityHidden(true)
    }

    private var sampleFooter: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.xs) {
            Image(
                systemName: presentation.isSampleLimited ? "info.circle.fill" : "chart.bar.doc.horizontal"
            )
            .font(ObserveTypography.caption)
            .foregroundStyle(
                presentation.isSampleLimited ? ObserveColors.severityWarning : ObserveColors.textTertiary
            )
            .accessibilityHidden(true)

            Text(presentation.sampleCaption)
                .font(ObserveTypography.caption)
                .foregroundStyle(
                    presentation.isSampleLimited ? ObserveColors.severityWarning : ObserveColors.textSecondary
                )
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
    }

    private func errorSymbolName(for severity: ObserveSeverity) -> String {
        switch severity {
        case .critical:
            return "xmark.octagon.fill"
        case .warning:
            return "exclamationmark.triangle.fill"
        case .healthy:
            return "checkmark.circle"
        case .neutral:
            return "minus.circle"
        }
    }

    private func errorForegroundColor(for severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical:
            return ObserveColors.severityCritical
        case .warning:
            return ObserveColors.severityWarning
        case .healthy, .neutral:
            return ObserveColors.textSecondary
        }
    }
}
