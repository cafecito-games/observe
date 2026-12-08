// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("Domain Mapping — Issues, Events, Feedback, and Traces")
struct DomainMappingIssuesAndTracesTests {
    @Test("Maps IssueDetail, EventRecord stack frames, attachments, and absent/null optionals")
    func mapsIssueDetailAndEvents() throws {
        let detail = try ObserveWireDecoder.decodeIssueDetail(
            from: MappingTestAssertions.jsonData(IssuesAndTracesFixtures.populatedIssueDetailJSON)
        )
        #expect(detail.issue.status == .unresolved)
        #expect(detail.issue.level == .error)
        #expect(detail.issue.lastEnvironment == "production")
        #expect(detail.events.count == 1)

        let event = detail.events[0]
        #expect(event.level == .error)
        #expect(event.exceptions.count == 1)
        #expect(event.stackFrames.count == 1)
        #expect(event.stackFrames[0].function == "Step")
        #expect(event.stackFrames[0].lineNumber == 142)
        #expect(event.stackFrames[0].isInApp)
        #expect(event.attachments.count == 1)
        #expect(event.attachments[0].contentType == "application/octet-stream")

        let minimal = try ObserveWireDecoder.decodeIssueDetail(
            from: MappingTestAssertions.jsonData(IssuesAndTracesFixtures.minimalIssueDetailJSON)
        )
        #expect(minimal.issue.level == .warning)
        #expect(minimal.issue.culprit == nil)
        #expect(minimal.events.isEmpty)
    }

    @Test("Rejects invalid IssueGroup timestamps and malformed EventRecord exception payloads")
    func rejectsInvalidIssuesAndEvents() {
        MappingTestAssertions.expectMappingFailure(type: "IssueGroup", field: "last_seen") {
            try ObserveWireDecoder.decodeIssueGroup(
                from: MappingTestAssertions.jsonData(IssuesAndTracesFixtures.reversedIssueDatesJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "EventRecord", field: "payload.exception.values") {
            try ObserveWireDecoder.decodeEvent(
                from: MappingTestAssertions.jsonData(IssuesAndTracesFixtures.malformedExceptionEventJSON)
            )
        }
    }

    @Test("Maps FeedbackRecord for populated, absent/null optionals, empty list, and blank id failure")
    func mapsFeedback() throws {
        let records = try ObserveWireDecoder.decodeFeedback(
            from: MappingTestAssertions.jsonData(IssuesAndTracesFixtures.feedbackJSON)
        )
        #expect(records.count == 2)
        #expect(records[0].associatedEventID == "evt_1")
        #expect(records[0].payload["scene"] == .string("Town Square"))
        #expect(records[1].name == nil)
        #expect(records[1].payload.isEmpty)

        let empty = try ObserveWireDecoder.decodeFeedback(from: MappingTestAssertions.jsonData(#"{"feedback":[]}"#))
        #expect(empty.isEmpty)

        MappingTestAssertions.expectMappingFailure(type: "FeedbackRecord", field: "id") {
            try ObserveWireDecoder.decodeFeedback(
                from: MappingTestAssertions.jsonData(
                    #"{"feedback":[{"id":"","project_id":"2","timestamp":"2026-12-07T12:00:00Z","message":"hi"}]}"#
                )
            )
        }
    }

    @Test("Maps TraceBundle, transactions, and nested spans with parentage, errors, and correlated logs")
    func mapsTraceBundleAndSpans() throws {
        let bundle = try ObserveWireDecoder.decodeTraceBundle(
            from: MappingTestAssertions.jsonData(IssuesAndTracesFixtures.traceBundleJSON)
        )
        #expect(bundle.traceID == "0123456789abcdef0123456789abcdef")
        #expect(bundle.transactions.count == 1)
        #expect(bundle.transactions[0].parentSpanID == "gateway_span")
        #expect(bundle.transactions[0].status == .ok)
        #expect(!bundle.transactions[0].isError)
        #expect(bundle.transactions[0].spans.count == 2)
        #expect(bundle.transactions[0].spans[0].parentSpanID == "root_span")
        #expect(bundle.transactions[0].spans[0].service == "gameserver")
        #expect(bundle.transactions[0].spans[0].attributes["bodies"] == .integer(420))
        #expect(bundle.transactions[0].spans[1].status == .deadlineExceeded)
        #expect(bundle.transactions[0].spans[1].isError)
        #expect(bundle.transactions[0].spans[1].service == "postgres")
        #expect(bundle.allSpans.count == 3)
        #expect(bundle.services == ["gameserver", "postgres"])
        #expect(bundle.logs.count == 1)
        #expect(bundle.events.isEmpty)

        let emptyBundle = try ObserveWireDecoder.decodeTraceBundle(
            from: MappingTestAssertions.jsonData(#"{"trace_id":"empty","transactions":[],"logs":[],"events":[]}"#)
        )
        #expect(emptyBundle.allSpans.isEmpty)
        #expect(emptyBundle.services.isEmpty)
        #expect(emptyBundle.totalDuration == nil)
    }

    @Test("Rejects invalid TransactionRecord duration and malformed nested span fields")
    func rejectsInvalidTransactionsAndSpans() {
        MappingTestAssertions.expectMappingFailure(type: "TraceSpan", field: "payload.spans[0].span_id") {
            try ObserveWireDecoder.decodeTransactions(
                from: MappingTestAssertions.jsonData(IssuesAndTracesFixtures.blankSpanIDTransactionJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "TransactionRecord", field: "duration_ms") {
            try ObserveWireDecoder.decodeTransactions(
                from: MappingTestAssertions.jsonData(IssuesAndTracesFixtures.negativeDurationTransactionJSON)
            )
        }
    }

    @Test("Classifies SpanStatus error semantics accurately including unknown_error vs unknown")
    func classifiesSpanStatusErrorSemantics() {
        #expect(!SpanStatus(wireValue: "ok").isError)
        #expect(!SpanStatus(wireValue: "unknown").isError)
        #expect(!SpanStatus(wireValue: "unset").isError)

        let unknownError = SpanStatus(wireValue: "unknown_error")
        #expect(unknownError == .unknownError)
        #expect(unknownError.rawValue == "unknown_error")
        #expect(unknownError.isError)

        #expect(SpanStatus(wireValue: "internal_error").isError)
        #expect(SpanStatus(wireValue: "deadline_exceeded").isError)
        #expect(SpanStatus(wireValue: "error").isError)
    }
}

private enum IssuesAndTracesFixtures {
    static let populatedIssueDetailJSON = """
        {
          "issue": {
            "group_id": "grp_abc", "project_id": "1", "status": "unresolved", "level": "error",
            "title": "PhysicsError: broadphase overflow", "culprit": "world.physics.Step",
            "service": "gameserver", "first_seen": "2026-12-07T10:00:00Z",
            "last_seen": "2026-12-07T12:00:00Z", "event_count": 14,
            "last_event_id": "evt_1", "last_release": "1.4.2", "last_env": "production"
          },
          "events": [
            {
              "event_id": "evt_1", "group_id": "grp_abc", "timestamp": "2026-12-07T12:00:00.25Z",
              "project_id": "1", "level": "", "service": "gameserver",
              "title": "PhysicsError: broadphase overflow", "exception_type": "PhysicsError",
              "exception_value": "broadphase overflow", "trace_id": "trace_99",
              "tags": {"region": "us-ord"},
              "payload": {
                "exception": {
                  "values": [{
                    "type": "PhysicsError", "value": "broadphase overflow",
                    "stacktrace": {
                      "frames": [{
                        "module": "world.physics", "filename": "broadphase.go",
                        "abs_path": "/src/world/broadphase.go", "function": "Step",
                        "lineno": 142, "colno": 8, "in_app": true
                      }]
                    }
                  }]
                }
              },
              "attachments": [{
                "id": 7, "event_id": "evt_1", "project_id": "1", "timestamp": "2026-12-07T12:00:00Z",
                "filename": "telemetry.json", "content_type": null, "attachment_type": "event.attachment",
                "size_bytes": 512, "sha256": "deadbeef"
              }]
            }
          ]
        }
        """

    static let minimalIssueDetailJSON = """
        {
          "issue": {
            "group_id": "grp_min", "project_id": "1", "status": "ignored", "level": "warn",
            "title": "Minor warning", "culprit": null, "service": null,
            "first_seen": "2026-12-07T10:00:00Z", "last_seen": "2026-12-07T10:00:00Z",
            "event_count": 0, "last_event_id": "evt_min"
          },
          "events": []
        }
        """

    static let reversedIssueDatesJSON = """
        {
          "group_id": "grp_bad", "project_id": "1", "status": "unresolved", "level": "error",
          "title": "Bad timestamps", "first_seen": "2026-12-07T12:00:00Z",
          "last_seen": "2026-12-07T11:00:00Z", "event_count": 1, "last_event_id": "evt_1"
        }
        """

    static let malformedExceptionEventJSON = """
        {
          "event_id": "evt_bad", "group_id": "grp_1", "timestamp": "2026-12-07T12:00:00Z",
          "project_id": "1", "level": "error", "title": "Malformed payload",
          "payload": {"exception": {"values": "not-an-array"}}
        }
        """

    static let feedbackJSON = """
        {
          "feedback": [
            {
              "id": "fb_1", "associated_event_id": "evt_1", "project_id": "2",
              "timestamp": "2026-12-07T12:00:00Z", "name": "Kael",
              "message": "Stuck near fountain", "release": "0.9.0",
              "environment": "production", "payload": {"scene": "Town Square"}
            },
            {
              "id": "fb_2", "associated_event_id": null, "project_id": "2",
              "timestamp": "2026-12-07T12:01:00Z", "name": null, "message": "", "payload": null
            }
          ]
        }
        """

    static let traceBundleJSON = """
        {
          "trace_id": "0123456789abcdef0123456789abcdef",
          "transactions": [{
            "event_id": "tx_1", "trace_id": "0123456789abcdef0123456789abcdef", "span_id": "root_span",
            "timestamp": "2026-12-07T12:00:00.100Z", "project_id": "1", "name": "world.tick",
            "op": "game.tick", "status": "ok", "duration_ms": 100.0, "service": "gameserver",
            "span_count": 2, "tags": {"server_id": "node-1"},
            "payload": {
              "start_timestamp": "2026-12-07T12:00:00.000Z",
              "contexts": {"trace": {"parent_span_id": "gateway_span"}},
              "spans": [
                {
                  "span_id": "child_physics", "parent_span_id": "root_span", "op": "ecs.physics",
                  "description": "broadphase", "status": "ok",
                  "start_timestamp": "2026-12-07T12:00:00.010Z",
                  "timestamp": "2026-12-07T12:00:00.060Z", "data": {"bodies": 420}
                },
                {
                  "span_id": "child_db", "parent_span_id": "root_span", "op": "db.query",
                  "description": "SELECT players", "status": "deadline_exceeded",
                  "start_timestamp": 1765108800.06, "timestamp": 1765108800.095,
                  "data": {"service": "postgres"}
                }
              ]
            }
          }],
          "logs": [{
            "timestamp": "2026-12-07T12:00:00.070Z", "project_id": "1", "level": "error",
            "severity": 17, "service": "gameserver", "trace_id": "0123456789abcdef0123456789abcdef",
            "span_id": "child_db", "body": "db timeout"
          }],
          "events": []
        }
        """

    static let blankSpanIDTransactionJSON = """
        {
          "transactions": [{
            "event_id": "tx_bad", "trace_id": "t1", "span_id": "s1",
            "timestamp": "2026-12-07T12:00:01Z", "project_id": "1", "name": "bad.tx",
            "duration_ms": 10, "span_count": 1,
            "payload": {"spans": [{"span_id": "", "start_timestamp": "2026-12-07T12:00:00Z"}]}
          }]
        }
        """

    static let negativeDurationTransactionJSON = """
        {
          "transactions": [{
            "event_id": "tx_neg", "trace_id": "t1", "span_id": "s1",
            "timestamp": "2026-12-07T12:00:01Z", "project_id": "1", "name": "neg.tx",
            "duration_ms": -5.0, "span_count": 0
          }]
        }
        """
}
