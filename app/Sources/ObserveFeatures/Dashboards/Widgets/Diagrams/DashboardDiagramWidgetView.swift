// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete dashboard widget view for `type: diagram` widgets.
///
/// Parses inline Mermaid source strictly locally (zero network requests, zero `WKWebView`),
/// dispatches to the registered syntax renderer, supports toggling an accessible value list
/// in both compact (iPhone) and regular (iPad) layouts, and wires scoped drill-down.
@MainActor
public struct DashboardDiagramWidgetView: View {
    public let context: DashboardWidgetRenderContext
    public let syntaxRegistry: DashboardDiagramSyntaxRendererRegistry

    @State private var showingAccessibleList = false
    @State private var pendingDrillDownTarget: DashboardDiagramTargetOverlay?
    @State private var pendingDrillDownOptions: [DashboardDiagramDrillDownOption] = []

    public init(
        context: DashboardWidgetRenderContext,
        syntaxRegistry: DashboardDiagramSyntaxRendererRegistry = .default
    ) {
        self.context = context
        self.syntaxRegistry = syntaxRegistry
    }

    public var body: some View {
        let resolved = DashboardDiagramPresentation.resolve(
            widget: context.widget,
            data: context.data,
            syntaxRegistry: syntaxRegistry
        )
        let isInteractive = context.presentationMode == .viewer

        Group {
            switch resolved {
            case .ready(let document, let overlay, let renderer):
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    if isInteractive && !overlay.targetOverlays.isEmpty {
                        modeToggleHeader(overlay: overlay)
                    }
                    if showingAccessibleList && isInteractive {
                        DashboardDiagramAccessibleListView(
                            overlay: overlay,
                            isInteractive: true,
                            onSelectTarget: handleTargetTap
                        )
                    } else {
                        renderer.makeDiagramBody(
                            document: document,
                            overlay: overlay,
                            widthMode: context.widthMode,
                            isInteractive: isInteractive,
                            onSelectTarget: isInteractive ? handleTargetTap : nil
                        )
                    }
                }
                .confirmationDialog(
                    pendingDrillDownTarget?.displayLabel ?? "Open Telemetry",
                    isPresented: Binding(
                        get: { pendingDrillDownTarget != nil },
                        set: { if !$0 { pendingDrillDownTarget = nil } }
                    ),
                    titleVisibility: .visible
                ) {
                    ForEach(pendingDrillDownOptions) { option in
                        Button(option.title) {
                            DashboardDiagramNavigation.execute(
                                option.destination,
                                navigation: context.navigation
                            )
                            pendingDrillDownTarget = nil
                        }
                    }
                    Button("Cancel", role: .cancel) {
                        pendingDrillDownTarget = nil
                    }
                }

            case .invalid(let message):
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Label("Diagram error", systemImage: "exclamationmark.triangle.fill")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.severityWarning)
                    Text(message)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
                .padding(ObserveSpacing.sm)
            }
        }
    }

    private func modeToggleHeader(overlay: DashboardDiagramOverlayModel) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            if overlay.hasPartialData || overlay.hasStaleData {
                Label(
                    overlay.hasStaleData ? "Stale data" : "Partial data",
                    systemImage: "exclamationmark.triangle.fill"
                )
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.severityWarning)
            }
            Spacer(minLength: ObserveSpacing.xs)
            Button {
                showingAccessibleList.toggle()
            } label: {
                Label(
                    showingAccessibleList ? "Diagram" : "Values (\(overlay.targetOverlays.count))",
                    systemImage: showingAccessibleList ? "arrow.triangle.branch" : "list.bullet"
                )
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.accentText)
                .padding(.horizontal, ObserveSpacing.xs)
                .padding(.vertical, 3)
                .background(ObserveColors.accentSurface, in: Capsule())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(
                showingAccessibleList ? "Show diagram canvas" : "Show accessible values list"
            )
        }
    }

    private func handleTargetTap(_ targetOverlay: DashboardDiagramTargetOverlay) {
        let options = DashboardDiagramNavigation.drillDownOptions(for: targetOverlay, context: context)
        guard !options.isEmpty else { return }
        if options.count == 1, let only = options.first {
            DashboardDiagramNavigation.execute(only.destination, navigation: context.navigation)
            return
        }
        pendingDrillDownTarget = targetOverlay
        pendingDrillDownOptions = options
    }
}

/// Pure presentation resolver shared between ``DashboardDiagramWidgetView`` and card chrome.
@MainActor
public enum DashboardDiagramPresentation {
    public enum Resolution {
        case ready(
            document: DashboardMermaidDocument,
            overlay: DashboardDiagramOverlayModel,
            renderer: any DashboardDiagramSyntaxRenderer
        )
        case invalid(String)
    }

    public static func resolve(
        widget: DashboardWidget,
        data: DashboardWidgetData?,
        syntaxRegistry: DashboardDiagramSyntaxRendererRegistry = .default
    ) -> Resolution {
        let source = widget.mermaid ?? ""
        guard !source.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return .invalid("Diagram source is empty.")
        }
        let document: DashboardMermaidDocument
        do {
            document = try DashboardMermaidParser.parse(source)
        } catch {
            return .invalid(error.localizedDescription)
        }
        guard DashboardDiagramSyntaxSupport.isEnabled(document.syntax),
            let renderer = syntaxRegistry.renderer(for: document.syntax)
        else {
            return .invalid("Mermaid syntax '\(document.syntax.rawValue)' is not supported yet.")
        }
        let readings: [DashboardDiagramBindingReading]
        if case .diagram(let diagramData) = data {
            readings = diagramData.readings
        } else {
            readings = []
        }
        let overlay = DashboardDiagramOverlayModel.build(document: document, readings: readings)
        return .ready(document: document, overlay: overlay, renderer: renderer)
    }

    public static func chrome(
        for context: DashboardWidgetRenderContext,
        syntaxRegistry: DashboardDiagramSyntaxRendererRegistry = .default
    ) -> DashboardWidgetCardChrome {
        switch resolve(widget: context.widget, data: context.data, syntaxRegistry: syntaxRegistry) {
        case .invalid(let message):
            return DashboardWidgetCardChrome(
                subtitle: "Invalid diagram",
                severity: .warning,
                accessibilityValue: "Diagram error. \(message)"
            )
        case .ready(let document, let overlay, _):
            let subtitle: String?
            let headerStatus: DashboardWidgetHeaderStatus?
            if overlay.targetOverlays.isEmpty {
                subtitle = document.syntax.rawValue.capitalized
                headerStatus = nil
            } else if overlay.hasStaleData {
                subtitle = "\(overlay.targetOverlays.count) bound · stale"
                headerStatus = DashboardWidgetHeaderStatus(
                    label: "Stale",
                    systemImage: "exclamationmark.triangle.fill",
                    severity: .warning,
                    showsSpinner: context.isRefreshing
                )
            } else if overlay.hasPartialData {
                subtitle = "\(overlay.targetOverlays.count) bound · partial"
                headerStatus = DashboardWidgetHeaderStatus(
                    label: "Partial",
                    systemImage: "exclamationmark.circle.fill",
                    severity: .warning,
                    showsSpinner: context.isRefreshing
                )
            } else {
                let count = overlay.targetOverlays.count
                subtitle = "\(count) bound \(count == 1 ? "target" : "targets")"
                headerStatus = nil
            }
            return DashboardWidgetCardChrome(
                subtitle: subtitle,
                severity: overlay.worstKnownSeverity,
                headerStatus: headerStatus,
                accessibilityValue: overlay.summaryAccessibilityText
            )
        }
    }
}
