// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI
import Testing

@testable import ObserveFeatures

#if os(macOS)
    import AppKit

    /// Live AppKit view-hierarchy assertions verifying macOS 26 controls whose Liquid Glass fills
    /// are composited by WindowServer rather than off-screen `cacheDisplay` (§4.2.5, §4.4).
    @Suite("Issue #511 — Live AppKit Control Hierarchy")
    @MainActor
    struct ObserveMacAppControlHierarchyTests {
        @Test("ObserveSettingsView hosts native TabView with General, Servers, Notifications, and GitHub tabs")
        func settingsWindowHostsAllFourNativeTabs() async throws {
            let fixture = try await ObserveMacApp511VisualFixtures.makePopulatedFixture(liveConfig: nil)
            defer { fixture.cleanup() }

            #expect(ObserveSettingsTab.allCases == [.general, .servers, .notifications, .gitHub])
            let window = makeHostedWindow(
                ObserveSettingsView(coordinator: fixture.coordinator),
                size: CGSize(width: 600, height: 420)
            )
            defer { window.orderOut(nil) }

            let root = try #require(window.contentView?.superview)
            let segmentedControls = findDescendants(of: NSSegmentedControl.self, in: root)
            let tabControl = try #require(
                segmentedControls.first { control in
                    control.segmentCount == 4
                        && control.label(forSegment: 0) == "General"
                        && control.label(forSegment: 1) == "Servers"
                        && control.label(forSegment: 2) == "Notifications"
                        && control.label(forSegment: 3) == "GitHub"
                }
            )
            #expect(tabControl.selectedSegment == 0)
            for index in 0..<tabControl.segmentCount {
                #expect(tabControl.isEnabled(forSegment: index))
            }
        }

        @Test("Edit workspace toolbar hosts native Board|YAML segmented control and enabled Publish action")
        func editToolbarHostsNativeSegmentedControlAndPublishAction() async throws {
            let fixture = try await ObserveMacApp511VisualFixtures.makePopulatedFixture(liveConfig: nil)
            defer { fixture.cleanup() }

            let session = try #require(fixture.primaryShellStore.dashboardSession)
            let targetEntry = try #require(
                session.catalogStore.entries.first(where: { $0.source == .published })
                    ?? session.catalogStore.entries.first
            )
            #expect(
                session.editSceneController.enterEditMode(
                    entry: targetEntry,
                    widthMode: .regular,
                    router: fixture.primaryShellStore.router
                )
            )
            defer { session.editSceneController.chooseDiscardAndExit() }
            let editContext = try #require(session.editSceneController.activeContext)
            try editContext.session.setRefresh("10s")
            #expect(editContext.canCommitLocally)

            let window = makeHostedWindow(
                ObserveMainShellView(
                    shellStore: fixture.primaryShellStore,
                    screenRegistry: .default,
                    macCoordinator: fixture.coordinator
                ),
                size: CGSize(width: 1_280, height: 820)
            )
            defer { window.orderOut(nil) }

            let root = try #require(window.contentView?.superview)
            let switcher = try #require(
                findDescendants(of: NSSegmentedControl.self, in: root).first { seg in
                    seg.segmentCount == 2
                        && seg.label(forSegment: 0) == "Board"
                        && seg.label(forSegment: 1) == "YAML"
                }
            )
            #expect(switcher.selectedSegment == 0)
            #expect(switcher.isEnabled(forSegment: 0))
            #expect(switcher.isEnabled(forSegment: 1))
            try assertEditToolbarItems(in: window)
        }

        private func assertEditToolbarItems(in window: NSWindow) throws {
            let items = try #require(window.toolbar?.items)
            let expectedTips = [
                "Discard Changes… (⌥⌘⌫)",
                "Save on This Mac (⌘S)",
                "Publish… (⇧⌘P)",
                "Done Editing (⌘⏎)",
            ]
            for tip in expectedTips {
                let item = try #require(items.first { $0.toolTip == tip })
                #expect(item.isEnabled)
                #expect(item.view != nil)
            }
        }

        private func makeHostedWindow<Content: View>(_ view: Content, size: CGSize) -> NSWindow {
            let app = NSApplication.shared
            if !app.isRunning {
                app.setActivationPolicy(.regular)
                app.finishLaunching()
            }
            let hosting = NSHostingView(rootView: view)
            hosting.frame = CGRect(origin: .zero, size: size)
            let window = NSWindow(
                contentRect: CGRect(origin: CGPoint(x: 80, y: 80), size: size),
                styleMask: [.titled, .closable, .resizable, .fullSizeContentView],
                backing: .buffered,
                defer: false
            )
            window.toolbarStyle = .unified
            window.contentView = hosting
            window.orderFront(nil)
            let deadline = Date().addingTimeInterval(0.35)
            while Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
            }
            window.layoutIfNeeded()
            hosting.layoutSubtreeIfNeeded()
            return window
        }

        private func findDescendants<T: NSView>(of type: T.Type, in view: NSView) -> [T] {
            var found: [T] = []
            if let match = view as? T { found.append(match) }
            for subview in view.subviews {
                found.append(contentsOf: findDescendants(of: type, in: subview))
            }
            return found
        }
    }
#endif
