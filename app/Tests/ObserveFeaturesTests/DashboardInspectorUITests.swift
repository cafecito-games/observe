// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Inspector Views, Dynamic Type, and Accessibility (#243/#244)")
struct DashboardInspectorUITests {
    private func renderHostedView<Content: View>(
        _ view: Content,
        sizeCategory: ContentSizeCategory = .large
    ) -> CGSize {
        let root = view.environment(\.sizeCategory, sizeCategory)
        let controller = ObserveHostingController(rootView: root)
        controller.view.frame = CGRect(x: 0, y: 0, width: 340, height: 840)
        controller.view.setNeedsLayout()
        controller.view.layoutIfNeeded()
        return controller.sizeThatFits(in: CGSize(width: 340, height: 2_000))
    }

    @Test("All 16 widget inspectors render cleanly at standard and accessibility Dynamic Type sizes")
    func allSixteenWidgetInspectorsRenderWithDynamicType() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "ui-all16", title: "All 16")
        let sectionID = session.draft.sections[0].id
        _ = try session.addNamedQuery(name: "cpu") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("system.cpu")
            mutation.setAggregation(.avg)
        }
        _ = try session.addNamedQuery(name: "app_logs") { mutation in
            mutation.setSource(.logs)
            mutation.setLevels([.error])
        }
        _ = try session.addNamedFormula(name: "cpu_pct", expression: "cpu * 100")

        for widgetType in DashboardWidgetType.allCases {
            let starter = DashboardWidgetDescriptorMatrix.makeStarterWidget(type: widgetType)
            _ = try session.addRow(inSection: sectionID, height: .medium, widget: starter)

            let view = DashboardWidgetInspectorView(
                session: session,
                widgetID: starter.id,
                focusedTarget: .widgetField(id: starter.id, field: .title),
                serverDiagnostics: [
                    DashboardInspectorDiagnostic(
                        source: .server,
                        severity: .error,
                        field: "title",
                        message: "Server hint for \(widgetType.rawValue)"
                    )
                ],
                onResizeWidget: { _ in }
            )

            let standardSize = renderHostedView(view, sizeCategory: .large)
            let axSize = renderHostedView(view, sizeCategory: .accessibilityExtraExtraExtraLarge)
            #expect(standardSize.height > 0, "\(widgetType.rawValue) failed standard layout")
            #if os(iOS)
                #expect(axSize.height >= standardSize.height, "\(widgetType.rawValue) should scale for AX Dynamic Type")
            #else
                // macOS AppKit text styles do not scale with iOS Dynamic Type size categories; verify clean layout.
                #expect(axSize.height > 0, "\(widgetType.rawValue) failed AX layout on macOS")
            #endif
        }
    }

    @Test("Board, variable, palette footer, query, and formula inspectors render cleanly")
    func boardAndEntityInspectorsRenderCleanly() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "ui-panel", title: "Inspector Panel")
        let varID = try session.addVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")
        let queryID = try session.addNamedQuery(name: "reqs") { $0.setMetric("http.requests") }
        let formulaID = try session.addNamedFormula(name: "reqs_k", expression: "reqs / 1000")

        #expect(renderHostedView(DashboardBoardInspectorView(session: session)).height > 0)
        #expect(renderHostedView(DashboardPaletteVariablesFooterView(session: session)).height > 0)
        #expect(
            renderHostedView(DashboardVariableInspectorView(session: session, selectedVariableID: varID)).height > 0)
        #expect(
            renderHostedView(DashboardNamedQueryInspectorView(session: session, selectedQueryID: queryID)).height > 0)
        #expect(
            renderHostedView(
                DashboardNamedFormulaInspectorView(session: session, selectedFormulaID: formulaID)
            ).height > 0
        )
    }

    @Test("Unsupported widget inspector and unified inspector panel render cleanly at AX Dynamic Type")
    func unsupportedAndUnifiedPanelRenderCleanly() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "ui-panel-2", title: "Panel")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let navigator = DashboardValidationFindingNavigator()
        navigator.setFindings(
            [
                DashboardValidationFinding(field: "range", message: "bad range"),
                DashboardValidationFinding(field: "unknown_future_path", message: "raw fallback path"),
            ],
            in: session
        )

        let services = FakeObserveServices().container
        let preview = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: services,
            debounceInterval: .zero
        )

        let unsupported = DashboardWidgetDraft(
            kind: .unsupported(type: "sankey_v2"),
            title: "Future",
            span: 6,
            rawObject: [
                "type": .string("sankey_v2"), "title": .string("Future"),
                "span": .integer(6), "depth": .integer(3),
            ]
        )
        _ = try session.insertWidget(unsupported, intoRow: rowID)
        let unsupportedView = DashboardUnsupportedWidgetInspectorView(
            summary: DashboardUnsupportedWidgetSummary(widget: unsupported, resolvedSpan: 6),
            onMove: {}, onDuplicate: {}, onDelete: {}
        )
        #expect(renderHostedView(unsupportedView, sizeCategory: .accessibilityExtraLarge).height > 0)

        let panelView = DashboardInspectorPanelView(
            session: session,
            findingNavigator: navigator,
            previewController: preview
        )
        #expect(renderHostedView(panelView, sizeCategory: .accessibilityExtraExtraLarge).height > 0)
        preview.stop()
    }

    @Test("Finite numeric formatter preserves clean integers and rejects non-finite values")
    func finiteNumericFormattingAndTokenBehavior() {
        #expect(DashboardInspectorFiniteDoubleField.formatValue(nil).isEmpty)
        #expect(DashboardInspectorFiniteDoubleField.formatValue(100.0) == "100")
        #expect(DashboardInspectorFiniteDoubleField.formatValue(99.5) == "99.5")
        #expect(DashboardInspectorFiniteDoubleField.formatValue(.nan).isEmpty)
        #expect(DashboardInspectorFiniteDoubleField.formatValue(.infinity).isEmpty)

        // Confirm token values containing commas stay intact as single items (never comma-split).
        let commaValue = "us-east-1,primary"
        let variable = DashboardVariableDraft(name: "region", values: [commaValue], defaultValue: commaValue)
        let draft = DashboardDocumentDraft(
            dashboard: "token-test",
            title: "Token Test",
            variables: [variable],
            sections: [
                DashboardSectionDraft(
                    sectionID: "overview",
                    title: "Overview",
                    rows: [
                        DashboardRowDraft(
                            height: .medium,
                            widgets: [DashboardWidgetDescriptorMatrix.makeStarterWidget(type: .note)]
                        )
                    ]
                )
            ]
        )
        #expect(DashboardInspectorValidation.validateVariable(variable, in: draft).isEmpty)
        #expect(variable.values == ["us-east-1,primary"])
    }

    @Test("Required finite numeric field rejects empty text instead of silently retaining prior value")
    func requiredFiniteDoubleFieldRejectsEmptyInput() {
        #expect(
            DashboardInspectorFiniteDoubleField.evaluateInput(
                "",
                label: "Threshold value",
                allowEmpty: false
            ) == .invalid("Threshold value is required.")
        )
        #expect(
            DashboardInspectorFiniteDoubleField.evaluateInput(
                "   ",
                label: "Threshold value",
                allowEmpty: false
            ) == .invalid("Threshold value is required.")
        )
        #expect(
            DashboardInspectorFiniteDoubleField.evaluateInput(
                "",
                label: "Warn above",
                allowEmpty: true
            ) == .commit(nil)
        )
        #expect(
            DashboardInspectorFiniteDoubleField.evaluateInput(
                "42.5",
                label: "Threshold value",
                allowEmpty: false
            ) == .commit(42.5)
        )
    }

    @Test("Histogram inspector renders Display Mode segmented control for bars and cdf at standard and AX sizes")
    func histogramInspectorRendersDisplayModeControl() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "ui-hist-cdf", title: "Histogram CDF")
        let sectionID = session.draft.sections[0].id
        let starter = DashboardWidgetDescriptorMatrix.makeStarterWidget(type: .histogram)
        _ = try session.addRow(inSection: sectionID, height: .medium, widget: starter)
        try session.updateWidget(id: starter.id) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.request.duration_ms")
            mutation.setHistogramMode(.cdf)
        }

        let view = DashboardWidgetInspectorView(
            session: session,
            widgetID: starter.id,
            focusedTarget: .widgetField(id: starter.id, field: .histogramMode),
            serverDiagnostics: [],
            onResizeWidget: { _ in }
        )

        let standardSize = renderHostedView(view, sizeCategory: .large)
        let axSize = renderHostedView(view, sizeCategory: .accessibilityExtraExtraExtraLarge)
        #expect(standardSize.height > 0)
        #expect(axSize.height >= standardSize.height)
    }
}
