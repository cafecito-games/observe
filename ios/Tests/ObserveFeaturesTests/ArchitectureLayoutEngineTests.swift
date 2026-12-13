// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Architecture Diagram Layout Engine")
struct ArchitectureLayoutEngineTests {
    @Test("Places directional L/R/T/B port connections deterministically and stays invariant")
    func directionalPortPlacementAndDeterminism() throws {
        let source = """
            architecture-beta
              group prod(cloud)[Production]
              service center(server)[Center] in prod
              service rightSvc(database)[Right] in prod
              service leftSvc(internet)[Left] in prod
              service bottomSvc(disk)[Bottom] in prod
              service topSvc(server)[Top] in prod
              center:R -- L:rightSvc
              center:L -- R:leftSvc
              center:B -- T:bottomSvc
              center:T -- B:topSvc
            """
        let model = try #require(DashboardMermaidParser.parse(source).architecture)

        let first = ArchitectureLayoutEngine.layout(model)
        let second = ArchitectureLayoutEngine.layout(model)
        #expect(first == second)
        #expect(first.services.count == 5)
        #expect(first.groups.count == 1)
        #expect(first.edges.count == 4)

        let frames = Dictionary(uniqueKeysWithValues: first.services.map { ($0.id, $0.frame) })
        let centerFrame = try #require(frames["center"])
        #expect(try #require(frames["rightSvc"]).minX > centerFrame.maxX)
        #expect(try #require(frames["leftSvc"]).maxX < centerFrame.minX)
        #expect(try #require(frames["bottomSvc"]).minY > centerFrame.maxY)
        #expect(try #require(frames["topSvc"]).maxY < centerFrame.minY)

        let prodGroup = try #require(first.groups.first { $0.id == "prod" })
        for frame in frames.values {
            #expect(prodGroup.frame.contains(frame))
            #expect(frame.minY >= prodGroup.headerFrame.maxY)
        }
    }

    @Test("Nested groups, sibling groups, group border edges, junctions, and alignments do not overlap")
    func nestedGroupsGroupBorderEdgesJunctionsAndAlignments() throws {
        let source = """
            architecture-beta
              title Core Deployment
              accTitle: Core Infra
              accDescr: Production cluster topology
              group vpc(cloud)[VPC]
              group app(logos:aws-vpc)[App Tier] in vpc
              group data(database)[Data Tier] in vpc
              service edge(internet)[Edge] in vpc
              service api(server)[API] in app
              service worker(docker)[Worker] in app
              service db(database)[Orders] in data
              junction split in app
              align row edge api db
              align column api split
              edge:R --> L:api
              api{group}:R <--[SQL]--> L:db{group}
              api:B -- T:split
              split:R -- L:worker
            """
        let model = try #require(DashboardMermaidParser.parse(source).architecture)
        let layout = ArchitectureLayoutEngine.layout(model)

        #expect(layout.title == "Core Deployment")
        #expect(layout.accTitle == "Core Infra")
        #expect(layout.accDescr == "Production cluster topology")
        try assertNestedContainmentAndSeparation(in: layout)
        try assertAlignmentsAndGroupBorderEdge(in: layout)
    }

    @Test("Handles cyclic graphs, parallel edges, disconnected components, and empty groups safely")
    func handlesCyclesParallelEdgesDisconnectedAndEmptyGroups() throws {
        let source = """
            architecture-beta
              group emptyGroup(cloud)[Empty]
              service a(server)[Service A]
              service b(server)[Service B]
              service c(server)[Service C]
              service isolated(disk)[Isolated]
              a:R -- L:b
              b:B -- T:c
              c:L -- B:a
              a:R --> L:b
            """
        let model = try #require(DashboardMermaidParser.parse(source).architecture)
        let layout = ArchitectureLayoutEngine.layout(model)

        #expect(layout.services.count == 4)
        #expect(layout.groups.count == 1)
        #expect(layout.edges.count == 4)

        for firstIndex in 0..<layout.services.count {
            for secondIndex in (firstIndex + 1)..<layout.services.count {
                #expect(!layout.services[firstIndex].frame.intersects(layout.services[secondIndex].frame))
            }
        }

        let parallelEdges = layout.edges.filter { $0.selector == "a:R--L:b" }
        #expect(parallelEdges.count == 2)
        let startY0 = try #require(parallelEdges[0].points.first?.y)
        let startY1 = try #require(parallelEdges[1].points.first?.y)
        #expect(abs(startY0 - startY1) > 4.0)

        let canvasRect = CGRect(origin: .zero, size: layout.canvasSize)
        for service in layout.services {
            #expect(canvasRect.contains(service.frame))
        }
        for group in layout.groups {
            #expect(canvasRect.contains(group.frame))
        }
        for edge in layout.edges {
            for point in edge.points {
                #expect(canvasRect.contains(point))
            }
            #expect(canvasRect.contains(edge.labelCenter))
        }
    }

    @Test("Aligned orthogonal connections route outside card interiors and enter along port normals")
    func alignedOrthogonalConnectionsAvoidCardInteriors() throws {
        try assertAlignedOrthogonalEdge(
            alignment: "align row a b",
            edgeLine: "a:R --> T:b",
            targetID: "b",
            expectedEntrySide: .top
        )
        try assertAlignedOrthogonalEdge(
            alignment: "align row a b",
            edgeLine: "a:R --> B:b",
            targetID: "b",
            expectedEntrySide: .bottom
        )
        try assertAlignedOrthogonalEdge(
            alignment: "align column a b",
            edgeLine: "a:R --> T:b",
            targetID: "b",
            expectedEntrySide: .top
        )
        try assertAlignedOrthogonalEdge(
            alignment: "align column a b",
            edgeLine: "b:R --> T:a",
            targetID: "a",
            expectedEntrySide: .top
        )
    }

    @Test("Sibling overlap resolution preserves declared row and column alignments across group boundaries")
    func siblingOverlapResolutionPreservesRowAndColumnAlignments() throws {
        try assertGroupBoundaryRowAlignment(includeDualColumnPeer: false)
        try assertGroupBoundaryRowAlignment(includeDualColumnPeer: true)
        try assertGroupBoundaryColumnAlignment(includeDualRowPeer: false)
        try assertGroupBoundaryColumnAlignment(includeDualRowPeer: true)
    }

    @Test("Nested empty groups preserve resolved sibling translations without top-level overlap")
    func nestedEmptyGroupsPreserveSiblingTranslations() throws {
        let source = """
            architecture-beta
              group outer1(cloud)[Outer 1]
              group inner1(cloud)[Inner 1] in outer1
              group leaf1(cloud)[Leaf 1] in inner1
              group outer2(cloud)[Outer 2]
              group inner2(cloud)[Inner 2] in outer2
              group leaf2(cloud)[Leaf 2] in inner2
            """
        let model = try #require(DashboardMermaidParser.parse(source).architecture)
        let layout = ArchitectureLayoutEngine.layout(model)
        let groups = Dictionary(uniqueKeysWithValues: layout.groups.map { ($0.id, $0.frame) })

        let outer1 = try #require(groups["outer1"])
        let inner1 = try #require(groups["inner1"])
        let leaf1 = try #require(groups["leaf1"])
        let outer2 = try #require(groups["outer2"])
        let inner2 = try #require(groups["inner2"])
        let leaf2 = try #require(groups["leaf2"])

        #expect(outer1.contains(inner1) && inner1.contains(leaf1))
        #expect(outer2.contains(inner2) && inner2.contains(leaf2))
        #expect(!outer1.intersects(outer2))
        #expect(!inner1.intersects(inner2))
        #expect(!leaf1.intersects(leaf2))
    }

    @Test("Hanan visibility-grid bypass routes through clear gap channel without crossing wide intervening cards")
    func bypassRoutesThroughClearGapChannelWithoutCrossingWideObstacles() throws {
        let source = """
            architecture-beta
              service e(server)[Extremely Wide Edge Gateway]
              service a(server)[API]
              service c(server)[Extremely Wide Cache Cluster]
              service b(database)[DB]
              service d(disk)[Side]
              align column e a c b
              align row a d
              a:R --> T:b
            """
        let model = try #require(DashboardMermaidParser.parse(source).architecture)
        let layout = ArchitectureLayoutEngine.layout(model)
        let edge = try #require(layout.edges.first)
        let services = Dictionary(uniqueKeysWithValues: layout.services.map { ($0.id, $0.frame) })

        let frameA = try #require(services["a"])
        let frameB = try #require(services["b"])
        let frameC = try #require(services["c"])
        let frameD = try #require(services["d"])
        let frameE = try #require(services["e"])

        try assertPolylineAvoidsCardInteriors(edge.points, cards: [frameA, frameB, frameC, frameD, frameE])
        let lastPoint = try #require(edge.points.last)
        let previousPoint = edge.points[edge.points.count - 2]
        #expect(abs(lastPoint.y - frameB.minY) < 1.0)
        #expect(previousPoint.y < lastPoint.y)
    }
}

extension ArchitectureLayoutEngineTests {
    private func assertAlignedOrthogonalEdge(
        alignment: String,
        edgeLine: String,
        targetID: String,
        expectedEntrySide: DashboardMermaidArchitectureSide
    ) throws {
        let source = """
            architecture-beta
              service a(server)[Service A]
              service b(database)[Service B]
              \(alignment)
              \(edgeLine)
            """
        let layout = ArchitectureLayoutEngine.layout(try #require(DashboardMermaidParser.parse(source).architecture))
        let edge = try #require(layout.edges.first)
        let serviceMap = Dictionary(uniqueKeysWithValues: layout.services.map { ($0.id, $0.frame) })
        let frameA = try #require(serviceMap["a"])
        let frameB = try #require(serviceMap["b"])
        let targetFrame = try #require(serviceMap[targetID])

        try assertPolylineAvoidsCardInteriors(edge.points, cards: [frameA, frameB])
        let lastPoint = try #require(edge.points.last)
        let previousPoint = edge.points[edge.points.count - 2]
        if expectedEntrySide == .top {
            #expect(abs(lastPoint.y - targetFrame.minY) < 1.0)
            #expect(abs(previousPoint.x - lastPoint.x) < 1.0)
            #expect(previousPoint.y < lastPoint.y)
        } else if expectedEntrySide == .bottom {
            #expect(abs(lastPoint.y - targetFrame.maxY) < 1.0)
            #expect(abs(previousPoint.x - lastPoint.x) < 1.0)
            #expect(previousPoint.y > lastPoint.y)
        }
    }

    private func assertGroupBoundaryRowAlignment(includeDualColumnPeer: Bool) throws {
        let extraPeer = includeDualColumnPeer ? "  service d(server)[D]\n  align column b d\n" : ""
        let source =
            "architecture-beta\n  group prod(cloud)[Production]\n  service a(server)[A] in prod\n"
            + "  service b(server)[B]\n  service c(server)[C] in prod\n  align row a b c\n" + extraPeer
        let layout = ArchitectureLayoutEngine.layout(try #require(DashboardMermaidParser.parse(source).architecture))
        let prodFrame = try #require(layout.groups.first { $0.id == "prod" }?.frame)
        let services = Dictionary(uniqueKeysWithValues: layout.services.map { ($0.id, $0.frame) })
        let frameA = try #require(services["a"])
        let frameB = try #require(services["b"])
        let frameC = try #require(services["c"])

        #expect(abs(frameA.midY - frameB.midY) < 1.0)
        #expect(abs(frameB.midY - frameC.midY) < 1.0)
        #expect(!prodFrame.intersects(frameB))
        #expect(prodFrame.contains(frameA) && prodFrame.contains(frameC))
        if includeDualColumnPeer {
            let frameD = try #require(services["d"])
            #expect(abs(frameB.midX - frameD.midX) < 1.0)
            #expect(!prodFrame.intersects(frameD))
        }
    }

    private func assertGroupBoundaryColumnAlignment(includeDualRowPeer: Bool) throws {
        let extraPeer = includeDualRowPeer ? "  service d(server)[D]\n  align row b d\n" : ""
        let source =
            "architecture-beta\n  group prod(cloud)[Production]\n  service a(server)[A] in prod\n"
            + "  service b(server)[B]\n  service c(server)[C] in prod\n  align column a b c\n" + extraPeer
        let layout = ArchitectureLayoutEngine.layout(try #require(DashboardMermaidParser.parse(source).architecture))
        let prodFrame = try #require(layout.groups.first { $0.id == "prod" }?.frame)
        let services = Dictionary(uniqueKeysWithValues: layout.services.map { ($0.id, $0.frame) })
        let frameA = try #require(services["a"])
        let frameB = try #require(services["b"])
        let frameC = try #require(services["c"])

        #expect(abs(frameA.midX - frameB.midX) < 1.0)
        #expect(abs(frameB.midX - frameC.midX) < 1.0)
        #expect(!prodFrame.intersects(frameB))
        #expect(prodFrame.contains(frameA) && prodFrame.contains(frameC))
        if includeDualRowPeer {
            let frameD = try #require(services["d"])
            #expect(abs(frameB.midY - frameD.midY) < 1.0)
            #expect(!prodFrame.intersects(frameD))
        }
    }

    private func assertPolylineAvoidsCardInteriors(_ points: [CGPoint], cards: [CGRect]) throws {
        #expect(points.count >= 2)
        for index in 0..<(points.count - 1) {
            let start = points[index]
            let end = points[index + 1]
            let segmentRect = CGRect(
                x: min(start.x, end.x),
                y: min(start.y, end.y),
                width: max(0.5, abs(end.x - start.x)),
                height: max(0.5, abs(end.y - start.y))
            )
            for card in cards {
                let interior = card.insetBy(dx: 2, dy: 2)
                #expect(!interior.intersects(segmentRect), "Segment \(start)->\(end) crossed card interior \(card)")
            }
        }
    }

    private func assertNestedContainmentAndSeparation(in layout: ArchitectureLayout) throws {
        let groupMap = Dictionary(uniqueKeysWithValues: layout.groups.map { ($0.id, $0) })
        let serviceMap = Dictionary(uniqueKeysWithValues: layout.services.map { ($0.id, $0) })
        let junctionMap = Dictionary(uniqueKeysWithValues: layout.junctions.map { ($0.id, $0) })

        let vpc = try #require(groupMap["vpc"])
        let app = try #require(groupMap["app"])
        let data = try #require(groupMap["data"])
        let edgeSvc = try #require(serviceMap["edge"])
        let apiSvc = try #require(serviceMap["api"])
        let workerSvc = try #require(serviceMap["worker"])
        let dbSvc = try #require(serviceMap["db"])
        let splitJunction = try #require(junctionMap["split"])

        #expect(vpc.frame.contains(app.frame))
        #expect(vpc.frame.contains(data.frame))
        #expect(vpc.frame.contains(edgeSvc.frame))
        #expect(app.frame.contains(apiSvc.frame))
        #expect(app.frame.contains(workerSvc.frame))
        #expect(app.frame.contains(splitJunction.frame))
        #expect(data.frame.contains(dbSvc.frame))

        #expect(!app.frame.intersects(data.frame))
        #expect(!app.frame.intersects(edgeSvc.frame))
        #expect(!data.frame.intersects(edgeSvc.frame))
    }

    private func assertAlignmentsAndGroupBorderEdge(in layout: ArchitectureLayout) throws {
        let groupMap = Dictionary(uniqueKeysWithValues: layout.groups.map { ($0.id, $0) })
        let serviceMap = Dictionary(uniqueKeysWithValues: layout.services.map { ($0.id, $0) })
        let junctionMap = Dictionary(uniqueKeysWithValues: layout.junctions.map { ($0.id, $0) })

        let app = try #require(groupMap["app"])
        let data = try #require(groupMap["data"])
        let edgeSvc = try #require(serviceMap["edge"])
        let apiSvc = try #require(serviceMap["api"])
        let dbSvc = try #require(serviceMap["db"])
        let splitJunction = try #require(junctionMap["split"])

        #expect(abs(edgeSvc.frame.midY - apiSvc.frame.midY) < 1.0)
        #expect(abs(apiSvc.frame.midY - dbSvc.frame.midY) < 1.0)
        #expect(abs(apiSvc.frame.midX - splitJunction.center.x) < 1.0)

        let sqlEdge = try #require(layout.edges.first { $0.selector == "api:R--L:db" })
        #expect(sqlEdge.leftGroup && sqlEdge.rightGroup)
        #expect(sqlEdge.leftArrow && sqlEdge.rightArrow)
        #expect(sqlEdge.labelText == "SQL")
        #expect(abs(try #require(sqlEdge.points.first).x - app.frame.maxX) < 1.0)
        #expect(abs(try #require(sqlEdge.points.last).x - data.frame.minX) < 1.0)
    }
}
