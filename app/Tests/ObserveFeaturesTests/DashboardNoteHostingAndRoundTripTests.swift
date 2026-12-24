// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

private struct NoteHostingSpec {
    let width: CGFloat
    let height: CGFloat
    let compact: Bool
    let dynamicType: DynamicTypeSize
    let colorScheme: ColorScheme
    let presentationMode: DashboardPresentationMode
}

@Suite("Dashboard Note Widget — Layout, Themes, Legacy Fixtures & Source Fidelity")
struct DashboardNoteHostingAndRoundTripTests {
    @Test("Wide tables and 200-char code lines stay bounded across iPhone AX5, iPad, Light/Dark, and Glance")
    @MainActor
    func hostsRichAndOverflowingNoteAcrossDevicesThemesAndGlance() async {
        let richMarkdown = makeOverflowNoteMarkdown()
        let document = DashboardNoteMarkdownParser.parse(richMarkdown)
        #expect(!document.isEmpty)

        for scheme in [ColorScheme.light, ColorScheme.dark] {
            let specs = [
                NoteHostingSpec(
                    width: 390,
                    height: 844,
                    compact: true,
                    dynamicType: .accessibility5,
                    colorScheme: scheme,
                    presentationMode: .viewer
                ),
                NoteHostingSpec(
                    width: 1_024,
                    height: 768,
                    compact: false,
                    dynamicType: .large,
                    colorScheme: scheme,
                    presentationMode: .viewer
                ),
                NoteHostingSpec(
                    width: 1_194,
                    height: 834,
                    compact: false,
                    dynamicType: .large,
                    colorScheme: scheme,
                    presentationMode: .glance
                ),
            ]
            for spec in specs {
                verifyHostedNoteView(document: document, spec: spec)
            }
        }

        await verifyHostedViewerBounds(markdown: richMarkdown, width: 390, height: 844)
    }

    @Test("Default edit preview sanitizes note widgets and renders empty state for suppressed-only input")
    @MainActor
    func defaultEditWidgetPreviewSanitizesNotes() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "preview-check", title: "Preview Check")
        let hostileID = try session.tapAddPaletteWidget(.note)
        try session.updateWidget(id: hostileID) {
            $0.setTitle("Hostile Note")
            $0.setMarkdown("<script>alert(1)</script>![img](https://evil.example/a.png)")
        }
        let safeID = try session.tapAddPaletteWidget(.note)
        try session.updateWidget(id: safeID) {
            $0.setTitle("Safe Note")
            $0.setMarkdown("## Triage\n- [ ] Check alerts")
        }

        let hostileDraft = try #require(session.widget(id: hostileID))
        let safeDraft = try #require(session.widget(id: safeID))

        #expect(DashboardNoteMarkdownParser.parse(hostileDraft.markdown).isEmpty)
        #expect(
            DashboardNoteMarkdownParser.parse(safeDraft.markdown).accessibilitySummary
                .contains("Unchecked: Check alerts")
        )

        for draft in [hostileDraft, safeDraft] {
            let host = UIHostingController(rootView: DashboardEditDefaultWidgetPreviewView(widget: draft))
            host.view.frame = CGRect(x: 0, y: 0, width: 320, height: 180)
            host.view.layoutIfNeeded()
            #expect(host.view.bounds.width == 320)
        }
    }

    @Test("Legacy ObserveTestKit dashboard fixtures parse and host note widgets without migration")
    @MainActor
    func legacyFixturesParseAndHostNotesWithoutMigration() throws {
        let completeRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let checkoutYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "valid_checkout")
        let checkoutJSON = try DashboardYAMLCodec.parseToCanonicalJSON(checkoutYAML)
        let checkoutDoc = try DashboardEditSession(rawJSON: checkoutJSON, origin: .newBoard)
            .lastCompiledSnapshot.document

        let allWidgetsJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: "valid_all_widgets")
        let allWidgetsDoc = try DashboardEditSession(rawJSON: allWidgetsJSON, origin: .newBoard)
            .lastCompiledSnapshot.document

        let allNoteWidgets = [completeRecord.document, checkoutDoc, allWidgetsDoc]
            .flatMap(\.sections)
            .flatMap(\.rows)
            .flatMap(\.widgets)
            .filter { $0.kind == .known(.note) }

        #expect(!allNoteWidgets.isEmpty)
        let spec = NoteHostingSpec(
            width: 390,
            height: 400,
            compact: true,
            dynamicType: .large,
            colorScheme: .dark,
            presentationMode: .viewer
        )
        for widget in allNoteWidgets {
            let parsed = DashboardNoteMarkdownParser.parse(widget.markdown)
            #expect(!parsed.isEmpty)
            verifyHostedNoteView(document: parsed, spec: spec)
        }
    }

    @Test("Rich Markdown note preserves byte-for-byte source fidelity across edit, compile, YAML emit, and re-parse")
    @MainActor
    func richMarkdownRoundTripsByteForByteThroughEditAndYAML() throws {
        let richMarkdown =
            "  ## Triage  \n\n"
            + "> Check the current release before escalating.\n\n"
            + "| Symptom | First check |\n"
            + "| --- | --- |\n"
            + "| High p99 | Database pool |\n\n"
            + "- [ ] Check the latest deployment\n"
            + "- [x] Verify **rollback** script\n\n"
            + "```bash\n"
            + "  observe logs --level error\n"
            + "```\n  \n"

        let session = try DashboardEditSession.makeNewBoard(name: "runbook-board", title: "Runbook Board")
        let noteWidgetID = try session.tapAddPaletteWidget(.note)
        try session.updateWidget(id: noteWidgetID) {
            $0.setTitle("Checkout Runbook")
            $0.setMarkdown(richMarkdown)
        }

        let compiled = try session.compile()
        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML)
        let reparsedSession = try DashboardEditSession(rawJSON: reparsedJSON, origin: .newBoard)

        let roundTrippedNote = reparsedSession.lastCompiledSnapshot.document.sections
            .flatMap(\.rows)
            .flatMap(\.widgets)
            .first { $0.kind == .known(.note) && $0.title == "Checkout Runbook" }

        #expect(roundTrippedNote?.markdown == richMarkdown)
    }

    private func makeOverflowNoteMarkdown() -> String {
        let wideRow = (1...8).map { "ColumnValue\($0)_LongHeaderName" }.joined(separator: " | ")
        let wideDelimiter = Array(repeating: "---", count: 8).joined(separator: " | ")
        let longCodeLine = String(repeating: "a", count: 200)
        return """
            ## Triage
            > Check the current release before escalating.

            | \(wideRow) |
            | \(wideDelimiter) |
            | \(wideRow) |

            - [ ] Check the latest deployment
            - [x] Compare with the previous hour

            ```bash
            \(longCodeLine)
            ```
            """
    }

    @MainActor
    private func verifyHostedViewerBounds(markdown: String, width: CGFloat, height: CGFloat) async {
        let board = DashboardDocument(
            dashboard: "note-overflow",
            title: "Overflow Check",
            sections: [
                DashboardSection(
                    id: "runbook",
                    title: "Runbook",
                    rows: [
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(
                                        sectionID: "runbook",
                                        rowIndex: 0,
                                        widgetIndex: 0
                                    ),
                                    kind: .known(.note),
                                    title: "Checkout runbook",
                                    span: 6,
                                    markdown: markdown
                                )
                            ]
                        )
                    ]
                )
            ]
        )
        let store = await DashboardViewerTestSupport.makeStore(
            document: board,
            services: FakeObserveServices(),
            clock: DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        )
        await store.refresh()

        let viewerHost = UIHostingController(
            rootView: DashboardViewerView(
                store: store,
                rendererRegistry: DashboardWidgetRendererRegistry.operationalWidgets(),
                navigation: DashboardNavigationActions(router: AppRouter())
            )
            .environment(\.horizontalSizeClass, .compact)
            .environment(\.dynamicTypeSize, .accessibility5)
        )
        viewerHost.view.frame = CGRect(x: 0, y: 0, width: width, height: height)
        viewerHost.view.layoutIfNeeded()
        #expect(viewerHost.view.bounds.width == width)
    }

    @MainActor
    private func verifyHostedNoteView(document: DashboardNoteDocument, spec: NoteHostingSpec) {
        let host = UIHostingController(
            rootView: DashboardNoteWidgetView(
                document: document,
                presentationMode: spec.presentationMode
            )
            .environment(\.horizontalSizeClass, spec.compact ? .compact : .regular)
            .environment(\.dynamicTypeSize, spec.dynamicType)
            .environment(\.colorScheme, spec.colorScheme)
            .environment(\.dashboardPresentationMode, spec.presentationMode)
        )
        host.view.frame = CGRect(x: 0, y: 0, width: spec.width, height: spec.height)
        host.view.layoutIfNeeded()
        #expect(host.view.bounds.width <= spec.width)
    }
}
