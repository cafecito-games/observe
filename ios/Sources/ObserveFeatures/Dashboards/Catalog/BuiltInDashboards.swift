// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Canonical client-synthesized built-in dashboards shipped with Observe iOS.
///
/// Built-in boards are never seeded into server storage. The shipped JSON definition is the sole
/// source of truth for both initial rendering and resetting a device-local override.
public enum BuiltInDashboards: Sendable {
    /// Stable catalog identifier and dashboard name for the built-in *On call* board.
    public static let onCallID = "on-call"
    /// Default display title for the built-in *On call* board.
    public static let onCallTitle = "On call"

    /// Complete set of recognized client-synthesized built-in dashboard identifiers.
    public static let allBuiltInIDs: Set<String> = [onCallID]

    /// Returns `true` when `stableID` matches a shipped built-in dashboard identifier.
    public static func isBuiltIn(_ stableID: String) -> Bool {
        allBuiltInIDs.contains(stableID)
    }

    /// Canonical version-1 *On call* dashboard document JSON.
    public static let onCallJSONString: String = """
        {
          "version": 1,
          "dashboard": "on-call",
          "title": "On call",
          "range": "1h",
          "refresh": "15s",
          "glance": {
            "sections": [
              "overview",
              "active-alerts"
            ],
            "alert_takeover": "critical"
          },
          "sections": [
            {
              "id": "overview",
              "title": "Overview",
              "rows": [
                {
                  "height": "compact",
                  "widgets": [
                    {
                      "type": "alert_status",
                      "title": "Alert status"
                    }
                  ]
                }
              ]
            },
            {
              "id": "active-alerts",
              "title": "Active alerts",
              "rows": [
                {
                  "height": "tall",
                  "widgets": [
                    {
                      "type": "alert_list",
                      "title": "Active alerts",
                      "states": [
                        "firing",
                        "pending"
                      ]
                    }
                  ]
                }
              ]
            }
          ]
        }
        """

    /// Canonical UTF-8 bytes for the shipped version-1 *On call* dashboard document.
    public static let onCallRawJSON: Data = Data(onCallJSONString.utf8)

    /// Decodes the shipped *On call* definition through ObserveKit's lossless ``DashboardDecoder``,
    /// failing closed with ``ObserveError/decodingFailed(message:)`` if the bytes are corrupt or
    /// do not match the canonical `on-call` dashboard identity.
    public static func decodeOnCall(from rawJSON: Data = onCallRawJSON) throws -> DashboardDocument {
        let document = try DashboardDecoder.decodeDocument(from: rawJSON)
        guard document.dashboard == onCallID else {
            throw ObserveError.decodingFailed(
                message:
                    "Built-in On call fixture identity mismatch: expected '\(onCallID)', "
                    + "got '\(document.dashboard)'."
            )
        }
        return document
    }
}
