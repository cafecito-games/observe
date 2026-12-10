// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Compact variables footer designed to sit at the foot of the edit-mode widget palette (`#243`).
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
            HStack {
                Text("VARIABLES")
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityAddTraits(.isHeader)

                Spacer(minLength: 0)

                Button {
                    if let onAddVariable {
                        onAddVariable()
                    } else {
                        addNextDefaultVariable()
                    }
                } label: {
                    Label("Add", systemImage: "plus")
                        .labelStyle(.iconOnly)
                        .font(ObserveTypography.captionSemibold)
                }
                .buttonStyle(.bordered)
                .controlSize(.mini)
                .accessibilityLabel("Add template variable")
            }

            if session.draft.variables.isEmpty {
                Text("No variables yet")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    ForEach(session.draft.variables) { variable in
                        footerRow(for: variable)
                    }
                }
            }
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.surfaceRecessed, in: RoundedRectangle(cornerRadius: ObserveRadius.md))
    }

    private func footerRow(for variable: DashboardVariableDraft) -> some View {
        let isSelected = session.selection == .variable(variable.id)
        return Button {
            try? session.select(.variable(variable.id))
            onSelectVariable?(variable.id)
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Text("$\(variable.name)")
                    .font(ObserveTypography.code)
                    .foregroundStyle(
                        isSelected ? ObserveColors.accentText : ObserveColors.textPrimary
                    )
                Spacer(minLength: 0)
                Text(variable.from == .dimension ? "dimension" : "\(variable.values.count) vals")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
            .padding(.horizontal, ObserveSpacing.xs)
            .padding(.vertical, ObserveSpacing.xxs)
            .background(
                isSelected ? ObserveColors.surfaceSelected : Color.clear,
                in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
            )
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Edit variable \(variable.name)")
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
        if !existing.contains("env") { return "env" }
        var suffix = 1
        while existing.contains("var_\(suffix)") {
            suffix += 1
        }
        return "var_\(suffix)"
    }
}
