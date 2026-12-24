// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveFeatures

@Suite("Architecture Diagram Local Icon Catalog")
struct ArchitectureDiagramIconCatalogTests {
    @Test("Maps all 7 official Mermaid built-in icons to exact local SF Symbols")
    func mapsAllSevenBuiltInIcons() {
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "cloud") == "cloud.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "database") == "cylinder.split.1x2.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "disk") == "internaldrive.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "internet") == "globe")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "server") == "server.rack")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "unknown") == "questionmark.square.dashed")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "blank") == nil)

        // Case-insensitive lookup and resolved glyphs.
        #expect(ArchitectureDiagramIconCatalog.resolve(icon: "CLOUD") == .symbol("cloud.fill"))
        #expect(ArchitectureDiagramIconCatalog.resolve(icon: "blank") == .none)
        #expect(ArchitectureDiagramIconCatalog.resolve(icon: "") == .none)
    }

    @Test("Maps curated local pack aliases and falls back deterministically to cube.fill")
    func mapsPackAliasesAndLocalFallback() {
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "logos:postgresql") == "cylinder.split.1x2.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "aws:rds") == "cylinder.split.1x2.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "logos:redis") == "bolt.horizontal.circle.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "aws:sqs") == "tray.full.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "logos:nginx") == "arrow.triangle.branch")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "aws:cdn-edge") == "network")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "logos:kubernetes") == "cpu.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "aws:s3-bucket") == "externaldrive.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "mdi:shield-lock") == "lock.shield.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "fa:mobile-client") == "iphone")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "mdi:server-network") == "server.rack")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "logos:aws-vpc") == "cloud.fill")

        // Unrecognized safe local pack IDs fall back deterministically to cube.fill.
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "logos:custom-widget") == "cube.fill")
        #expect(ArchitectureDiagramIconCatalog.symbolName(for: "fa:sprocket") == "cube.fill")
    }

    @Test("Resolves sanitized custom text icons locally")
    func resolvesCustomTextIcons() {
        #expect(ArchitectureDiagramIconCatalog.resolve(icon: "", iconText: "GW") == .text("GW"))
        #expect(ArchitectureDiagramIconCatalog.resolve(icon: "server", iconText: "  API\n ") == .text("API"))
        #expect(ArchitectureDiagramIconCatalog.resolve(icon: "", iconText: "VERYLONGTEXT") == .text("VERYLO"))
    }

    @Test("Defense-in-depth rejects external URLs and path traversal strings without network access")
    func rejectsExternalURLsAndPaths() {
        let unsafeInputs = [
            "https://example.com/icon.svg",
            "http://evil.local/icon.png",
            "file:///etc/passwd",
            "data:image/svg+xml,<svg/>",
            "javascript:alert(1)",
            "../secret-icon",
            "pack/subdir/icon",
            "pack\\subdir\\icon",
        ]
        for input in unsafeInputs {
            #expect(ArchitectureDiagramIconCatalog.containsUnsafeResourceReference(input))
            #expect(ArchitectureDiagramIconCatalog.symbolName(for: input) == "questionmark.square.dashed")
            #expect(
                ArchitectureDiagramIconCatalog.resolve(icon: "", iconText: input)
                    == .symbol("questionmark.square.dashed")
            )
        }
    }
}
