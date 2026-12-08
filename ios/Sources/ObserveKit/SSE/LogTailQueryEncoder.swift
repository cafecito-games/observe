// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Encodes ``LogQuery`` into Query API path and query parameters for `GET /v1/logs/tail`,
/// matching Observe's Go server contract (including repeated `attr=key=value` parameters).
public enum LogTailQueryEncoder: Sendable {
    private static let tailPath = "/v1/logs/tail"
    private static let rfc3986Unreserved = CharacterSet(
        charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"
    )

    /// Produces ordered `URLQueryItem` entries for `GET /v1/logs/tail`.
    ///
    /// For `.relative` time ranges, `from` is sent and `to` is omitted so Observe's live tail
    /// does not discard newly ingested logs arriving after the stream connects. For `.absolute`
    /// time ranges, both `from` and `to` are encoded.
    public static func queryItems(
        for query: LogQuery,
        now: Date = Date()
    ) -> [URLQueryItem] {
        var items: [URLQueryItem] = []
        appendScalar(name: "project", value: query.project, to: &items)
        appendTimeRange(query.timeRange, now: now, to: &items)
        appendScalar(name: "q", value: query.search, to: &items)
        appendLevels(query.levels, to: &items)
        appendScopeScalars(for: query, to: &items)
        appendAttributes(query.attributes, to: &items)
        appendPagination(for: query, to: &items)
        return items
    }

    /// Encodes the full `/v1/logs/tail` path and percent-encoded query string.
    public static func pathAndQuery(
        for query: LogQuery,
        now: Date = Date()
    ) -> String {
        let items = queryItems(for: query, now: now)
        guard !items.isEmpty else {
            return tailPath
        }
        let encodedQuery = items.map { item in
            let name = percentEncodeQueryComponent(item.name)
            let value = percentEncodeQueryComponent(item.value ?? "")
            return "\(name)=\(value)"
        }.joined(separator: "&")
        return "\(tailPath)?\(encodedQuery)"
    }

    private static func appendTimeRange(
        _ timeRange: TimeRange?,
        now: Date,
        to items: inout [URLQueryItem]
    ) {
        guard let timeRange else {
            return
        }
        let transcoder = ObserveDateTranscoder()
        let resolved = timeRange.queryParameters(now: now)
        if let encodedFrom = try? transcoder.encode(resolved.from) {
            items.append(URLQueryItem(name: "from", value: encodedFrom))
        }
        if case .absolute = timeRange, let encodedTo = try? transcoder.encode(resolved.to) {
            items.append(URLQueryItem(name: "to", value: encodedTo))
        }
    }

    private static func appendLevels(_ levels: [LogLevel], to items: inout [URLQueryItem]) {
        var seenLevels: Set<LogLevel> = []
        for level in levels where seenLevels.insert(level).inserted {
            items.append(URLQueryItem(name: "level", value: level.rawValue))
        }
    }

    private static func appendScopeScalars(for query: LogQuery, to items: inout [URLQueryItem]) {
        appendScalar(name: "service", value: query.service, to: &items)
        appendScalar(name: "server_id", value: query.serverID, to: &items)
        appendScalar(name: "env", value: query.environment, to: &items)
        appendScalar(name: "release", value: query.release, to: &items)
        appendScalar(name: "trace_id", value: query.traceID, to: &items)
    }

    private static func appendAttributes(_ attributes: [String: String], to items: inout [URLQueryItem]) {
        for key in attributes.keys.sorted() {
            let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedKey.isEmpty else {
                continue
            }
            let value = attributes[key] ?? ""
            items.append(URLQueryItem(name: "attr", value: "\(trimmedKey)=\(value)"))
        }
    }

    private static func appendPagination(for query: LogQuery, to items: inout [URLQueryItem]) {
        if let limit = query.limit, limit > 0 {
            items.append(URLQueryItem(name: "limit", value: String(limit)))
        }
        if let cursor = query.cursor, cursor > 0 {
            items.append(URLQueryItem(name: "cursor", value: String(cursor)))
        }
    }

    private static func appendScalar(name: String, value: String?, to items: inout [URLQueryItem]) {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return
        }
        items.append(URLQueryItem(name: name, value: trimmed))
    }

    private static func percentEncodeQueryComponent(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: rfc3986Unreserved) ?? value
    }
}
