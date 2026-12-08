// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Stored attachment metadata associated with an error event.
public struct AttachmentMetadata: Sendable, Hashable, Identifiable {
    public let attachmentID: Int64?

    public var id: String {
        if let attachmentID {
            return String(attachmentID)
        }
        return "\(eventID):\(filename)"
    }

    public let eventID: String
    public let projectID: String
    public let timestamp: Date
    public let filename: String
    public let contentType: String
    public let attachmentType: String?
    public let sizeBytes: Int64
    public let sha256: String
    public let relativePath: String?

    public init(
        attachmentID: Int64? = nil,
        eventID: String,
        projectID: String,
        timestamp: Date,
        filename: String,
        contentType: String = "application/octet-stream",
        attachmentType: String? = nil,
        sizeBytes: Int64,
        sha256: String,
        relativePath: String? = nil
    ) {
        self.attachmentID = attachmentID
        self.eventID = eventID
        self.projectID = projectID
        self.timestamp = timestamp
        self.filename = filename
        self.contentType = contentType
        self.attachmentType = attachmentType
        self.sizeBytes = sizeBytes
        self.sha256 = sha256
        self.relativePath = relativePath
    }
}

/// Downloaded attachment payload bytes and header metadata from `GET /v1/events/{event_id}/attachments/{name}`.
public struct AttachmentDownload: Sendable, Hashable {
    public let data: Data
    public let filename: String?
    public let contentType: String
    public let sha256: String?
    public let attachmentType: String?

    public init(
        data: Data,
        filename: String? = nil,
        contentType: String = "application/octet-stream",
        sha256: String? = nil,
        attachmentType: String? = nil
    ) {
        self.data = data
        self.filename = filename
        self.contentType = contentType
        self.sha256 = sha256
        self.attachmentType = attachmentType
    }
}

/// A single stack frame decoded from an event's Sentry exception payload.
public struct StackFrame: Sendable, Hashable {
    public let module: String?
    public let filename: String?
    public let absolutePath: String?
    public let function: String?
    public let lineNumber: Int?
    public let columnNumber: Int?
    public let isInApp: Bool

    public init(
        module: String? = nil,
        filename: String? = nil,
        absolutePath: String? = nil,
        function: String? = nil,
        lineNumber: Int? = nil,
        columnNumber: Int? = nil,
        isInApp: Bool = false
    ) {
        self.module = module
        self.filename = filename
        self.absolutePath = absolutePath
        self.function = function
        self.lineNumber = lineNumber
        self.columnNumber = columnNumber
        self.isInApp = isInApp
    }
}

/// A structured exception entry decoded from an event's Sentry payload.
public struct EventException: Sendable, Hashable {
    public let type: String?
    public let value: String?
    public let stackFrames: [StackFrame]

    public init(
        type: String? = nil,
        value: String? = nil,
        stackFrames: [StackFrame] = []
    ) {
        self.type = type
        self.value = value
        self.stackFrames = stackFrames
    }
}

/// Individual error or message event returned by `GET /v1/events/{event_id}`, `GET /v1/issues/{group_id}`,
/// and `GET /v1/traces/{trace_id}`.
public struct EventRecord: Sendable, Hashable, Identifiable {
    public var id: String {
        eventID
    }

    public let eventID: String
    public let groupID: String
    public let timestamp: Date
    public let projectID: String
    public let level: EventLevel
    public let service: String?
    public let serverID: String?
    public let environment: String?
    public let release: String?
    public let title: String
    public let culprit: String?
    public let exceptionType: String?
    public let exceptionValue: String?
    public let exceptions: [EventException]
    public let traceID: String?
    public let tags: [String: String]
    public let payload: [String: JSONValue]
    public let attachments: [AttachmentMetadata]

    /// Stack frames from the outermost exception with frames, or an empty array when none are present.
    public var stackFrames: [StackFrame] {
        exceptions.last(where: { !$0.stackFrames.isEmpty })?.stackFrames ?? []
    }

    public init(
        eventID: String,
        groupID: String,
        timestamp: Date,
        projectID: String,
        level: EventLevel,
        service: String? = nil,
        serverID: String? = nil,
        environment: String? = nil,
        release: String? = nil,
        title: String,
        culprit: String? = nil,
        exceptionType: String? = nil,
        exceptionValue: String? = nil,
        exceptions: [EventException] = [],
        traceID: String? = nil,
        tags: [String: String] = [:],
        payload: [String: JSONValue] = [:],
        attachments: [AttachmentMetadata] = []
    ) {
        self.eventID = eventID
        self.groupID = groupID
        self.timestamp = timestamp
        self.projectID = projectID
        self.level = level
        self.service = service
        self.serverID = serverID
        self.environment = environment
        self.release = release
        self.title = title
        self.culprit = culprit
        self.exceptionType = exceptionType
        self.exceptionValue = exceptionValue
        self.exceptions = exceptions
        self.traceID = traceID
        self.tags = tags
        self.payload = payload
        self.attachments = attachments
    }
}
