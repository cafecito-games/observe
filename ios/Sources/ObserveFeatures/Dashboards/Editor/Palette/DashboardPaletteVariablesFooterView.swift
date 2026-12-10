// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Pinned board-variables footer displayed at the foot of the iPad edit-mode widget palette,
/// reflecting ``DashboardEditSession/draft`` variables and routing selection directly to the
/// persistent variables inspector.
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
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    ForEach(session.draft.variables) { variable in
                        footerRow(for: variable)
                    }
                }
            }

            Button {
                if let onAddVariable {
                    onAddVariable()
                } else {
                    addNextDefaultVariable()
                }
            } label: {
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
        .padding(.horizontal, ObserveSpacing.xs)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("dashboard-palette-variables-footer")
    }

    private func footerRow(for variable: DashboardVariableDraft) -> some View {
        let isSelected = session.selection == .variable(variable.id)
        let summary = variableSummary(variable)
        return Button {
            try? session.select(.variable(variable.id))
            onSelectVariable?(variable.id)
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Text("$\(variable.name)")
                    .font(ObserveTypography.code)
                    .foregroundStyle(
                        isSelected ? ObserveColors.accentText : ObserveColors.severityHealthy
                    )
                    .lineLimit(1)
                Spacer(minLength: ObserveSpacing.xs)
                Text(summary)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
            }
            .padding(.horizontal, ObserveSpacing.xs)
            .padding(.vertical, ObserveSpacing.xxs)
            .frame(maxWidth: .infinity, minHeight: 32, alignment: .leading)
            .background(
                isSelected ? ObserveColors.surfaceSelected : Color.clear,
                in: RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Variable \(variable.name), \(summary)")
        .accessibilityAddTraits(isSelected ? [.isSelected] : [])
    }

    private func variableSummary(_ variable: DashboardVariableDraft) -> String {
        if let from = variable.from {
            return from.rawValue
        }
        let count = variable.values.count
        return count == 1 ? "1 value" : "\(count) values"
    }

    private func addNextDefaultVariable() {
        let baseName = nextUniqueVariableName(in: session.draft)
        if let id = try? session.addVariable(name: baseName, from: .dimension) {
            try? session.select(.variable(id))
            onSelectVariable?(id)
        }
    }

    private func nextUniqueVariableName(in draft: DashboardDocumentDraft) -> String {
        let existing = Set(draft.variables.map(\.name))
        if !existing.contains("env") {
            return "env"
        }
        var suffix = 1
        while existing.contains("var_\(suffix)") {
            suffix += 1
        }
        return "var_\(suffix)"
    }
}
