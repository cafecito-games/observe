// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("ObserveAppGroup")
struct ObserveAppGroupTests {
    @Test("Base identifier matches the shared Observe App Group constant")
    func baseIdentifierConstant() {
        #expect(ObserveAppGroup.baseIdentifier == "group.games.cafecito.platform.observe")
        #expect(ObserveAppGroup.entitlementKey == "com.apple.security.application-groups")
        #if os(macOS)
            #expect(ObserveAppGroup.requiresTeamIdentifierPrefix)
        #else
            #expect(!ObserveAppGroup.requiresTeamIdentifierPrefix)
        #endif
    }

    @Test("iOS resolution always returns the unprefixed group identifier")
    func iosResolutionUsesBaseIdentifier() {
        let resolved = ObserveAppGroup.resolvedIdentifier(
            requiresTeamPrefix: false,
            teamID: "WFR732PRT8",
            entitledGroups: ["WFR732PRT8.group.games.cafecito.platform.observe"]
        )
        #expect(resolved == "group.games.cafecito.platform.observe")
    }

    @Test("macOS resolution prefers the matching Team-ID-prefixed entitled App Group")
    func macResolutionPrefersEntitledGroup() {
        let resolved = ObserveAppGroup.resolvedIdentifier(
            requiresTeamPrefix: true,
            teamID: "IGNORED123",
            entitledGroups: [
                "WFR732PRT8.group.other.unrelated",
                "WFR732PRT8.group.games.cafecito.platform.observe",
            ]
        )
        #expect(resolved == "WFR732PRT8.group.games.cafecito.platform.observe")
    }

    @Test("macOS resolution falls back to explicit Team ID and strips trailing dot")
    func macResolutionFallsBackToTeamID() {
        let fromPlainTeamID = ObserveAppGroup.resolvedIdentifier(
            requiresTeamPrefix: true,
            teamID: "WFR732PRT8",
            entitledGroups: []
        )
        #expect(fromPlainTeamID == "WFR732PRT8.group.games.cafecito.platform.observe")

        let fromPrefixedTeamID = ObserveAppGroup.resolvedIdentifier(
            requiresTeamPrefix: true,
            teamID: "SA243FPW9G.",
            entitledGroups: []
        )
        #expect(fromPrefixedTeamID == "SA243FPW9G.group.games.cafecito.platform.observe")
    }

    @Test("macOS resolution rejects malformed Team IDs and returns nil when unsigned")
    func macResolutionRejectsInvalidOrMissingTeamID() {
        let malformed = ObserveAppGroup.resolvedIdentifier(
            requiresTeamPrefix: true,
            teamID: "bad-team!",
            entitledGroups: []
        )
        #expect(malformed == nil)

        let unprefixedEntitlement = ObserveAppGroup.resolvedIdentifier(
            requiresTeamPrefix: true,
            teamID: "",
            entitledGroups: ["group.games.cafecito.platform.observe"]
        )
        #expect(unprefixedEntitlement == nil)
    }

    @Test("containerURL passes the resolved identifier to the lookup seam")
    func containerURLUsesResolvedIdentifier() {
        var capturedIdentifiers: [String] = []
        let expectedURL = URL(fileURLWithPath: "/tmp/observe-group-container", isDirectory: true)

        let macURL = ObserveAppGroup.containerURL(
            requiresTeamPrefix: true,
            teamID: "WFR732PRT8",
            entitledGroups: [],
            resolver: { identifier in
                capturedIdentifiers.append(identifier)
                return expectedURL
            }
        )
        #expect(macURL == expectedURL)
        #expect(capturedIdentifiers == ["WFR732PRT8.group.games.cafecito.platform.observe"])

        let iosURL = ObserveAppGroup.containerURL(
            requiresTeamPrefix: false,
            entitledGroups: [],
            resolver: { identifier in
                capturedIdentifiers.append(identifier)
                return expectedURL
            }
        )
        #expect(iosURL == expectedURL)
        #expect(
            capturedIdentifiers == [
                "WFR732PRT8.group.games.cafecito.platform.observe",
                "group.games.cafecito.platform.observe",
            ]
        )

        let missingURL = ObserveAppGroup.containerURL(
            requiresTeamPrefix: true,
            teamID: nil,
            entitledGroups: [],
            resolver: { _ in
                Issue.record("Resolver must not be invoked when no App Group identifier resolves")
                return expectedURL
            }
        )
        #expect(missingURL == nil)
    }
}
