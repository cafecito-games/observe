// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension TraceStore {
    // MARK: - Selection, Zoom & Pan

    /// Selects a span by `spanID`, or clears selection when `nil`.
    public func selectSpan(_ spanID: String?) {
        guard let spanID else {
            selectedSpanID = nil
            return
        }
        guard let waterfall, waterfall.row(for: spanID) != nil else {
            return
        }
        selectedSpanID = spanID
    }

    /// Applies one of the discrete zoom presets centered around the selected span (if any) or the
    /// active viewport midpoint.
    public func applyZoomPreset(_ preset: TraceZoomPreset) {
        guard let waterfall, waterfall.hasSpans else {
            return
        }
        if preset == .fit {
            resetZoom()
            return
        }
        viewport = TraceTimeViewport.zoomed(
            factor: preset.factor,
            aroundCenterMilliseconds: activeZoomAnchorMilliseconds,
            totalDurationMilliseconds: waterfall.totalDurationMilliseconds
        )
    }

    /// Doubles the current zoom magnification centered on the selected span or viewport midpoint.
    public func zoomIn() {
        guard let waterfall, waterfall.hasSpans else {
            return
        }
        let nextFactor = min(max(viewport.zoomFactor * 2.0, 2.0), TraceTimeViewport.maximumZoomFactor)
        viewport = TraceTimeViewport.zoomed(
            factor: nextFactor,
            aroundCenterMilliseconds: activeZoomAnchorMilliseconds,
            totalDurationMilliseconds: waterfall.totalDurationMilliseconds
        )
    }

    /// Halves the current zoom magnification, snapping back to `Fit` (`1×`) when below `1.1×`.
    public func zoomOut() {
        guard let waterfall, waterfall.hasSpans else {
            return
        }
        let nextFactor = viewport.zoomFactor / 2.0
        if nextFactor <= 1.1 {
            resetZoom()
            return
        }
        viewport = TraceTimeViewport.zoomed(
            factor: nextFactor,
            aroundCenterMilliseconds: activeZoomAnchorMilliseconds,
            totalDurationMilliseconds: waterfall.totalDurationMilliseconds
        )
    }

    /// Resets the viewport to unzoomed `1×` (`Fit`) covering the full trace duration.
    public func resetZoom() {
        let total = waterfall?.totalDurationMilliseconds ?? 0
        viewport = .full(totalDurationMilliseconds: total)
    }

    /// Zooms the viewport directly onto the currently selected span so even sub-millisecond or
    /// 3 ms spans in multi-second traces expand to a clearly readable solid bar.
    public func zoomToSelectedSpan() {
        guard let selectedSpan else {
            return
        }
        zoomToSpan(selectedSpan.spanID)
    }

    /// Selects `spanID` and focuses the viewport directly onto that span's execution window.
    public func zoomToSpan(_ spanID: String) {
        guard let waterfall, let row = waterfall.row(for: spanID) else {
            return
        }
        selectedSpanID = row.spanID
        viewport = TraceTimeViewport.focused(
            on: row,
            totalDurationMilliseconds: waterfall.totalDurationMilliseconds
        )
    }

    /// Pans the zoomed viewport by a signed fraction of the visible window (negative = earlier,
    /// positive = later).
    public func pan(byFraction fraction: Double) {
        viewport = viewport.panned(byFraction: fraction)
    }

    /// Pans the zoomed viewport in response to a horizontal drag delta on a track of `trackWidthPoints`.
    /// Dragging right reveals earlier timestamps (negative delta); dragging left reveals later timestamps.
    public func pan(byTrackDeltaPoints deltaPoints: Double, trackWidthPoints: Double) {
        pan(from: viewport, trackDeltaPoints: deltaPoints, trackWidthPoints: trackWidthPoints)
    }

    /// Pans from a gesture-start `origin` viewport by `deltaPoints` on a track of `trackWidthPoints`.
    public func pan(
        from origin: TraceTimeViewport,
        trackDeltaPoints deltaPoints: Double,
        trackWidthPoints: Double
    ) {
        guard trackWidthPoints.isFinite, trackWidthPoints > 0, origin.isZoomed else {
            return
        }
        let fraction = -(deltaPoints / trackWidthPoints)
        viewport = origin.panned(byFraction: fraction)
    }

    /// Computes exact horizontal bar geometry for `row` inside the active ``viewport``.
    public func barGeometry(
        for row: TraceWaterfallRow,
        trackWidthPoints: Double
    ) -> TraceSpanBarGeometry {
        TraceWaterfallGeometry.barGeometry(
            offsetMilliseconds: row.offsetMilliseconds,
            durationMilliseconds: row.durationMilliseconds,
            viewport: viewport,
            trackWidthPoints: trackWidthPoints
        )
    }

    // MARK: - Navigation Out (Span Logs & Related Issue)

    /// Builds a scoped ``LogScope`` targeting logs emitted within `row`'s trace and execution window.
    ///
    /// Uses an absolute window tightly bracketing `row` (and any correlated span logs) with a 1 ms
    /// margin on each side so RFC 3339 millisecond query encoding never truncates sub-millisecond
    /// logs, while excluding logs emitted in distant parts of the trace.
    public func logScope(for row: TraceWaterfallRow) -> LogScope {
        let logTimestamps = row.correlatedLogs.map(\.timestamp)
        let earliest = ([row.span.startTimestamp] + logTimestamps).min() ?? row.span.startTimestamp
        let latest = ([row.span.endTimestamp] + logTimestamps).max() ?? row.span.endTimestamp
        let margin: TimeInterval = 0.001
        let spanWindow = TimeRange.absolute(
            from: earliest.addingTimeInterval(-margin),
            to: max(latest, earliest).addingTimeInterval(margin)
        )

        return LogScope(
            timeRange: spanWindow,
            project: projectID,
            service: resolvedLogService(for: row),
            traceID: row.traceID
        )
    }

    /// Opens Logs scoped to the currently selected span via `router.openScopedLogs(_:)`.
    public func openLogsForSelectedSpan(using router: AppRouter) {
        guard let selectedSpan else {
            return
        }
        openLogs(for: selectedSpan, using: router)
    }

    /// Opens Logs scoped to `row` via `router.openScopedLogs(_:)`.
    public func openLogs(for row: TraceWaterfallRow, using router: AppRouter) {
        router.openScopedLogs(logScope(for: row))
    }

    /// Opens the correlated Issue detail screen for the currently selected span carrying ``timeRange``.
    public func openRelatedIssueForSelectedSpan(using router: AppRouter) {
        guard let selectedSpan else {
            return
        }
        openRelatedIssue(for: selectedSpan, using: router)
    }

    /// Opens the correlated Issue detail screen for `row` carrying ``timeRange``.
    public func openRelatedIssue(for row: TraceWaterfallRow, using router: AppRouter) {
        guard let issue = row.relatedIssue, !issue.groupID.isEmpty else {
            return
        }
        router.openIssueDetail(groupID: issue.groupID, timeRange: timeRange)
    }

    /// Opens the Issue detail screen for a correlated trace event carrying ``timeRange``.
    public func openCorrelatedEvent(_ event: TraceCorrelatedEvent, using router: AppRouter) {
        guard event.canOpenIssue else {
            return
        }
        router.openIssueDetail(groupID: event.groupID, timeRange: timeRange)
    }

    /// Opens Logs scoped to the entire trace carrying ``timeRange``.
    public func openTraceLogs(using router: AppRouter) {
        let resolvedTraceID = waterfall?.traceID ?? traceID
        guard !resolvedTraceID.isEmpty else {
            return
        }
        router.openScopedLogs(LogScope(timeRange: timeRange, project: projectID, traceID: resolvedTraceID))
    }

    /// Builds user-facing failure guidance tailored for trace lookups (giving `.notFound` clear
    /// trace-specific copy and a retry action while delegating all other errors to ``ObserveError``).
    public func failureGuidance(for error: ObserveError) -> ObserveErrorGuidance {
        if case .notFound(let message) = error {
            let trimmedMessage = message?.trimmingCharacters(in: .whitespacesAndNewlines)
            let isGenericNotFound =
                trimmedMessage.map { Self.genericNotFoundMessages.contains($0.lowercased()) } ?? true
            let resolvedMessage: String
            if let trimmedMessage, !trimmedMessage.isEmpty, !isGenericNotFound {
                resolvedMessage = trimmedMessage
            } else {
                resolvedMessage =
                    "No trace matching '\(TraceWaterfallBuilder.abbreviatedTraceID(traceID))' "
                    + "exists in the retained window on this server."
            }
            return ObserveErrorGuidance(
                kind: .validationFailure,
                title: "Trace not found",
                message: resolvedMessage,
                detail: traceID.isEmpty ? nil : "Trace ID: \(traceID)",
                primaryActionTitle: "Try again",
                requiresReenrollment: false,
                isRetryable: true
            )
        }
        return error.presentationGuidance(serverURL: serverURL, context: .authenticatedRequest)
    }

    // MARK: - Private Helpers

    private static let genericNotFoundMessages: Set<String> = [
        "not found",
        "trace not found",
        "404 not found",
        "404 page not found",
    ]

    private var activeZoomAnchorMilliseconds: Double {
        if let selectedSpan {
            return selectedSpan.offsetMilliseconds + selectedSpan.durationMilliseconds / 2.0
        }
        return viewport.startMilliseconds + viewport.visibleDurationMilliseconds / 2.0
    }

    private func resolvedLogService(for row: TraceWaterfallRow) -> String? {
        if !row.correlatedLogs.isEmpty {
            var uniqueServices: Set<String> = []
            for log in row.correlatedLogs {
                guard let trimmed = log.service?.trimmingCharacters(in: .whitespacesAndNewlines),
                    !trimmed.isEmpty
                else {
                    return nil
                }
                uniqueServices.insert(trimmed)
                if uniqueServices.count > 1 {
                    return nil
                }
            }
            return uniqueServices.first
        }
        return row.hasExplicitService ? row.serviceName : nil
    }
}
