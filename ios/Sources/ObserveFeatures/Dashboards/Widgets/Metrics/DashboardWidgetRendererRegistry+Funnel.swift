// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    internal static func makeFunnelRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                FunnelWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
            },
            projection: LoadedChromeProjection(
                subtitle: \.subtitle,
                severity: \.severity,
                accessibility: \.accessibilitySummary
            ),
            makeView: { context, outcome in
                FunnelWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    widthMode: context.widthMode,
                    outcome: outcome
                )
            }
        )
    }
}
