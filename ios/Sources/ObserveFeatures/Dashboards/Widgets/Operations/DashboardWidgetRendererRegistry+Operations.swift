// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    /// Returns a widget renderer registry populated with all operational dashboard widgets:
    /// `alert_status`, `alert_list`, `issue_list`, and `note`.
    public static func operationalWidgets() -> DashboardWidgetRendererRegistry {
        var registry = DashboardWidgetRendererRegistry()
        registry.register(.alertStatus, registration: alertStatusRegistration())
        registry.register(.alertList, registration: alertListRegistration())
        registry.register(.issueList, registration: issueListRegistration())
        registry.register(.note, registration: noteRegistration())
        return registry
    }

    private static func alertStatusRegistration() -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                guard let presentation = makeAlertStatusPresentation(from: context) else {
                    return DashboardWidgetCardChrome()
                }
                return DashboardWidgetCardChrome(
                    subtitle: presentation.subtitle,
                    severity: presentation.cardSeverity,
                    headerStatus: presentation.headerStatus,
                    accessibilityValue: presentation.accessibilityValue
                )
            },
            makeBody: { context in
                if let presentation = makeAlertStatusPresentation(from: context) {
                    DashboardAlertStatusWidgetView(
                        presentation: presentation,
                        presentationMode: context.presentationMode
                    )
                } else {
                    DashboardWidgetEmptyView(
                        systemImage: "bell.slash",
                        title: "Alert data unavailable",
                        subtitle: "Alert snapshot data is not available for this widget."
                    )
                }
            }
        )
    }

    private static func alertListRegistration() -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                guard let presentation = makeAlertListPresentation(from: context) else {
                    return DashboardWidgetCardChrome()
                }
                return DashboardWidgetCardChrome(
                    subtitle: presentation.subtitle,
                    severity: presentation.cardSeverity,
                    headerStatus: presentation.headerStatus,
                    accessibilityValue: presentation.accessibilityValue
                )
            },
            makeBody: { context in
                if let presentation = makeAlertListPresentation(from: context) {
                    DashboardAlertListWidgetView(
                        presentation: presentation,
                        effectiveTimeRange: context.effectiveTimeRange,
                        presentationMode: context.presentationMode,
                        onSelectRule: { alertInstanceID in
                            context.navigation.openAlertDetail?(alertInstanceID, context.effectiveTimeRange)
                        }
                    )
                } else {
                    DashboardWidgetEmptyView(
                        systemImage: "bell.slash",
                        title: "Alert data unavailable",
                        subtitle: "Alert snapshot data is not available for this widget."
                    )
                }
            }
        )
    }

    private static func issueListRegistration() -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                guard let presentation = makeIssueListPresentation(from: context) else {
                    return DashboardWidgetCardChrome()
                }
                return DashboardWidgetCardChrome(
                    subtitle: presentation.subtitle,
                    severity: presentation.cardSeverity,
                    headerStatus: presentation.headerStatus,
                    accessibilityValue: presentation.accessibilityValue
                )
            },
            makeBody: { context in
                if let presentation = makeIssueListPresentation(from: context) {
                    DashboardIssueListWidgetView(
                        presentation: presentation,
                        effectiveTimeRange: context.effectiveTimeRange,
                        presentationMode: context.presentationMode,
                        onSelectIssue: { groupID in
                            context.navigation.openIssueDetail?(groupID, context.effectiveTimeRange)
                        }
                    )
                } else {
                    DashboardWidgetEmptyView(
                        systemImage: "ladybug",
                        title: "Issue data unavailable",
                        subtitle: "Issue list data is not available for this widget."
                    )
                }
            }
        )
    }

    private static func noteRegistration() -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                let document = DashboardNoteMarkdownParser.parse(context.widget.markdown)
                return DashboardWidgetCardChrome(
                    severity: .neutral,
                    accessibilityValue: document.accessibilitySummary
                )
            },
            makeBody: { context in
                let document = DashboardNoteMarkdownParser.parse(context.widget.markdown)
                DashboardNoteWidgetView(
                    document: document,
                    presentationMode: context.presentationMode,
                    openExternalURL: context.navigation.openExternalURL
                )
            }
        )
    }

    private static func makeAlertStatusPresentation(
        from context: DashboardWidgetRenderContext
    ) -> DashboardAlertStatusPresentation? {
        guard case .alerts(let snapshot, _, let filter) = context.data else {
            return nil
        }
        return DashboardAlertStatusPresentation.build(snapshot: snapshot, filter: filter)
    }

    private static func makeAlertListPresentation(
        from context: DashboardWidgetRenderContext
    ) -> DashboardAlertListPresentation? {
        guard case .alerts(let snapshot, _, let filter) = context.data else {
            return nil
        }
        return DashboardAlertListPresentation.build(
            snapshot: snapshot,
            filter: filter,
            now: context.now()
        )
    }

    private static func makeIssueListPresentation(
        from context: DashboardWidgetRenderContext
    ) -> DashboardIssueListPresentation? {
        guard case .issues(let issues, let projection) = context.data else {
            return nil
        }
        let filters = DashboardIssueListFilterSummary.resolve(
            widget: context.widget,
            widgetPlan: context.widgetPlan
        )
        return DashboardIssueListPresentation.build(
            issues: issues,
            projection: projection,
            filters: filters,
            sparklineState: context.issueSparkline,
            now: context.now()
        )
    }
}
