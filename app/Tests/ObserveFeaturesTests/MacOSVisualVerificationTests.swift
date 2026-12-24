// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

#if canImport(AppKit) && !canImport(UIKit)
    import AppKit
#elseif canImport(UIKit)
    import UIKit
#endif

/// Opt-in Retina 2x visual verification renderer for issue #510 screenshots (`S510-01`–`S510-09`).
///
/// Inactive unless `OBSERVE_MACOS_510_SCREENS_DIR` is set in the process environment.
@Suite("Issue #510 Visual Verification Screenshots")
@MainActor
struct MacOSVisualVerificationTests {
    private static let outputDirEnvKey = "OBSERVE_MACOS_510_SCREENS_DIR"
    private static let macWindowSize = CGSize(width: 1_280, height: 820)
    private static let iPadRegularSize = CGSize(width: 1_366, height: 1_024)

    private static func configuredOutputDirectory() -> URL? {
        guard let rawPath = ProcessInfo.processInfo.environment[outputDirEnvKey] else {
            return nil
        }
        let trimmed = rawPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return nil
        }
        return URL(fileURLWithPath: trimmed, isDirectory: true)
    }

    #if os(macOS)
        @Test("Renders S510-01 through S510-08 Light and Dark Retina PNGs on macOS when configured")
        func renderMacOSVerificationScreens() async throws {
            guard let outputDir = Self.configuredOutputDirectory() else {
                return
            }
            try FileManager.default.createDirectory(at: outputDir, withIntermediateDirectories: true)

            for appearance in MacOSVisualAppearance.allCases {
                try await renderEnrollmentRoot(outputDir: outputDir, appearance: appearance)
                try await renderEnrollmentExpandedWithError(outputDir: outputDir, appearance: appearance)
                try await renderEnrollmentLinkConfirmation(outputDir: outputDir, appearance: appearance)
                try await renderAddServerSheetOverDashboard(outputDir: outputDir, appearance: appearance)
                try await renderLogSavedFiltersSheet(outputDir: outputDir, appearance: appearance)
                try await renderIssuesListWithSearch(outputDir: outputDir, appearance: appearance)
                try await renderLogsLiveTail(outputDir: outputDir, appearance: appearance)
                try await renderTraceDetailWaterfall(outputDir: outputDir, appearance: appearance)
            }
        }
    #elseif os(iOS)
        @Test("Renders S510-09-light iPad Pro 13-inch regular shell regression screenshot when configured")
        func renderIPadRegularShellRegressionScreen() async throws {
            guard let outputDir = Self.configuredOutputDirectory() else {
                return
            }
            try FileManager.default.createDirectory(at: outputDir, withIntermediateDirectories: true)

            let fixture = try await MacOSVisualVerificationFixtures.makeIPadShellFixture()
            defer { fixture.harness.cleanup() }

            let rootView = ObserveMainShellView(
                shellStore: fixture.shellStore,
                screenRegistry: .default
            )
            .environment(\.horizontalSizeClass, .regular)
            .environment(\.colorScheme, .light)

            let image = try MacOSVisualVerificationRenderer.renderInIPadWindow(
                rootView,
                size: Self.iPadRegularSize
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S510-09-light.png")
            )
        }
    #endif
}

#if os(macOS)
    extension MacOSVisualVerificationTests {
        private func renderEnrollmentRoot(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let store = try EnrollmentTestFixtures.makeStore(service: FakeEnrollmentService.empty())
            let view = ManualEnrollView(store: store, initialManualEntryExpanded: false)
                .environment(\.colorScheme, appearance.colorScheme)
                .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: Self.macWindowSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Observe"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S510-01-\(appearance.suffix).png")
            )
        }

        private func renderEnrollmentExpandedWithError(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let store = try EnrollmentTestFixtures.makeStore(service: FakeEnrollmentService.empty())
            store.manualServerURL = "http://observe.internal:8081"
            store.manualProfileName = "prod"
            store.manualToken = "obs_dev_sample_token_for_validation"
            store.manualFingerprint = "sha256:0123456789abcdef"
            store.saveManualEnrollment()
            #expect(store.manualValidationError != nil)

            let view = ManualEnrollView(store: store, initialManualEntryExpanded: true)
                .environment(\.colorScheme, appearance.colorScheme)
                .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: Self.macWindowSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Observe"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S510-02-\(appearance.suffix).png")
            )
        }

        private func renderEnrollmentLinkConfirmation(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let store = try EnrollmentTestFixtures.makeStore(service: FakeEnrollmentService.empty())
            let accepted = store.submitEnrollmentLink(EnrollmentTestFixtures.prodQRPayload)
            #expect(accepted)
            #expect(store.step == .linkConfirmation)

            let view = EnrollmentLinkConfirmationView(store: store)
                .environment(\.colorScheme, appearance.colorScheme)
                .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: Self.macWindowSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Observe"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S510-03-\(appearance.suffix).png")
            )
        }

        private func renderAddServerSheetOverDashboard(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let enrollStore = try EnrollmentTestFixtures.makeStore(service: FakeEnrollmentService.empty())
            let macBoard = MacOSVisualVerificationFixtures.makeMacHeroBoard()
            let registry = DashboardWidgetRendererRegistry.allWidgets()

            let backgroundView = ScrollView {
                ShowcaseCanvasView(board: macBoard, plan: macBoard.compilePlan(), registry: registry)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, appearance.colorScheme)

            let sheetView = ManualEnrollView(store: enrollStore, onCancel: {}, initialManualEntryExpanded: false)
                .environment(\.colorScheme, appearance.colorScheme)
                .environment(\.controlActiveState, .key)

            let parentImage = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                backgroundView,
                options: MacWindowRenderOptions(
                    size: Self.macWindowSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Checkout & Edge API Overview"
                )
            )
            let sheetSize = CGSize(width: 560, height: 640)
            let sheetImage = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                sheetView,
                options: MacWindowRenderOptions(
                    size: sheetSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Add Server",
                    isBorderlessSheet: true
                )
            )
            let composite = try MacOSVisualVerificationRenderer.compositeSheet(
                sheetImage,
                sheetSize: sheetSize,
                over: parentImage,
                windowSize: Self.macWindowSize,
                isDark: appearance.colorScheme == .dark
            )
            try MacOSVisualVerificationRenderer.writePNG(
                composite,
                to: outputDir.appendingPathComponent("S510-04-\(appearance.suffix).png")
            )
        }

        private func renderLogSavedFiltersSheet(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let fixture = try await MacOSVisualVerificationFixtures.makePopulatedLogsFixture()
            defer { fixture.cleanup() }

            let backgroundView = NavigationStack {
                LogsView(store: fixture.logStore, context: fixture.context)
            }
            .environment(\.colorScheme, appearance.colorScheme)

            let sheetView = LogSavedFiltersSheet(store: fixture.logStore)
                .environment(\.colorScheme, appearance.colorScheme)
                .environment(\.controlActiveState, .key)

            let parentImage = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                backgroundView,
                options: MacWindowRenderOptions(
                    size: Self.macWindowSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Logs"
                )
            )
            let sheetSize = CGSize(width: 560, height: 520)
            let sheetImage = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                sheetView,
                options: MacWindowRenderOptions(
                    size: sheetSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Saved Filters",
                    hideTrafficLights: true
                )
            )
            let composite = try MacOSVisualVerificationRenderer.compositeSheet(
                sheetImage,
                sheetSize: sheetSize,
                over: parentImage,
                windowSize: Self.macWindowSize,
                isDark: appearance.colorScheme == .dark
            )
            try MacOSVisualVerificationRenderer.writePNG(
                composite,
                to: outputDir.appendingPathComponent("S510-05-\(appearance.suffix).png")
            )
        }

        private func renderIssuesListWithSearch(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let fixture = try await MacOSVisualVerificationFixtures.makePopulatedIssuesFixture()
            defer { fixture.harness.cleanup() }

            let view = NavigationStack {
                IssuesView(context: fixture.context, store: fixture.issueStore)
            }
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: Self.macWindowSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Issues",
                    focusToolbarSearchField: true
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S510-06-\(appearance.suffix).png")
            )
        }

        private func renderLogsLiveTail(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let fixture = try await MacOSVisualVerificationFixtures.makePopulatedLogsFixture()
            defer { fixture.cleanup() }

            let view = NavigationStack {
                LogsView(store: fixture.logStore, context: fixture.context)
            }
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: Self.macWindowSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Logs"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S510-07-\(appearance.suffix).png")
            )
        }

        private func renderTraceDetailWaterfall(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let fixture = try await MacOSVisualVerificationFixtures.makePopulatedTraceFixture()
            defer { fixture.harness.cleanup() }

            let view = NavigationStack {
                TraceDetailView(
                    traceID: fixture.traceID,
                    timeRange: .last1Hour,
                    context: fixture.context,
                    store: fixture.traceStore
                )
            }
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: Self.macWindowSize,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Trace"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S510-08-\(appearance.suffix).png")
            )
        }
    }
#endif
