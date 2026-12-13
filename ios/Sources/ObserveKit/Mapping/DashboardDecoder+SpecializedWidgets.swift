// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal struct DecodedPieVisualization {
        let style: DashboardPieStyle?
        let showTotal: Bool
        let labels: DashboardPieLabels?
    }

    internal struct DecodedStatusGridVisualization {
        let freshness: String?
        let statusSort: DashboardStatusGridSort?
        let tileValues: Bool
    }

    internal struct DecodedTreemapVisualization {
        let labels: DashboardTreemapLabels?
        let colour: DashboardTreemapColourMode?
    }

    internal struct DecodedCalendarHeatmapVisualization {
        let timeZone: String?
        let weekStart: DashboardWeekStart?
        let colourScale: DashboardColourScale?
    }

    internal struct DecodedFunnelVisualization {
        let steps: [DashboardFunnelStep]
        let layout: DashboardFunnelLayout?
    }

    internal struct DecodedGeoMapVisualization {
        let mapScope: DashboardGeoMapScope?
        let regionDimension: String?
    }

    internal static func decodePieVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedPieVisualization {
        DecodedPieVisualization(
            style: try optionalStrictEnum(in: object, key: "pie_style", path: joinPath(path, "pie_style")),
            showTotal: try optionalStrictBool(
                in: object,
                key: "show_total",
                defaultValue: false,
                path: joinPath(path, "show_total")
            ),
            labels: try optionalStrictEnum(in: object, key: "pie_labels", path: joinPath(path, "pie_labels"))
        )
    }

    internal static func decodeGeoMapVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedGeoMapVisualization {
        DecodedGeoMapVisualization(
            mapScope: try optionalStrictEnum(in: object, key: "map_scope", path: joinPath(path, "map_scope")),
            regionDimension: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "region_dimension",
                path: joinPath(path, "region_dimension")
            )
        )
    }

    internal static func decodeStatusGridVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedStatusGridVisualization {
        DecodedStatusGridVisualization(
            freshness: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "freshness",
                path: joinPath(path, "freshness")
            ),
            statusSort: try optionalStrictEnum(in: object, key: "status_sort", path: joinPath(path, "status_sort")),
            tileValues: try optionalStrictBool(
                in: object,
                key: "tile_values",
                defaultValue: false,
                path: joinPath(path, "tile_values")
            )
        )
    }

    internal static func decodeTreemapVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedTreemapVisualization {
        DecodedTreemapVisualization(
            labels: try optionalStrictEnum(
                in: object,
                key: "treemap_labels",
                path: joinPath(path, "treemap_labels")
            ),
            colour: try optionalStrictEnum(
                in: object,
                key: "treemap_colour",
                path: joinPath(path, "treemap_colour")
            )
        )
    }

    internal static func decodeScatterVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedScatterVisualization {
        DecodedScatterVisualization(
            xQuery: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "x_query",
                path: joinPath(path, "x_query")
            ),
            yQuery: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "y_query",
                path: joinPath(path, "y_query")
            ),
            xLabel: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "x_label",
                path: joinPath(path, "x_label")
            ),
            yLabel: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "y_label",
                path: joinPath(path, "y_label")
            ),
            xUnit: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "x_unit",
                path: joinPath(path, "x_unit")
            ),
            yUnit: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "y_unit",
                path: joinPath(path, "y_unit")
            ),
            maxPoints: try decodeStrictOptionalBoundedInt(
                in: object,
                key: "max_points",
                range: 1...DashboardWidget.maxScatterPoints,
                path: joinPath(path, "max_points")
            )
        )
    }

    internal static func decodeCalendarHeatmapVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedCalendarHeatmapVisualization {
        DecodedCalendarHeatmapVisualization(
            timeZone: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "time_zone",
                path: joinPath(path, "time_zone")
            ),
            weekStart: try optionalStrictEnum(in: object, key: "week_start", path: joinPath(path, "week_start")),
            colourScale: try optionalStrictEnum(
                in: object,
                key: "colour_scale",
                path: joinPath(path, "colour_scale")
            )
        )
    }

    internal static func decodeFunnelVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedFunnelVisualization {
        DecodedFunnelVisualization(
            steps: try decodeFunnelSteps(in: object, path: joinPath(path, "steps")),
            layout: try optionalStrictEnum(in: object, key: "funnel_layout", path: joinPath(path, "funnel_layout"))
        )
    }

    internal static func decodeBarVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedBarVisualization {
        DecodedBarVisualization(
            orientation: try optionalStrictEnum(in: object, key: "orientation", path: joinPath(path, "orientation")),
            barMode: try optionalStrictEnum(in: object, key: "bar_mode", path: joinPath(path, "bar_mode")),
            categoryBy: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "category_by",
                path: joinPath(path, "category_by")
            ),
            seriesBy: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "series_by",
                path: joinPath(path, "series_by")
            )
        )
    }

    internal static func decodeStrictOptionalNonEmptyString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String? {
        guard let rawValue = object[key] else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected string")
        }
        guard !stringValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw decodingFailure(path: path, reason: "must not be empty")
        }
        return stringValue
    }

    internal static func decodeStrictOptionalBoundedInt(
        in object: [String: JSONValue],
        key: String,
        range: ClosedRange<Int>,
        path: String
    ) throws -> Int? {
        guard let rawValue = object[key] else {
            return nil
        }
        guard case .integer(let integerValue) = rawValue, let converted = Int(exactly: integerValue) else {
            throw decodingFailure(
                path: path,
                reason: "expected integer between \(range.lowerBound) and \(range.upperBound)"
            )
        }
        guard range.contains(converted) else {
            throw decodingFailure(
                path: path,
                reason: "must be between \(range.lowerBound) and \(range.upperBound) (got \(converted))"
            )
        }
        return converted
    }

    internal static func optionalStrictBool(
        in object: [String: JSONValue],
        key: String,
        defaultValue: Bool,
        path: String
    ) throws -> Bool {
        guard let rawValue = object[key] else {
            return defaultValue
        }
        guard case .bool(let boolValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected boolean")
        }
        return boolValue
    }
}
