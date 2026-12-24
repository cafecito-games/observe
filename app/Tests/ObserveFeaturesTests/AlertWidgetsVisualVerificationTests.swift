// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

#if canImport(AppKit) && !canImport(UIKit)
    import AppKit
#elseif canImport(UIKit)
    import UIKit
#endif

/// Opt-in Retina 2x visual verification harness for issue #551 compact alert widget layouts.
///
/// Inactive unless `OBSERVE_ALERT_551_SCREENS_DIR` is set in the process environment.
@Suite("Issue #551 Alert Widgets Visual Verification")
@MainActor
struct AlertWidgetsVisualVerificationTests {
    private static let outputDirEnvKey = "OBSERVE_ALERT_551_SCREENS_DIR"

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
        @Test("Renders S551 narrow, stacked, and wide Light/Dark Retina PNGs on macOS when configured")
        func renderMacOSAlertVerificationScreens() async throws {
            guard let outputDir = Self.configuredOutputDirectory() else {
                return
            }
            try FileManager.default.createDirectory(at: outputDir, withIntermediateDirectories: true)

            for appearance in MacOSVisualAppearance.allCases {
                try renderNarrowScreen(outputDir: outputDir, appearance: appearance)
                try renderStackedScreen(outputDir: outputDir, appearance: appearance)
                try renderWideScreen(outputDir: outputDir, appearance: appearance)
            }
        }
    #elseif os(iOS)
        @Test("Renders S551 iPad Pro 13-inch narrow alert verification PNGs when configured")
        func renderIPadAlertVerificationScreens() async throws {
            guard let outputDir = Self.configuredOutputDirectory() else {
                return
            }
            try FileManager.default.createDirectory(at: outputDir, withIntermediateDirectories: true)

            for style in [UIUserInterfaceStyle.light, UIUserInterfaceStyle.dark] {
                let suffix = style == .dark ? "dark" : "light"
                let colorScheme: ColorScheme = style == .dark ? .dark : .light
                let view = makeIPadNarrowCanvas()
                    .environment(\.colorScheme, colorScheme)
                    .environment(\.horizontalSizeClass, .regular)
                    .environment(\.dynamicTypeSize, .medium)

                let image = try renderIPadWindow(
                    view,
                    size: CGSize(width: 1_366, height: 1_024),
                    interfaceStyle: style
                )
                try MacOSVisualVerificationRenderer.writePNG(
                    image,
                    to: outputDir.appendingPathComponent("S551-ipad-narrow-\(suffix).png")
                )
            }
        }
    #endif
}

#if os(macOS)
    extension AlertWidgetsVisualVerificationTests {
        private func renderNarrowScreen(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let view = HStack(spacing: 0) {
                AlertWidgetsVisualFixtures.sidebarColumn(width: 256, topPadding: 44)
                Divider()
                narrowDetailColumn
            }
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: CGSize(width: 960, height: 1_160),
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Game Server Health — Narrow 4-Column Tiles"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S551-narrow-\(appearance.suffix).png")
            )
        }

        private var narrowDetailColumn: some View {
            let status402 = AlertWidgetsVisualFixtures.makeStandardStatusPresentation()
            let statusHigh = AlertWidgetsVisualFixtures.makeHighVolumeStatusPresentation()
            let alertList = AlertWidgetsVisualFixtures.makeAlertListPresentation()

            return VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                narrowRowSection(
                    title: "960 PT SPLIT WINDOW — 4-COL CARDS (213 PT CARD / 189 PT CONTENT)",
                    rowWidth: 663,
                    status: status402,
                    alertList: alertList,
                    stat: AlertWidgetsVisualFixtures.tickDurationStat
                )
                narrowRowSection(
                    title: "900 PT SPLIT WINDOW — 4-COL CARDS (193 PT CARD / 169 PT CONTENT)",
                    rowWidth: 603,
                    status: statusHigh,
                    alertList: alertList,
                    stat: AlertWidgetsVisualFixtures.activePlayersStat
                )
                Spacer(minLength: 0)
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, 44)
            .padding(.bottom, ObserveSpacing.xl)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(ObserveColors.backgroundPrimary)
        }

        private func narrowRowSection(
            title: String,
            rowWidth: CGFloat,
            status: DashboardAlertStatusPresentation,
            alertList: DashboardAlertListPresentation,
            stat: AlertWidgetsVisualFixtures.StatFillerSpec
        ) -> some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                AlertWidgetsVisualFixtures.sectionBanner(title)
                DashboardRowGridLayout(minimumRowHeight: 216) {
                    AlertWidgetsVisualFixtures.alertStatusCard(title: "Alert Status", presentation: status)
                        .dashboardSlotPlacement(columnStart: 0, columnSpan: 4)
                    AlertWidgetsVisualFixtures.alertListCard(title: "Firing Alerts", presentation: alertList)
                        .dashboardSlotPlacement(columnStart: 4, columnSpan: 4)
                    AlertWidgetsVisualFixtures.statFillerCard(stat)
                        .dashboardSlotPlacement(columnStart: 8, columnSpan: 4)
                }
                .frame(width: rowWidth)
            }
        }

        private func renderStackedScreen(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let status402 = AlertWidgetsVisualFixtures.makeStandardStatusPresentation()
            let statusHigh = AlertWidgetsVisualFixtures.makeHighVolumeStatusPresentation()
            let alertList = AlertWidgetsVisualFixtures.makeAlertListPresentation()

            let view = VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                AlertWidgetsVisualFixtures.sectionBanner("3-COLUMN NARROW TILES (174 PT CARD / 150 PT CONTENT)")
                DashboardRowGridLayout(minimumRowHeight: 216) {
                    AlertWidgetsVisualFixtures.alertStatusCard(title: "Alert Status", presentation: status402)
                        .dashboardSlotPlacement(columnStart: 0, columnSpan: 3)
                    AlertWidgetsVisualFixtures.alertStatusCard(title: "Alert Status", presentation: statusHigh)
                        .dashboardSlotPlacement(columnStart: 3, columnSpan: 3)
                    AlertWidgetsVisualFixtures.alertListCard(title: "Firing Alerts", presentation: alertList)
                        .dashboardSlotPlacement(columnStart: 6, columnSpan: 3)
                    AlertWidgetsVisualFixtures.statFillerCard(AlertWidgetsVisualFixtures.compactTickStat)
                        .dashboardSlotPlacement(columnStart: 9, columnSpan: 3)
                }
                .frame(width: 732)

                Spacer(minLength: 0)
            }
            .padding(ObserveSpacing.xl)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: CGSize(width: 820, height: 640),
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Alert Status — Stacked Mode (150pt)"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S551-stacked-\(appearance.suffix).png")
            )
        }

        private func renderWideScreen(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let status402 = AlertWidgetsVisualFixtures.makeStandardStatusPresentation()
            let alertList = AlertWidgetsVisualFixtures.makeAlertListPresentation()

            let view = VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                AlertWidgetsVisualFixtures.sectionBanner("12-COLUMN WIDE TILES (664 PT CARD / 640 PT CONTENT)")
                DashboardRowGridLayout(minimumRowHeight: 148) {
                    AlertWidgetsVisualFixtures.alertStatusCard(title: "Alert status", presentation: status402)
                        .dashboardSlotPlacement(columnStart: 0, columnSpan: 12)
                }
                .frame(width: 664)

                DashboardRowGridLayout(minimumRowHeight: 280) {
                    AlertWidgetsVisualFixtures.alertListCard(title: "Active alerts", presentation: alertList)
                        .dashboardSlotPlacement(columnStart: 0, columnSpan: 12)
                }
                .frame(width: 664)

                Spacer(minLength: 0)
            }
            .padding(ObserveSpacing.xl)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let image = try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: CGSize(width: 740, height: 680),
                    appearanceName: appearance.appearanceName,
                    windowTitle: "On call — Wide 12-Column Tiles"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                image,
                to: outputDir.appendingPathComponent("S551-wide-\(appearance.suffix).png")
            )
        }
    }
#elseif os(iOS)
    extension AlertWidgetsVisualVerificationTests {
        private func makeIPadNarrowCanvas() -> some View {
            HStack(spacing: 0) {
                AlertWidgetsVisualFixtures.sidebarColumn(width: 300, topPadding: ObserveSpacing.lg)
                Divider()
                iPadDetailColumn
            }
            .frame(width: 1_366, height: 1_024, alignment: .topLeading)
        }

        private var iPadDetailColumn: some View {
            let status402 = AlertWidgetsVisualFixtures.makeStandardStatusPresentation()
            let statusHigh = AlertWidgetsVisualFixtures.makeHighVolumeStatusPresentation()
            let alertList = AlertWidgetsVisualFixtures.makeAlertListPresentation()

            return VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                    AlertWidgetsVisualFixtures.sectionBanner(
                        "IPAD PRO 13\" SPLIT COLUMN — 4-COL COMPACT (224 PT CARD / 200 PT CONTENT)"
                    )
                    DashboardRowGridLayout(minimumRowHeight: 216) {
                        AlertWidgetsVisualFixtures.alertStatusCard(title: "Alert Status", presentation: status402)
                            .dashboardSlotPlacement(columnStart: 0, columnSpan: 4)
                        AlertWidgetsVisualFixtures.alertListCard(title: "Firing Alerts", presentation: alertList)
                            .dashboardSlotPlacement(columnStart: 4, columnSpan: 4)
                        AlertWidgetsVisualFixtures.statFillerCard(AlertWidgetsVisualFixtures.tickDurationStat)
                            .dashboardSlotPlacement(columnStart: 8, columnSpan: 4)
                    }
                    .frame(width: 696)
                }

                VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                    AlertWidgetsVisualFixtures.sectionBanner(
                        "IPAD NARROW 3-COL STACKED (189 PT CARD / 165 PT CONTENT < 180 PT)"
                    )
                    DashboardRowGridLayout(minimumRowHeight: 180) {
                        AlertWidgetsVisualFixtures.alertStatusCard(title: "Alert Status", presentation: statusHigh)
                            .dashboardSlotPlacement(columnStart: 0, columnSpan: 3)
                        AlertWidgetsVisualFixtures.alertStatusCard(title: "Alert Status", presentation: status402)
                            .dashboardSlotPlacement(columnStart: 3, columnSpan: 9)
                    }
                    .frame(width: 792)
                }

                Spacer(minLength: 0)
            }
            .padding(ObserveSpacing.xl)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(ObserveColors.backgroundPrimary)
        }

        private func renderIPadWindow<Content: View>(
            _ view: Content,
            size: CGSize,
            interfaceStyle: UIUserInterfaceStyle
        ) throws -> CGImage {
            let backgroundColor =
                interfaceStyle == .dark
                ? ObserveColorPalette.dark.backgroundPrimary.uiColor
                : ObserveColorPalette.light.backgroundPrimary.uiColor
            let traits = UITraitCollection(traitsFrom: [
                UITraitCollection(userInterfaceStyle: interfaceStyle),
                UITraitCollection(horizontalSizeClass: .regular),
                UITraitCollection(displayScale: MacOSVisualVerificationRenderer.renderScale),
            ])

            var rendered: CGImage?
            traits.performAsCurrent {
                let controller = UIHostingController(rootView: view)
                controller.overrideUserInterfaceStyle = interfaceStyle
                controller.traitOverrides.horizontalSizeClass = .regular
                controller.traitOverrides.userInterfaceStyle = interfaceStyle
                controller.view.backgroundColor = backgroundColor

                let window = UIWindow(frame: CGRect(origin: .zero, size: size))
                window.overrideUserInterfaceStyle = interfaceStyle
                window.traitOverrides.horizontalSizeClass = .regular
                window.backgroundColor = backgroundColor
                window.rootViewController = controller
                window.isHidden = false

                controller.view.frame = CGRect(origin: .zero, size: size)
                window.setNeedsLayout()
                window.layoutIfNeeded()
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                RunLoop.main.run(until: Date().addingTimeInterval(0.25))
                window.layoutIfNeeded()
                controller.view.layoutIfNeeded()

                let format = UIGraphicsImageRendererFormat()
                format.scale = MacOSVisualVerificationRenderer.renderScale
                format.opaque = true
                format.preferredRange = .standard
                let renderer = UIGraphicsImageRenderer(size: size, format: format)
                let uiImage = renderer.image { context in
                    backgroundColor.setFill()
                    context.fill(CGRect(origin: .zero, size: size))
                    window.layer.render(in: context.cgContext)
                }
                rendered = uiImage.cgImage

                window.isHidden = true
                window.rootViewController = nil
            }
            return try #require(rendered)
        }
    }
#endif
