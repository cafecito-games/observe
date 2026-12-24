// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard State Diagram Layout Engine")
@MainActor
struct DashboardStateDiagramLayoutTests {
    @Test("Produces deterministic coordinates invariant across calls and routes return cycles clear of obstacles")
    func deterministicLayoutAndCycleBackEdgeRouting() throws {
        let source = """
            stateDiagram-v2
              [*] --> Lobby
              Lobby --> Matchmaking: queue
              Matchmaking --> Playing: matched
              Playing --> Lobby: return
              Lobby --> [*]
            """
        let model = try #require(try DashboardMermaidParser.parse(source).state)
        let first = StateDiagramLayoutEngine.layout(model)
        let second = StateDiagramLayoutEngine.layout(model)
        #expect(first == second)
        #expect(first.direction == .topToBottom)
        #expect(first.states.count == 5)
        #expect(first.transitions.count == 5)

        let lobby = try #require(first.states.first { $0.id == "Lobby" })
        let matchmaking = try #require(first.states.first { $0.id == "Matchmaking" })
        let playing = try #require(first.states.first { $0.id == "Playing" })
        #expect(matchmaking.frame.minY > lobby.frame.maxY)
        #expect(playing.frame.minY > matchmaking.frame.maxY)

        let returnEdge = try #require(first.transitions.first { $0.selector == "Playing->Lobby:return" })
        #expect(returnEdge.isBackEdge)
        let returnLabelRect = StateDiagramLayoutEngine.estimatedTransitionLabelRect(
            center: returnEdge.labelCenter,
            labelText: returnEdge.labelText
        )
        #expect(!returnLabelRect.intersects(matchmaking.frame))
        #expect(!returnLabelRect.intersects(lobby.frame))
        #expect(!returnLabelRect.intersects(playing.frame))

        let canvasRect = CGRect(origin: .zero, size: first.canvasSize)
        #expect(canvasRect.contains(returnLabelRect))
        for point in returnEdge.points {
            #expect(canvasRect.contains(point))
        }
    }

    @Test("Respects TB, BT, LR, and RL directions and perpendicular fork/join bar orientation")
    func respectsAllFourDirectionsAndForkJoinOrientation() throws {
        let checks: [(String, (CGRect, CGRect, CGRect) -> Bool)] = [
            ("TB", { alpha, beta, fork in beta.minY > alpha.maxY && fork.width > fork.height }),
            ("BT", { alpha, beta, fork in alpha.minY > beta.maxY && fork.width > fork.height }),
            ("LR", { alpha, beta, fork in beta.minX > alpha.maxX && fork.height > fork.width }),
            ("RL", { alpha, beta, fork in alpha.minX > beta.maxX && fork.height > fork.width }),
        ]
        for (direction, check) in checks {
            let layout = try layoutDirectionFixture(direction)
            let alpha = try #require(layout.states.first { $0.id == "Alpha" })
            let beta = try #require(layout.states.first { $0.id == "Beta" })
            let fork = try #require(layout.states.first { $0.id == "f1" })
            let join = try #require(layout.states.first { $0.id == "j1" })
            let choice = try #require(layout.states.first { $0.id == "c1" })
            #expect(fork.kind == .fork && !fork.isBindable)
            #expect(join.kind == .join && !join.isBindable)
            #expect(choice.kind == .choice && !choice.isBindable)
            #expect(check(alpha.frame, beta.frame, fork.frame), "Direction \(direction) geometry mismatch")
        }
    }

    @Test("Recursively sizes composite states, concurrency dividers, and cross-composite transitions")
    func compositeStatesConcurrencyDividersAndCrossCompositeTransitions() throws {
        let tbSource = """
            stateDiagram-v2
              state "Active Session" as Active {
                [*] --> NumLockOff
                NumLockOff --> NumLockOn: toggle
                --
                [*] --> CapsLockOff
                CapsLockOff --> CapsLockOn: toggle
              }
              Lobby --> NumLockOff: enter
              CapsLockOn --> Done: finish
            """
        let tbLayout = StateDiagramLayoutEngine.layout(try #require(try DashboardMermaidParser.parse(tbSource).state))
        let active = try #require(tbLayout.states.first { $0.id == "Active" })
        let numOff = try #require(tbLayout.states.first { $0.id == "NumLockOff" })
        let capsOn = try #require(tbLayout.states.first { $0.id == "CapsLockOn" })
        #expect(active.kind == .composite && active.isBindable)
        #expect(active.frame.contains(numOff.frame))
        #expect(active.frame.contains(capsOn.frame))
        #expect(tbLayout.regions.count == 2)

        let tbDivider = try #require(tbLayout.regionDividers.first)
        #expect(abs(tbDivider.start.x - tbDivider.end.x) < 0.01)
        #expect(tbLayout.regions[1].frame.minX > tbLayout.regions[0].frame.maxX)

        let enterEdge = try #require(tbLayout.transitions.first { $0.selector == "Lobby->NumLockOff:enter" })
        let canvasRect = CGRect(origin: .zero, size: tbLayout.canvasSize)
        for point in enterEdge.points {
            #expect(canvasRect.contains(point))
        }

        let lrSource = "stateDiagram-v2\n  direction LR\n  state Active {\n    A --> B\n    --\n    C --> D\n  }\n"
        let lrLayout = StateDiagramLayoutEngine.layout(try #require(try DashboardMermaidParser.parse(lrSource).state))
        let lrDivider = try #require(lrLayout.regionDividers.first)
        #expect(abs(lrDivider.start.y - lrDivider.end.y) < 0.01)
        #expect(lrLayout.regions[1].frame.minY > lrLayout.regions[0].frame.maxY)
    }

    @Test("Separates parallel transitions, self-loops, and wide bypass arcs without label overlap")
    func parallelTransitionsSelfLoopsAndWideBypassDoNotOverlap() throws {
        let layout = try layoutComplexRoutingFixture()
        let queueEdge = try #require(layout.transitions.first { $0.selector == "Lobby->Matchmaking:queue" })
        let retryEdge = try #require(layout.transitions.first { $0.selector == "Lobby->Matchmaking:retry" })
        let queueRect = StateDiagramLayoutEngine.estimatedTransitionLabelRect(
            center: queueEdge.labelCenter,
            labelText: queueEdge.labelText
        )
        let retryRect = StateDiagramLayoutEngine.estimatedTransitionLabelRect(
            center: retryEdge.labelCenter,
            labelText: retryEdge.labelText
        )
        #expect(!queueRect.intersects(retryRect))
        #expect(queueEdge.parallelSlotCount == 2 && retryEdge.parallelSlotCount == 2)

        let selfLoop = try #require(layout.transitions.first { $0.selector == "Matchmaking->Matchmaking:heartbeat" })
        #expect(selfLoop.isSelfLoop && selfLoop.points.count == 4)
        let matchmakingFrame = try #require(layout.states.first { $0.id == "Matchmaking" }?.frame)
        let loopRect = StateDiagramLayoutEngine.estimatedTransitionLabelRect(
            center: selfLoop.labelCenter,
            labelText: selfLoop.labelText
        )
        #expect(!loopRect.intersects(matchmakingFrame))

        let returnEdge = try #require(layout.transitions.first { $0.selector == "Playing->Lobby:return" })
        let returnRect = StateDiagramLayoutEngine.estimatedTransitionLabelRect(
            center: returnEdge.labelCenter,
            labelText: returnEdge.labelText
        )
        #expect(!returnRect.intersects(matchmakingFrame))
    }

    @Test("Places attached and floating notes without colliding with states or each other")
    func attachedAndFloatingNotesAreCollisionFree() throws {
        let layout = try layoutComplexRoutingFixture()
        #expect(layout.notes.count == 3)
        let attached = layout.notes.filter { !$0.floating }
        let floating = layout.notes.filter(\.floating)
        #expect(attached.count == 2 && floating.count == 1)

        for note in attached {
            #expect(note.connectorStart != nil && note.connectorEnd != nil)
        }
        for note in layout.notes {
            for state in layout.states {
                #expect(!note.frame.intersects(state.frame), "Note \(note.id) collided with \(state.id)")
            }
        }
        for firstIndex in layout.notes.indices {
            for secondIndex in (firstIndex + 1)..<layout.notes.count {
                #expect(!layout.notes[firstIndex].frame.intersects(layout.notes[secondIndex].frame))
            }
        }
    }

    @Test("Repeated concurrent composite declarations deduplicate regions without crashing")
    func repeatedConcurrentCompositeDeclarationsDeduplicateRegions() throws {
        let source = """
            stateDiagram-v2
              state Active {
                A
                --
                B
              }
              state Active {
                C
                --
                D
              }
            """
        let model = try #require(try DashboardMermaidParser.parse(source).state)
        let layout = StateDiagramLayoutEngine.layout(model)

        let stateIDs = layout.states.map(\.id)
        #expect(Set(stateIDs).count == stateIDs.count)
        #expect(layout.regions.count == 2)

        let active = try #require(layout.states.first { $0.id == "Active" })
        for childID in ["A", "B", "C", "D"] {
            let child = try #require(layout.states.first { $0.id == childID })
            #expect(active.frame.contains(child.frame), "Expected \(childID) inside Active composite")
        }
    }

    @Test("Nested transitions inherit enclosing composite direction overrides for horizontal port routing")
    func nestedTransitionsInheritCompositeDirectionOverride() throws {
        let source = """
            stateDiagram-v2
              state Outer {
                direction LR
                state Inner {
                  A --> B: next
                }
              }
            """
        let model = try #require(try DashboardMermaidParser.parse(source).state)
        let layout = StateDiagramLayoutEngine.layout(model)

        let stateA = try #require(layout.states.first { $0.id == "A" })
        let stateB = try #require(layout.states.first { $0.id == "B" })
        #expect(stateB.frame.minX > stateA.frame.maxX)

        let transition = try #require(layout.transitions.first { $0.selector == "A->B:next" })
        let start = try #require(transition.points.first)
        let end = try #require(transition.points.last)
        #expect(abs(start.x - stateA.frame.maxX) < 0.01)
        #expect(abs(start.y - stateA.frame.midY) < 0.01)
        #expect(abs(end.x - stateB.frame.minX) < 0.01)
        #expect(abs(end.y - stateB.frame.midY) < 0.01)
    }

    @Test("Attached note on nested state stays adjacent to target state rather than floating")
    func attachedNoteOnNestedStatePositionsAdjacentToTarget() throws {
        let source = """
            stateDiagram-v2
              state Running {
                Active
              }
              note right of Active : processing
            """
        let model = try #require(try DashboardMermaidParser.parse(source).state)
        let layout = StateDiagramLayoutEngine.layout(model)

        let running = try #require(layout.states.first { $0.id == "Running" })
        let active = try #require(layout.states.first { $0.id == "Active" })
        let note = try #require(layout.notes.first)
        #expect(!note.floating)
        #expect(note.target == "Active")
        #expect(note.frame.minX > active.frame.maxX)
        #expect(!note.frame.intersects(active.frame))
        #expect(!note.frame.intersects(running.frame))
        #expect(abs(note.frame.midY - active.frame.midY) < 1.0)
        #expect(note.connectorStart != nil)
        let connectorEnd = try #require(note.connectorEnd)
        #expect(abs(connectorEnd.x - active.frame.maxX) < 0.01)
    }
}

extension DashboardStateDiagramLayoutTests {
    private func layoutDirectionFixture(_ direction: String) throws -> StateDiagramLayout {
        let source = """
            stateDiagram-v2
              direction \(direction)
              state f1 <<fork>>
              state j1 [[join]]
              state c1 <<choice>>
              [*] --> f1
              f1 --> Alpha
              Alpha --> Beta: next
              Beta --> j1
              j1 --> c1
              c1 --> [*]
            """
        let model = try #require(try DashboardMermaidParser.parse(source).state)
        return StateDiagramLayoutEngine.layout(model)
    }

    private func layoutComplexRoutingFixture() throws -> StateDiagramLayout {
        let source = """
            stateDiagram-v2
              state "Very Wide Intermediate Matchmaking Queue State" as Matchmaking
              Lobby --> Matchmaking: queue
              Lobby --> Matchmaking: retry
              Matchmaking --> Matchmaking: heartbeat
              Matchmaking --> Playing: matched
              Playing --> Lobby: return
              note left of Lobby : Players wait here
              note right of Matchmaking
                Queue occupancy
                monitored live
              end note
              note "Global SLO: p95 < 10s" as N1
            """
        let model = try #require(try DashboardMermaidParser.parse(source).state)
        return StateDiagramLayoutEngine.layout(model)
    }
}
