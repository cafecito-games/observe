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
        let topTargetSource = """
            architecture-beta
              service a(server)[Service A]
              service b(database)[Service B]
              align row a b
              a:R --> T:b
            """
        let topLayout = ArchitectureLayoutEngine.layout(
            try #require(DashboardMermaidParser.parse(topTargetSource).architecture))
        let topEdge = try #require(topLayout.edges.first)
        let topA = try #require(topLayout.services.first { $0.id == "a" }?.frame)
        let topB = try #require(topLayout.services.first { $0.id == "b" }?.frame)

        try assertPolylineAvoidsCardInteriors(topEdge.points, cards: [topA, topB])
        let lastTop = try #require(topEdge.points.last)
        let prevTop = topEdge.points[topEdge.points.count - 2]
        #expect(abs(lastTop.y - topB.minY) < 1.0)
        #expect(abs(prevTop.x - lastTop.x) < 1.0)
        #expect(prevTop.y < lastTop.y)

        let bottomTargetSource = """
            architecture-beta
              service a(server)[Service A]
              service b(database)[Service B]
              align row a b
              a:R --> B:b
            """
        let bottomLayout = ArchitectureLayoutEngine.layout(
            try #require(DashboardMermaidParser.parse(bottomTargetSource).architecture)
        )
        let bottomEdge = try #require(bottomLayout.edges.first)
        let bottomA = try #require(bottomLayout.services.first { $0.id == "a" }?.frame)
        let bottomB = try #require(bottomLayout.services.first { $0.id == "b" }?.frame)

        try assertPolylineAvoidsCardInteriors(bottomEdge.points, cards: [bottomA, bottomB])
        let lastBottom = try #require(bottomEdge.points.last)
        let prevBottom = bottomEdge.points[bottomEdge.points.count - 2]
        #expect(abs(lastBottom.y - bottomB.maxY) < 1.0)
        #expect(prevBottom.y > lastBottom.y)
    }

    @Test("Sibling overlap resolution preserves declared row and column alignments across group boundaries")
    func siblingOverlapResolutionPreservesRowAndColumnAlignments() throws {
        let rowSource = """
            architecture-beta
              group prod(cloud)[Production]
              service a(server)[A] in prod
              service b(server)[B]
              service c(server)[C] in prod
              align row a b c
            """
        let rowLayout = ArchitectureLayoutEngine.layout(
            try #require(DashboardMermaidParser.parse(rowSource).architecture))
        let prodRow = try #require(rowLayout.groups.first { $0.id == "prod" }?.frame)
        let rowServices = Dictionary(uniqueKeysWithValues: rowLayout.services.map { ($0.id, $0.frame) })
        let rowA = try #require(rowServices["a"])
        let rowB = try #require(rowServices["b"])
        let rowC = try #require(rowServices["c"])

        #expect(abs(rowA.midY - rowB.midY) < 1.0)
        #expect(abs(rowB.midY - rowC.midY) < 1.0)
        #expect(!prodRow.intersects(rowB))
        #expect(prodRow.contains(rowA) && prodRow.contains(rowC))

        let columnSource = """
            architecture-beta
              group prod(cloud)[Production]
              service a(server)[A] in prod
              service b(server)[B]
              service c(server)[C] in prod
              align column a b c
            """
        let colLayout = ArchitectureLayoutEngine.layout(
            try #require(DashboardMermaidParser.parse(columnSource).architecture))
        let prodCol = try #require(colLayout.groups.first { $0.id == "prod" }?.frame)
        let colServices = Dictionary(uniqueKeysWithValues: colLayout.services.map { ($0.id, $0.frame) })
        let colA = try #require(colServices["a"])
        let colB = try #require(colServices["b"])
        let colC = try #require(colServices["c"])

        #expect(abs(colA.midX - colB.midX) < 1.0)
        #expect(abs(colB.midX - colC.midX) < 1.0)
        #expect(!prodCol.intersects(colB))
        #expect(prodCol.contains(colA) && prodCol.contains(colC))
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
}

extension ArchitectureLayoutEngineTests {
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
