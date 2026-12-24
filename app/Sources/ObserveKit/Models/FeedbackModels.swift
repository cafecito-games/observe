// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Player feedback or legacy user report returned by `GET /v1/feedback`.
public struct FeedbackRecord: Sendable, Hashable, Identifiable {
    public let id: String
    public let associatedEventID: String?
    public let projectID: String
    public let timestamp: Date
    public let name: String?
    public let message: String
    public let release: String?
    public let environment: String?
    public let payload: [String: JSONValue]

    public init(
        id: String,
        associatedEventID: String? = nil,
        projectID: String,
        timestamp: Date,
        name: String? = nil,
        message: String,
        release: String? = nil,
        environment: String? = nil,
        payload: [String: JSONValue] = [:]
    ) {
        self.id = id
        self.associatedEventID = associatedEventID
        self.projectID = projectID
        self.timestamp = timestamp
        self.name = name
        self.message = message
        self.release = release
        self.environment = environment
        self.payload = payload
    }
}

/// Domain-level query specification for `GET /v1/feedback`.
public struct FeedbackQuery: Sendable, Hashable {
    public let project: String?
    public let timeRange: TimeRange?
    public let search: String?
    public let limit: Int?

    public init(
        project: String? = nil,
        timeRange: TimeRange? = nil,
        search: String? = nil,
        limit: Int? = nil
    ) {
        self.project = project
        self.timeRange = timeRange
        self.search = search
        self.limit = limit
    }
}
