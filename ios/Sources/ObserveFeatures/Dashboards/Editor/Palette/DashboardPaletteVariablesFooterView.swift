// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Default pinned board-variables footer displayed at the bottom of the widget palette, providing
/// a clean handoff slot for the board-variables inspector (#243).
@MainActor
public struct DashboardPaletteVariablesFooterView: View {
    public let session: DashboardEditSession
    public let onSelectVariable: ((UUID) -> Void)?
    public let onAddVariable: (() -> Void)?

    public init(
        session: DashboardEditSession,
        onSelectVariable: ((UUID) -> Void)? = nil,
        onAddVariable: (() -> Void)? = nil
    ) {
        self.session = session
        self.onSelectVariable = onSelectVariable
        self.onAddVariable = onAddVariable
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("VARIABLES")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityAddTraits(.isHeader)

            if session.draft.variables.isEmpty {
                Text("No board variables")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
            } else {
                ForEach(session.draft.variables) { variable in
                    Button {
                        if let onSelectVariable {
                            onSelectVariable(variable.id)
                        } else {
                            try? session.select(.variable(variable.id))
                        }
                    } label: {
                        HStack(spacing: ObserveSpacing.xs) {
                            Text("$\(variable.name)")
                                .font(ObserveTypography.code)
                                .foregroundStyle(ObserveColors.severityHealthy)
                                .lineLimit(1)
                            Spacer(minLength: ObserveSpacing.xs)
                            Text(variableSummary(variable))
                                .font(ObserveTypography.caption)
                                .foregroundStyle(ObserveColors.textMuted)
                        }
                        .padding(.vertical, ObserveSpacing.xxs)
                        .frame(maxWidth: .infinity, minHeight: 32, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Variable \(variable.name), \(variableSummary(variable))")
                }
            }

            if let onAddVariable {
                Button(action: onAddVariable) {
                    Text("+ Add variable")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)
                        .frame(
                            maxWidth: .infinity,
                            minHeight: DashboardLayoutTokens.minimumTouchTarget,
                            alignment: .leading
                        )
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Add board variable")
            }
        }
        .padding(.horizontal, ObserveSpacing.xs)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("dashboard-palette-variables-footer")
    }

    private func variableSummary(_ variable: DashboardVariableDraft) -> String {
        if let from = variable.from {
            return from.rawValue
        }
        let count = variable.values.count
        return count == 1 ? "1 value" : "\(count) values"
    }
}
