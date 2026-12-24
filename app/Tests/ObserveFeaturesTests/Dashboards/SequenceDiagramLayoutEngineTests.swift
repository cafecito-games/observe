// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("Sequence Diagram Layout Engine")
struct SequenceDiagramLayoutEngineTests {
    @Test("Produces deterministic coordinates strictly invariant across repeated layouts")
    func deterministicLayoutInvariantAcrossRefreshes() throws {
        let source = """
            sequenceDiagram
              participant API as Checkout
              database DB as Orders
              %% observe-id: lookup
              API->>+DB: Fetch order
              DB-->>-API: Result
            """
        let doc = try DashboardMermaidParser.parse(source)
        let model = try #require(doc.sequence)

        let first = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .regular)
        let second = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .regular)
        #expect(first == second)

        #expect(first.participants.map(\.id) == ["API", "DB"])
        #expect(first.participants[0].label == "Checkout")
        #expect(first.participants[1].label == "Orders")
        #expect(first.participants[1].kind == .database)
        #expect(first.participants[0].centerX < first.participants[1].centerX)

        #expect(first.messages.count == 2)
        #expect(first.messages[0].observeID == "lookup")
        #expect(first.messages[1].observeID == nil)
        #expect(first.messages[0].y < first.messages[1].y)
        #expect(first.activations.count == 1)
        #expect(first.activations[0].participantID == "DB")
    }

    @Test("Maps all 26 official sequence arrow kinds deterministically")
    func mapsAll26OfficialArrowKinds() {
        #expect(DashboardMermaidSequenceArrowKind.allCases.count == 26)
        var seen = Set<SequenceArrowStyle>()
        for kind in DashboardMermaidSequenceArrowKind.allCases {
            let style = SequenceArrowStyle.from(arrowKind: kind, centralConnection: false)
            #expect(style == SequenceArrowStyle.from(arrowKind: kind, centralConnection: false))
            seen.insert(style)

            let central = SequenceArrowStyle.from(arrowKind: kind, centralConnection: true)
            #expect(central.hasCentralConnection)
            #expect(central.lineStyle == style.lineStyle)
            #expect(central.startHead == style.startHead)
            #expect(central.endHead == style.endHead)
        }
        #expect(seen.count == 26)

        #expect(
            SequenceArrowStyle.from(arrowKind: .solidOpen)
                == SequenceArrowStyle(lineStyle: .solid, startHead: .none, endHead: .none)
        )
        #expect(
            SequenceArrowStyle.from(arrowKind: .bidirectionalSolid)
                == SequenceArrowStyle(lineStyle: .solid, startHead: .filled, endHead: .filled)
        )
        #expect(
            SequenceArrowStyle.from(arrowKind: .dottedCross)
                == SequenceArrowStyle(lineStyle: .dashed, startHead: .none, endHead: .cross)
        )
        #expect(
            SequenceArrowStyle.from(arrowKind: .solidPoint)
                == SequenceArrowStyle(lineStyle: .solid, startHead: .none, endHead: .open)
        )
    }

    @Test("Layouts all 8 participant kinds, boxes, inline create/destroy, and self-messages")
    func participantKindsBoxesCreateDestroyAndSelfMessages() throws {
        let doc = try DashboardMermaidParser.parse(Self.complexSequenceSource)
        let model = try #require(doc.sequence)
        let layout = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .regular)

        #expect(layout.title == "Full Checkout Flow")
        #expect(layout.titleFrame != nil)
        #expect(layout.participants.count == 9)
        #expect(
            layout.participants.map(\.kind) == [
                .actor, .participant, .boundary, .control, .entity, .database, .collections, .queue, .participant,
            ]
        )

        let edgeBox = try #require(layout.boxes.first)
        let userCol = try #require(layout.participants.first { $0.id == "User" })
        let apiCol = try #require(layout.participants.first { $0.id == "API" })
        #expect(edgeBox.frame.minX < userCol.headerFrame.minX)
        #expect(edgeBox.frame.maxX > apiCol.headerFrame.maxX)

        let workerCol = try #require(layout.participants.first { $0.id == "Worker" })
        #expect(workerCol.isCreatedInline)
        #expect(workerCol.headerFrame.minY > apiCol.headerFrame.maxY)
        #expect(workerCol.footerFrame == nil)
        let destroyCenter = try #require(workerCol.destroyMarkerCenter)
        let workerLifeline = try #require(layout.lifelines.first { $0.participantID == "Worker" })
        #expect(workerLifeline.startY == workerCol.headerFrame.maxY)
        #expect(workerLifeline.endY == destroyCenter.y)

        let selfMessage = try #require(layout.messages.first { $0.isSelfMessage })
        let loopRect = try #require(selfMessage.selfLoopRect)
        let proxyCol = try #require(layout.participants.first { $0.id == "Proxy" })
        #expect(loopRect.maxX < proxyCol.centerX)
    }

    @Test("Layouts nested activations, fragments, dividers, rects, notes, and autonumber")
    func nestedActivationsFragmentsRectNotesAndAutonumber() throws {
        let doc = try DashboardMermaidParser.parse(Self.complexSequenceSource)
        let model = try #require(doc.sequence)
        let layout = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .regular)

        let workerActivations = layout.activations.filter { $0.participantID == "Worker" }
        #expect(workerActivations.count == 2)
        let depthZero = try #require(workerActivations.first { $0.nestingDepth == 0 })
        let depthOne = try #require(workerActivations.first { $0.nestingDepth == 1 })
        #expect(abs((depthOne.frame.minX - depthZero.frame.minX) - 6) < 0.01)

        #expect(layout.fragments.count == 6)
        let altFragment = try #require(layout.fragments.first { $0.kind == "alt" })
        #expect(altFragment.dividers.count == 1)
        #expect(altFragment.dividers[0].label == "cache miss")
        #expect(layout.rects.count == 1)
        #expect(layout.notes.count == 3)

        let leftNote = try #require(layout.notes.first { $0.placement == "left" })
        #expect(leftNote.frame.minX >= 20)
        #expect(layout.messages[0].autonumberPrefix == "10")
        #expect(layout.messages[1].autonumberPrefix == "15")
        #expect(layout.messages.last?.autonumberPrefix == nil)
    }

    @Test("Inserting a duplicate call before %% observe-id: lookup keeps hitTarget mapped solely to annotated row")
    func duplicateCallPreservesAnnotatedHitTargetAndOrder() throws {
        let source = """
            sequenceDiagram
              participant API as Checkout
              participant DB as Orders
              API->>DB: Fetch order
              %% observe-id: lookup
              API->>DB: Fetch order
              DB-->>API: Result
            """
        let doc = try DashboardMermaidParser.parse(source)
        let model = try #require(doc.sequence)
        let layout = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .regular)

        #expect(layout.messages.count == 3)
        #expect(layout.messages[0].observeID == nil)
        #expect(layout.messages[1].observeID == "lookup")
        #expect(layout.messages[2].observeID == nil)
        #expect(layout.messages[0].y < layout.messages[1].y)
        #expect(layout.messages[1].y < layout.messages[2].y)

        let messageTargets = layout.hitTargets.filter { $0.targetKind == .message }
        #expect(messageTargets.count == 1)
        #expect(messageTargets[0].targetID == "lookup")
        #expect(messageTargets[0].frame == layout.messages[1].hitFrame)
        let duplicatePoint = CGPoint(x: layout.messages[0].badgeAnchor.x, y: layout.messages[0].y)
        #expect(!messageTargets[0].frame.contains(duplicatePoint))
    }

    @Test("Compact and regular width modes adapt cleanly without overlapping headers, notes, or message rows")
    func compactVsRegularAdaptationWithoutOverlaps() throws {
        let source = """
            sequenceDiagram
              participant API as Checkout
              participant DB as Orders
              participant Cache as Redis
              %% observe-id: lookup
              API->>DB: Fetch order
              Note over API,DB: Cache write-through
              DB->>Cache: Store entry
              Cache-->>API: Ack
            """
        let doc = try DashboardMermaidParser.parse(source)
        let model = try #require(doc.sequence)

        let compact = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .compact)
        let regular = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .regular)
        #expect(compact.canvasSize.width < regular.canvasSize.width)

        for layout in [compact, regular] {
            for index in 0..<(layout.participants.count - 1) {
                #expect(layout.participants[index].headerFrame.maxX < layout.participants[index + 1].headerFrame.minX)
            }
            let maxHeaderBadgeBottom = layout.participants.map { $0.badgeAnchor.y + 12 }.max() ?? 0
            #expect(layout.messages[0].labelFrame.minY > maxHeaderBadgeBottom)
            for index in 0..<(layout.messages.count - 1) {
                #expect(layout.messages[index].badgeAnchor.y < layout.messages[index + 1].labelFrame.minY)
            }
            let note = try #require(layout.notes.first)
            #expect(note.frame.minY > layout.messages[0].badgeAnchor.y)
            #expect(note.frame.maxY < layout.messages[1].labelFrame.minY)
        }
    }

    @Test("Color parser parses safe hex, rgb, rgba, and named CSS colors and falls back safely")
    func safeColorParserAllowlist() throws {
        let hex3 = try #require(SequenceDiagramColorParser.parse("#f0a"))
        #expect(abs(hex3.red - 1.0) < 0.01)
        #expect(abs(hex3.green - 0.0) < 0.01)
        #expect(abs(hex3.blue - (170.0 / 255.0)) < 0.01)

        let rgba = try #require(SequenceDiagramColorParser.parse("rgba(200, 220, 255, 0.2)"))
        #expect(abs(rgba.red - (200.0 / 255.0)) < 0.01)
        #expect(abs(rgba.alpha - 0.2) < 0.01)

        let named = try #require(SequenceDiagramColorParser.parse("lightblue"))
        #expect(named.blue > named.red)

        #expect(SequenceDiagramColorParser.parse("url(https://evil.example/bg.svg)") == nil)
        #expect(SequenceDiagramColorParser.parse("expression(alert(1))") == nil)
        #expect(SequenceDiagramColorParser.parse("") == nil)
    }
}

extension SequenceDiagramLayoutEngineTests {
    @Test("Autonumber handles Int.max overflow without trapping")
    func autonumberOverflowDoesNotTrap() throws {
        let source = """
            sequenceDiagram
              autonumber 9223372036854775807
              A->>B: Ping
              B-->>A: Pong
            """
        let doc = try DashboardMermaidParser.parse(source)
        let model = try #require(doc.sequence)
        let layout = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .regular)

        #expect(layout.messages.count == 2)
        #expect(layout.messages[0].autonumberPrefix == "9223372036854775807")
        #expect(layout.messages[1].autonumberPrefix == nil)
    }

    @Test("Open activation bars clamp cleanly at destroyed participant lifeline marker")
    func openActivationClampsAtDestroyMarker() throws {
        let source = """
            sequenceDiagram
              participant A
              participant B
              participant C
              A->>+B: Start
              destroy B
              B-->>A: Done
              A->>C: Continue
            """
        let doc = try DashboardMermaidParser.parse(source)
        let model = try #require(doc.sequence)
        let layout = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .regular)

        let participantB = try #require(layout.participants.first { $0.id == "B" })
        let destroyCenter = try #require(participantB.destroyMarkerCenter)
        let activationB = try #require(layout.activations.first { $0.participantID == "B" })
        let continueMessage = try #require(layout.messages.last)

        #expect(activationB.frame.maxY <= destroyCenter.y)
        #expect(activationB.frame.maxY < continueMessage.y)
    }

    @Test("Creation message label does not overlap inline created participant header in compact mode")
    func creationMessageLabelDoesNotOverlapInlineHeaderInCompactMode() throws {
        let source = """
            sequenceDiagram
              participant A
              create participant B as Background Worker Service
              A->>B: Start background job
            """
        let doc = try DashboardMermaidParser.parse(source)
        let model = try #require(doc.sequence)
        let layout = SequenceDiagramLayoutEngine.layout(model: model, widthMode: .compact)

        let participantB = try #require(layout.participants.first { $0.id == "B" })
        let creationMessage = try #require(layout.messages.first)

        #expect(participantB.isCreatedInline)
        #expect(!creationMessage.labelFrame.intersects(participantB.headerFrame))
        #expect(creationMessage.labelFrame.maxX <= participantB.headerFrame.minX)
    }

    private static let complexSequenceSource = """
        sequenceDiagram
          title Full Checkout Flow
          autonumber 10 5
          box rgba(200,220,255,0.2) Edge
            actor User as Shopper
            participant API as Gateway
          end
          boundary Proxy
          control Coordinator
          entity OrderEntity
          database DB as Orders
          collections Shards
          queue Events
          create participant Worker as AsyncWorker
          User->>+API: Start
          API->>API: Validate JWT
          API->>+Worker: Spawn job
          activate Worker
          deactivate Worker
          alt cache hit
            API-->>-User: Cached
          else cache miss
            par fanout
              API()->>()DB: Query
            and notify
              API->>Events: Emit
            end
          end
          critical payment
            API->>Worker: Charge
          option timeout
            Worker--xAPI: Failed
          end
          opt audit
            loop retry
              break fatal
                rect rgb(240,240,240)
                  Note left of User: Browser
                  Note right of Events: Queue consumer
                  Note over API,DB: Shared transaction
                end
              end
            end
          end
          destroy Worker
          autonumber off
          API->>Proxy: Cleanup
        """
}
