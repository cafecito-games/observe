// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Encodes ``LogQuery`` into Query API path and query parameters for `GET /v1/logs/tail`,
/// sharing ``LogQueryEncoder`` with generated `GET /v1/logs` and `GET /v1/logs/facets` calls
/// so positive, negative, existence, escaped exact, and wildcard predicates never drift.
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
        let encoded = LogQueryEncoder.encode(
            query,
            now: now,
            includeRelativeUpperBound: false
        )
        return queryItems(from: encoded)
    }

    /// Validates `query` against the server predicate contract and returns the full
    /// `/v1/logs/tail` path and percent-encoded query string.
    public static func validatedPathAndQuery(
        for query: LogQuery,
        now: Date = Date()
    ) throws -> String {
        let encoded = try LogQueryEncoder.encodeValidated(
            query,
            now: now,
            includeRelativeUpperBound: false
        )
        return formatPathAndQuery(items: queryItems(from: encoded))
    }

    /// Encodes the full `/v1/logs/tail` path and percent-encoded query string.
    public static func pathAndQuery(
        for query: LogQuery,
        now: Date = Date()
    ) -> String {
        formatPathAndQuery(items: queryItems(for: query, now: now))
    }

    private static func queryItems(from encoded: LogCanonicalQueryParameters) -> [URLQueryItem] {
        var items: [URLQueryItem] = []
        appendCoreItems(from: encoded, to: &items)
        appendPredicateItems(from: encoded, to: &items)
        appendPaginationItems(from: encoded, to: &items)
        return items
    }

    private static func appendCoreItems(
        from encoded: LogCanonicalQueryParameters,
        to items: inout [URLQueryItem]
    ) {
        let transcoder = ObserveDateTranscoder()
        appendOptional(name: "project", value: encoded.project, to: &items)
        if let from = encoded.from, let encodedFrom = try? transcoder.encode(from) {
            items.append(URLQueryItem(name: "from", value: encodedFrom))
        }
        if let to = encoded.to, let encodedTo = try? transcoder.encode(to) {
            items.append(URLQueryItem(name: "to", value: encodedTo))
        }
        appendOptional(name: "q", value: encoded.search, to: &items)
        for level in encoded.levels {
            items.append(URLQueryItem(name: "level", value: level.rawValue))
        }
    }

    private static func appendPredicateItems(
        from encoded: LogCanonicalQueryParameters,
        to items: inout [URLQueryItem]
    ) {
        appendOptional(name: "service", value: encoded.service, to: &items)
        appendOptional(name: "server_id", value: encoded.serverID, to: &items)
        appendOptional(name: "env", value: encoded.environment, to: &items)
        appendOptional(name: "release", value: encoded.release, to: &items)
        appendOptional(name: "trace_id", value: encoded.traceID, to: &items)
        for attribute in encoded.attributes {
            items.append(URLQueryItem(name: "attr", value: attribute))
        }
        for negated in encoded.negated {
            items.append(URLQueryItem(name: "not", value: negated))
        }
        for existsField in encoded.exists {
            items.append(URLQueryItem(name: "exists", value: existsField))
        }
    }

    private static func appendPaginationItems(
        from encoded: LogCanonicalQueryParameters,
        to items: inout [URLQueryItem]
    ) {
        if let limit = encoded.limit {
            items.append(URLQueryItem(name: "limit", value: String(limit)))
        }
        if let cursor = encoded.cursor {
            items.append(URLQueryItem(name: "cursor", value: String(cursor)))
        }
    }

    private static func appendOptional(name: String, value: String?, to items: inout [URLQueryItem]) {
        if let value {
            items.append(URLQueryItem(name: name, value: value))
        }
    }

    private static func formatPathAndQuery(items: [URLQueryItem]) -> String {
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

    private static func percentEncodeQueryComponent(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: rfc3986Unreserved) ?? value
    }
}
