// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("Dashboard Operational Widgets — Safe Note Markdown")
struct DashboardOperationalNoteWidgetTests {
    @Test("Note parser supports headings, emphasis, inline/fenced code, lists, and valid https links")
    func parsesSupportedMarkdownSubset() {
        let markdown = """
            # Incident Runbook
            ## Escalation

            If **p99 checkout** is *red* and ***all retries*** fail, inspect `http_request_duration_ms`.
            Check p99 > 800 and latency < 50ms.

            - Check [Payments Runbook](https://docs.example.com/runbooks/payments_(v2) "Payments")
            - Verify `<div>` literal inside inline code

            1. Drain canary
            2. Page on-call

            ```bash
            observe logs --level error
            ```
            """

        let document = DashboardNoteMarkdownParser.parse(markdown)
        #expect(!document.isTruncated && document.blocks.count == 6)
        #expect(document.blocks[0] == .heading(level: 1, inlines: [.text("Incident Runbook")]))
        #expect(document.blocks[1] == .heading(level: 2, inlines: [.text("Escalation")]))

        if case .paragraph(let inlines) = document.blocks[2] {
            #expect(inlines.contains(.strong("p99 checkout")))
            #expect(inlines.contains(.emphasis("red")))
            #expect(inlines.contains(.strongEmphasis("all retries")))
            #expect(inlines.contains(.code("http_request_duration_ms")))
            let joined = inlines.map(\.plainText).joined()
            #expect(joined.contains("p99 > 800") && joined.contains("latency < 50ms"))
        } else {
            Issue.record("Expected paragraph block at index 2")
        }

        let expectedURL = URL(string: "https://docs.example.com/runbooks/payments_(v2)")!
        if case .unorderedList(let items) = document.blocks[3] {
            #expect(items.count == 2)
            #expect(items[0].contains(.link(label: "Payments Runbook", url: expectedURL)))
            #expect(items[1].contains(.code("<div>")))
        } else {
            Issue.record("Expected unordered list block at index 3")
        }
        if case .orderedList(let orderedItems) = document.blocks[4] {
            #expect(orderedItems.map(\.number) == [1, 2])
        } else {
            Issue.record("Expected ordered list block at index 4")
        }
        #expect(document.blocks[5] == .codeBlock("observe logs --level error"))
        #expect(document.validatedLinks == [expectedURL])
    }

    @Test("Note parser strips HTML, scripts, styles, comments, and embedded remote images")
    func stripsDangerousHTMLScriptsAndRemoteImages() {
        let adversarial = """
            <script>alert("xss")</script>
            <style>body { display: none; }</style>
            <!-- hidden comment
            still hidden -->
            <iframe src="https://evil.example/frame"></iframe>
            <svg onload="alert(1)"/>
            ![tracking pixel](https://evil.example/pixel.png)
            <img src="https://evil.example/img.png" onerror="alert(1)">
            <a href="javascript:alert(1)">Do not click</a>
            Safe **runbook** text remains.
            <script type="text/javascript">
            window.location = "https://evil.example";
            </script>
            After script text.
            """

        let document = DashboardNoteMarkdownParser.parse(adversarial)
        let allText = document.accessibilitySummary
        #expect(!allText.contains("alert(") && !allText.contains("display: none"))
        #expect(!allText.contains("hidden comment") && !allText.contains("window.location"))
        #expect(!allText.contains("pixel.png") && !allText.contains("img.png") && !allText.contains("iframe"))
        #expect(allText.contains("Safe runbook text remains."))
        #expect(allText.contains("After script text."))
        #expect(document.validatedLinks.isEmpty)
    }

    @Test("Note URL validation allows strictly https with host and rejects unsafe schemes and credentials")
    func validatesSafeAndUnsafeMarkdownLinks() {
        let markdown = """
            - [Safe](HTTPS://Docs.Example.com/path?a=1#frag)
            - [Plain HTTP](http://docs.example.com/runbook)
            - [JS](javascript:alert(1))
            - [Data](data:text/html,<script>alert(1)</script>)
            - [File](file:///etc/passwd)
            - [Observe](observe://enroll?code=secret)
            - [Mail](mailto:oncall@example.com)
            - [Tel](tel:+15551234567)
            - [Protocol Relative](//evil.example/phish)
            - [Relative](/internal/admin)
            - [Userinfo](https://trusted.example@evil.example/phish)
            """

        let document = DashboardNoteMarkdownParser.parse(markdown)
        #expect(document.validatedLinks.map(\.absoluteString) == ["https://Docs.Example.com/path?a=1#frag"])

        guard case .unorderedList(let items) = document.blocks.first else {
            Issue.record("Expected unordered list of link test cases")
            return
        }
        #expect(items.count == 11)
        for (index, item) in items.enumerated() {
            let attributed = DashboardNoteAttributedTextBuilder.makeAttributedString(
                from: item,
                baseFont: ObserveTypography.body,
                boldFont: ObserveTypography.bodySemibold,
                codeFont: ObserveTypography.code
            )
            let linkRuns = attributed.runs.compactMap(\.link)
            #expect(index == 0 ? linkRuns.count == 1 && linkRuns[0].scheme == "https" : linkRuns.isEmpty)
        }

        #expect(DashboardNoteURLValidator.validatedExternalURL(from: "https://example.com/\nfoo") == nil)
        #expect(DashboardNoteURLValidator.validatedExternalURL(from: "https://") == nil)
    }

    @Test("Note link activation routes validated https URLs to openExternalURL and discards unsafe URLs")
    @MainActor
    func noteLinkActivationDefenseInDepth() {
        var opened: [URL] = []
        let safeURL = URL(string: "https://docs.example.com/runbook")!
        let httpURL = URL(string: "http://docs.example.com/runbook")!
        let customSchemeURL = URL(string: "observe://enroll?code=abc")!

        let safeResult = DashboardNoteWidgetView.resolveLinkActivation(safeURL) { opened.append($0) }
        #expect(opened == [safeURL])
        #expect(safeResult == .handled(safeURL))

        let systemResult = DashboardNoteWidgetView.resolveLinkActivation(safeURL, openExternalURL: nil)
        #expect(systemResult == .systemBrowser(safeURL))

        for unsafeURL in [httpURL, customSchemeURL] {
            let result = DashboardNoteWidgetView.resolveLinkActivation(unsafeURL) { opened.append($0) }
            #expect(result == .discarded)
        }
        #expect(opened == [safeURL])
    }

    @Test("Note parser bounds oversized markdown and turns HTML-only notes into empty documents")
    func noteBoundsAndEmptyHTMLOnlyContent() {
        let oversized = String(repeating: "a", count: DashboardNoteMarkdownParser.maxSourceCharacters + 500)
        let bounded = DashboardNoteMarkdownParser.parse(oversized)
        #expect(bounded.isTruncated && !bounded.isEmpty)

        let manyBlocks = (1...120).map { "# Heading \($0)" }.joined(separator: "\n\n")
        let boundedBlocks = DashboardNoteMarkdownParser.parse(manyBlocks)
        #expect(boundedBlocks.isTruncated && boundedBlocks.blocks.count == DashboardNoteMarkdownParser.maxBlocks)

        let htmlOnly = DashboardNoteMarkdownParser.parse(
            "<script>evil()</script>![img](https://evil.example/a.png)"
        )
        #expect(htmlOnly.isEmpty && htmlOnly.accessibilitySummary == "Empty note")
    }
}

@Suite("Dashboard Operational Widgets — Registry & Viewer Hosting")
struct DashboardOperationalRegistryHostingTests {
    @Test("operationalWidgets registers all four types and hosts cleanly on iPad, AX5 iPhone, and Glance")
    @MainActor
    func operationalRegistryComposesAndHostsCleanly() async {
        let registry = DashboardWidgetRendererRegistry.operationalWidgets()
        #expect(registry.registeredTypes == [.alertStatus, .alertList, .issueList, .note])
        #expect(!registry.hasRenderer(for: .stat))

        let services = FakeObserveServices()
        let baseNow = DashboardRuntimeTestFixtures.baseNow
        let clock = DashboardTestClock(baseNow)
        services.alerts.setResponse(.success(DashboardRuntimeTestFixtures.makeAlertSnapshot(now: baseNow)))
        services.issues.setIssuesHandler { _ in
            [DashboardRuntimeTestFixtures.makeIssueGroup(id: "grp-1", eventCount: 42)]
        }
        services.issues.setDetailHandler { request in
            DashboardRuntimeTestFixtures.makeIssueDetail(groupID: request.groupID, eventCount: 3)
        }

        let store = await DashboardViewerTestSupport.makeStore(
            document: makeFullOperationalBoard(),
            services: services,
            clock: clock
        )
        await store.refresh()

        let navigation = DashboardNavigationActions(router: AppRouter())
        verifyHostedSize(store: store, registry: registry, navigation: navigation, width: 1_024, height: 768)
        verifyHostedSize(
            store: store,
            registry: registry,
            navigation: navigation,
            width: 390,
            height: 844,
            compact: true,
            dynamicType: .accessibility5
        )
        verifyHostedSize(
            store: store,
            registry: registry,
            navigation: navigation,
            width: 1_194,
            height: 834,
            presentationMode: .glance
        )
    }

    @MainActor
    private func verifyHostedSize(
        store: DashboardStore,
        registry: DashboardWidgetRendererRegistry,
        navigation: DashboardNavigationActions,
        width: CGFloat,
        height: CGFloat,
        compact: Bool = false,
        dynamicType: DynamicTypeSize = .large,
        presentationMode: DashboardPresentationMode = .viewer
    ) {
        let host = UIHostingController(
            rootView: DashboardViewerView(
                store: store,
                rendererRegistry: registry,
                navigation: navigation
            )
            .environment(\.horizontalSizeClass, compact ? .compact : .regular)
            .environment(\.dynamicTypeSize, dynamicType)
            .environment(\.dashboardPresentationMode, presentationMode)
        )
        host.view.frame = CGRect(x: 0, y: 0, width: width, height: height)
        host.view.layoutIfNeeded()
        #expect(host.view.bounds.width == width)
    }

    private func makeFullOperationalBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "ops-full",
            title: "Operations",
            sections: [
                DashboardSection(
                    id: "ops",
                    title: "Operational Overview",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "ops", rowIndex: 0, widgetIndex: 0),
                                    kind: .known(.alertStatus),
                                    title: "Alerts",
                                    span: 6
                                ),
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "ops", rowIndex: 0, widgetIndex: 1),
                                    kind: .known(.note),
                                    title: "Runbook",
                                    span: 6,
                                    markdown: "Check **alerts** and [Runbook](https://docs.example.com/ops)."
                                ),
                            ]
                        ),
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "ops", rowIndex: 1, widgetIndex: 0),
                                    kind: .known(.alertList),
                                    title: "Active alerts",
                                    span: 6,
                                    states: [.firing, .pending]
                                ),
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "ops", rowIndex: 1, widgetIndex: 1),
                                    kind: .known(.issueList),
                                    title: "Top issues",
                                    span: 6,
                                    orderBy: .events,
                                    limit: 5
                                ),
                            ]
                        ),
                    ]
                )
            ]
        )
    }
}
