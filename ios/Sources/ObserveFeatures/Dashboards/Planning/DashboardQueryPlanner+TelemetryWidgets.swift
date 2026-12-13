// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func compileNonMetricWidget(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        context: BoardContext,
        visibleLogStreamCount: inout Int
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        switch widgetType {
        case .logVolume:
            return try compileLogVolumeWidget(widget, context: context)
        case .logStream:
            return try compileLogStreamWidget(
                widget,
                context: context,
                visibleLogStreamCount: &visibleLogStreamCount
            )
        case .alertStatus:
            return try compileAlertWidget(widget, includeStatesAndLimit: false, context: context)
        case .alertList:
            return try compileAlertWidget(widget, includeStatesAndLimit: true, context: context)
        case .issueList:
            return try compileIssueListWidget(widget, context: context)
        case .transactions:
            return try compileTransactionsWidget(widget, context: context)
        case .serviceGraph:
            return try compileServiceGraphWidget(widget, context: context)
        case .sessionHealth:
            return try compileSessionHealthWidget(widget, context: context)
        case .note:
            return try compileNoteWidget(widget)
        case .stat, .meter, .timeseries, .quantileBand, .stackedArea, .bar, .pie, .heatmap, .calendarHeatmap,
            .statusGrid, .histogram, .boxPlot, .funnel, .geoMap, .stateTimeline, .treemap, .scatter, .diagram, .table:
            throw .invalidWidgetConfiguration(reason: "unexpected metric widget dispatch")
        }
    }

    internal static func compileLogExecution(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        namedQuery: DashboardNamedQuery?,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try validateLogExecutionInputs(widget: widget, widgetType: widgetType, namedQuery: namedQuery)

        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: namedQuery, context: context)
        let window = try resolveEffectiveWindow(widget: widget, namedQuery: namedQuery, context: context)
        let bucketStep = try resolveLogBucketStep(
            widget: widget,
            widgetType: widgetType,
            namedQuery: namedQuery,
            window: window,
            now: context.compiledAt
        )
        let resolvedSearch = try resolveEffectiveLogSearch(widget: widget, namedQuery: namedQuery, context: context)
        let splitFilters = try resolveLogWhereFilters(widget: widget, namedQuery: namedQuery, context: context)
        let levels = widget.levels.isEmpty ? (namedQuery?.levels ?? []) : widget.levels
        let normalizedLimit = try validateOptionalLimit(widget.limit)

        let primary = CanonicalLogRequest(
            project: resolvedProject,
            window: window,
            search: resolvedSearch,
            levels: levels,
            service: splitFilters.service,
            serverID: splitFilters.serverID,
            environment: splitFilters.environment,
            release: splitFilters.release,
            traceID: splitFilters.traceID,
            attributes: splitFilters.attributes,
            limit: normalizedLimit
        )
        let annotations = try compileAnnotations(
            for: widget, widgetType: widgetType, window: window, context: context
        )
        return try buildLogWidgetPlanState(
            LogWidgetPlanInput(
                primary: primary,
                widget: widget,
                widgetType: widgetType,
                window: window,
                bucketStep: bucketStep,
                annotations: annotations
            )
        )
    }

    private static func resolveEffectiveLogSearch(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?,
        context: BoardContext
    ) throws(DashboardPlanningError) -> String? {
        let rawSearch =
            DashboardVariableResolver.normalizeOptionalRawString(widget.search)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.search)
        return try substituteOptionalString(rawSearch, context: context)
    }

    private static func compileLogVolumeWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        let namedQuery = try resolveLogOnlyNamedQuery(widget, widgetTypeName: "log_volume", context: context)
        return try compileLogExecution(
            widget: widget,
            widgetType: .logVolume,
            namedQuery: namedQuery,
            context: context
        )
    }

    private static func compileLogStreamWidget(
        _ widget: DashboardWidget,
        context: BoardContext,
        visibleLogStreamCount: inout Int
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        let namedQuery = try resolveLogOnlyNamedQuery(widget, widgetTypeName: "log_stream", context: context)
        if let namedQuery {
            try validateNamedLogQuery(namedQuery)
            try validateOptionalDurationField(namedQuery.range, field: "range")
            try validateOptionalDurationField(namedQuery.step, field: "step")
        }

        visibleLogStreamCount += 1
        if visibleLogStreamCount > Self.maxLogStreamWidgets {
            throw .logStreamLimitExceeded(maximum: Self.maxLogStreamWidgets)
        }

        let resolvedProject = try resolveEffectiveProject(
            widget: widget,
            namedQuery: namedQuery,
            context: context
        )
        let rawSearch =
            DashboardVariableResolver.normalizeOptionalRawString(widget.search)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.search)
        let resolvedSearch = try substituteOptionalString(rawSearch, context: context)
        let splitFilters = try resolveLogWhereFilters(
            widget: widget,
            namedQuery: namedQuery,
            context: context
        )
        let levels = widget.levels.isEmpty ? (namedQuery?.levels ?? []) : widget.levels
        let normalizedLimit = try validateOptionalLimit(widget.limit)

        let streamRequest = CanonicalLogStreamRequest(
            project: resolvedProject,
            search: resolvedSearch,
            levels: levels,
            service: splitFilters.service,
            serverID: splitFilters.serverID,
            environment: splitFilters.environment,
            release: splitFilters.release,
            traceID: splitFilters.traceID,
            attributes: splitFilters.attributes,
            limit: normalizedLimit
        )
        return .executable(
            DashboardWidgetExecution(primaryRequest: .logStream(streamRequest))
        )
    }

    private static func compileAlertWidget(
        _ widget: DashboardWidget,
        includeStatesAndLimit: Bool,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        let typeName = includeStatesAndLimit ? "alert_list" : "alert_status"
        try rejectTelemetryQuerySources(widget, widgetTypeName: typeName)

        let resolvedRuleset = try substituteOptionalString(widget.ruleset, context: context)
        let normalizedLimit = includeStatesAndLimit ? try validateOptionalLimit(widget.limit) : nil
        let filter = DashboardAlertFilter(
            ruleset: resolvedRuleset,
            states: includeStatesAndLimit ? widget.states : [],
            limit: normalizedLimit
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .alerts(CanonicalAlertRequest()),
                alertFilter: filter
            )
        )
    }

    private static func compileIssueListWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try rejectTelemetryQuerySources(widget, widgetTypeName: "issue_list")

        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: nil, context: context)
        let resolvedService = try substituteOptionalString(widget.service, context: context)
        let resolvedSearch = try substituteOptionalString(widget.search, context: context)
        let normalizedLimit = try validateOptionalLimit(widget.limit)
        let effectiveOrderBy = widget.orderBy ?? .lastSeen

        // Observe's `listIssues` endpoint always sorts by `last_seen_ns DESC` before applying `limit`.
        // Keep server-side limiting for `last_seen`; for `events` and `first_seen`, fetch a bounded
        // high candidate window independent of the display limit and apply the display limit after
        // local sorting (defaulting omitted widget limits to the server's 100-item default).
        let wireLimit: Int?
        let projectionLimit: Int?
        switch effectiveOrderBy {
        case .lastSeen:
            wireLimit = normalizedLimit
            projectionLimit = normalizedLimit
        case .events, .firstSeen:
            let effectiveDisplayLimit = normalizedLimit ?? DashboardIssueProjection.defaultServerIssueLimit
            wireLimit = DashboardIssueProjection.alternateOrderCandidateLimit
            projectionLimit = effectiveDisplayLimit
        }

        let request = CanonicalIssueRequest(
            project: resolvedProject,
            status: widget.status,
            level: widget.level,
            service: resolvedService,
            search: resolvedSearch,
            limit: wireLimit
        )
        let projection = DashboardIssueProjection(orderBy: effectiveOrderBy, limit: projectionLimit)
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .issues(request),
                issueProjection: projection
            )
        )
    }

    private static func compileTransactionsWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try rejectTelemetryQuerySources(widget, widgetTypeName: "transactions")

        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: nil, context: context)
        let window = try resolveEffectiveWindow(widget: widget, namedQuery: nil, context: context)
        let resolvedService = try substituteOptionalString(widget.service, context: context)
        let resolvedOperation = try substituteOptionalString(widget.operation, context: context)
        let resolvedName = try substituteOptionalString(widget.name, context: context)
        let normalizedLimit = try validateOptionalLimit(widget.limit)

        let request = CanonicalTransactionRequest(
            project: resolvedProject,
            window: window,
            operation: resolvedOperation,
            name: resolvedName,
            service: resolvedService,
            minimumDurationMilliseconds: widget.minimumDurationMilliseconds,
            limit: normalizedLimit
        )
        return .executable(
            DashboardWidgetExecution(primaryRequest: .transactions(request))
        )
    }

    private static func compileServiceGraphWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try rejectTelemetryQuerySources(widget, widgetTypeName: "service_graph")
        try validateServiceGraphDisallowedOptions(widget)

        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: nil, context: context)?
            .trimmingCharacters(in: .whitespacesAndNewlines)
        guard let resolvedProject, !resolvedProject.isEmpty else {
            throw .invalidWidgetConfiguration(reason: "service_graph requires a widget or dashboard project")
        }

        let window = try resolveEffectiveWindow(widget: widget, namedQuery: nil, context: context)
        let normalizedLimit = try validateOptionalLimit(widget.limit)
        if let rawLimit = widget.limit, rawLimit > ServiceGraphQuery.maxLimit {
            throw .invalidNumericField(
                field: "limit",
                reason: "service_graph returns at most \(ServiceGraphQuery.maxLimit) edges"
            )
        }

        let request = CanonicalServiceGraphRequest(
            project: resolvedProject,
            window: window,
            limit: normalizedLimit
        )
        return .executable(
            DashboardWidgetExecution(primaryRequest: .serviceGraph(request))
        )
    }

    private static func compileSessionHealthWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try rejectTelemetryQuerySources(widget, widgetTypeName: "session_health")

        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: nil, context: context)
        let window = try resolveEffectiveWindow(widget: widget, namedQuery: nil, context: context)
        let resolvedRelease = try substituteOptionalString(widget.release, context: context)
        let resolvedEnvironment = try substituteOptionalString(widget.environment, context: context)

        let request = CanonicalSessionRequest(
            project: resolvedProject,
            window: window,
            release: resolvedRelease,
            environment: resolvedEnvironment
        )
        return .executable(
            DashboardWidgetExecution(primaryRequest: .sessions(request))
        )
    }

    private static func compileNoteWidget(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try rejectTelemetryQuerySources(widget, widgetTypeName: "note")
        guard let markdown = widget.markdown,
            !markdown.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        else {
            throw .invalidWidgetConfiguration(reason: "note widget requires non-empty markdown")
        }
        return .noRequest
    }
}
