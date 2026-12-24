// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Trace waterfall & span detail screen matching `Trace.html`.
///
/// Loads `GET /v1/traces/{trace_id}` standalone from a ``TracesRoute/traceDetail(traceID:timeRange:)``
/// value, renders spans inside a virtualised `LazyVStack` with an adaptive time ruler, interactive
/// region zoom/pan for short spans, a deterministic service legend, and a selected-span detail panel
/// with attributes and working drill-downs to span logs and correlated issues.
@MainActor
public struct TraceDetailView: View {
    @State private var store: TraceStore
    @State private var didCopyTraceID: Bool = false
    @State private var activeDragStartViewport: TraceTimeViewport?
    private let context: ObserveShellContext
    private let pasteboard: any ObservePasteboardProviding

    public init(
        traceID: String,
        timeRange: TimeRange,
        projectID: String? = nil,
        context: ObserveShellContext,
        store: TraceStore? = nil,
        pasteboard: any ObservePasteboardProviding = SystemObservePasteboard.shared
    ) {
        self.context = context
        self.pasteboard = pasteboard
        let initialStore =
            store
            ?? TraceStore(
                traceID: traceID,
                timeRange: timeRange,
                projectID: projectID,
                traceService: context.services.traces,
                serverURL: context.activeServer.baseURL,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                }
            )
        _store = State(initialValue: initialStore)
    }

    public var body: some View {
        contentBody
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle(macTraceTitle)
            #if os(macOS)
                .navigationSubtitle("\(context.activeServer.displayName) · Traces")
            #endif
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    copyTraceIDButton
                }
            }
            .task {
                await store.loadIfNeeded()
            }
            .task(id: didCopyTraceID) {
                guard didCopyTraceID else {
                    return
                }
                try? await Task.sleep(for: .seconds(1.5))
                if !Task.isCancelled {
                    didCopyTraceID = false
                }
            }
            .onDisappear {
                store.cancelPendingWork()
            }
    }

    private var macTraceTitle: String {
        #if os(macOS)
            if case .loaded(let waterfall) = store.state {
                let rootName = waterfall.title.trimmingCharacters(in: .whitespacesAndNewlines)
                if !rootName.isEmpty {
                    return rootName
                }
            }
            return TraceWaterfallBuilder.abbreviatedTraceID(store.traceID)
        #else
            return "Trace"
        #endif
    }

    @ViewBuilder
    private var contentBody: some View {
        switch store.state {
        case .idle,
            .loading:
            ObserveLoadingView(
                title: "Loading trace…",
                subtitle: TraceWaterfallBuilder.abbreviatedTraceID(store.traceID)
            )
        case .failed(let error):
            ObserveFailureView(
                guidance: store.failureGuidance(for: error),
                onRetry: {
                    Task { await store.retry() }
                },
                onReenroll: {
                    context.handleReenrollmentRequired(for: error)
                }
            )
        case .loaded(let waterfall):
            switch waterfall.displayMode {
            case .waterfall:
                loadedWaterfallView(waterfall: waterfall)
            case .correlatedEventsOnly:
                TraceCorrelatedEventsView(
                    waterfall: waterfall,
                    onSelectEvent: { event in
                        store.openCorrelatedEvent(event, using: context.router)
                    },
                    onOpenLogs: {
                        store.openTraceLogs(using: context.router)
                    },
                    onRefresh: {
                        await store.refresh()
                    }
                )
            case .logsOnlyEmptySpans,
                .empty:
                emptySpansView(waterfall: waterfall)
            }
        }
    }

    private func loadedWaterfallView(waterfall: TraceWaterfall) -> some View {
        GeometryReader { proxy in
            let trackWidth = TraceWaterfallLayout.trackWidth(for: proxy.size.width)

            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                TraceHeaderView(waterfall: waterfall)
                    .padding(.horizontal, TraceWaterfallLayout.horizontalInset)
                    .padding(.top, ObserveSpacing.sm)

                zoomControlsSection

                TraceTimeRulerHeaderView(
                    ticks: store.rulerTicks,
                    trackWidth: trackWidth
                )
                .padding(.horizontal, TraceWaterfallLayout.horizontalInset)
                .gesture(horizontalPanGesture(trackWidth: trackWidth))

                waterfallScrollSection(waterfall: waterfall, trackWidth: trackWidth)

                if !waterfall.serviceLegend.isEmpty || waterfall.errorSpanCount > 0 {
                    TraceServiceLegendView(
                        items: waterfall.serviceLegend,
                        hasErrorSpans: waterfall.errorSpanCount > 0
                    )
                    .padding(.horizontal, TraceWaterfallLayout.horizontalInset)
                }

                selectedSpanSection
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        }
    }

    private var zoomControlsSection: some View {
        TraceZoomControlsBar(
            viewport: store.viewport,
            activePreset: store.activeZoomPreset,
            zoomFactorLabel: store.zoomFactorLabel,
            hasSelectedSpan: store.selectedSpan != nil,
            onSelectPreset: { store.applyZoomPreset($0) },
            onZoomToSelectedSpan: { store.zoomToSelectedSpan() },
            onZoomIn: { store.zoomIn() },
            onZoomOut: { store.zoomOut() },
            onPanBackward: { store.pan(byFraction: -0.25) },
            onPanForward: { store.pan(byFraction: 0.25) }
        )
        .padding(.horizontal, TraceWaterfallLayout.horizontalInset)
    }

    private func waterfallScrollSection(waterfall: TraceWaterfall, trackWidth: CGFloat) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                ForEach(waterfall.rows) { row in
                    TraceWaterfallRowView(
                        row: row,
                        geometry: store.barGeometry(for: row, trackWidthPoints: Double(trackWidth)),
                        trackWidth: trackWidth,
                        isSelected: store.selectedSpanID == row.spanID,
                        onSelect: { store.selectSpan(row.spanID) }
                    )
                }
            }
            .padding(.horizontal, TraceWaterfallLayout.horizontalInset)
            .padding(.bottom, ObserveSpacing.md)
        }
        .observeRefreshable {
            await store.refresh()
        }
        .frame(maxHeight: .infinity)
    }

    @ViewBuilder
    private var selectedSpanSection: some View {
        if let selectedSpan = store.selectedSpan {
            TraceSpanDetailPanelView(
                row: selectedSpan,
                onZoomToSpan: { store.zoomToSelectedSpan() },
                onOpenLogs: { store.openLogs(for: selectedSpan, using: context.router) },
                onOpenIssue: selectedSpan.relatedIssue != nil
                    ? { store.openRelatedIssue(for: selectedSpan, using: context.router) }
                    : nil,
                onClose: { store.selectSpan(nil) }
            )
            .padding(.horizontal, TraceWaterfallLayout.horizontalInset)
            .padding(.bottom, ObserveSpacing.md)
        }
    }

    private func emptySpansView(waterfall: TraceWaterfall) -> some View {
        let copy = TraceCorrelatedEventPresentation.emptyStateCopy(for: waterfall)
        return ObserveEmptyStateView(
            systemImage: copy.systemImage,
            title: copy.title,
            subtitle: copy.subtitle,
            actionTitle: copy.actionTitle,
            onAction: {
                if waterfall.totalLogCount > 0 {
                    store.openTraceLogs(using: context.router)
                } else {
                    Task { await store.refresh() }
                }
            }
        )
    }

    private var copyTraceIDButton: some View {
        Button {
            pasteboard.writeString(store.traceID)
            didCopyTraceID = true
        } label: {
            Image(systemName: didCopyTraceID ? "checkmark" : "doc.on.doc")
                .foregroundStyle(didCopyTraceID ? ObserveSeverity.healthy.color : ObserveColors.textSecondary)
        }
        .accessibilityLabel(didCopyTraceID ? "Trace ID copied" : "Copy trace ID")
        .help(didCopyTraceID ? "Trace ID copied" : "Copy Trace ID")
    }

    private func horizontalPanGesture(trackWidth: CGFloat) -> some Gesture {
        DragGesture(minimumDistance: 8)
            .onChanged { value in
                guard store.viewport.isZoomed, trackWidth > 0 else {
                    return
                }
                if activeDragStartViewport == nil {
                    activeDragStartViewport = store.viewport
                }
                guard let origin = activeDragStartViewport else {
                    return
                }
                store.pan(
                    from: origin,
                    trackDeltaPoints: Double(value.translation.width),
                    trackWidthPoints: Double(trackWidth)
                )
            }
            .onEnded { _ in
                activeDragStartViewport = nil
            }
    }
}
