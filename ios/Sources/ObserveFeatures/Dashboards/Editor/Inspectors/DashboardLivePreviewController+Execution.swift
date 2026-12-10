// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardLivePreviewController {
    /// Schedules a debounced live preview refresh for the currently selected widget in `session`.
    public func schedulePreview(
        for session: DashboardEditSession,
        hasUncommittedLocalInputError: Bool = false,
        uncommittedErrorMessage: String? = nil
    ) {
        guard case .widget(let widgetID) = session.selection,
            let widgetDraft = session.widget(id: widgetID)
        else {
            handleSelectionLeftWidget()
            return
        }

        handleSelectionOrTypeTransition(widgetID: widgetID, rawType: widgetDraft.rawType)

        if let invalidReason = blockingLocalReason(
            for: widgetDraft,
            in: session,
            hasUncommittedLocalInputError: hasUncommittedLocalInputError,
            uncommittedErrorMessage: uncommittedErrorMessage
        ) {
            pausePreview(for: widgetID, rawType: widgetDraft.rawType, reason: invalidReason)
            return
        }

        let snapshot: DashboardCompiledSnapshot
        do {
            snapshot = try DashboardCanonicalCompiler.compile(session.draft)
        } catch {
            pausePreview(
                for: widgetID,
                rawType: widgetDraft.rawType,
                reason: "Fix invalid configuration to refresh preview."
            )
            return
        }

        guard let position = snapshot.widgetPositionsByID[widgetID] else {
            cancelPendingPreviewWork()
            phase = .idle
            return
        }
        activeWidgetPosition = position
        launchDebouncedPreview(
            widgetID: widgetID,
            rawType: widgetDraft.rawType,
            position: position,
            snapshot: snapshot
        )
    }

    /// Synchronizes the full compiled board snapshot into ``previewStore`` for live Board-canvas
    /// rendering while preserving debounced execution, generation guards, and clean teardown on `stop()`.
    public func scheduleBoardCanvasSync(for session: DashboardEditSession) {
        if case .widget = session.selection {
            schedulePreview(for: session)
            return
        }
        guard let snapshot = try? DashboardCanonicalCompiler.compile(session.draft) else { return }

        cancelPendingPreviewWork()
        let generation = previewGeneration
        isPreviewRunning = true
        let sleepClosure = debounceSleep
        let interval = debounceInterval

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer {
                if self.previewGeneration == generation {
                    self.isPreviewRunning = false
                    self.activeTask = nil
                }
            }
            if interval > .zero {
                guard (try? await sleepClosure(interval)) != nil else { return }
            }
            guard !Task.isCancelled, self.previewGeneration == generation else { return }
            await self.applyBoardCanvasSnapshot(snapshot)
        }
        activeTask = task
    }

    private func applyBoardCanvasSnapshot(_ snapshot: DashboardCompiledSnapshot) async {
        previewExecutionCount += 1
        let previewEntry = DashboardCatalogEntry(
            id: previewBoardID,
            dashboardName: snapshot.document.dashboard,
            title: snapshot.document.title,
            project: snapshot.document.project,
            widgetCount: snapshot.document.widgetCount,
            documentState: .loaded(snapshot.document),
            lastGoodDocument: snapshot.document,
            localRawJSON: snapshot.canonicalJSON
        )
        if !previewStore.isVisible {
            previewStore.onAppear()
        }
        let wasSameDocument = previewStore.activeDocument == snapshot.document
        previewStore.applyCatalogEntry(previewEntry, triggerExecutionIfChanged: !wasSameDocument)
        if wasSameDocument {
            previewStore.replanAndExecuteImmediately()
        }
        await previewStore.waitForActiveRefresh()
    }

    internal func cancelPendingPreviewWork() {
        if activeTask != nil {
            cancelledPreviewCount += 1
        }
        previewGeneration &+= 1
        activeTask?.cancel()
        activeTask = nil
        isPreviewRunning = false
    }

    private func handleSelectionLeftWidget() {
        cancelPendingPreviewWork()
        previewStore.stopAllStreams()
        activeWidgetID = nil
        activeWidgetRawType = nil
        activeWidgetPosition = nil
        lastPreviewError = nil
        isPreviewRunning = false
        phase = .idle
    }

    private func handleSelectionOrTypeTransition(widgetID: UUID, rawType: String) {
        let changed = activeWidgetID != widgetID || activeWidgetRawType != rawType
        guard changed else { return }
        previewStore.stopAllStreams()
        if activeWidgetRawType != rawType {
            lastGoodByWidgetID.removeValue(forKey: widgetID)
        }
        activeWidgetID = widgetID
        activeWidgetRawType = rawType
        lastPreviewError = nil
    }

    private func pausePreview(for widgetID: UUID, rawType: String, reason: String) {
        cancelPendingPreviewWork()
        previewStore.stopAllStreams()
        if let lastGood = lastGoodByWidgetID[widgetID], lastGood.widgetRawType == rawType {
            phase = .dimmedLastGood(lastGood: lastGood, overlayMessage: reason)
        } else {
            phase = .incompletePlaceholder(message: reason)
        }
    }

    private func launchDebouncedPreview(
        widgetID: UUID,
        rawType: String,
        position: DashboardWidgetPosition,
        snapshot: DashboardCompiledSnapshot
    ) {
        cancelPendingPreviewWork()
        let generation = previewGeneration
        phase = .debouncing
        isPreviewRunning = true

        let sleepClosure = debounceSleep
        let interval = debounceInterval

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            if interval > .zero {
                do {
                    try await sleepClosure(interval)
                } catch {
                    return
                }
            }
            guard !Task.isCancelled, self.previewGeneration == generation else {
                return
            }
            await self.executeCompiledPreview(
                widgetID: widgetID,
                rawType: rawType,
                position: position,
                snapshot: snapshot,
                generation: generation
            )
        }
        activeTask = task
    }

    private func executeCompiledPreview(
        widgetID: UUID,
        rawType: String,
        position: DashboardWidgetPosition,
        snapshot: DashboardCompiledSnapshot,
        generation: UInt64
    ) async {
        defer {
            if self.previewGeneration == generation {
                self.isPreviewRunning = false
                self.activeTask = nil
            }
        }

        previewExecutionCount += 1
        let previewEntry = DashboardCatalogEntry(
            id: previewBoardID,
            dashboardName: snapshot.document.dashboard,
            title: snapshot.document.title,
            project: snapshot.document.project,
            widgetCount: snapshot.document.widgetCount,
            documentState: .loaded(snapshot.document),
            lastGoodDocument: snapshot.document,
            localRawJSON: snapshot.canonicalJSON
        )

        if !previewStore.isVisible {
            previewStore.onAppear()
        }
        let wasSameDocument = previewStore.activeDocument == snapshot.document
        previewStore.applyCatalogEntry(previewEntry, triggerExecutionIfChanged: !wasSameDocument)
        if wasSameDocument {
            previewStore.replanAndExecuteImmediately()
        }
        await previewStore.waitForActiveRefresh()

        guard !Task.isCancelled, previewGeneration == generation else { return }

        let runtimeState = previewStore.widgetState(at: position)
        lastPreviewError = extractPreviewError(from: runtimeState) ?? previewStore.refreshError

        if let runtimeState, isSuccessfulPreviewState(runtimeState) {
            if let compiledWidget = findWidget(at: position, in: snapshot.document) {
                lastGoodByWidgetID[widgetID] = DashboardLastGoodPreviewSnapshot(
                    widgetID: widgetID,
                    widgetRawType: rawType,
                    widget: compiledWidget,
                    position: position,
                    document: snapshot.document,
                    runtimeState: runtimeState,
                    capturedAt: clock()
                )
            }
        }
        phase = .live
    }

    private func blockingLocalReason(
        for widget: DashboardWidgetDraft,
        in session: DashboardEditSession,
        hasUncommittedLocalInputError: Bool,
        uncommittedErrorMessage: String?
    ) -> String? {
        if hasUncommittedLocalInputError {
            return uncommittedErrorMessage ?? "Fix invalid input to refresh preview."
        }
        if widget.isUnsupported {
            return "Unsupported widget type '\(widget.rawType)' cannot be previewed."
        }
        if DashboardWidgetDescriptorMatrix.needsDataSource(widget) {
            return "Needs data source — select a query, formula, or inline source."
        }
        let referenceIndex = session.makeReferenceIndex()
        let widgetDiagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            widget,
            in: session.draft,
            referenceIndex: referenceIndex
        )
        return widgetDiagnostics.first(where: { $0.severity == .error })?.message
    }

    private func isSuccessfulPreviewState(_ state: DashboardWidgetRuntimeState) -> Bool {
        switch state {
        case .staticWidget:
            return true
        case .executable(let execution):
            return execution.isLoaded && execution.effectiveError == nil
        case .collapsed, .placeholder, .planningFailed:
            return false
        }
    }

    private func extractPreviewError(from state: DashboardWidgetRuntimeState?) -> ObserveError? {
        guard case .executable(let execution) = state else { return nil }
        return execution.effectiveError
    }

    private func findWidget(
        at position: DashboardWidgetPosition,
        in document: DashboardDocument
    ) -> DashboardWidget? {
        guard let section = document.sections.first(where: { $0.id == position.sectionID }),
            section.rows.indices.contains(position.rowIndex),
            section.rows[position.rowIndex].widgets.indices.contains(position.widgetIndex)
        else {
            return nil
        }
        return section.rows[position.rowIndex].widgets[position.widgetIndex]
    }
}
