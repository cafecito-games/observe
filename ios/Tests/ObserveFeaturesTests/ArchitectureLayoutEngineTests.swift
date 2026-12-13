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
