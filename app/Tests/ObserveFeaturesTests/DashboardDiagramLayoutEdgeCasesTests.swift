// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Diagram Flowchart Routing, Invisible Links & Viewport Fit")
@MainActor
struct DashboardDiagramLayoutEdgeCasesTests {
    @Test("Invisible Mermaid layout links constrain layer placement without rendering visuals")
    func invisibleLinksConstrainLayoutWithoutRendering() throws {
        let parsed = try DashboardMermaidParser.parse("flowchart LR\n  api[API] ~~~ db[(Database)]\n")
        let flowchart = try #require(parsed.flowchart)
        let layout = FlowchartLayoutEngine.layout(flowchart)

        let api = try #require(layout.nodes.first { $0.id == "api" })
        let db = try #require(layout.nodes.first { $0.id == "db" })
        #expect(db.frame.minX > api.frame.maxX)

        let edge = try #require(layout.edges.first)
        #expect(edge.stroke == "invisible")
        #expect(!FlowchartDiagramCanvasView.shouldRenderEdge(edge))
    }

    @Test("Long multi-layer bypass edge routes its label and live reading pill clear of intermediate nodes")
    func longBypassEdgeLabelAvoidsIntermediateNode() throws {
        let source = """
            flowchart LR
              A[Start] --> B[Middle]
              B --> C[End]
              A bypass@-->|direct| C
            """
        let parsed = try DashboardMermaidParser.parse(source)
        let flowchart = try #require(parsed.flowchart)
        let layout = FlowchartLayoutEngine.layout(flowchart)

        let nodeA = try #require(layout.nodes.first { $0.id == "A" })
        let nodeB = try #require(layout.nodes.first { $0.id == "B" })
        let nodeC = try #require(layout.nodes.first { $0.id == "C" })
        let bypassEdge = try #require(layout.edges.first { $0.id == "bypass" })

        let bypassLabelRect = FlowchartLayoutEngine.estimatedEdgeLabelRect(
            center: bypassEdge.labelCenter,
            labelText: bypassEdge.labelText,
            hasExplicitID: bypassEdge.userDefinedID
        )
        #expect(!bypassLabelRect.intersects(nodeB.frame))
        #expect(!bypassLabelRect.intersects(nodeA.frame))
        #expect(!bypassLabelRect.intersects(nodeC.frame))

        let canvasRect = CGRect(origin: .zero, size: layout.canvasSize)
        #expect(canvasRect.contains(bypassLabelRect))
        for point in bypassEdge.points {
            #expect(canvasRect.contains(point))
        }
    }

    @Test("Wide TD intermediate node and long bypass edge label dynamically search beyond fixed offsets")
    func wideTDIntermediateNodeBypassEdgeLabelClearsObstacle() throws {
        let source = """
            flowchart TD
              A[Gateway] --> B[Payment processing service]
              B --> C[Ledger]
              A bypass@-->|Synchronous fallback request| C
            """
        let parsed = try DashboardMermaidParser.parse(source)
        let flowchart = try #require(parsed.flowchart)
        let layout = FlowchartLayoutEngine.layout(flowchart)

        let nodeA = try #require(layout.nodes.first { $0.id == "A" })
        let nodeB = try #require(layout.nodes.first { $0.id == "B" })
        let nodeC = try #require(layout.nodes.first { $0.id == "C" })
        let bypassEdge = try #require(layout.edges.first { $0.id == "bypass" })
        #expect(bypassEdge.userDefinedID)

        let bypassLabelRect = FlowchartLayoutEngine.estimatedEdgeLabelRect(
            center: bypassEdge.labelCenter,
            labelText: bypassEdge.labelText,
            hasExplicitID: bypassEdge.userDefinedID
        )
        #expect(!bypassLabelRect.intersects(nodeB.frame))
        #expect(!bypassLabelRect.intersects(nodeA.frame))
        #expect(!bypassLabelRect.intersects(nodeC.frame))

        let canvasRect = CGRect(origin: .zero, size: layout.canvasSize)
        #expect(canvasRect.contains(bypassLabelRect))
        for point in bypassEdge.points {
            #expect(canvasRect.contains(point))
        }
    }

    @Test("Automatic viewport fit scales large 12-node LR chains cleanly inside compact 320pt preview")
    func automaticFitDoesNotClipLargeFlowchartInCompactViewport() throws {
        let links = (1..<12).map { index in "  n\(index)[Stage \(index)] --> n\(index + 1)[Stage \(index + 1)]" }
        let source = "flowchart LR\n" + links.joined(separator: "\n") + "\n"
        let parsed = try DashboardMermaidParser.parse(source)
        let flowchart = try #require(parsed.flowchart)
        let layout = FlowchartLayoutEngine.layout(flowchart)

        let compactViewport = CGSize(width: 320, height: 220)
        #expect(layout.canvasSize.width > 1_600)
        let fitScale = DashboardDiagramViewportView<EmptyView>.computeFitScale(
            contentSize: layout.canvasSize,
            viewportSize: compactViewport
        )
        #expect(fitScale > 0 && fitScale < 0.2)
        #expect(layout.canvasSize.width * fitScale <= compactViewport.width)
        #expect(layout.canvasSize.height * fitScale <= compactViewport.height)
    }
}
