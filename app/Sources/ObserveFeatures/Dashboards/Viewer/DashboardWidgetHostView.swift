// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Hosts one positioned dashboard widget inside ``DashboardWidgetCardShell``, resolving its
/// independent runtime state and delegating loaded/static content to ``DashboardWidgetRendererRegistry``.
@MainActor
internal struct DashboardWidgetHostView: View {
    @Environment(\.dashboardPresentationMode) private var presentationMode

    let slot: DashboardResolvedWidgetSlot
    let rowHeight: DashboardRowHeight
    let widthMode: DashboardLayoutWidthMode
    let document: DashboardDocument
    let store: DashboardStore
    let serverURL: URL?
    let rendererRegistry: DashboardWidgetRendererRegistry
    let navigation: DashboardNavigationActions
    let onReenroll: ((ObserveError) -> Void)?

    var body: some View {
        let registration = rendererRegistry.registration(for: slot.widget.kind)
        let presentation = DashboardWidgetCardPresentation.make(
            widget: slot.widget,
            runtimeState: store.widgetState(at: slot.position),
            hasConcreteRenderer: registration != nil,
            serverURL: serverURL
        )

        let renderContext = makeRenderContext(for: presentation)
        let customChrome: DashboardWidgetCardChrome? = {
            guard let registration,
                let chromeProvider = registration.chrome,
                let renderContext
            else {
                return nil
            }
            return chromeProvider(renderContext)
        }()

        let resolvedChrome = Self.resolveCardChrome(
            presentation: presentation,
            customChrome: customChrome
        )

        DashboardWidgetCardShell(
            title: presentation.title,
            subtitle: customChrome?.subtitle,
            severity: customChrome?.severity ?? .neutral,
            headerStatus: resolvedChrome.headerStatus,
            staleRefreshError: resolvedChrome.staleRefreshError,
            serverURL: serverURL,
            accessibilityValueText: resolvedChrome.accessibilityValue,
            accessibilityHintText: customChrome?.accessibilityHint,
            menuActions: makeCardMenuActions(customChrome: customChrome),
            onTap: customChrome?.onTap,
            onRetryRefresh: presentation.canRetry
                ? {
                    Task {
                        await store.retryWidget(at: slot.position)
                    }
                }
                : nil,
            onReenroll: onReenroll
        ) {
            bodyContent(
                presentation: presentation,
                registration: registration,
                renderContext: renderContext
            )
        }
    }
}

extension DashboardWidgetHostView {
    private func makeCardMenuActions(
        customChrome: DashboardWidgetCardChrome?
    ) -> [DashboardWidgetCardMenuAction] {
        var actions = customChrome?.menuActions ?? []
        if actions.isEmpty, let onTap = customChrome?.onTap {
            let (title, symbol) = drillInActionLabel(for: slot.widget.kind)
            actions.append(
                DashboardWidgetCardMenuAction(
                    id: "drill-in",
                    title: title,
                    systemImage: symbol,
                    action: onTap
                )
            )
        }
        if let copyValue = customChrome?.copyableValue, !copyValue.isEmpty {
            actions.append(
                DashboardWidgetCardMenuAction(
                    id: "copy-value",
                    title: "Copy Value",
                    systemImage: "doc.on.doc",
                    action: {
                        SystemObservePasteboard.shared.writeString(copyValue)
                    }
                )
            )
        }
        return actions
    }

    private func drillInActionLabel(for kind: DashboardWidgetKind) -> (String, String) {
        switch kind.knownType {
        case .logStream,
            .logVolume:
            return ("Open in Logs", ObserveTab.logs.systemImage)
        case .issueList:
            return ("Open in Issues", ObserveTab.issues.systemImage)
        case .alertList,
            .alertStatus:
            return ("Open Alert", "bell.badge")
        case .serviceGraph,
            .transactions:
            return ("Open in Traces", ObserveTab.traces.systemImage)
        case .note:
            return ("Open Link", "arrow.up.right")
        default:
            return ("Open in Metrics", ObserveTab.metrics.systemImage)
        }
    }

    internal struct ResolvedCardChrome: Sendable, Equatable {
        let staleRefreshError: ObserveError?
        let headerStatus: DashboardWidgetHeaderStatus?
        let accessibilityValue: String
    }

    internal static func resolveCardChrome(
        presentation: DashboardWidgetCardPresentation,
        customChrome: DashboardWidgetCardChrome?
    ) -> ResolvedCardChrome {
        let staleRefreshError: ObserveError? = {
            if case .staleRefresh(_, let error) = presentation.phase {
                return error
            }
            return nil
        }()

        let effectiveHeaderStatus: DashboardWidgetHeaderStatus? =
            staleRefreshError != nil
            ? presentation.headerStatus
            : (customChrome?.headerStatus ?? presentation.headerStatus)

        let effectiveAccessibilityValue: String = {
            if staleRefreshError != nil, let customValue = customChrome?.accessibilityValue, !customValue.isEmpty {
                return "\(customValue). \(presentation.accessibilityValue)"
            }
            return customChrome?.accessibilityValue ?? presentation.accessibilityValue
        }()

        return ResolvedCardChrome(
            staleRefreshError: staleRefreshError,
            headerStatus: effectiveHeaderStatus,
            accessibilityValue: effectiveAccessibilityValue
        )
    }

    @ViewBuilder
    private func bodyContent(
        presentation: DashboardWidgetCardPresentation,
        registration: DashboardWidgetRegistration?,
        renderContext: DashboardWidgetRenderContext?
    ) -> some View {
        switch presentation.phase {
        case .loading:
            DashboardWidgetLoadingView(widgetTitle: presentation.title)

        case .failed(let error):
            DashboardWidgetFailureView(
                error: error,
                serverURL: serverURL,
                context: .authenticatedRequest,
                onRetry: {
                    Task {
                        await store.retryWidget(at: slot.position)
                    }
                },
                onReenroll: {
                    onReenroll?(error)
                }
            )

        case .planningFailed(let planningError):
            DashboardWidgetFailureView(
                title: "Widget configuration error",
                message: planningError.localizedDescription,
                severity: .warning
            )

        case .serverSupportRequired,
            .unknownWidget:
            if let copy = presentation.placeholderCopy {
                DashboardWidgetPlaceholderView(
                    systemImage: copy.systemImage,
                    badgeText: copy.badgeText,
                    title: copy.title,
                    message: copy.message
                )
            }

        case .empty:
            DashboardWidgetEmptyView()

        case .loaded(let data),
            .staleRefresh(let data, _):
            if let registration, let renderContext {
                registration.makeBody(renderContext)
            } else {
                unregisteredLoadedContent(data: data)
            }

        case .staticContent:
            if let registration, let renderContext {
                registration.makeBody(renderContext)
            } else {
                unregisteredStaticContent()
            }
        }
    }

    private func makeRenderContext(
        for presentation: DashboardWidgetCardPresentation
    ) -> DashboardWidgetRenderContext? {
        let data: DashboardWidgetData?
        switch presentation.phase {
        case .loaded(let payload),
            .empty(let payload),
            .staleRefresh(let payload, _):
            data = payload
        case .staticContent:
            data = nil
        case .loading,
            .failed,
            .planningFailed,
            .serverSupportRequired,
            .unknownWidget:
            return nil
        }

        let effectiveRange =
            store.viewerState.rangeOverride
            ?? store.plan?.resolvedRange
            ?? DashboardDurationParser.parsePositiveDuration(document.range).map { TimeRange.relative($0) }
            ?? .last1Hour

        return DashboardWidgetRenderContext(
            widget: slot.widget,
            position: slot.position,
            rowHeight: rowHeight,
            columnSpan: slot.columnSpan,
            widthMode: widthMode,
            presentationMode: presentationMode,
            document: document,
            plan: store.plan,
            widgetPlan: store.plan?.widgetPlan(at: slot.position),
            data: data,
            annotationResults: store.widgetState(at: slot.position)?.executionState?.annotationResults ?? [],
            isRefreshing: presentation.isRefreshing,
            baselineError: presentation.baselineError,
            lastSucceededAt: presentation.lastSucceededAt,
            effectiveTimeRange: effectiveRange,
            resolvedWindow: store.plan?.resolvedBoardWindow,
            issueSparkline: { groupID in
                store.issueSparkline(for: groupID)
            },
            tableSortOverride: store.tableSortOverride(at: slot.position),
            onChangeTableSort: { sortState in
                store.setTableSortOverride(sortState, at: slot.position)
            },
            navigation: navigation
        )
    }

    private func unregisteredLoadedContent(data: DashboardWidgetData) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(slot.widget.rawType.uppercased())
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            Text(data.shellFallbackSummary)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)

            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    @ViewBuilder
    private func unregisteredStaticContent() -> some View {
        let trimmed = slot.widget.markdown?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if trimmed.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: "doc.text",
                title: "Empty note",
                subtitle: "This note widget has no text."
            )
        } else {
            Text(trimmed)
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }
}
