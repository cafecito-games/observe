// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

internal enum MappingTestAssertions {
    static func expectMappingFailure<T>(
        type expectedType: String,
        field expectedField: String,
        _ operation: () throws -> T
    ) {
        do {
            _ = try operation()
            Issue.record("Expected MappingError for \(expectedType).\(expectedField)")
        } catch let error as ObserveError {
            guard case .mappingFailed(let mappingError) = error else {
                Issue.record("Expected .mappingFailed for \(expectedType).\(expectedField), got \(error)")
                return
            }
            #expect(mappingError.typeName == expectedType)
            #expect(mappingError.field == expectedField)
            #expect(!error.isRetryable)
            #expect(!error.requiresReenrollment)
            #expect(error.errorDescription?.contains(expectedField) == true)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }
    }

    static func jsonData(_ string: String) -> Data {
        Data(string.utf8)
    }
}

@Suite("Domain Mapping — System, Metrics, and Logs")
struct DomainMappingSystemAndMetricsTests {
    @Test("Maps health and readiness responses including ready and not ready")
    func mapsHealthAndReadiness() throws {
        let health = try ObserveWireDecoder.decodeHealth(from: MappingTestAssertions.jsonData(#"{"status":"ok"}"#))
        #expect(health == .ok)

        let readyJSON =
            #"{"status":"ready","project_usage":{"state":"ready","#
            + #""partitions_total":0,"partitions_complete":0,"elapsed_seconds":0}}"#
        let ready = try ObserveWireDecoder.decodeReadiness(
            from: MappingTestAssertions.jsonData(readyJSON),
            statusCode: 200
        )
        #expect(ready == .ready)

        let notReady = try ObserveWireDecoder.decodeReadiness(
            from: MappingTestAssertions.jsonData(
                #"{"title":"Service Unavailable","status":503,"detail":"not ready"}"#
            ),
            statusCode: 503
        )
        #expect(notReady == .notReady)
    }

    @Test("Maps ServerStats populated and empty partitions")
    func mapsServerStats() throws {
        let populated = try ObserveWireDecoder.decodeServerStats(
            from: MappingTestAssertions.jsonData(SystemMetricsFixtures.populatedStatsJSON)
        )
        #expect(populated.uptimeSeconds == 3_600)
        #expect(populated.seriesCount == 42)
        #expect(populated.partitions.count == 1)
        #expect(populated.partitions[0].day == "2026-12-07")
        #expect(populated.partitions[0].isSealed)
        #expect(!populated.partitions[0].isArchived)

        let empty = try ObserveWireDecoder.decodeServerStats(
            from: MappingTestAssertions.jsonData(SystemMetricsFixtures.emptyStatsJSON)
        )
        #expect(empty.partitions.isEmpty)
    }

    @Test("Rejects ServerStats and PartitionInfo mapping errors naming the offending field")
    func rejectsInvalidServerStats() {
        MappingTestAssertions.expectMappingFailure(type: "ServerStats", field: "queue_depth") {
            try ObserveWireDecoder.decodeServerStats(
                from: MappingTestAssertions.jsonData(SystemMetricsFixtures.negativeQueueStatsJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "PartitionInfo", field: "day") {
            try ObserveWireDecoder.decodeServerStats(
                from: MappingTestAssertions.jsonData(SystemMetricsFixtures.blankPartitionDayStatsJSON)
            )
        }
    }

    @Test("Maps projects for populated, absent, null allowed_origins, empty list, and blank slug failure")
    func mapsProjects() throws {
        let projects = try ObserveWireDecoder.decodeProjects(
            from: MappingTestAssertions.jsonData(SystemMetricsFixtures.projectsJSON)
        )
        #expect(projects.count == 3)
        #expect(projects[0].allowedOrigins == ["https://uzir.gg"])
        #expect(projects[1].allowedOrigins.isEmpty)
        #expect(projects[2].allowedOrigins.isEmpty)

        let empty = try ObserveWireDecoder.decodeProjects(from: MappingTestAssertions.jsonData(#"{"projects":[]}"#))
        #expect(empty.isEmpty)

        let withSystemJSON = """
            {
              "projects": [
                {"id":"1","slug":"game-server","strip_ip":true,"github_configured":false},
                {"id":"0","slug":"observe","system":true,"strip_ip":true,"github_configured":false}
              ]
            }
            """
        let withSystem = try ObserveWireDecoder.decodeProjects(
            from: MappingTestAssertions.jsonData(withSystemJSON)
        )
        #expect(withSystem.count == 2)
        #expect(!withSystem[0].system)
        #expect(withSystem[1].system)
        #expect(withSystem[1].slug == "observe")

        MappingTestAssertions.expectMappingFailure(type: "ProjectSummary", field: "slug") {
            try ObserveWireDecoder.decodeProjects(
                from: MappingTestAssertions.jsonData(
                    #"{"projects":[{"id":"1","slug":"","strip_ip":true,"github_configured":false}]}"#
                )
            )
        }
    }

    @Test("Maps metric names for populated, absent/null optionals, empty list, and negative series failure")
    func mapsMetricNames() throws {
        let names = try ObserveWireDecoder.decodeMetricNames(
            from: MappingTestAssertions.jsonData(SystemMetricsFixtures.metricNamesJSON)
        )
        #expect(names.count == 3)
        #expect(names[0].type == .distribution)
        #expect(names[0].unit == "millisecond")
        #expect(names[0].seriesCount == 4)
        #expect(names[0].attributes["region"] == ["us-ord", "eu-fra"])
        #expect(names[1].unit == nil)
        #expect(names[1].attributes.isEmpty)
        #expect(names[2].unit == nil)
        #expect(names[2].attributes.isEmpty)

        let empty = try ObserveWireDecoder.decodeMetricNames(from: MappingTestAssertions.jsonData(#"{"metrics":[]}"#))
        #expect(empty.isEmpty)

        MappingTestAssertions.expectMappingFailure(type: "MetricNameInfo", field: "series") {
            try ObserveWireDecoder.decodeMetricNames(
                from: MappingTestAssertions.jsonData(
                    #"{"metrics":[{"project_id":"1","name":"m","type":"gauge","series":-2}]}"#
                )
            )
        }
    }

    @Test("Maps MetricQueryResult with RFC 3339 nano timestamps, null optionals, and validation errors")
    func mapsMetricQueryResult() throws {
        let populated = try ObserveWireDecoder.decodeMetricQueryResult(
            from: MappingTestAssertions.jsonData(SystemMetricsFixtures.metricQueryJSON)
        )
        #expect(populated.name == "game.tick.duration_ms")
        #expect(populated.step == 60)
        #expect(populated.series.count == 2)
        #expect(populated.series[0].labels == ["server_id": "node-1"])
        #expect(populated.series[0].points[0].value(for: .p99) == 48.2)
        #expect(populated.series[0].points[0].count == 100)
        #expect(populated.series[0].summary["p99"] == 48.2)
        #expect(populated.series[1].unit == nil)
        #expect(populated.series[1].labels.isEmpty)
        #expect(populated.series[1].points.isEmpty)
        #expect(populated.series[1].summary.isEmpty)

        MappingTestAssertions.expectMappingFailure(type: "MetricQueryResult", field: "step") {
            try ObserveWireDecoder.decodeMetricQueryResult(
                from: MappingTestAssertions.jsonData(SystemMetricsFixtures.zeroStepMetricQueryJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricQueryResult", field: "to") {
            try ObserveWireDecoder.decodeMetricQueryResult(
                from: MappingTestAssertions.jsonData(SystemMetricsFixtures.reversedRangeMetricQueryJSON)
            )
        }
    }

    @Test("Maps LogPage and LogRecord handling omitted zero-value levels, null optionals, and errors")
    func mapsLogPageAndRecords() throws {
        let page = try ObserveWireDecoder.decodeLogPage(
            from: MappingTestAssertions.jsonData(SystemMetricsFixtures.logPageJSON)
        )
        #expect(page.hasMore)
        #expect(page.nextCursor == "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6MTAxfQ")
        #expect(page.logs.count == 3)
        #expect(page.logs[0].recordID == 101)
        #expect(page.logs[0].level == .warn)
        #expect(page.logs[0].attributes["tick"] == .integer(9001))
        #expect(page.logs[0].attributes["overrun"] == .bool(true))
        #expect(page.logs[0].attributes["note"] == .null)
        #expect(page.logs[1].recordID == nil)
        #expect(page.logs[1].level == .error)
        #expect(page.logs[1].service == nil)
        #expect(page.logs[1].attributes.isEmpty)
        #expect(page.logs[2].recordID == nil)
        #expect(page.logs[2].level == .info)

        let emptyPage = try ObserveWireDecoder.decodeLogPage(
            from: MappingTestAssertions.jsonData(#"{"logs":[],"next_cursor":null,"has_more":false}"#)
        )
        #expect(emptyPage.logs.isEmpty)
        #expect(emptyPage.nextCursor == nil)
        #expect(!emptyPage.hasMore)
        let blankCursorPage = try ObserveWireDecoder.decodeLogPage(
            from: MappingTestAssertions.jsonData(#"{"logs":[],"next_cursor":"   ","has_more":false}"#)
        )
        #expect(blankCursorPage.nextCursor == nil)
        #expect(!blankCursorPage.hasMore)
    }

    @Test("Rejects invalid LogRecord levels, negative severities, and missing or blank cursors when has_more is true")
    func rejectsInvalidLogs() {
        MappingTestAssertions.expectMappingFailure(type: "LogRecord", field: "level") {
            try ObserveWireDecoder.decodeLogRecord(
                from: MappingTestAssertions.jsonData(SystemMetricsFixtures.invalidLogLevelJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "LogRecord", field: "severity") {
            try ObserveWireDecoder.decodeLogRecord(
                from: MappingTestAssertions.jsonData(SystemMetricsFixtures.negativeLogSeverityJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "LogPage", field: "next_cursor") {
            try ObserveWireDecoder.decodeLogPage(
                from: MappingTestAssertions.jsonData(#"{"logs":[],"has_more":true}"#)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "LogPage", field: "next_cursor") {
            try ObserveWireDecoder.decodeLogPage(
                from: MappingTestAssertions.jsonData(#"{"logs":[],"next_cursor":"   ","has_more":true}"#)
            )
        }
    }
}

private enum SystemMetricsFixtures {
    static let populatedStatsJSON = """
        {
          "uptime_seconds": 3600, "envelopes_accepted": 120, "envelopes_rejected": 2,
          "metrics_ingested": 500, "logs_ingested": 300, "events_ingested": 15,
          "attachments_stored": 4, "feedback_ingested": 3, "transactions_stored": 20,
          "sessions_ingested": 40, "sdk_discarded_events": 1, "unknown_items": 0,
          "dropped_on_backpressure": 0, "queue_depth": 5, "ingest_inflight_bytes": 2048,
          "ingest_queued_bytes": 1024, "series_count": 42, "total_disk_bytes": 1048576,
          "partitions": [
            {"day": "2026-12-07", "path": "/var/lib/observe/2026-12-07.db",
             "size_bytes": 65536, "sealed": true, "archived": false}
          ]
        }
        """

    static let emptyStatsJSON = """
        {
          "uptime_seconds": 0, "envelopes_accepted": 0, "envelopes_rejected": 0,
          "metrics_ingested": 0, "logs_ingested": 0, "events_ingested": 0,
          "attachments_stored": 0, "feedback_ingested": 0, "transactions_stored": 0,
          "sessions_ingested": 0, "sdk_discarded_events": 0, "unknown_items": 0,
          "dropped_on_backpressure": 0, "queue_depth": 0, "ingest_inflight_bytes": 0,
          "ingest_queued_bytes": 0, "series_count": 0, "total_disk_bytes": 0, "partitions": []
        }
        """

    static let negativeQueueStatsJSON = """
        {
          "uptime_seconds": 10, "envelopes_accepted": 0, "envelopes_rejected": 0,
          "metrics_ingested": 0, "logs_ingested": 0, "events_ingested": 0,
          "attachments_stored": 0, "feedback_ingested": 0, "transactions_stored": 0,
          "sessions_ingested": 0, "sdk_discarded_events": 0, "unknown_items": 0,
          "dropped_on_backpressure": 0, "queue_depth": -1, "ingest_inflight_bytes": 0,
          "ingest_queued_bytes": 0, "series_count": 0, "total_disk_bytes": 0, "partitions": []
        }
        """

    static let blankPartitionDayStatsJSON = """
        {
          "uptime_seconds": 10, "envelopes_accepted": 0, "envelopes_rejected": 0,
          "metrics_ingested": 0, "logs_ingested": 0, "events_ingested": 0,
          "attachments_stored": 0, "feedback_ingested": 0, "transactions_stored": 0,
          "sessions_ingested": 0, "sdk_discarded_events": 0, "unknown_items": 0,
          "dropped_on_backpressure": 0, "queue_depth": 0, "ingest_inflight_bytes": 0,
          "ingest_queued_bytes": 0, "series_count": 0, "total_disk_bytes": 0,
          "partitions": [{"day": " ", "path": "/tmp/a.db", "size_bytes": 1, "sealed": false, "archived": false}]
        }
        """

    static let projectsJSON = """
        {
          "projects": [
            {
              "id": "1", "slug": "game-server", "strip_ip": true,
              "allowed_origins": ["https://uzir.gg"], "github_configured": true,
              "github_repo": "cafecito-games/game-server"
            },
            {"id": "2", "slug": "game-client", "strip_ip": false, "github_configured": false},
            {"id": "3", "slug": "tools", "strip_ip": true, "allowed_origins": null, "github_configured": false}
          ]
        }
        """

    static let metricNamesJSON = """
        {
          "metrics": [
            {
              "project_id": "1", "name": "game.tick.duration_ms", "type": "distribution",
              "unit": "millisecond", "series": 4,
              "attributes": {"service": ["gameserver"], "region": ["us-ord", "eu-fra"]}
            },
            {"project_id": "1", "name": "game.players", "type": "gauge", "series": 1},
            {"project_id": "1", "name": "game.chat.messages", "type": "counter",
             "unit": null, "series": 0, "attributes": null}
          ]
        }
        """

    static let metricQueryJSON = """
        {
          "name": "game.tick.duration_ms",
          "from": "2026-12-07T11:00:00.123456789Z",
          "to": "2026-12-07T12:00:00Z",
          "step": 60000000000,
          "resolution": 60000000000,
          "series": [
            {
              "name": "game.tick.duration_ms", "type": "distribution", "unit": "millisecond",
              "labels": {"server_id": "node-1"},
              "points": [
                {"timestamp": "2026-12-07T11:01:00.5Z", "values": {"p50": 12.5, "p99": 48.2}, "count": 100}
              ],
              "summary": {"p99": 48.2}
            },
            {
              "name": "game.tick.duration_ms", "type": "distribution",
              "unit": null, "labels": null, "points": [], "summary": null
            }
          ]
        }
        """

    static let zeroStepMetricQueryJSON = """
        {"name":"tick","from":"2026-12-07T11:00:00Z","to":"2026-12-07T12:00:00Z",
         "step":0,"resolution":60000000000,"series":[]}
        """

    static let reversedRangeMetricQueryJSON = """
        {"name":"tick","from":"2026-12-07T12:00:00Z","to":"2026-12-07T11:00:00Z",
         "step":10000000000,"resolution":10000000000,"series":[]}
        """

    static let logPageJSON = """
        {
          "logs": [
            {
              "id": 101, "timestamp": "2026-12-07T12:00:00.000123456Z", "project_id": "1",
              "level": "warning", "severity": 13, "service": "gameserver", "server_id": "node-1",
              "environment": "production", "release": "1.4.2", "trace_id": "trace-abc",
              "span_id": "span-1", "body": "slow tick",
              "attributes": {"tick": 9001, "overrun": true, "duration_ms": 51.4, "note": null}
            },
            {
              "timestamp": "2026-12-07T12:00:01Z", "project_id": "1",
              "level": "", "severity": 17, "service": null, "attributes": null,
              "body": "derived error from severity"
            },
            {
              "id": 0, "timestamp": "2026-12-07T12:00:02Z", "project_id": "1",
              "level": "", "severity": 0, "body": "zero value level defaults to info"
            }
          ],
          "next_cursor": "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6MTAxfQ",
          "has_more": true
        }
        """

    static let invalidLogLevelJSON = """
        {"timestamp":"2026-12-07T12:00:00Z","project_id":"1","level":"banana","severity":9,"body":"x"}
        """

    static let negativeLogSeverityJSON = """
        {"timestamp":"2026-12-07T12:00:00Z","project_id":"1","level":"info","severity":-5,"body":"x"}
        """
}
