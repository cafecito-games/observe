// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Read-Only YAML Tab Projection")
@MainActor
struct DashboardYAMLProjectionTests {
    @Test("YAML projection tab updates live on edits, tracks unsaved count, and copies complete text")
    func yamlTabLiveProjectionAndCopy() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        var copiedPayload: String?
        let projection = DashboardYAMLProjectionController(
            session: session,
            clipboardWriter: { copiedPayload = $0 }
        )

        #expect(!projection.isDirty)
        #expect(projection.changedItemCount == 0)
        #expect(projection.unsavedBadgeText == "SAVED")
        let initialYAML = try #require(projection.yamlText)
        #expect(initialYAML.contains("dashboard: checkout-health"))
        #expect(initialYAML.hasSuffix("\n"))
        #expect(projection.projectionError == nil)

        try session.setTitle("Checkout Health — Live Edit")
        #expect(projection.isDirty)
        #expect(projection.changedItemCount == 1)
        #expect(projection.unsavedBadgeText == "1 UNSAVED")
        let editedYAML = try #require(projection.yamlText)
        #expect(editedYAML != initialYAML)
        #expect(editedYAML.contains("title: Checkout Health — Live Edit"))

        #expect(projection.copyYAML())
        #expect(copiedPayload == editedYAML)
        #expect(projection.didRecentlyCopy)

        session.discard()
        #expect(!projection.isDirty)
        #expect(projection.unsavedBadgeText == "SAVED")
        #expect(projection.yamlText == initialYAML)
    }

    @Test("YAML projection error leaves Board tab usable and never publishes partial text")
    func yamlProjectionErrorFallback() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let originalSnapshot = session.lastCompiledSnapshot

        var copiedPayload: String?
        let failingProjection = DashboardYAMLProjectionController(
            session: session,
            projector: { _ in
                throw DashboardYAMLParseError(
                    DashboardYAMLDiagnostic(kind: .nonFiniteNumber, message: "Non-finite value in projection.")
                )
            },
            clipboardWriter: { copiedPayload = $0 }
        )

        #expect(failingProjection.yamlText == nil)
        #expect(failingProjection.projectionError?.contains("Non-finite") == true)
        #expect(!failingProjection.canCopy)
        #expect(!failingProjection.copyYAML())
        #expect(copiedPayload == nil)

        #expect(session.lastCompiledSnapshot == originalSnapshot)
        try session.setTitle("Board Still Usable")
        #expect(session.draft.title == "Board Still Usable")
    }
}
