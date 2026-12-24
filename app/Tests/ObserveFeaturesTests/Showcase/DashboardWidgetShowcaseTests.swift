// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Widget Showcase")
@MainActor
struct DashboardWidgetShowcaseTests {
    private static func allBoards() -> [ShowcaseBoard] {
        [
            ShowcaseHeroBoard.makeBoard(),
            ShowcaseCoreGalleryBoard.makeBoard(),
            ShowcaseTimeSeriesGalleryBoard.makeBoard(),
            ShowcaseDistributionsGalleryBoard.makeBoard(),
            ShowcaseOperationsBoard.makeBoard(),
            ShowcaseDiagramsGalleryBoard.makeBoard(),
            ShowcaseAnalysisGalleryBoard.makeBoard(),
        ]
    }

    @Test("All seven showcase boards build cleanly and cover all 28 dashboard widget types without disk writes")
    func allBoardsCoverAllWidgetTypesWithValidLoadedContent() throws {
        let boards = Self.allBoards()
        let registry = DashboardWidgetRendererRegistry.allWidgets()
        #expect(boards.count == 7)

        var coveredTypes = Set<DashboardWidgetType>()
        for board in boards {
            let plan = board.compilePlan()
            #expect(!board.allEntries.isEmpty)
            coveredTypes.formUnion(board.coveredWidgetTypes)

            for entry in board.allEntries {
                let widgetType = try #require(entry.widget.kind.knownType)
                #expect(registry.hasRenderer(for: widgetType))
                try assertValidWidgetContent(entry: entry, board: board, plan: plan)
            }
        }

        let missingTypes = Set(DashboardWidgetType.allCases).subtracting(coveredTypes)
        #expect(missingTypes.isEmpty, "Showcase missing widget types: \(missingTypes.map(\.rawValue).sorted())")
    }

    #if os(iOS)
        // Reviewed omission on macOS: showcase PNG rendering targets iOS Simulator
        // (`task app:render-showcase`).
        @Test("Opt-in showcase renderer writes all 14 Dark and Light PNGs when OBSERVE_SHOWCASE_OUTPUT_DIR is set")
        func renderAllShowcaseImagesWhenConfigured() throws {
            guard let outputDirectory = ShowcaseImageRenderer.configuredOutputDirectory() else {
                return
            }

            let boards = Self.allBoards()
            let registry = DashboardWidgetRendererRegistry.allWidgets()
            var artifacts: [ShowcaseRenderArtifact] = []

            for board in boards {
                for appearance in ShowcaseAppearance.allCases {
                    let artifact = try ShowcaseImageRenderer.renderBoard(
                        board,
                        appearance: appearance,
                        registry: registry,
                        outputDirectory: outputDirectory
                    )
                    #expect(FileManager.default.fileExists(atPath: artifact.fileURL.path))
                    #expect(artifact.byteCount > 10_000)
                    #expect(artifact.pixelWidth == Int(board.canvasWidth * ShowcaseImageRenderer.renderScale))
                    #expect(artifact.pixelHeight > 400)
                    #expect(
                        artifact.hasVisualVariance, "Rendered image \(artifact.fileURL.lastPathComponent) was blank")
                    artifacts.append(artifact)
                }
            }

            #expect(artifacts.count == 14)
        }
    #endif

    private func assertValidWidgetContent(
        entry: ShowcaseWidgetEntry,
        board: ShowcaseBoard,
        plan: DashboardQueryPlan
    ) throws {
        let widget = entry.widget
        guard let widgetType = widget.kind.knownType else {
            Issue.record("Unexpected unknown widget type in \(board.slug)")
            return
        }

        if widgetType == .note {
            let parsedNote = DashboardNoteMarkdownParser.parse(widget.markdown)
            #expect(!parsedNote.isEmpty, "Empty note in \(board.slug)")
            return
        }

        #expect(entry.data != nil, "Missing payload for \(widgetType.rawValue) in \(board.slug)")

        if widgetType == .diagram {
            let resolved = DashboardDiagramPresentation.resolve(
                widget: widget,
                data: entry.data,
                syntaxRegistry: .default
            )
            if case .invalid(let message) = resolved {
                Issue.record("Invalid diagram '\(widget.title ?? "")' in \(board.slug): \(message)")
            }
            return
        }

        if let widgetPlan = plan.widgetPlan(at: widget.position), case .failed(let error) = widgetPlan.state {
            Issue.record(
                "Widget \(widgetType.rawValue) in \(board.slug) failed query planning: \(error.localizedDescription)"
            )
        }
    }
}
