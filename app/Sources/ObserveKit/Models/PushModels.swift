// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// APNs delivery environment registered with Observe (`POST /v1/devices/push`).
public enum PushEnvironment: String, Sendable, Hashable, CaseIterable, Codable {
    case sandbox
    case production

    /// Default APNs environment for the current build configuration (`sandbox` in `DEBUG` builds,
    /// `production` in Release builds).
    public static var currentBuildDefault: PushEnvironment {
        #if DEBUG
            return .sandbox
        #else
            return .production
        #endif
    }

    /// Human-readable label suitable for settings and diagnostics screens.
    public var displayName: String {
        switch self {
        case .sandbox:
            return "Sandbox"
        case .production:
            return "Production"
        }
    }
}

/// Apple APNs client platform registered with Observe (`POST /v1/devices/push`).
public enum PushPlatform: String, Sendable, Hashable, CaseIterable, Codable {
    case ios
    case macos

    /// Platform matching the current compilation target (`macos` on macOS, `ios` on iOS/iPadOS).
    public static var current: PushPlatform {
        #if os(macOS)
            return .macos
        #else
            return .ios
        #endif
    }
}

/// Server acknowledgement returned by `POST /v1/devices/push` and `DELETE /v1/devices/push`.
public struct DevicePushRegistrationStatus: Sendable, Hashable {
    public let deviceID: String
    public let isRegistered: Bool
    public let environment: PushEnvironment?
    public let platform: PushPlatform?

    public init(
        deviceID: String,
        isRegistered: Bool,
        environment: PushEnvironment? = nil,
        platform: PushPlatform? = nil
    ) {
        self.deviceID = deviceID
        self.isRegistered = isRegistered
        self.environment = environment
        self.platform = platform
    }
}

/// Formats raw APNs `Data` tokens into canonical lowercase hex strings matching Observe's server contract.
public enum PushTokenFormatter: Sendable {
    /// Converts raw APNs device token bytes into a lowercase hexadecimal string.
    public static func hexString(from deviceToken: Data) -> String {
        guard !deviceToken.isEmpty else {
            return ""
        }
        return deviceToken.map { String(format: "%02x", $0) }.joined()
    }

    /// Trims and lowercases a push token string, returning `nil` if empty or containing whitespace/control bytes.
    public static func normalizedToken(from rawToken: String) -> String? {
        let trimmed = rawToken.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return nil
        }
        guard !trimmed.unicodeScalars.contains(where: { CharacterSet.whitespacesAndNewlines.contains($0) }) else {
            return nil
        }
        return trimmed.lowercased()
    }
}

/// Typed representation of an Observe alert APNs notification payload (`observe` dictionary in
/// `server/internal/alerts/apns.go`).
///
/// Push notifications are strictly wake-up signals: UI screens use ``ruleID`` and ``timeRange``
/// to open Alert Detail and refresh live state from ``AlertService`` rather than rendering
/// potentially stale status fields from the notification payload.
public struct AlertPushNotification: Sendable, Hashable {
    /// Default firing window fallback matching `server/internal/alerts/apns.go` (`15m`).
    public static let defaultFallbackWindowDuration: TimeInterval = 15 * 60

    public let ruleID: String
    public let ruleName: String?
    public let state: String?
    public let severity: AlertSeverity?
    public let project: String?
    public let groupKey: String?
    public let value: Double?
    public let threshold: Double?
    public let operatorSymbol: String?
    public let firedAt: Date?
    public let windowFrom: Date?
    public let windowTo: Date?
    public let serverID: String?
    public let serverURL: URL?
    public let title: String?
    public let body: String?

    public init(
        ruleID: String,
        ruleName: String? = nil,
        state: String? = nil,
        severity: AlertSeverity? = nil,
        project: String? = nil,
        groupKey: String? = nil,
        value: Double? = nil,
        threshold: Double? = nil,
        operatorSymbol: String? = nil,
        firedAt: Date? = nil,
        windowFrom: Date? = nil,
        windowTo: Date? = nil,
        serverID: String? = nil,
        serverURL: URL? = nil,
        title: String? = nil,
        body: String? = nil
    ) {
        self.ruleID = ruleID
        self.ruleName = ruleName
        self.state = state
        self.severity = severity
        self.project = project
        self.groupKey = groupKey
        self.value = value
        self.threshold = threshold
        self.operatorSymbol = operatorSymbol
        self.firedAt = firedAt
        self.windowFrom = windowFrom
        self.windowTo = windowTo
        self.serverID = serverID
        self.serverURL = serverURL
        self.title = title
        self.body = body
    }

    /// Derives the Alert Detail ``TimeRange`` for this notification's firing window.
    public var timeRange: TimeRange {
        if let windowFrom, let windowTo {
            if windowFrom < windowTo {
                return .absolute(from: windowFrom, to: windowTo)
            }
            if windowFrom > windowTo {
                return .absolute(from: windowTo, to: windowFrom)
            }
            return .absolute(
                from: windowTo.addingTimeInterval(-Self.defaultFallbackWindowDuration),
                to: windowTo
            )
        }
        if let anchor = windowTo ?? firedAt {
            return .absolute(
                from: anchor.addingTimeInterval(-Self.defaultFallbackWindowDuration),
                to: anchor
            )
        }
        return .last15Minutes
    }
}

/// Parses APNs notification `userInfo` dictionaries or raw JSON payloads generated by
/// `server/internal/alerts/apns.go` into ``AlertPushNotification`` values.
public enum AlertPushPayloadParser: Sendable {
    private static let dateTranscoder = ObserveDateTranscoder()

    /// Parses a `UNNotification` `userInfo` dictionary into an ``AlertPushNotification``.
    ///
    /// Returns `nil` when the payload does not contain a valid `observe` object with a non-empty `rule_id`.
    public static func parse(userInfo: [AnyHashable: Any]) -> AlertPushNotification? {
        guard let observe = dictionary(forKey: "observe", in: userInfo) else {
            return nil
        }
        guard let ruleID = nonEmptyString(forKey: "rule_id", in: observe) else {
            return nil
        }

        let aps = dictionary(forKey: "aps", in: userInfo)
        let alert = aps.flatMap { dictionary(forKey: "alert", in: $0) }
        let title = alert.flatMap { nonEmptyString(forKey: "title", in: $0) }
        let body = alert.flatMap { nonEmptyString(forKey: "body", in: $0) }

        let severity = nonEmptyString(forKey: "severity", in: observe).flatMap { rawSeverity in
            try? AlertSeverity.fromWire(rawSeverity, typeName: "AlertPushNotification")
        }
        let serverURL = nonEmptyString(forKey: "server_url", in: observe).flatMap { rawURL in
            URL(string: rawURL)
        }

        return AlertPushNotification(
            ruleID: ruleID,
            ruleName: nonEmptyString(forKey: "rule_name", in: observe),
            state: nonEmptyString(forKey: "state", in: observe)?.lowercased(),
            severity: severity,
            project: nonEmptyString(forKey: "project", in: observe),
            groupKey: nonEmptyString(forKey: "group_key", in: observe),
            value: finiteDouble(forKey: "value", in: observe),
            threshold: finiteDouble(forKey: "threshold", in: observe),
            operatorSymbol: nonEmptyString(forKey: "operator", in: observe),
            firedAt: date(forKey: "fired_at", in: observe),
            windowFrom: date(forKey: "window_from", in: observe),
            windowTo: date(forKey: "window_to", in: observe),
            serverID: nonEmptyString(forKey: "server_id", in: observe)
                ?? nonEmptyString(forKey: "device_id", in: observe),
            serverURL: serverURL,
            title: title,
            body: body
        )
    }

    /// Parses raw APNs JSON payload bytes into an ``AlertPushNotification``.
    public static func parse(jsonData: Data) -> AlertPushNotification? {
        guard
            let object = try? JSONSerialization.jsonObject(with: jsonData),
            let dictionary = object as? [AnyHashable: Any]
        else {
            return nil
        }
        return parse(userInfo: dictionary)
    }

    private static func dictionary(forKey key: String, in source: [AnyHashable: Any]) -> [AnyHashable: Any]? {
        source[key] as? [AnyHashable: Any]
    }

    private static func nonEmptyString(forKey key: String, in source: [AnyHashable: Any]) -> String? {
        guard let value = source[key] as? String else {
            return nil
        }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func finiteDouble(forKey key: String, in source: [AnyHashable: Any]) -> Double? {
        guard let rawValue = source[key] else {
            return nil
        }
        if rawValue is Bool {
            return nil
        }
        if let number = rawValue as? NSNumber {
            if CFGetTypeID(number) == CFBooleanGetTypeID() {
                return nil
            }
            let doubleValue = number.doubleValue
            return doubleValue.isFinite ? doubleValue : nil
        }
        if let doubleValue = rawValue as? Double {
            return doubleValue.isFinite ? doubleValue : nil
        }
        return nil
    }

    private static func date(forKey key: String, in source: [AnyHashable: Any]) -> Date? {
        guard let rawValue = source[key] else {
            return nil
        }
        if let stringValue = rawValue as? String {
            return try? dateTranscoder.decode(stringValue)
        }
        if let seconds = finiteDouble(forKey: key, in: source) {
            return Date(timeIntervalSince1970: seconds)
        }
        return nil
    }
}
