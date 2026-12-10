// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

extension MetricAlertDraftSheet {
    var metricHero: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            ZStack {
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .fill(ObserveColors.accentSurface)
                    .frame(width: 48, height: 48)
                Image(systemName: "bell.badge.waveform")
                    .font(.system(size: 20, weight: .semibold))
                    .foregroundStyle(ObserveColors.accentText)
                    .accessibilityHidden(true)
            }

            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("Alert on this metric")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(draft.query.metricName)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
            Spacer(minLength: ObserveSpacing.sm)
            Text(draft.aggregation.rawValue.uppercased())
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.accentText)
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, ObserveSpacing.xs + 1)
                .background(ObserveColors.accentSurface)
                .clipShape(Capsule())
        }
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.surfaceCard)
        .overlay(cardBorder)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    var conditionSection: some View {
        section(title: "Condition", subtitle: conditionSummary) {
            VStack(spacing: 0) {
                formRow(title: "Trigger when") {
                    Picker("Trigger when", selection: $draft.comparisonOperator) {
                        ForEach(MetricAlertDraftOperator.allCases, id: \.self) { comparisonOperator in
                            Text(comparisonOperator.displayName).tag(comparisonOperator)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                }

                divider

                formRow(title: "Threshold") {
                    TextField("Value", text: $thresholdText)
                        .font(ObserveTypography.statValue)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .keyboardType(.decimalPad)
                        .multilineTextAlignment(.trailing)
                        .focused($focusedField, equals: .threshold)
                        .frame(maxWidth: 150)
                        .onChange(of: thresholdText) { _, newValue in
                            updateThreshold(newValue)
                        }
                }

                divider

                formRow(title: "Look back") {
                    Picker("Look back", selection: $draft.windowDuration) {
                        ForEach(Self.windowOptions, id: \.self) { option in
                            Text(Self.durationLabel(option)).tag(option)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                }

                divider

                formRow(title: "Trigger after") {
                    Picker("Trigger after", selection: $draft.forDuration) {
                        ForEach(Self.forDurationOptions, id: \.self) { option in
                            Text(option == "0s" ? "Immediately" : Self.durationLabel(option)).tag(option)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                }
            }
            .formCard()
        }
    }

    var deliverySection: some View {
        section(title: "Delivery", subtitle: "Choose the urgency and where your team should be notified.") {
            VStack(spacing: ObserveSpacing.md) {
                Picker("Severity", selection: $draft.severity) {
                    ForEach(MetricAlertDraftSeverity.allCases, id: \.self) { severity in
                        Text(severity.displayName).tag(severity)
                    }
                }
                .pickerStyle(.segmented)

                VStack(spacing: 0) {
                    destinationRow
                    divider
                    Toggle(isOn: $draft.notifyResolved) {
                        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                            Text("Recovery notification")
                                .font(ObserveTypography.bodySemibold)
                                .foregroundStyle(ObserveColors.textPrimary)
                            Text("Let the team know when this returns to normal.")
                                .font(ObserveTypography.caption)
                                .foregroundStyle(ObserveColors.textSecondary)
                        }
                    }
                    .tint(ObserveColors.accent)
                    .padding(ObserveSpacing.md)
                }
                .formCard()
            }
        }
    }

    @ViewBuilder
    var destinationRow: some View {
        if isLoadingDestinations {
            HStack(spacing: ObserveSpacing.sm) {
                Text("Notify")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Spacer()
                ProgressView()
                    .controlSize(.small)
                Text("Loading channels…")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            .padding(ObserveSpacing.md)
        } else if let destinationErrorMessage {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                Text("Channels unavailable")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(destinationErrorMessage)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                Button("Try again") {
                    Task { await loadDestinations() }
                }
                .font(ObserveTypography.captionSemibold)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(ObserveSpacing.md)
        } else if destinations.isEmpty {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("No notification channels")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text("Add a notification destination on the server before creating this alert.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(ObserveSpacing.md)
        } else {
            formRow(title: "Notify") {
                Picker("Notify", selection: $selectedDestination) {
                    ForEach(destinations) { destination in
                        Text(Self.destinationLabel(destination)).tag(Optional(destination.name))
                    }
                }
                .labelsHidden()
                .pickerStyle(.menu)
            }
        }
    }

    var detailsSection: some View {
        section(title: "Details", subtitle: "A clear name makes the alert easy to find later.") {
            VStack(spacing: 0) {
                formRow(title: "Alert name") {
                    TextField("Alert name", text: $draft.ruleID)
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .multilineTextAlignment(.trailing)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .focused($focusedField, equals: .name)
                }
                divider
                summaryRow(title: "Project", value: draft.project)
                if !draft.query.whereFilters.isEmpty {
                    divider
                    summaryRow(title: "Filters", value: filterSummary)
                }
                if !draft.query.groupBy.isEmpty {
                    divider
                    summaryRow(title: "Group by", value: draft.query.groupBy.joined(separator: ", "))
                }
            }
            .formCard()
        }
    }

    var actionBar: some View {
        VStack(spacing: 0) {
            Divider().overlay(ObserveColors.borderSubtle)
            Button {
                focusedField = nil
                Task { await createAlert() }
            } label: {
                HStack(spacing: ObserveSpacing.sm) {
                    if isSubmitting {
                        ProgressView()
                            .tint(ObserveColors.textOnAccent)
                    } else {
                        Image(systemName: "bell.badge.fill")
                            .accessibilityHidden(true)
                    }
                    Text(isSubmitting ? "Creating alert…" : "Create alert")
                }
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textOnAccent)
                .frame(maxWidth: .infinity)
                .padding(.vertical, ObserveSpacing.md + 2)
                .background(canSubmit ? ObserveColors.accent : ObserveColors.surfaceControl)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!canSubmit)
            .accessibilityHint("Creates this alert on the active Observe server")
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.vertical, ObserveSpacing.md)
        }
        .background(.ultraThinMaterial)
    }

    func successView(result: AlertRuleCreationResult) -> some View {
        VStack(spacing: ObserveSpacing.xxl) {
            Spacer()
            ZStack {
                Circle()
                    .fill(ObserveColors.severityHealthySurface)
                    .frame(width: 88, height: 88)
                Image(systemName: "checkmark")
                    .font(.system(size: 34, weight: .bold))
                    .foregroundStyle(ObserveColors.severityHealthy)
            }
            .accessibilityHidden(true)

            VStack(spacing: ObserveSpacing.sm) {
                Text("You're covered")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(successMessage(result: result))
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .multilineTextAlignment(.center)
            }

            VStack(spacing: 0) {
                summaryRow(title: "Metric", value: draft.query.metricName)
                divider
                summaryRow(title: "Condition", value: conditionSummary)
                divider
                summaryRow(title: "Severity", value: draft.severity.displayName)
            }
            .formCard()

            Spacer()
            Button("Done") {
                dismiss()
            }
            .font(ObserveTypography.bodySemibold)
            .foregroundStyle(ObserveColors.textOnAccent)
            .frame(maxWidth: .infinity)
            .padding(.vertical, ObserveSpacing.md + 2)
            .background(ObserveColors.accent)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
        }
        .padding(ObserveSpacing.xl)
    }

    func section<Content: View>(
        title: String,
        subtitle: String,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text(title)
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(subtitle)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            content()
        }
    }

    func formRow<Content: View>(title: String, @ViewBuilder content: () -> Content) -> some View {
        HStack(spacing: ObserveSpacing.md) {
            Text(title)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
            Spacer(minLength: ObserveSpacing.md)
            content()
        }
        .padding(ObserveSpacing.md)
        .frame(minHeight: 48)
    }

    func summaryRow(title: String, value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.md) {
            Text(title)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
            Spacer(minLength: ObserveSpacing.md)
            Text(value)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.trailing)
                .lineLimit(2)
        }
        .padding(ObserveSpacing.md)
        .frame(minHeight: 48)
    }

    func errorBanner(message: String) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.md) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(ObserveColors.severityCritical)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("Alert wasn't created")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(message)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.severityCriticalSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.severityCriticalBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    var divider: some View {
        Divider()
            .overlay(ObserveColors.borderSubtle)
            .padding(.leading, ObserveSpacing.md)
    }

    var cardBorder: some View {
        RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
            .stroke(ObserveColors.borderDefault, lineWidth: 1)
    }
}

extension View {
    fileprivate func formCard() -> some View {
        background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }
}
