// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Chromeless full-screen Glance display presenting the shared ``DashboardStore`` at wall-readable
/// scale with zero navigation chrome, subtle Reduce-Motion-aware burn-in drift, explicit exit
/// controls, unobtrusive unavailable-alert status cues, and deterministic full-screen alert takeover.
@MainActor
public struct DashboardGlanceView: View {
    @Environment(\.observeHorizontalSizeClass) private var horizontalSizeClass
    @Environment(\.observeEffectiveScenePhase) private var scenePhase
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public let controller: DashboardGlanceController
    public let serverURL: URL?
    public let rendererRegistry: DashboardWidgetRendererRegistry
    public let navigation: DashboardNavigationActions
    internal let onReenroll: ((ObserveError) -> Void)?

    @State private var driftOrigin: Date = Date()

    public init(
        controller: DashboardGlanceController,
        serverURL: URL? = nil,
        rendererRegistry: DashboardWidgetRendererRegistry = .default,
        navigation: DashboardNavigationActions = DashboardNavigationActions(),
        onReenroll: ((ObserveError) -> Void)? = nil
    ) {
        self.controller = controller
        self.serverURL = serverURL
        self.rendererRegistry = rendererRegistry
        self.navigation = navigation
        self.onReenroll = onReenroll
    }

    public var body: some View {
        ZStack {
            ObserveColors.backgroundPrimary
                .ignoresSafeArea()

            activeContent

            #if os(macOS)
                // macOS has no public display brightness API; apply a 45% non-interactive dim overlay (spec §4.6).
                Color.black
                    .opacity(controller.isDimmed ? 0.45 : 0)
                    .ignoresSafeArea()
                    .allowsHitTesting(false)
                    .animation(
                        reduceMotion ? nil : .easeInOut(duration: 0.6),
                        value: controller.isDimmed
                    )
                    .accessibilityHidden(true)
            #endif
        }
        .environment(\.dashboardPresentationMode, .glance)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        #if os(iOS)
            // Reviewed omission on macOS: desktop windows have no iOS status bar.
            .statusBarHidden(true)
        #endif
        .onKeyPress(.escape) {
            controller.exit(reason: .keyboardEscape)
            return .handled
        }
        .accessibilityAction(.escape) {
            controller.exit(reason: .keyboardEscape)
        }
        .onAppear {
            driftOrigin = controller.clock()
            controller.handleWidthModeChange(
                DashboardLayoutWidthMode.resolve(horizontalSizeClass: horizontalSizeClass)
            )
            controller.handleScenePhaseChange(scenePhase)
            controller.syncWithStoreState()
        }
        .onDisappear {
            controller.exit(reason: .viewTeardown)
        }
        .onChange(of: scenePhase) { _, newPhase in
            controller.handleScenePhaseChange(newPhase)
        }
        .onChange(of: horizontalSizeClass) { _, newSizeClass in
            controller.handleWidthModeChange(
                DashboardLayoutWidthMode.resolve(horizontalSizeClass: newSizeClass)
            )
        }
        .onChange(of: controller.activeStore?.alertsRequestState) { _, _ in
            controller.syncWithStoreState()
        }
        .onChange(of: controller.activeStore?.requestStates) { _, _ in
            controller.syncWithStoreState()
        }
        .onChange(of: controller.activeStore?.activeDocument) { _, _ in
            controller.syncWithStoreState()
        }
        .onChange(of: controller.activeStore?.boardID) { _, _ in
            controller.syncWithStoreState()
        }
        .onChange(of: controller.activeStore?.isReenrollmentBlocked) { _, _ in
            controller.syncWithStoreState()
        }
        .onReceive(NotificationCenter.default.publisher(for: .NSSystemTimeZoneDidChange)) { _ in
            controller.handleClockOrTimeZoneChange(isTimeZoneChange: true)
        }
        .onReceive(NotificationCenter.default.publisher(for: .NSSystemClockDidChange)) { _ in
            controller.handleClockOrTimeZoneChange(isTimeZoneChange: false)
        }
    }

    private struct ActiveGlanceInputs {
        let store: DashboardStore
        let document: DashboardDocument
        let plan: DashboardGlancePlan
    }

    @ViewBuilder
    private var activeContent: some View {
        if let inputs = activeGlanceInputs {
            activeGlanceSurface(
                store: inputs.store,
                document: inputs.document,
                plan: inputs.plan
            )
        } else {
            ObserveLoadingView(title: "Preparing Glance…")
        }
    }

    private var activeGlanceInputs: ActiveGlanceInputs? {
        guard let store = controller.activeStore,
            let document = store.activeDocument,
            let plan = controller.activePlan
        else {
            return nil
        }
        return ActiveGlanceInputs(store: store, document: document, plan: plan)
    }

    @ViewBuilder
    private func activeGlanceSurface(
        store: DashboardStore,
        document: DashboardDocument,
        plan: DashboardGlancePlan
    ) -> some View {
        if case .takeover(let snapshot) = controller.phase {
            DashboardGlanceAlertTakeoverView(
                snapshot: snapshot,
                effectiveTimeRange: effectiveTimeRange(for: store, document: document),
                clock: controller.clock,
                onOpenAlertDetail: { alertInstanceID, timeRange in
                    controller.openAlertDetail(ruleID: alertInstanceID, timeRange: timeRange) { id, range in
                        navigation.openAlertDetail?(id, range)
                    }
                },
                onExitGlance: { reason in
                    controller.exit(reason: reason)
                }
            )
        } else {
            boardCanvas(store: store, document: document, plan: plan)
        }
    }

    @ViewBuilder
    private func boardCanvas(
        store: DashboardStore,
        document: DashboardDocument,
        plan: DashboardGlancePlan
    ) -> some View {
        if reduceMotion || controller.phase == .backgrounded {
            boardScrollContent(
                store: store,
                document: document,
                plan: plan,
                driftOffset: .zero
            )
        } else {
            TimelineView(.periodic(from: driftOrigin, by: DashboardGlancePixelDrift.stepIntervalSeconds)) { context in
                let offset = DashboardGlancePixelDrift.offset(
                    at: context.date,
                    relativeTo: driftOrigin,
                    reduceMotion: false
                )
                boardScrollContent(
                    store: store,
                    document: document,
                    plan: plan,
                    driftOffset: offset
                )
            }
        }
    }

    private func boardScrollContent(
        store: DashboardStore,
        document: DashboardDocument,
        plan: DashboardGlancePlan,
        driftOffset: CGSize
    ) -> some View {
        let resolvedLayout = DashboardLayoutResolver.resolve(
            document: document,
            widthMode: .regular,
            isSectionExpanded: { section in
                plan.visibleSectionIDs.contains(section.id)
            },
            visibleSectionIDs: plan.visibleSectionIDs
        )

        return ZStack(alignment: .topTrailing) {
            // Single tap on non-interactive background exits Glance; child Buttons/Links retain priority.
            ObserveColors.backgroundPrimary
                .ignoresSafeArea()
                .contentShape(Rectangle())
                .onTapGesture {
                    controller.exit(reason: .backgroundTap)
                }

            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: DashboardGlanceTokens.sectionSpacing) {
                    glanceMinimalStatusStrip(document: document)
                    DashboardBoardSectionsView(
                        layout: resolvedLayout,
                        document: document,
                        store: store,
                        serverURL: serverURL,
                        rendererRegistry: rendererRegistry,
                        navigation: makeGlanceNavigation(),
                        allowsCollapse: false,
                        onReenroll: { error in
                            controller.exit(reason: .error)
                            onReenroll?(error)
                        }
                    )
                }
                .padding(.horizontal, DashboardGlanceTokens.screenHorizontalPadding)
                .padding(.vertical, DashboardGlanceTokens.screenVerticalPadding)
                .frame(maxWidth: .infinity, alignment: .topLeading)
                .offset(x: driftOffset.width, y: driftOffset.height)
                .background(backgroundExitTapLayer)
            }
            .scrollIndicators(.hidden)

            closeControl
                .padding(.top, ObserveSpacing.lg)
                .padding(.trailing, DashboardGlanceTokens.screenHorizontalPadding)
        }
    }

    private var backgroundExitTapLayer: some View {
        Color.clear
            .contentShape(Rectangle())
            .onTapGesture {
                controller.exit(reason: .backgroundTap)
            }
    }
}
