// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI
import UIKit

/// Non-submitting "Alert on this" rule draft sheet.
///
/// Pre-fills an Observe `alerts.yaml` `metric_threshold` draft directly from the canonical
/// ``MetricExplorerQuery``, explains that device tokens are read-only for alert rules, and
/// provides copy and share affordances without any submit action.
@MainActor
internal struct MetricAlertDraftSheet: View {
    @Environment(\.dismiss) private var dismiss
    @State private var draft: MetricAlertRuleDraft
    @State private var thresholdText: String
    @State private var didCopyYAML: Bool = false

    private static let forDurationOptions: [String] = ["1m", "2m", "5m", "10m", "15m"]

    init(draft: MetricAlertRuleDraft) {
        _draft = State(initialValue: draft)
        let formatted: String
        if abs(draft.threshold.rounded() - draft.threshold) < 1e-9 {
            formatted = String(format: "%.0f", draft.threshold)
        } else {
            formatted = String(draft.threshold)
        }
        _thresholdText = State(initialValue: formatted)
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                    readOnlyNoticeBanner
                    draftParametersCard
                    yamlPreviewCard
                    cliCommandsCard
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.vertical, ObserveSpacing.lg)
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .safeAreaInset(edge: .bottom) {
                actionBar
            }
            .navigationTitle("Alert Rule Draft")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") {
                        dismiss()
                    }
                }
            }
        }
    }

    private var readOnlyNoticeBanner: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.md) {
            Image(systemName: "lock.shield")
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.accentText)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("Draft only — apply via CLI")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(MetricAlertRuleDraft.readOnlyExplanation)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.accentSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.accentBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var draftParametersCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Text("RULE PARAMETERS")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            VStack(spacing: ObserveSpacing.md) {
                parameterRow(label: "Rule ID") {
                    TextField("Rule ID", text: $draft.ruleID)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .multilineTextAlignment(.trailing)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }

                Divider().overlay(ObserveColors.borderSubtle)

                parameterRow(label: "Metric") {
                    Text(draft.query.metricName)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                }

                Divider().overlay(ObserveColors.borderSubtle)

                parameterRow(label: "Aggregation") {
                    if draft.query.aggregations.count > 1 {
                        Picker("Aggregation", selection: $draft.aggregation) {
                            ForEach(draft.query.aggregations, id: \.self) { aggregation in
                                Text(aggregation.rawValue).tag(aggregation)
                            }
                        }
                        .pickerStyle(.menu)
                    } else {
                        Text(draft.aggregation.rawValue)
                            .font(ObserveTypography.code)
                            .foregroundStyle(ObserveColors.textPrimary)
                    }
                }

                Divider().overlay(ObserveColors.borderSubtle)

                parameterRow(label: "Severity") {
                    Picker("Severity", selection: $draft.severity) {
                        ForEach(MetricAlertDraftSeverity.allCases, id: \.self) { severity in
                            Text(severity.rawValue).tag(severity)
                        }
                    }
                    .pickerStyle(.segmented)
                    .frame(maxWidth: 210)
                }

                Divider().overlay(ObserveColors.borderSubtle)

                parameterRow(label: "Condition") {
                    conditionEditor
                }

                Divider().overlay(ObserveColors.borderSubtle)

                parameterRow(label: "For duration") {
                    Picker("For", selection: $draft.forDuration) {
                        ForEach(Self.forDurationOptions, id: \.self) { option in
                            Text(option).tag(option)
                        }
                    }
                    .pickerStyle(.menu)
                }
            }
            .padding(ObserveSpacing.md)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }
    }
}

extension MetricAlertDraftSheet {
    private var conditionEditor: some View {
        HStack(spacing: ObserveSpacing.sm) {
            Picker("Operator", selection: $draft.comparisonOperator) {
                ForEach(MetricAlertDraftOperator.allCases, id: \.self) { comparisonOperator in
                    Text(comparisonOperator.rawValue).tag(comparisonOperator)
                }
            }
            .pickerStyle(.menu)

            TextField("Threshold", text: $thresholdText)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .keyboardType(.decimalPad)
                .multilineTextAlignment(.trailing)
                .frame(width: 88)
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, ObserveSpacing.xs)
                .background(ObserveColors.surfaceControl)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                .onChange(of: thresholdText) { _, newValue in
                    let trimmed = newValue.trimmingCharacters(in: .whitespacesAndNewlines)
                    if let parsed = Double(trimmed), parsed.isFinite {
                        draft.threshold = parsed
                    }
                }
        }
    }

    private var yamlPreviewCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("ALERTS.YAML DRAFT")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            ScrollView(.horizontal, showsIndicators: false) {
                Text(draft.yamlSnippet)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(ObserveSpacing.md)
            .background(ObserveColors.surfaceRecessed)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
    }

    private var cliCommandsCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("APPLY FROM YOUR LAPTOP")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text(MetricAlertRuleDraft.validateCommand)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textSecondary)
                Text(MetricAlertRuleDraft.submitCommand)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
            }
            .textSelection(.enabled)
            .padding(ObserveSpacing.md)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
    }

    private var actionBar: some View {
        HStack(spacing: ObserveSpacing.sm) {
            Button {
                UIPasteboard.general.string = draft.yamlSnippet
                didCopyYAML = true
            } label: {
                Label(
                    didCopyYAML ? "Copied YAML" : "Copy YAML",
                    systemImage: didCopyYAML ? "checkmark" : "doc.on.doc"
                )
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textOnAccent)
                .frame(maxWidth: .infinity)
                .padding(.vertical, ObserveSpacing.md)
                .background(ObserveColors.accent)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)

            ShareLink(
                item: draft.yamlSnippet,
                subject: Text("Observe alert draft: \(draft.ruleID)")
            ) {
                Label("Share", systemImage: "square.and.arrow.up")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .padding(.horizontal, ObserveSpacing.lg)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.surfaceControl)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                            .stroke(ObserveColors.borderStrong, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.vertical, ObserveSpacing.md)
        .background(ObserveColors.backgroundSecondary)
        .overlay(alignment: .top) {
            Divider().overlay(ObserveColors.borderSubtle)
        }
    }

    private func parameterRow<Content: View>(
        label: String,
        @ViewBuilder content: () -> Content
    ) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Text(label)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
            Spacer(minLength: ObserveSpacing.sm)
            content()
        }
    }
}
