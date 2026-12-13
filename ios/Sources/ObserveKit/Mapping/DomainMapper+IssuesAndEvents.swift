// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    // MARK: - Issues & Events

    internal static func mapIssueStatus(_ dto: Components.Schemas.IssueGroup.statusPayload) -> IssueStatus {
        switch dto {
        case .unresolved:
            return .unresolved
        case .resolved:
            return .resolved
        case .ignored:
            return .ignored
        }
    }

    internal static func mapIssueListStatusToWire(
        _ status: IssueStatus
    ) -> Operations.listIssues.Input.Query.statusPayload {
        switch status {
        case .unresolved:
            return .unresolved
        case .resolved:
            return .resolved
        case .ignored:
            return .ignored
        }
    }

    internal static func mapUpdateIssueStatusToWire(
        _ status: IssueStatus
    ) -> Components.Schemas.UpdateIssueStatusRequest.statusPayload {
        switch status {
        case .unresolved:
            return .unresolved
        case .resolved:
            return .resolved
        case .ignored:
            return .ignored
        }
    }

    internal static func mapIssueGroup(_ dto: Components.Schemas.IssueGroup) throws -> IssueGroup {
        let groupID = try requireNonEmpty(dto.group_id, typeName: "IssueGroup", field: "group_id")
        let projectID = try requireNonEmpty(dto.project_id, typeName: "IssueGroup", field: "project_id")
        let level = try EventLevel.fromWire(dto.level, typeName: "IssueGroup")
        let title = try requireNonEmpty(dto.title, typeName: "IssueGroup", field: "title")
        let eventCount = try requireNonNegative(dto.event_count, typeName: "IssueGroup", field: "event_count")
        let lastEventID = try requireNonEmpty(dto.last_event_id, typeName: "IssueGroup", field: "last_event_id")

        guard dto.last_seen >= dto.first_seen else {
            throw MappingError(
                typeName: "IssueGroup",
                field: "last_seen",
                reason: "last_seen must not precede first_seen"
            )
        }

        let gitHubIssues = try (dto.github_issues ?? []).map(mapIssueGitHubLink)

        return IssueGroup(
            groupID: groupID,
            projectID: projectID,
            status: mapIssueStatus(dto.status),
            level: level,
            title: title,
            culprit: optionalNonEmpty(dto.culprit),
            service: optionalNonEmpty(dto.service),
            firstSeen: dto.first_seen,
            lastSeen: dto.last_seen,
            eventCount: eventCount,
            lastEventID: lastEventID,
            lastRelease: optionalNonEmpty(dto.last_release),
            lastEnvironment: optionalNonEmpty(dto.last_env),
            gitHubIssues: gitHubIssues
        )
    }

    internal static func mapIssues(_ dto: Components.Schemas.IssueListResponse) throws -> [IssueGroup] {
        try dto.issues.map(mapIssueGroup)
    }

    internal static func mapAttachmentMetadata(
        _ dto: Components.Schemas.AttachmentMeta
    ) throws -> AttachmentMetadata {
        AttachmentMetadata(
            attachmentID: try optionalPositiveID(dto.id, typeName: "AttachmentMetadata", field: "id"),
            eventID: try requireNonEmpty(dto.event_id, typeName: "AttachmentMetadata", field: "event_id"),
            projectID: try requireNonEmpty(dto.project_id, typeName: "AttachmentMetadata", field: "project_id"),
            timestamp: dto.timestamp,
            filename: try requireNonEmpty(dto.filename, typeName: "AttachmentMetadata", field: "filename"),
            contentType: optionalNonEmpty(dto.content_type) ?? "application/octet-stream",
            attachmentType: optionalNonEmpty(dto.attachment_type),
            sizeBytes: try requireNonNegative(dto.size_bytes, typeName: "AttachmentMetadata", field: "size_bytes"),
            sha256: try requireNonEmpty(dto.sha256, typeName: "AttachmentMetadata", field: "sha256"),
            relativePath: optionalNonEmpty(dto.rel_path)
        )
    }

    internal static func mapEventRecord(_ dto: Components.Schemas.EventRecord) throws -> EventRecord {
        let eventID = try requireNonEmpty(dto.event_id, typeName: "EventRecord", field: "event_id")
        let groupID = try requireNonEmpty(dto.group_id, typeName: "EventRecord", field: "group_id")
        let projectID = try requireNonEmpty(dto.project_id, typeName: "EventRecord", field: "project_id")
        let level = try EventLevel.fromWire(dto.level, typeName: "EventRecord")
        let title = try requireNonEmpty(dto.title, typeName: "EventRecord", field: "title")
        let payload = try JSONValue.mapOpenAPIValueObject(
            dto.payload,
            typeName: "EventRecord",
            field: "payload"
        )
        let exceptions = try extractExceptions(from: payload)
        let attachments = try (dto.attachments ?? []).map(mapAttachmentMetadata)

        return EventRecord(
            eventID: eventID,
            groupID: groupID,
            timestamp: dto.timestamp,
            projectID: projectID,
            level: level,
            service: optionalNonEmpty(dto.service),
            serverID: optionalNonEmpty(dto.server_id),
            environment: optionalNonEmpty(dto.environment),
            release: optionalNonEmpty(dto.release),
            title: title,
            culprit: optionalNonEmpty(dto.culprit),
            exceptionType: optionalNonEmpty(dto.exception_type),
            exceptionValue: optionalNonEmpty(dto.exception_value),
            exceptions: exceptions,
            traceID: optionalNonEmpty(dto.trace_id),
            tags: dto.tags?.additionalProperties ?? [:],
            payload: payload,
            attachments: attachments
        )
    }

    internal static func mapIssueDetail(_ dto: Components.Schemas.IssueDetail) throws -> IssueDetail {
        IssueDetail(
            issue: try mapIssueGroup(dto.issue),
            events: try dto.events.map(mapEventRecord)
        )
    }

    // MARK: - Feedback

    internal static func mapFeedbackRecord(_ dto: Components.Schemas.FeedbackRecord) throws -> FeedbackRecord {
        FeedbackRecord(
            id: try requireNonEmpty(dto.id, typeName: "FeedbackRecord", field: "id"),
            associatedEventID: optionalNonEmpty(dto.associated_event_id),
            projectID: try requireNonEmpty(dto.project_id, typeName: "FeedbackRecord", field: "project_id"),
            timestamp: dto.timestamp,
            name: optionalNonEmpty(dto.name),
            message: dto.message,
            release: optionalNonEmpty(dto.release),
            environment: optionalNonEmpty(dto.environment),
            payload: try JSONValue.mapOpenAPIValueObject(
                dto.payload,
                typeName: "FeedbackRecord",
                field: "payload"
            )
        )
    }

    internal static func mapFeedback(_ dto: Components.Schemas.FeedbackListResponse) throws -> [FeedbackRecord] {
        try dto.feedback.map(mapFeedbackRecord)
    }

    // MARK: - Sentry Exception Payload Extractor

    internal static func extractExceptions(from payload: [String: JSONValue]) throws -> [EventException] {
        guard let rawException = payload["exception"], rawException != .null else {
            return []
        }

        let entries: [JSONValue]
        switch rawException {
        case .array(let list):
            entries = list
        case .object(let container):
            guard let rawValues = container["values"], rawValues != .null else {
                return []
            }
            guard let list = rawValues.arrayValue else {
                throw MappingError(
                    typeName: "EventRecord",
                    field: "payload.exception.values",
                    reason: "expected array of exception objects"
                )
            }
            entries = list
        default:
            throw MappingError(
                typeName: "EventRecord",
                field: "payload.exception",
                reason: "expected array or object containing values"
            )
        }

        return try entries.enumerated().map { index, entry in
            guard let object = entry.objectValue else {
                throw MappingError(
                    typeName: "EventRecord",
                    field: "payload.exception[\(index)]",
                    reason: "expected exception object"
                )
            }
            return EventException(
                type: optionalNonEmpty(object["type"]?.stringValue),
                value: optionalNonEmpty(object["value"]?.stringValue),
                stackFrames: try extractStackFrames(from: object["stacktrace"], exceptionIndex: index)
            )
        }
    }

    private static func extractStackFrames(
        from rawStacktrace: JSONValue?,
        exceptionIndex: Int
    ) throws -> [StackFrame] {
        guard let rawStacktrace, rawStacktrace != .null else {
            return []
        }
        guard let stackObject = rawStacktrace.objectValue else {
            throw MappingError(
                typeName: "EventRecord",
                field: "payload.exception[\(exceptionIndex)].stacktrace",
                reason: "expected stacktrace object"
            )
        }
        guard let rawFrames = stackObject["frames"], rawFrames != .null else {
            return []
        }
        guard let frameList = rawFrames.arrayValue else {
            throw MappingError(
                typeName: "EventRecord",
                field: "payload.exception[\(exceptionIndex)].stacktrace.frames",
                reason: "expected array of stack frames"
            )
        }

        return try frameList.enumerated().map { frameIndex, rawFrame in
            guard let frameObject = rawFrame.objectValue else {
                throw MappingError(
                    typeName: "EventRecord",
                    field: "payload.exception[\(exceptionIndex)].stacktrace.frames[\(frameIndex)]",
                    reason: "expected stack frame object"
                )
            }
            return StackFrame(
                module: optionalNonEmpty(frameObject["module"]?.stringValue),
                filename: optionalNonEmpty(frameObject["filename"]?.stringValue),
                absolutePath: optionalNonEmpty(frameObject["abs_path"]?.stringValue),
                function: optionalNonEmpty(frameObject["function"]?.stringValue),
                lineNumber: frameObject["lineno"]?.int64Value.flatMap { Int(exactly: $0) },
                columnNumber: frameObject["colno"]?.int64Value.flatMap { Int(exactly: $0) },
                isInApp: frameObject["in_app"]?.boolValue ?? false
            )
        }
    }
}
