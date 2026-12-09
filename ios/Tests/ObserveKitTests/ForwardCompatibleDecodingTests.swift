// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("Forward-Compatible OpenAPI Response Decoding")
struct ForwardCompatibleDecodingTests {
    @Test("Decodes IssueGroup and IssueListResponse containing unknown additive fields")
    func decodesIssueGroupWithUnknownFields() throws {
        let issues = try ObserveWireDecoder.decodeIssues(
            from: Data(ForwardCompatiblePayloads.issueListJSON.utf8)
        )
        #expect(issues.count == 1)
        let issue = try #require(issues.first)
        #expect(issue.groupID == "grp_fwd_1")
        #expect(issue.title == "EXC_BAD_ACCESS in WorldTick")
        #expect(issue.eventCount == 9)
        #expect(issue.gitHubIssues.count == 1)
        #expect(issue.gitHubIssues[0].issueNumber == 186)

        let singleIssue = try ObserveWireDecoder.decodeIssueGroup(
            from: Data(ForwardCompatiblePayloads.issueGroupJSON.utf8)
        )
        #expect(singleIssue.groupID == "grp_fwd_1")
        #expect(singleIssue.status == .unresolved)
    }

    @Test("Decodes EventRecord containing unknown top-level and nested attachment/exception/frame fields")
    func decodesEventRecordWithUnknownFields() throws {
        let event = try ObserveWireDecoder.decodeEvent(
            from: Data(ForwardCompatiblePayloads.eventRecordJSON.utf8)
        )
        #expect(event.eventID == "evt_fwd_1")
        #expect(event.groupID == "grp_fwd_1")
        #expect(event.title == "EXC_BAD_ACCESS in WorldTick")
        #expect(event.exceptions.count == 1)
        let firstFrame = try #require(event.stackFrames.first)
        #expect(firstFrame.function == "WorldTick::Step")
        let firstAttachment = try #require(event.attachments.first)
        #expect(firstAttachment.filename == "crash.dmp")
    }

    @Test("Decodes AlertsSnapshot and AlertState containing unknown additive fields")
    func decodesAlertStateWithUnknownFields() throws {
        let snapshot = try ObserveWireDecoder.decodeAlertsSnapshot(
            from: Data(ForwardCompatiblePayloads.alertsSnapshotJSON.utf8)
        )
        #expect(snapshot.states.count == 1)
        #expect(snapshot.states[0].ruleID == "slow-tick-p99")
        #expect(snapshot.states[0].status == .firing)
        #expect(snapshot.states[0].severity == .critical)
        #expect(snapshot.history.count == 1)
        #expect(snapshot.history[0].id == 42)
    }

    @Test("Decodes ProjectSummary and ProjectListResponse containing unknown additive fields")
    func decodesProjectSummaryWithUnknownFields() throws {
        let projects = try ObserveWireDecoder.decodeProjects(
            from: Data(ForwardCompatiblePayloads.projectsJSON.utf8)
        )
        #expect(projects.count == 1)
        #expect(projects[0].id == "1")
        #expect(projects[0].slug == "game-server")
        #expect(projects[0].gitHubConfigured)
    }

    @Test("Decodes IssueDiagnosticBundle containing unknown top-level and nested additive fields")
    func decodesDiagnosticBundleWithUnknownFields() throws {
        let preview = try ObserveWireDecoder.decodeDiagnosticBundlePreview(
            from: Data(ForwardCompatiblePayloads.diagnosticBundleJSON.utf8)
        )
        #expect(preview.suggestedTitle == "Crash: WorldTick::Step")
        #expect(preview.projectSlug == "game-server")
        #expect(preview.sections.count == 1)
        #expect(preview.sections[0].key == "stack_trace")
        #expect(preview.redactionsApplied == 2)
    }

    @Test("Decodes DashboardRecord with unknown additive fields and unknown widget types losslessly")
    func decodesDashboardRecordWithUnknownFieldsAndWidgetTypes() throws {
        let record = try ObserveWireDecoder.decodeDashboardRecord(
            from: Data(ForwardCompatiblePayloads.dashboardRecordJSON.utf8)
        )
        #expect(record.name == "fwd-board")
        #expect(record.unknownFields["future_record_flag"] == .bool(true))
        #expect(record.document.unknownFields["future_theme"] == .string("midnight"))
        let widgets = record.document.sections[0].rows[0].widgets
        #expect(widgets.count == 2)
        #expect(widgets[0].kind == .known(.stat))
        #expect(widgets[0].unknownFields["future_sparkline_fill"] == .string("gradient"))
        if case .unsupported(let widgetType, let rawObject) = widgets[1].kind {
            #expect(widgetType == "flamegraph_v2")
            #expect(rawObject["sample_rate"] == .integer(100))
        } else {
            Issue.record("Expected unsupported widget kind for unknown widget type")
        }
    }
}

private enum ForwardCompatiblePayloads {
    static let issueGroupJSON = #"""
        {
          "group_id": "grp_fwd_1",
          "project_id": "1",
          "status": "unresolved",
          "level": "error",
          "title": "EXC_BAD_ACCESS in WorldTick",
          "first_seen": "2026-12-07T10:00:00Z",
          "last_seen": "2026-12-07T12:00:00Z",
          "event_count": 9,
          "last_event_id": "evt_fwd_1",
          "future_field": "v2",
          "future_symbolication": {
            "mode": "dwarf",
            "resolved_frames": 12,
            "tags": ["native", "arm64"]
          },
          "github_issues": [
            {
              "id": 88,
              "group_id": "grp_fwd_1",
              "repo": "cafecito-games/observe",
              "issue_number": 186,
              "html_url": "https://github.com/cafecito-games/observe/issues/186",
              "title": "Forward-compatible decoding",
              "created_by_login": "octocat",
              "created_at": "2026-12-07T12:05:00Z",
              "future_link_state": "open"
            }
          ]
        }
        """#

    static let issueListJSON = """
        {
          "issues": [\(issueGroupJSON)],
          "future_pagination": {
            "next_cursor": "abc123",
            "total_estimate": 1
          }
        }
        """

    static let eventRecordJSON = #"""
        {
          "event_id": "evt_fwd_1",
          "group_id": "grp_fwd_1",
          "project_id": "1",
          "timestamp": "2026-12-07T12:00:00Z",
          "level": "error",
          "title": "EXC_BAD_ACCESS in WorldTick",
          "future_field": "v2",
          "future_native_metadata": {
            "debug_images": 4,
            "symbolicator": "observe-symbolic/2"
          },
          "payload": {
            "exception": {
              "values": [
                {
                  "type": "EXC_BAD_ACCESS",
                  "value": "KERN_INVALID_ADDRESS at 0x0",
                  "stacktrace": {
                    "frames": [
                      {
                        "function": "WorldTick::Step",
                        "filename": "world_tick.cpp",
                        "lineno": 142,
                        "in_app": true,
                        "future_inlined_depth": 2
                      }
                    ]
                  }
                }
              ]
            }
          },
          "exceptions": [
            {
              "type": "EXC_BAD_ACCESS",
              "value": "KERN_INVALID_ADDRESS at 0x0",
              "future_mechanism": {"handled": false},
              "frames": [
                {
                  "function": "WorldTick::Step",
                  "filename": "world_tick.cpp",
                  "lineno": 142,
                  "in_app": true,
                  "future_inlined_depth": 2
                }
              ]
            }
          ],
          "attachments": [
            {
              "event_id": "evt_fwd_1",
              "project_id": "1",
              "timestamp": "2026-12-07T12:00:00Z",
              "filename": "crash.dmp",
              "content_type": "application/octet-stream",
              "size_bytes": 1024,
              "sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
              "future_checksum_alg": "blake3"
            }
          ]
        }
        """#

    static let alertsSnapshotJSON = #"""
        {
          "states": [
            {
              "rule_id": "slow-tick-p99",
              "group_key": "server_id=node-1",
              "state": "firing",
              "severity": "critical",
              "since": "2026-12-07T11:50:00Z",
              "last_eval": "2026-12-07T12:00:00Z",
              "last_value": 48.2,
              "last_message": "p99 tick exceeded 40ms",
              "future_field": "v2",
              "future_routing": {
                "notifiers": ["ops-discord"],
                "silenced": false
              }
            }
          ],
          "history": [
            {
              "id": 42,
              "rule_id": "slow-tick-p99",
              "group_key": "server_id=node-1",
              "transition_at": "2026-12-07T11:50:00Z",
              "from_state": "pending",
              "to_state": "firing",
              "value": 48.2,
              "summary": "p99 tick exceeded 40ms",
              "notified": true,
              "future_transition_source": "evaluator-v2"
            }
          ],
          "future_snapshot_revision": 7
        }
        """#

    static let projectsJSON = #"""
        {
          "projects": [
            {
              "id": "1",
              "slug": "game-server",
              "strip_ip": true,
              "github_repo": "cafecito-games/observe",
              "github_configured": true,
              "future_field": "v2",
              "future_quotas": {"max_events_per_min": 5000}
            }
          ],
          "future_server_capabilities": ["symbolication", "deep_links"]
        }
        """#

    static let diagnosticBundleJSON = #"""
        {
          "suggested_title": "Crash: WorldTick::Step",
          "markdown": "## Summary\nNative crash",
          "truncated": false,
          "markdown_length": 24,
          "max_markdown_length": 65536,
          "future_field": "v2",
          "sections": [
            {
              "key": "stack_trace",
              "title": "Stack Trace",
              "included": true,
              "truncated": false,
              "item_count": 3,
              "future_section_rank": 1
            }
          ],
          "bundle": {
            "generated_at": "2026-12-07T12:00:00Z",
            "project_slug": "game-server",
            "issue": {
              "group_id": "grp_fwd_1",
              "project_id": "1",
              "status": "unresolved",
              "level": "error",
              "title": "EXC_BAD_ACCESS in WorldTick",
              "first_seen": "2026-12-07T10:00:00Z",
              "last_seen": "2026-12-07T12:00:00Z",
              "event_count": 9,
              "last_event_id": "evt_fwd_1",
              "future_issue_score": 0.95
            },
            "event_sample_count": 1,
            "hourly_counts_24h": [],
            "affected_servers": [],
            "affected_environments": [],
            "affected_releases": [],
            "recent_events": [],
            "correlated_logs": [],
            "feedback": [],
            "attachments": [],
            "follow_up_commands": [],
            "redactions_applied": 2,
            "future_bundle_meta": {"generator": "v2"}
          }
        }
        """#

    static let dashboardRecordJSON = #"""
        {
          "name": "fwd-board",
          "revision": 2,
          "created_at": "2026-12-08T10:00:00Z",
          "updated_at": "2026-12-09T12:00:00Z",
          "updated_by": "cli",
          "future_record_flag": true,
          "document": {
            "version": 2,
            "dashboard": "fwd-board",
            "title": "Forward Board",
            "future_theme": "midnight",
            "sections": [
              {
                "id": "overview",
                "title": "Overview",
                "rows": [
                  {
                    "height": "compact",
                    "widgets": [
                      {
                        "type": "stat",
                        "title": "Latency",
                        "metric": "api.latency",
                        "future_sparkline_fill": "gradient"
                      },
                      {
                        "type": "flamegraph_v2",
                        "title": "CPU Profile",
                        "span": 6,
                        "sample_rate": 100
                      }
                    ]
                  }
                ]
              }
            ]
          }
        }
        """#
}
