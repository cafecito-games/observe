// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Contract Fixtures Decoding")
struct ContractFixturesTests {
    @Test("Committed legacy fixtures load and decode through the backward-compatibility path")
    func decodeLegacyFixtures() throws {
        for name in ObserveContractFixtures.legacyFixtureNames {
            let data = try ObserveContractFixtures.rawData(named: name, variant: .legacy)
            #expect(!data.isEmpty, "Legacy fixture '\(name)' must be non-empty JSON")
        }

        let legacyPagedLogs = try ObserveContractFixtures.legacyPagedLogs()
        #expect(legacyPagedLogs.nextCursor == "1796743514202888000")
        #expect(legacyPagedLogs.hasMore)
        #expect(legacyPagedLogs.logs.count == 1)
    }

    @Test("All committed populated fixture files load and decode alerts, issues, events, and logs")
    func decodePopulatedTriageAndLogFixtures() throws {
        for name in ObserveContractFixtures.populatedFixtureNames {
            let data = try ObserveContractFixtures.rawData(named: name, variant: .populated)
            #expect(!data.isEmpty, "Populated fixture '\(name)' must be non-empty JSON")
        }

        let alerts = try ObserveContractFixtures.populatedAlerts()
        #expect(alerts.states.count == 2)
        #expect(alerts.firingCount == 1)
        #expect(alerts.healthyCount == 1)
        #expect(!alerts.history.isEmpty)
        let firing = alerts.states.first(where: { $0.status == .firing })
        #expect(firing?.ruleID == "slow-tick-p99")
        #expect(firing?.severity == .critical)
        #expect(firing?.groupKey == "server_id=node-1")

        let issues = try ObserveContractFixtures.populatedIssues()
        #expect(!issues.isEmpty)
        #expect(issues[0].status == .unresolved)
        #expect(issues[0].level == .error)

        let issueDetail = try ObserveContractFixtures.populatedIssueDetail()
        #expect(issueDetail.issue.status == .unresolved)
        #expect(!issueDetail.events.isEmpty)
        #expect(!issueDetail.events[0].exceptions.isEmpty)
        #expect(!issueDetail.events[0].stackFrames.isEmpty)

        let patchedIssue = try ObserveContractFixtures.populatedPatchedIssue()
        #expect(patchedIssue.status == .resolved)
        #expect(patchedIssue.groupID == issueDetail.issue.groupID)

        let godotEvent = try ObserveContractFixtures.populatedEvent()
        #expect(godotEvent.attachments.count == 2)
        #expect(godotEvent.attachments.contains(where: { $0.filename == "event.minidump" }))

        let simpleEvent = try ObserveContractFixtures.populatedSimpleEvent()
        #expect(simpleEvent.attachments.isEmpty)

        let logs = try ObserveContractFixtures.populatedLogs()
        #expect(logs.logs.count == 2)
        #expect(!logs.hasMore)
        #expect(logs.logs.allSatisfy { $0.service == "gameserver" })

        let pagedLogs = try ObserveContractFixtures.populatedPagedLogs()
        #expect(pagedLogs.logs.count == 1)
        #expect(pagedLogs.hasMore)
        #expect(pagedLogs.nextCursor != nil)

        let logFacets = try ObserveContractFixtures.populatedLogFacets()
        #expect(logFacets.matchingLogs == 2)
        #expect(!logFacets.fields.isEmpty)
        #expect(logFacets.promotedFields.map(\.key) == ["service", "environment", "server_id", "release"])
        #expect(logFacets.field(for: .promoted(.service))?.values.first?.value == "gameserver")
        #expect(logFacets.field(for: .attribute("region"))?.values.first?.value == "eu")
    }

    @Test("Populated metrics, traces, sessions, feedback, system, and enrollment fixtures decode cleanly")
    func decodePopulatedMetricsTracesSystemAndEnrollmentFixtures() throws {
        let metricNames = try ObserveContractFixtures.populatedMetricNames()
        let tickMetric = metricNames.first(where: { $0.name == "game.tick.duration_ms" })
        #expect(tickMetric?.type == .distribution)
        #expect(tickMetric?.unit == "millisecond")

        let metricQuery = try ObserveContractFixtures.populatedMetricQueryResult()
        #expect(metricQuery.name == "game.tick.duration_ms")
        #expect(metricQuery.step == 60)
        #expect(metricQuery.series.count == 1)
        #expect(metricQuery.series[0].points[0].value(for: .p99) != nil)

        let groupedMetricQuery = try ObserveContractFixtures.populatedGroupedMetricQueryResult()
        #expect(groupedMetricQuery.series.count == 2)
        #expect(groupedMetricQuery.series[0].labels["system"] == "physics")
        #expect(groupedMetricQuery.series[1].labels["system"] == "ai")

        let transactions = try ObserveContractFixtures.populatedTransactions()
        #expect(transactions.count == 1)
        #expect(transactions[0].name == "world.tick")
        #expect(transactions[0].spanCount > 0)

        let trace = try ObserveContractFixtures.populatedTrace()
        #expect(!trace.transactions.isEmpty)
        #expect(!trace.logs.isEmpty)
        #expect(!trace.events.isEmpty)
        #expect(trace.allSpans.count >= 2)
        #expect(trace.services.contains("gameserver"))
        #expect(trace.totalDuration != nil)

        let sessions = try ObserveContractFixtures.populatedSessions()
        #expect(sessions.count == 1)
        #expect(sessions[0].total == 4)
        #expect(sessions[0].crashed == 1)
        #expect(sessions[0].crashFreeRate == 0.75)

        let feedback = try ObserveContractFixtures.populatedFeedback()
        #expect(feedback.count == 1)
        #expect(feedback[0].message.contains("fountain"))

        #expect(try ObserveContractFixtures.populatedHealth() == .ok)
        #expect(try ObserveContractFixtures.populatedReadiness() == .ready)
        let stats = try ObserveContractFixtures.populatedServerStats()
        #expect(stats.metricsIngested >= 105)
        #expect(!stats.partitions.isEmpty)

        let projects = try ObserveContractFixtures.populatedProjects()
        #expect(projects.count == 3)
        #expect(projects[0].allowedOrigins == ["https://example.com"])
        #expect(projects[1].allowedOrigins.isEmpty)
        #expect(projects[2].slug == "observe" && projects[2].system)

        let claim = try ObserveContractFixtures.populatedEnrollmentClaim()
        #expect(claim.token.hasPrefix("obs_dev_"))
        #expect(claim.grants == DeviceGrant.knownGrants)

        let devices = try ObserveContractFixtures.populatedEnrolledDevices()
        #expect(devices.count == 1)
        #expect(devices[0].id == claim.deviceID)
    }

    @Test("Populated batch metrics and distribution contract fixtures decode cleanly")
    func decodePopulatedBatchAndDistributionFixtures() throws {
        let batchMetrics = try ObserveContractFixtures.populatedBatchMetricsResult()
        #expect(batchMetrics.step == 60)
        #expect(batchMetrics.formulas.count == 2)
        #expect(batchMetrics.formula(named: "errors_per_player")?.output == .series)
        #expect(batchMetrics.formula(named: "errors_per_player")?.series.first?.points.count == 1)
        let scalarFormula = try #require(batchMetrics.formula(named: "error_ratio"))
        #expect(scalarFormula.output == .scalar)
        #expect(scalarFormula.previousFrom != nil)
        #expect(scalarFormula.previousTo != nil)
        #expect(scalarFormula.series.first?.value != nil)
        #expect(scalarFormula.series.first?.previousValue == nil)
        #expect(batchMetrics.queries?.count == 2)
        #expect(batchMetrics.query(named: "errors")?.series.first?.points.first?.value == 1)
        #expect(batchMetrics.query(named: "players")?.series.first?.points.first?.value == 142)

        let groupedBatchMetrics = try ObserveContractFixtures.populatedGroupedBatchMetricsResult()
        #expect(groupedBatchMetrics.queries == nil)
        #expect(groupedBatchMetrics.formula(named: "system_share")?.series.count == 2)
        #expect(groupedBatchMetrics.formula(named: "system_share")?.series[0].labels["system"] == "physics")

        let distribution = try ObserveContractFixtures.populatedMetricDistributionResult()
        #expect(distribution.name == "game.tick.duration_ms")
        #expect(distribution.series.count == 1)
        #expect(distribution.series[0].type == .distribution)
        #expect(distribution.series[0].unit == "millisecond")
        #expect(distribution.series[0].count == 100)
        #expect(distribution.series[0].min == 0.5)
        #expect(distribution.series[0].max == 50)
        #expect(distribution.series[0].relativeAccuracy == 0.01)
        #expect(!distribution.series[0].buckets.isEmpty)

        let groupedDistribution = try ObserveContractFixtures.populatedGroupedMetricDistributionResult()
        #expect(groupedDistribution.name == "game.tick.system_ms")
        #expect(groupedDistribution.series.count == 2)
        #expect(groupedDistribution.series[0].labels["system"] == "ai")
        #expect(groupedDistribution.series[1].labels["system"] == "physics")

        let slicedDistribution = try ObserveContractFixtures.populatedSlicedMetricDistributionResult()
        #expect(slicedDistribution.name == "latency")
        #expect(slicedDistribution.stepSeconds == 10)
        #expect(slicedDistribution.boundaries?.count == 33)
        #expect(slicedDistribution.series.count == 1)
        #expect(slicedDistribution.series[0].slices?.count == 2)
        #expect(slicedDistribution.series[0].slices?[0].count == 2)
        #expect(slicedDistribution.series[0].slices?[1].isMissing == true)
    }

    @Test("Populated trace summary and trace facet contract fixtures decode cleanly")
    func decodePopulatedTraceSummariesAndFacets() throws {
        let traces = try ObserveContractFixtures.populatedTraces()
        #expect(traces.traces.count == 1)
        #expect(!traces.hasMore)
        #expect(traces.nextCursor == nil)
        #expect(traces.traces[0].name == "world.tick")
        #expect(traces.traces[0].services == ["gameserver"])
        #expect(traces.traces[0].spanCount == 1)
        #expect(traces.traces[0].transactionCount == 1)
        #expect(traces.traces[0].errorCount == 0)

        let traceFacets = try ObserveContractFixtures.populatedTraceFacets()
        #expect(traceFacets.matchingTraces == 1)
        #expect(!traceFacets.fieldsTruncated)
        #expect(traceFacets.promotedField(.service)?.values.first?.value == "gameserver")
        #expect(traceFacets.promotedField(.environment)?.values.first?.value == "production")
        #expect(traceFacets.promotedField(.operation)?.values.first?.value == "game.tick")
        #expect(traceFacets.promotedField(.outcome)?.values.first?.value == "ok")
        #expect(traceFacets.tagField(key: "service")?.values.first?.value == "gameserver")
    }

    @Test("Every committed empty fixture loads from Bundle.module and decodes cleanly without optionality bugs")
    func decodeAllEmptyFixtures() throws {
        for name in ObserveContractFixtures.emptyFixtureNames {
            let data = try ObserveContractFixtures.rawData(named: name, variant: .empty)
            #expect(!data.isEmpty, "Empty fixture '\(name)' must be valid non-empty JSON")
        }

        #expect(try ObserveContractFixtures.emptyHealth() == .ok)
        #expect(try ObserveContractFixtures.emptyReadiness() == .ready)

        let stats = try ObserveContractFixtures.emptyServerStats()
        #expect(stats.metricsIngested == 0)
        #expect(stats.partitions.isEmpty)

        #expect(try ObserveContractFixtures.emptyProjects().isEmpty)
        #expect(try ObserveContractFixtures.emptyMetricNames().isEmpty)
        #expect(try ObserveContractFixtures.emptyMetricQueryResult().series.isEmpty)

        let emptyBatch = try ObserveContractFixtures.emptyBatchMetricsResult()
        #expect(emptyBatch.step == 60)
        #expect(emptyBatch.formulas.count == 1)
        #expect(emptyBatch.formulas[0].series.isEmpty)
        #expect(emptyBatch.queries == nil)

        let emptyDistribution = try ObserveContractFixtures.emptyMetricDistributionResult()
        #expect(emptyDistribution.name == "game.tick.duration_ms")
        #expect(emptyDistribution.series.isEmpty)

        let emptySlicedDistribution = try ObserveContractFixtures.emptySlicedMetricDistributionResult()
        #expect(emptySlicedDistribution.name == "latency")
        #expect(emptySlicedDistribution.stepSeconds == 10)
        #expect(emptySlicedDistribution.boundaries == nil)
        #expect(emptySlicedDistribution.series.isEmpty)

        let emptyLogs = try ObserveContractFixtures.emptyLogs()
        #expect(emptyLogs.logs.isEmpty)
        #expect(!emptyLogs.hasMore)
        #expect(emptyLogs.nextCursor == nil)

        let emptyLogFacets = try ObserveContractFixtures.emptyLogFacets()
        #expect(emptyLogFacets.matchingLogs == 0)
        #expect(emptyLogFacets.fields.isEmpty)
        #expect(!emptyLogFacets.fieldsTruncated)

        #expect(try ObserveContractFixtures.emptyIssues().isEmpty)
        #expect(try ObserveContractFixtures.emptyFeedback().isEmpty)
        #expect(try ObserveContractFixtures.emptyTransactions().isEmpty)

        let emptyTraces = try ObserveContractFixtures.emptyTraces()
        #expect(emptyTraces.traces.isEmpty)
        #expect(!emptyTraces.hasMore)
        #expect(emptyTraces.nextCursor == nil)

        let emptyTraceFacets = try ObserveContractFixtures.emptyTraceFacets()
        #expect(emptyTraceFacets.matchingTraces == 0)
        #expect(emptyTraceFacets.fields.isEmpty)
        #expect(!emptyTraceFacets.fieldsTruncated)

        #expect(try ObserveContractFixtures.emptySessions().isEmpty)

        let emptyAlerts = try ObserveContractFixtures.emptyAlerts()
        #expect(emptyAlerts.states.isEmpty)
        #expect(emptyAlerts.history.isEmpty)

        #expect(try ObserveContractFixtures.emptyEnrolledDevices().isEmpty)
    }
}

extension ContractFixturesTests {
    @Test("Loading a missing fixture throws ContractFixtureError.missingResource")
    func missingFixtureThrowsTypedError() {
        #expect(throws: ContractFixtureError.missingResource(name: "does_not_exist", variant: .populated)) {
            _ = try ObserveContractFixtures.rawData(named: "does_not_exist", variant: .populated)
        }
    }

    @Test("All committed dashboard contract fixtures load and decode expected states")
    func decodeDashboardFixtures() throws {
        for name in ObserveContractFixtures.dashboardFixtureNames {
            let data = try ObserveContractFixtures.rawDashboardData(named: name)
            #expect(!data.isEmpty, "Dashboard fixture '\(name)' must be non-empty JSON")
        }

        let summaries = try ObserveContractFixtures.populatedDashboardSummaries()
        #expect(summaries.count == 2)
        #expect(try ObserveContractFixtures.emptyDashboardSummaries().isEmpty)

        let complete = try ObserveContractFixtures.populatedDashboardRecord()
        #expect(complete.name == "checkout-health")
        #expect(complete.document.widgetCount == 19)

        let tableRecord = try ObserveContractFixtures.dashboardRecordWithTable()
        #expect(tableRecord.name == "service-health-table")
        #expect(tableRecord.document.sections[0].rows[0].widgets[0].kind == .known(.table))

        let unknownFields = try ObserveContractFixtures.dashboardRecordWithUnknownFields()
        #expect(!unknownFields.document.unknownFields.isEmpty)

        let unknownWidget = try ObserveContractFixtures.dashboardRecordWithUnknownWidgetType()
        #expect(unknownWidget.document.sections[0].rows[0].widgets[1].rawType == "service_topology")

        let boxPlotSuccess = try ObserveContractFixtures.boxPlotSuccessDistributionResult()
        #expect(boxPlotSuccess.name == "api.latency")
        #expect(boxPlotSuccess.series.count == 3)
        #expect(boxPlotSuccess.series.allSatisfy { $0.hasValidMonotoneQuartiles })

        let boxPlotEmpty = try ObserveContractFixtures.boxPlotEmptyDistributionResult()
        #expect(boxPlotEmpty.name == "api.latency")
        #expect(boxPlotEmpty.series.isEmpty)

        let boxPlotErrorData = try ObserveContractFixtures.rawBoxPlotErrorData()
        #expect(!boxPlotErrorData.isEmpty)
    }
}

extension ContractFixturesTests {
    @Test("Committed populated and empty service_graph fixtures decode cleanly")
    func decodeServiceGraphFixtures() throws {
        let populated = try ObserveContractFixtures.populatedServiceGraph()
        #expect(populated.projectID == "1" && populated.edges.count == 2)
        #expect(populated.edges[0].source == "A" && populated.edges[0].target == "B")
        #expect(populated.edges[1].source == "B" && populated.edges[1].target == "A")
        #expect(populated.edges[0].id != populated.edges[1].id)
        #expect(populated.edges[0].errorFraction == 0.5 && populated.edges[0].p95Milliseconds == 50)
        #expect(populated.edges[1].errorFraction == nil && populated.edges[1].p95Milliseconds == nil)
        #expect(populated.samplingUnknown && !populated.truncated && populated.coverage.scannedSpans == 13)

        let empty = try ObserveContractFixtures.emptyServiceGraph()
        #expect(empty.projectID == "1" && empty.edges.isEmpty && empty.coverage.scannedSpans == 0)
    }
}
