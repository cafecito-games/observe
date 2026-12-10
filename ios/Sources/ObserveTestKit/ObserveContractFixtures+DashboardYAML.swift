// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension ObserveContractFixtures {
    /// Shared CLI/iOS YAML <-> JSON semantic round-trip fixture basenames committed under
    /// `DashboardFixtures/` and kept byte-identical to `cli/internal/dashboardspec/testdata/`.
    public static let dashboardYAMLRoundTripFixtureNames: [String] = [
        "valid_checkout",
        "valid_all_widgets",
        "valid_unknown_fields",
    ]

    /// Loads raw UTF-8 YAML text for a shared CLI/iOS round-trip fixture under `DashboardFixtures/`.
    public static func rawDashboardYAMLFixture(named name: String) throws -> String {
        let data = try rawDashboardFixtureResource(named: name, fileExtension: "yaml")
        guard let text = String(data: data, encoding: .utf8) else {
            throw ContractFixtureError.missingResource(name: "DashboardFixtures/\(name).yaml", variant: .populated)
        }
        return text
    }

    /// Loads raw golden JSON bytes for a shared CLI/iOS round-trip fixture under `DashboardFixtures/`.
    public static func rawDashboardGoldenJSONFixture(named name: String) throws -> Data {
        try rawDashboardFixtureResource(named: "\(name).golden", fileExtension: "json")
    }

    private static func rawDashboardFixtureResource(named name: String, fileExtension: String) throws -> Data {
        guard
            let url = Bundle.module.url(
                forResource: name,
                withExtension: fileExtension,
                subdirectory: "DashboardFixtures"
            )
        else {
            throw ContractFixtureError.missingResource(
                name: "DashboardFixtures/\(name).\(fileExtension)",
                variant: .populated
            )
        }
        return try Data(contentsOf: url)
    }
}
