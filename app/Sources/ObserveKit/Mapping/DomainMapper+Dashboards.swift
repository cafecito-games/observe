// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    internal static func mapDashboardSummary(_ dto: Components.Schemas.DashboardSummary) throws -> DashboardSummary {
        let name = try requireNonEmpty(dto.name, typeName: "DashboardSummary", field: "name")
        guard dto.name == name else {
            throw MappingError(
                typeName: "DashboardSummary",
                field: "name",
                reason: "identifier must not contain leading or trailing whitespace"
            )
        }
        return DashboardSummary(
            name: name,
            title: try requireNonEmpty(dto.title, typeName: "DashboardSummary", field: "title"),
            project: optionalNonEmpty(dto.project),
            revision: try requirePositive(dto.revision, typeName: "DashboardSummary", field: "revision"),
            updatedAt: dto.updated_at,
            updatedBy: dto.updated_by.trimmingCharacters(in: .whitespacesAndNewlines),
            widgetCount: try requireNonNegativeInt(
                dto.widget_count,
                typeName: "DashboardSummary",
                field: "widget_count"
            )
        )
    }

    internal static func mapDashboardSummaries(
        _ dto: Components.Schemas.DashboardListResponse
    ) throws -> [DashboardSummary] {
        try dto.dashboards.map(mapDashboardSummary)
    }
}
