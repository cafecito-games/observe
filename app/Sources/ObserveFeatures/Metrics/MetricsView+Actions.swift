// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

extension MetricsView {
    internal var bottomActionBar: some View {
        HStack(spacing: ObserveSpacing.sm) {
            Button {
                isPresentingSaveQuery = true
            } label: {
                Text("Save query")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.surfaceControl)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                            .stroke(ObserveColors.borderStrong, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!store.query.hasMetricName)

            Button {
                activeAlertDraft = store.makeAlertRuleDraft()
            } label: {
                Text(store.needsAlertProject ? "Select project to alert" : "Alert on this")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textOnAccent)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.accent)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!store.query.hasMetricName || store.needsAlertProject)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.vertical, ObserveSpacing.md)
        .background(ObserveColors.backgroundPrimary)
    }
}
