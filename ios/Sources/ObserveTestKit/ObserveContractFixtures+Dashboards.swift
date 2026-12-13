// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveContractFixtures {
    /// Complete list of committed dashboard contract fixture basenames under `DashboardFixtures/`.
    public static let dashboardFixtureNames: [String] = [
        "formula_conformance_v1",
        "list_empty",
        "list_populated",
        "mermaid_conformance_v1",
        "record_complete_v1",
        "record_identity_mismatch",
        "record_malformed_known_field",
        "record_stacked_area_percent",
        "record_unknown_fields",
        "record_unknown_widget",
    ]

    /// Loads raw JSON bytes for the shared Go/Swift dashboard formula conformance corpus.
    public static func rawFormulaConformanceData() throws -> Data {
        try rawDashboardData(named: "formula_conformance_v1")
    }

    /// Loads raw JSON bytes for the shared Go/Swift dashboard Mermaid conformance corpus.
    public static func rawMermaidConformanceData() throws -> Data {
        try rawDashboardData(named: "mermaid_conformance_v1")
    }

    /// Loads raw JSON bytes for a committed dashboard fixture under `DashboardFixtures/`.
    public static func rawDashboardData(named name: String) throws -> Data {
        guard
            let url = Bundle.module.url(
                forResource: name,
                withExtension: "json",
                subdirectory: "DashboardFixtures"
            )
        else {
            throw ContractFixtureError.missingResource(name: "DashboardFixtures/\(name)", variant: .populated)
        }
        return try Data(contentsOf: url)
    }

    /// Populated `GET /v1/dashboards` summary list fixture.
    public static func populatedDashboardSummaries() throws -> [DashboardSummary] {
        try ObserveWireDecoder.decodeDashboardSummaries(
            from: rawDashboardData(named: "list_populated")
        )
    }

    /// Empty `GET /v1/dashboards` summary list fixture.
    public static func emptyDashboardSummaries() throws -> [DashboardSummary] {
        try ObserveWireDecoder.decodeDashboardSummaries(
            from: rawDashboardData(named: "list_empty")
        )
    }

    /// Complete version-1 `GET /v1/dashboards/{name}` record exercising all 16 widget types.
    public static func populatedDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_complete_v1")
        )
    }

    /// Forward-compatible dashboard record containing additive unknown fields across nested objects.
    public static func dashboardRecordWithUnknownFields() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_unknown_fields")
        )
    }

    /// Forward-compatible dashboard record containing an unrecognized future widget type beside known siblings.
    public static func dashboardRecordWithUnknownWidgetType() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_unknown_widget")
        )
    }

    /// Dashboard record exercising `stacked_area` with `stack_mode: "percent"`, `"absolute"`, and omitted.
    public static func dashboardRecordWithNormalizedStackedArea() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_stacked_area_percent")
        )
    }
}
