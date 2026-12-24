// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

extension DashboardWidgetRendererRegistry {
    /// Registers the concrete `diagram` widget renderer supporting local Mermaid diagram rendering
    /// and live metric overlays.
    public static func diagramWidgets(
        syntaxRegistry: DashboardDiagramSyntaxRendererRegistry = .default
    ) -> DashboardWidgetRendererRegistry {
        var registry = DashboardWidgetRendererRegistry()
        registry.register(
            .diagram,
            registration: DashboardWidgetRegistration(
                chrome: { context in
                    DashboardDiagramPresentation.chrome(
                        for: context,
                        syntaxRegistry: syntaxRegistry
                    )
                },
                makeBody: { context in
                    DashboardDiagramWidgetView(
                        context: context,
                        syntaxRegistry: syntaxRegistry
                    )
                }
            )
        )
        return registry
    }
}
