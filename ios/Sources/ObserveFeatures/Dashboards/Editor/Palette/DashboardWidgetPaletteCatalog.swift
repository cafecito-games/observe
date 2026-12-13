// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Logical authoring groups shown in the iPad dashboard edit-mode widget palette.
public enum DashboardWidgetPaletteGroup: String, Sendable, Hashable, CaseIterable, Identifiable {
    case summaryAndKPIs = "summary"
    case chartsAndDistributions = "charts"
    case operationalAndStreams = "operational"

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .summaryAndKPIs:
            return "Summary & KPIs"
        case .chartsAndDistributions:
            return "Charts & Distributions"
        case .operationalAndStreams:
            return "Operational & Streams"
        }
    }
}

/// Palette metadata describing one addable version-1 dashboard widget type using the same
/// label and icon vocabulary as the Stage 3 viewer.
public struct DashboardWidgetPaletteItem: Sendable, Hashable, Identifiable {
    public var id: DashboardWidgetType { widgetType }

    public let widgetType: DashboardWidgetType
    public let title: String
    public let subtitle: String
    public let systemImage: String
    public let group: DashboardWidgetPaletteGroup
    public let keywords: [String]
    public let requiresQueryConfiguration: Bool
    public let isFeatured: Bool

    public init(
        widgetType: DashboardWidgetType,
        title: String,
        subtitle: String,
        systemImage: String,
        group: DashboardWidgetPaletteGroup,
        keywords: [String],
        requiresQueryConfiguration: Bool,
        isFeatured: Bool
    ) {
        self.widgetType = widgetType
        self.title = title
        self.subtitle = subtitle
        self.systemImage = systemImage
        self.group = group
        self.keywords = keywords
        self.requiresQueryConfiguration = requiresQueryConfiguration
        self.isFeatured = isFeatured
    }

    /// Returns `true` when `searchQuery` is empty or matches the item's title, wire type,
    /// subtitle, group title, or search keywords (case- and diacritic-insensitive).
    public func matches(searchQuery: String) -> Bool {
        let trimmed = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return true }

        let tokens = trimmed.split(whereSeparator: \.isWhitespace).map(String.init)
        let haystack = ([title, widgetType.rawValue, subtitle, group.title] + keywords).joined(separator: " ")

        return tokens.allSatisfy { token in
            haystack.range(of: token, options: [.caseInsensitive, .diacriticInsensitive]) != nil
        }
    }
}

/// Grouped search result section rendered by ``DashboardWidgetPaletteView``.
public struct DashboardWidgetPaletteSection: Sendable, Hashable, Identifiable {
    public var id: DashboardWidgetPaletteGroup { group }

    public let group: DashboardWidgetPaletteGroup
    public let items: [DashboardWidgetPaletteItem]

    public init(group: DashboardWidgetPaletteGroup, items: [DashboardWidgetPaletteItem]) {
        self.group = group
        self.items = items
    }
}

/// Authoritative catalog of all 20 addable version-1 dashboard widget types.
public enum DashboardWidgetPaletteCatalog: Sendable {
    /// Complete ordered list of all 20 supported dashboard widget types.
    public static let allItems: [DashboardWidgetPaletteItem] =
        summaryItems + chartItems + operationalItems

    private static let summaryItems: [DashboardWidgetPaletteItem] = [
        DashboardWidgetPaletteItem(
            widgetType: .stat,
            title: "Stat",
            subtitle: "Single metric or log KPI value",
            systemImage: "number.square",
            group: .summaryAndKPIs,
            keywords: ["kpi", "number", "scalar", "counter", "sparkline"],
            requiresQueryConfiguration: true,
            isFeatured: true
        ),
        DashboardWidgetPaletteItem(
            widgetType: .meter,
            title: "Meter",
            subtitle: "Progress against a budget or target",
            systemImage: "gauge.with.needle",
            group: .summaryAndKPIs,
            keywords: ["budget", "quota", "slo", "gauge", "progress"],
            requiresQueryConfiguration: true,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .alertStatus,
            title: "Alert status",
            subtitle: "Summary of firing and pending alerts",
            systemImage: "bell.badge",
            group: .summaryAndKPIs,
            keywords: ["alerts", "firing", "status", "indicator", "ruleset"],
            requiresQueryConfiguration: false,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .sessionHealth,
            title: "Session health",
            subtitle: "Crash-free sessions and user stability",
            systemImage: "heart.text.square",
            group: .summaryAndKPIs,
            keywords: ["crashes", "crash-free", "release", "stability", "sessions"],
            requiresQueryConfiguration: false,
            isFeatured: false
        ),
    ]

    private static let chartItems: [DashboardWidgetPaletteItem] = [
        DashboardWidgetPaletteItem(
            widgetType: .timeseries,
            title: "Time series",
            subtitle: "Metric or log trend line over time",
            systemImage: "chart.xyaxis.line",
            group: .chartsAndDistributions,
            keywords: ["line", "line chart", "trend", "graph", "series"],
            requiresQueryConfiguration: true,
            isFeatured: true
        ),
        DashboardWidgetPaletteItem(
            widgetType: .quantileBand,
            title: "Quantile band",
            subtitle: "Latency percentile bands (p50, p90, p99)",
            systemImage: "chart.line.uptrend.xyaxis",
            group: .chartsAndDistributions,
            keywords: ["percentiles", "p50", "p90", "p95", "p99", "latency", "band"],
            requiresQueryConfiguration: true,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .stackedArea,
            title: "Stacked area",
            subtitle: "Additive breakdown stacked over time",
            systemImage: "chart.line.flattrend.xyaxis",
            group: .chartsAndDistributions,
            keywords: ["area", "stacked", "sum", "count", "rate"],
            requiresQueryConfiguration: true,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .logVolume,
            title: "Log volume",
            subtitle: "Log counts grouped by severity level",
            systemImage: "chart.bar.xaxis",
            group: .chartsAndDistributions,
            keywords: ["logs", "bars", "severity", "errors", "volume"],
            requiresQueryConfiguration: false,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .bar,
            title: "Top values",
            subtitle: "Ranked horizontal top-k breakdown bars",
            systemImage: "chart.bar.fill",
            group: .chartsAndDistributions,
            keywords: ["top-k", "bar", "bars", "ranking", "breakdown"],
            requiresQueryConfiguration: true,
            isFeatured: true
        ),
        DashboardWidgetPaletteItem(
            widgetType: .pie,
            title: "Pie chart",
            subtitle: "Proportional shares of grouped additive totals",
            systemImage: "chart.pie",
            group: .chartsAndDistributions,
            keywords: ["pie", "donut", "ring", "share", "shares", "proportion", "percentage", "breakdown"],
            requiresQueryConfiguration: true,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .heatmap,
            title: "Heatmap",
            subtitle: "Group intensity or time-sliced distribution heatmap",
            systemImage: "square.grid.3x3.fill",
            group: .chartsAndDistributions,
            keywords: [
                "matrix", "density", "buckets", "intensity",
                "distribution", "latency", "time-sliced", "heatmap_mode",
            ],
            requiresQueryConfiguration: true,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .calendarHeatmap,
            title: "Calendar heatmap",
            subtitle: "Daily activity grid aligned by weekday and time zone",
            systemImage: "calendar",
            group: .chartsAndDistributions,
            keywords: [
                "calendar", "heatmap", "daily", "activity", "incidents", "weeks", "months", "time_zone", "weekday",
            ],
            requiresQueryConfiguration: true,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .histogram,
            title: "Distribution",
            subtitle: "Value distribution histogram buckets",
            systemImage: "chart.bar.doc.horizontal",
            group: .chartsAndDistributions,
            keywords: ["histogram", "buckets", "spread", "distribution", "cdf", "cumulative"],
            requiresQueryConfiguration: true,
            isFeatured: true
        ),
        DashboardWidgetPaletteItem(
            widgetType: .boxPlot,
            title: "Box plot",
            subtitle: "Compare grouped distribution quartiles and spread",
            systemImage: "slider.horizontal.below.rectangle",
            group: .chartsAndDistributions,
            keywords: [
                "box plot", "boxplot", "quartiles", "p25", "p50", "p75", "whisker", "spread", "distribution", "iqr",
            ],
            requiresQueryConfiguration: true,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .stateTimeline,
            title: "State timeline",
            subtitle: "Discrete operational states and outages across time",
            systemImage: "rectangle.split.3x1.fill",
            group: .chartsAndDistributions,
            keywords: [
                "state", "timeline", "availability", "uptime", "outage", "status", "slo", "health", "probe",
            ],
            requiresQueryConfiguration: true,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .diagram,
            title: "Diagram",
            subtitle: "Mermaid flowchart with optional live metrics",
            systemImage: "arrow.triangle.branch",
            group: .chartsAndDistributions,
            keywords: ["mermaid", "flowchart", "diagram", "topology", "graph", "architecture", "sequence", "state"],
            requiresQueryConfiguration: false,
            isFeatured: true
        ),
    ]
}

extension DashboardWidgetPaletteCatalog {
    internal static let operationalItems: [DashboardWidgetPaletteItem] = [
        DashboardWidgetPaletteItem(
            widgetType: .statusGrid,
            title: "Status grid",
            subtitle: "Fleet health tiles with freshness & thresholds",
            systemImage: "square.grid.2x2.fill",
            group: .operationalAndStreams,
            keywords: ["fleet", "hosts", "health", "status", "grid", "nodes", "freshness"],
            requiresQueryConfiguration: true,
            isFeatured: true
        ),
        DashboardWidgetPaletteItem(
            widgetType: .issueList,
            title: "Issues",
            subtitle: "Top grouped error issues list",
            systemImage: "ladybug",
            group: .operationalAndStreams,
            keywords: ["top issues", "errors", "bugs", "exceptions", "list"],
            requiresQueryConfiguration: false,
            isFeatured: true
        ),
        DashboardWidgetPaletteItem(
            widgetType: .alertList,
            title: "Alerts",
            subtitle: "Rule-by-rule alert states table",
            systemImage: "exclamationmark.triangle",
            group: .operationalAndStreams,
            keywords: ["alert rules", "firing", "pending", "list"],
            requiresQueryConfiguration: false,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .logStream,
            title: "Live logs",
            subtitle: "Real-time streaming log tail",
            systemImage: "dot.radiowaves.left.and.right",
            group: .operationalAndStreams,
            keywords: ["tail", "stream", "sse", "logs", "live"],
            requiresQueryConfiguration: false,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .transactions,
            title: "Transactions",
            subtitle: "Slowest trace spans and operations",
            systemImage: "point.3.connected.trianglepath.dotted",
            group: .operationalAndStreams,
            keywords: ["traces", "spans", "latency", "endpoints", "apm"],
            requiresQueryConfiguration: false,
            isFeatured: false
        ),
        DashboardWidgetPaletteItem(
            widgetType: .serviceGraph,
            title: "Service dependencies",
            subtitle: "Directed service call graph from traces",
            systemImage: "point.3.connected.trianglepath.dotted",
            group: .operationalAndStreams,
            keywords: ["service graph", "dependencies", "topology", "traces", "services", "edges"],
            requiresQueryConfiguration: false,
            isFeatured: true
        ),
        DashboardWidgetPaletteItem(
            widgetType: .note,
            title: "Note",
            subtitle: "Markdown runbook, table, or checklist",
            systemImage: "doc.text",
            group: .operationalAndStreams,
            keywords: [
                "markdown",
                "text",
                "runbook",
                "documentation",
                "annotation",
                "checklist",
                "table",
                "triage",
                "notes",
                "blockquote",
            ],
            requiresQueryConfiguration: false,
            isFeatured: true
        ),
    ]

    /// Featured items surfaced in collapsed palette mode before expanding all widget types.
    public static var featuredItems: [DashboardWidgetPaletteItem] {
        allItems.filter(\.isFeatured)
    }
}

extension DashboardWidgetPaletteCatalog {
    /// Returns the palette metadata entry for a recognized version-1 widget type.
    public static func item(for widgetType: DashboardWidgetType) -> DashboardWidgetPaletteItem {
        allItems.first { $0.widgetType == widgetType }
            ?? DashboardWidgetPaletteItem(
                widgetType: widgetType, title: widgetType.rawValue, subtitle: "", systemImage: "square.grid.2x2",
                group: .operationalAndStreams, keywords: [], requiresQueryConfiguration: false, isFeatured: false
            )
    }

    /// Returns matching palette items grouped in canonical category order.
    public static func groupedSections(matching searchQuery: String = "") -> [DashboardWidgetPaletteSection] {
        DashboardWidgetPaletteGroup.allCases.compactMap { group in
            let matches = allItems.filter { $0.group == group && $0.matches(searchQuery: searchQuery) }
            return matches.isEmpty ? nil : DashboardWidgetPaletteSection(group: group, items: matches)
        }
    }

    /// Resolves a concise display title for a mutable ``DashboardWidgetDraft``, matching
    /// ``DashboardWidgetDisplayTitle`` conventions.
    public static func displayTitle(for widget: DashboardWidgetDraft) -> String {
        let explicit = widget.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !explicit.isEmpty { return explicit }
        switch widget.kind {
        case .unsupported(let rawType):
            let trimmed = rawType.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? "Unknown widget" : trimmed
        case .known(let widgetType):
            let metric = widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return metric.isEmpty ? item(for: widgetType).title : metric
        }
    }
}
