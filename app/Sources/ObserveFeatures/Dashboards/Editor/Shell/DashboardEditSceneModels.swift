// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import SwiftUI

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

/// Injectable VoiceOver announcement sink so edit-mode mode/selection/validation/commit
/// announcements can be asserted deterministically in Swift Testing suites.
@MainActor
public protocol DashboardAccessibilityAnnouncing: AnyObject {
    func announce(_ message: String)
}

#if canImport(UIKit)
    /// Default UIKit VoiceOver announcer posting `.announcement` notifications on iOS/iPadOS.
    @MainActor
    public final class UIKitDashboardAccessibilityAnnouncer: DashboardAccessibilityAnnouncing {
        public init() {}

        public func announce(_ message: String) {
            UIAccessibility.post(notification: .announcement, argument: message)
        }
    }
#elseif canImport(AppKit)
    /// Default AppKit VoiceOver announcer posting `.announcementRequested` notifications on macOS.
    @MainActor
    public final class AppKitDashboardAccessibilityAnnouncer: DashboardAccessibilityAnnouncing {
        public typealias AnnouncementPoster = @MainActor (Any, [NSAccessibility.NotificationUserInfoKey: Any]) -> Void

        private let poster: AnnouncementPoster

        public init(poster: AnnouncementPoster? = nil) {
            self.poster =
                poster
                ?? { element, userInfo in
                    NSAccessibility.post(
                        element: element,
                        notification: .announcementRequested,
                        userInfo: userInfo
                    )
                }
        }

        public func announce(_ message: String) {
            let element: Any = NSApp?.mainWindow ?? NSApp as Any
            poster(
                element,
                [
                    .announcement: message,
                    .priority: NSAccessibilityPriorityLevel.high.rawValue,
                ]
            )
        }
    }
#endif

/// Platform factory resolving the default ``DashboardAccessibilityAnnouncing`` implementation.
@MainActor
public enum SystemDashboardAccessibilityAnnouncer {
    public static func makeDefault() -> any DashboardAccessibilityAnnouncing {
        #if canImport(UIKit)
            return UIKitDashboardAccessibilityAnnouncer()
        #elseif canImport(AppKit)
            return AppKitDashboardAccessibilityAnnouncer()
        #else
            return NoOpDashboardAccessibilityAnnouncer()
        #endif
    }
}

/// Fallback no-op announcer used on platforms without UIKit or AppKit accessibility services.
@MainActor
public final class NoOpDashboardAccessibilityAnnouncer: DashboardAccessibilityAnnouncing {
    public init() {}

    public func announce(_ message: String) {
        _ = message
    }
}

/// Pre-edit Stage 3 shell state captured on entry and restored exactly upon exiting edit mode.
public struct DashboardPreEditShellSnapshot: Sendable, Equatable {
    public let sidebarSelection: ObserveSidebarSelection
    public let selectedDashboardID: DashboardCatalogID
    public let sidebarVisibility: NavigationSplitViewVisibility

    public init(
        sidebarSelection: ObserveSidebarSelection,
        selectedDashboardID: DashboardCatalogID,
        sidebarVisibility: NavigationSplitViewVisibility = .automatic
    ) {
        self.sidebarSelection = sidebarSelection
        self.selectedDashboardID = selectedDashboardID
        self.sidebarVisibility = sidebarVisibility
    }
}

/// Outcome reported to a macOS window-close or quit coordinator after a dirty-draft decision.
public enum DashboardEditWindowCloseOutcome: Sendable, Equatable {
    case proceedClose
    case cancelled
}

/// Follow-up action to execute after a dirty edit session resolves its Done exit decision.
public enum DashboardEditExitTransition: Sendable, Hashable {
    case returnToViewer
    case switchToEdit(DashboardCatalogID)
    case runLifecycleAction(DashboardPendingLifecycleAction)
    case closeWindow
}

/// Explicit user decision required before discarding or leaving a dirty dashboard edit session.
public enum DashboardEditExitDecision: Sendable, Hashable, Identifiable {
    case doneWithChanges(transition: DashboardEditExitTransition)
    case discardConfirmation

    public var id: String {
        switch self {
        case .doneWithChanges(let transition):
            return "done:\(transition)"
        case .discardConfirmation:
            return "discard"
        }
    }
}

/// Non-commit board lifecycle modal sheets presented by ``DashboardEditSceneController``.
public enum DashboardEditSceneModal: Sendable, Hashable, Identifiable {
    case createNewBoard
    case duplicateBoard(DashboardCatalogEntry)
    case deleteLocalBoard(DashboardCatalogEntry)
    case resetOnCall(DashboardCatalogEntry)

    public var id: String {
        switch self {
        case .createNewBoard:
            return "create-new-board"
        case .duplicateBoard(let entry):
            return "duplicate:\(entry.id.description)"
        case .deleteLocalBoard(let entry):
            return "delete-local:\(entry.id.description)"
        case .resetOnCall(let entry):
            return "reset-on-call:\(entry.id.description)"
        }
    }
}

/// Hardware keyboard commands routed through ``DashboardEditSceneController``.
public enum DashboardEditShellCommand: Sendable, Hashable {
    case enterEdit
    case done
    case discard
    case saveLocal
    case publish
    case selectBoardTab
    case selectYAMLTab
    case selectNextEntity
    case selectPreviousEntity
    case escape
    case newBoard
    case duplicateBoard
}

/// In-memory authoring bundle for the single active edit session in one iPad scene (`#245`).
@MainActor
@Observable
public final class DashboardActiveEditContext {
    public let generation: UInt64
    public let initialCatalogID: DashboardCatalogID
    public let session: DashboardEditSession
    public let canvasController: DashboardCanvasEditController
    public let yamlProjectionController: DashboardYAMLProjectionController
    public let findingNavigator: DashboardValidationFindingNavigator
    public let previewController: DashboardLivePreviewController
    public let commitController: DashboardCommitController
    public let preEditSnapshot: DashboardPreEditShellSnapshot

    /// Currently active center tab (`Board` canvas vs read-only `YAML` projection).
    public var activeTab: DashboardEditTab = .board
    /// Preserved vertical scroll offset of the Board canvas across Board <-> YAML tab switches.
    public var canvasScrollOffsetY: CGFloat = 0
    /// Control-local uncommitted draft validation errors reported by inspector fields.
    public var uncommittedControlErrors: [DashboardEditSelection: String] = [:]

    /// Composite catalog identity currently associated with this edit session.
    public var activeCatalogID: DashboardCatalogID {
        commitController.activeCatalogID
    }

    public init(
        generation: UInt64,
        initialCatalogID: DashboardCatalogID,
        session: DashboardEditSession,
        canvasController: DashboardCanvasEditController,
        yamlProjectionController: DashboardYAMLProjectionController,
        findingNavigator: DashboardValidationFindingNavigator,
        previewController: DashboardLivePreviewController,
        commitController: DashboardCommitController,
        preEditSnapshot: DashboardPreEditShellSnapshot
    ) {
        self.generation = generation
        self.initialCatalogID = initialCatalogID
        self.session = session
        self.canvasController = canvasController
        self.yamlProjectionController = yamlProjectionController
        self.findingNavigator = findingNavigator
        self.previewController = previewController
        self.commitController = commitController
        self.preEditSnapshot = preEditSnapshot
    }

    /// Aggregated blocking local validation issues across the entire draft + uncommitted controls.
    public var blockingLocalIssues: [DashboardLocalBlockingIssue] {
        DashboardGlobalLocalValidator.blockingIssues(
            for: session,
            uncommittedControlErrors: uncommittedControlErrors
        )
    }

    /// Total count of global blocking local issues gating Save Local and Publish.
    public var blockingLocalIssueCount: Int {
        blockingLocalIssues.count
    }

    /// `true` when Save Local and Publish are allowed by local draft/compilation state.
    public var canCommitLocally: Bool {
        session.lastCompilationError == nil && blockingLocalIssues.isEmpty
    }
}
