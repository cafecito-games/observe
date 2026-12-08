// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("Domain Mapping — Sessions, Alerts, and Enrollment")
struct DomainMappingAlertsAndEnrollmentTests {
    @Test("Maps SessionRollup populated, empty list, and rejects out-of-range crash_free_rate")
    func mapsSessions() throws {
        let sessions = try ObserveWireDecoder.decodeSessions(
            from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.sessionsJSON)
        )
        #expect(sessions.count == 1)
        #expect(sessions[0].crashFreeRate == 0.99)

        let empty = try ObserveWireDecoder.decodeSessions(from: MappingTestAssertions.jsonData(#"{"sessions":[]}"#))
        #expect(empty.isEmpty)

        MappingTestAssertions.expectMappingFailure(type: "SessionRollup", field: "crash_free_rate") {
            try ObserveWireDecoder.decodeSessions(
                from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.invalidCrashFreeRateJSON)
            )
        }
    }

    @Test("Maps AlertsSnapshot with omitted severity defaults, null optionals, empty lists, and errors")
    func mapsAlertsSnapshot() throws {
        let snapshot = try ObserveWireDecoder.decodeAlertsSnapshot(
            from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.alertsSnapshotJSON)
        )
        #expect(snapshot.firingCount == 1)
        #expect(snapshot.pendingCount == 0)
        #expect(snapshot.healthyCount == 1)
        #expect(snapshot.states[0].severity == .critical)
        #expect(snapshot.states[0].ruleMetadata.groupKey == "server_id=node-1")
        #expect(snapshot.states[1].severity == .warning)
        #expect(snapshot.states[1].lastNotifiedAt == nil)
        #expect(snapshot.states[1].lastValue == nil)
        #expect(snapshot.history.count == 1)
        #expect(snapshot.history[0].fromStatus == .pending)
        #expect(snapshot.history[0].toStatus == .firing)

        let empty = try ObserveWireDecoder.decodeAlertsSnapshot(
            from: MappingTestAssertions.jsonData(#"{"states":[],"history":[]}"#)
        )
        #expect(empty.states.isEmpty)
        #expect(empty.history.isEmpty)

        MappingTestAssertions.expectMappingFailure(type: "AlertState", field: "severity") {
            try ObserveWireDecoder.decodeAlertsSnapshot(
                from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.invalidAlertSeverityJSON)
            )
        }
    }

    @Test("Maps EnrollmentClaim populated and null grants")
    func mapsEnrollmentClaim() throws {
        let claim = try ObserveWireDecoder.decodeEnrollmentClaim(
            from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.claimJSON)
        )
        #expect(claim.deviceID == "dev_01")
        #expect(claim.displayName == "Christian's iPhone")
        #expect(claim.token == "obs_dev_secret_token_999999")
        #expect(claim.grants == [.query, .issueStatus, .alertPush, .custom("future-grant")])

        let emptyGrantsClaim = try ObserveWireDecoder.decodeEnrollmentClaim(
            from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.nullGrantsClaimJSON)
        )
        #expect(emptyGrantsClaim.grants.isEmpty)
    }

    @Test("Rejects missing or invalid EnrollmentClaim fields naming the offending field")
    func rejectsInvalidEnrollmentClaim() {
        MappingTestAssertions.expectMappingFailure(type: "EnrollmentClaim", field: "token") {
            try ObserveWireDecoder.decodeEnrollmentClaim(
                from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.nullTokenClaimJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "EnrollmentClaim", field: "created_at") {
            try ObserveWireDecoder.decodeEnrollmentClaim(
                from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.missingCreatedAtClaimJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "EnrollmentClaim", field: "grants[1]") {
            try ObserveWireDecoder.decodeEnrollmentClaim(
                from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.blankGrantClaimJSON)
            )
        }
    }

    @Test("Maps EnrolledDevice list for populated, empty, and missing devices failures")
    func mapsEnrolledDevices() throws {
        let devices = try ObserveWireDecoder.decodeEnrolledDevices(
            from: MappingTestAssertions.jsonData(SessionsAlertsEnrollmentFixtures.devicesJSON)
        )
        #expect(devices.count == 1)
        #expect(!devices[0].isRevoked)
        #expect(devices[0].lastSeenAt != nil)

        let emptyDevices = try ObserveWireDecoder.decodeEnrolledDevices(
            from: MappingTestAssertions.jsonData(#"{"devices":[]}"#)
        )
        #expect(emptyDevices.isEmpty)

        MappingTestAssertions.expectMappingFailure(type: "DeviceListResponse", field: "devices") {
            try ObserveWireDecoder.decodeEnrolledDevices(from: MappingTestAssertions.jsonData(#"{}"#))
        }
    }
}

private enum SessionsAlertsEnrollmentFixtures {
    static let sessionsJSON = """
        {
          "sessions": [{
            "project_id": "2", "bucket_hour": "2026-12-07T12:00:00Z",
            "release": "game-client@0.9.0", "environment": "production",
            "total": 100, "ok": 98, "errored": 1, "crashed": 1, "abnormal": 0,
            "crash_free_rate": 0.99
          }]
        }
        """

    static let invalidCrashFreeRateJSON = """
        {
          "sessions": [{
            "project_id": "2", "bucket_hour": "2026-12-07T12:00:00Z",
            "release": "0.9.0", "environment": "prod",
            "total": 10, "ok": 10, "errored": 0, "crashed": 0, "abnormal": 0,
            "crash_free_rate": 1.5
          }]
        }
        """

    static let alertsSnapshotJSON = """
        {
          "states": [
            {
              "rule_id": "slow-tick-p99", "group_key": "server_id=node-1",
              "state": "firing", "severity": "critical",
              "since": "2026-12-07T12:00:00.123456789Z",
              "last_eval": "2026-12-07T12:05:00Z",
              "last_notified": "2026-12-07T12:01:00Z",
              "last_value": 52.4, "last_message": "p99 > 40ms"
            },
            {
              "rule_id": "healthy-players", "group_key": null, "state": "ok",
              "since": "2026-12-07T10:00:00Z", "last_eval": "2026-12-07T12:05:00Z",
              "last_notified": null, "last_value": null, "last_message": null
            }
          ],
          "history": [{
            "id": 12, "rule_id": "slow-tick-p99", "group_key": "server_id=node-1",
            "transition_at": "2026-12-07T12:00:00Z", "from_state": "pending",
            "to_state": "firing", "value": 52.4, "summary": "tick p99 exceeded 40ms",
            "notified": true, "notify_error": null
          }]
        }
        """

    static let invalidAlertSeverityJSON = """
        {
          "states": [{
            "rule_id": "r1", "state": "firing", "severity": "urgent",
            "since": "2026-12-07T12:00:00Z", "last_eval": "2026-12-07T12:05:00Z"
          }],
          "history": []
        }
        """

    static let claimJSON = """
        {
          "device_id": "dev_01", "display_name": "Christian's iPhone",
          "token": "obs_dev_secret_token_999999",
          "grants": ["query", "issue-status", "alert-push", "future-grant"],
          "created_at": "2026-12-07T12:00:00.500Z"
        }
        """

    static let nullGrantsClaimJSON = """
        {
          "device_id": "dev_02", "display_name": "iPad",
          "token": "obs_dev_another_secret_token", "grants": null,
          "created_at": "2026-12-07T12:00:00Z"
        }
        """

    static let nullTokenClaimJSON = """
        {
          "device_id": "dev_01", "display_name": "iPhone", "token": null,
          "grants": ["query"], "created_at": "2026-12-07T12:00:00Z"
        }
        """

    static let missingCreatedAtClaimJSON = """
        {"device_id": "dev_01", "display_name": "iPhone", "token": "obs_dev_abc", "grants": ["query"]}
        """

    static let blankGrantClaimJSON = """
        {
          "device_id": "dev_01", "display_name": "iPhone", "token": "obs_dev_abc",
          "grants": ["query", "  "], "created_at": "2026-12-07T12:00:00Z"
        }
        """

    static let devicesJSON = """
        {
          "devices": [{
            "id": "dev_01", "display_name": "iPhone", "grants": ["query"],
            "created_at": "2026-12-07T12:00:00Z",
            "last_seen_at": "2026-12-07T12:30:00Z",
            "revoked_at": null
          }]
        }
        """
}
