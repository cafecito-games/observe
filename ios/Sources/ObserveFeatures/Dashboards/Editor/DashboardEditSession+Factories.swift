// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    /// Opens an edit session from a hydrated server-published ``DashboardRecord``.
    public convenience init(publishedRecord record: DashboardRecord) throws {
        guard record.name == record.document.dashboard else {
            throw DashboardEditError.invalidBaseline(
                message:
                    "Published record name '\(record.name)' does not match document.dashboard "
                    + "'\(record.document.dashboard)'."
            )
        }
        try self.init(
            rawJSON: record.rawDocumentJSON,
            revision: record.revision,
            origin: .published(record: record)
        )
    }

    /// Opens an edit session from a persisted ``LocalDashboardRecord``, failing closed if its
    /// raw JSON bytes cannot be losslessly decoded.
    public convenience init(localRecord record: LocalDashboardRecord) throws {
        let origin: DashboardEditOrigin =
            record.isBuiltInOverride
            ? .builtIn(stableID: record.stableID, isOverride: true)
            : .local(record: record)
        try self.init(rawJSON: record.rawJSON, revision: nil, origin: origin)
        if record.isBuiltInOverride, draft.dashboard != record.stableID {
            throw DashboardEditError.invalidBaseline(
                message:
                    "Built-in override '\(record.stableID)' does not match document.dashboard "
                    + "'\(draft.dashboard)'."
            )
        }
    }

    /// Opens an edit session from a Stage 3 ``DashboardCatalogEntry``, failing closed when the
    /// entry is not hydrated or its stored bytes cannot be losslessly decoded.
    public convenience init(catalogEntry entry: DashboardCatalogEntry) throws {
        switch entry.source {
        case .published:
            guard let record = entry.publishedRecord else {
                throw DashboardEditError.invalidBaseline(
                    message: "Published dashboard '\(entry.dashboardName)' has not been hydrated yet."
                )
            }
            try self.init(publishedRecord: record)

        case .local:
            let rawJSON = try Self.requireReadableBytes(from: entry, label: "Local")
            let localRecord = LocalDashboardRecord(
                stableID: entry.stableID,
                serverProfileID: "",
                dashboardName: entry.dashboardName,
                title: entry.title,
                rawJSON: rawJSON,
                createdAt: entry.updatedAt ?? Date(),
                updatedAt: entry.updatedAt ?? Date(),
                isBuiltInOverride: false
            )
            try self.init(rawJSON: rawJSON, revision: nil, origin: .local(record: localRecord))

        case .builtIn:
            let rawJSON = try Self.requireReadableBytes(from: entry, label: "Built-in")
            try self.init(
                rawJSON: rawJSON,
                revision: nil,
                origin: .builtIn(stableID: entry.stableID, isOverride: entry.hasBuiltInOverride)
            )
        }
    }

    /// Opens an edit session from a standalone ObserveKit ``DashboardDocument``.
    public convenience init(
        document: DashboardDocument,
        revision: Int64? = nil,
        origin: DashboardEditOrigin = .newBoard,
        initialSelection: DashboardEditSelection = .board
    ) throws {
        try self.init(
            rawJSON: document.rawJSON,
            revision: revision,
            origin: origin,
            initialSelection: initialSelection
        )
    }

    /// Creates a new version-1 local dashboard edit session with canonical defaults (`range: 1h`,
    /// `refresh: 30s`, one `overview` section, one `medium` row, and one 12-column starter `note`
    /// widget selected for immediate authoring).
    public static func makeNewBoard(
        name: String,
        title: String,
        project: String? = nil
    ) throws -> DashboardEditSession {
        guard DashboardEditValidation.isValidStorageIdentifier(name) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .board(field: "dashboard"),
                reason: "storage name '\(name)' must match ^[a-z0-9][a-z0-9_-]{0,63}$."
            )
        }
        let validatedTitle = try DashboardEditValidation.requireNonEmptyString(
            title,
            entity: .board(field: "title")
        )
        let normalizedProject = DashboardEditValidation.normalizeOptionalString(project)

        let starterWidget = DashboardWidgetDraft.makeKnown(
            type: .note,
            span: DashboardDocument.rowColumns,
            markdown: starterNoteMarkdown
        )
        let starterSection = DashboardSectionDraft(
            sectionID: "overview",
            title: "Overview",
            rows: [DashboardRowDraft(height: .medium, widgets: [starterWidget])]
        )
        let documentDraft = DashboardDocumentDraft(
            version: DashboardDocument.latestVersion,
            dashboard: name,
            title: validatedTitle,
            project: normalizedProject,
            range: DashboardDocument.defaultRange,
            refresh: DashboardDocument.defaultRefresh,
            sections: [starterSection]
        )
        let snapshot = try DashboardCanonicalCompiler.compile(documentDraft)
        let session = try DashboardEditSession(
            rawJSON: snapshot.canonicalJSON,
            revision: nil,
            origin: .newBoard
        )
        if let firstWidgetID = session.draft.sections.first?.rows.first?.widgets.first?.id {
            session.selection = .widget(firstWidgetID)
        }
        return session
    }

    /// Creates a lossless duplicate edit session from `sourceRawJSON`, preserving `version`,
    /// every unknown field at every nesting level, and every unsupported widget verbatim while
    /// updating only `dashboard` and `title`.
    public static func makeDuplicate(
        from sourceRawJSON: Data,
        newName: String,
        newTitle: String,
        sourceCatalogID: DashboardCatalogID? = nil
    ) throws -> DashboardEditSession {
        guard DashboardEditValidation.isValidStorageIdentifier(newName) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .board(field: "dashboard"),
                reason: "storage name '\(newName)' must match ^[a-z0-9][a-z0-9_-]{0,63}$."
            )
        }
        let validatedTitle = try DashboardEditValidation.requireNonEmptyString(
            newTitle,
            entity: .board(field: "title")
        )
        let decodedSource: DashboardDocument
        do {
            decodedSource = try DashboardDecoder.decodeDocument(from: sourceRawJSON)
        } catch {
            throw DashboardEditError.invalidBaseline(message: error.localizedDescription)
        }

        var rootObject = try DashboardCanonicalCompiler.decodeRootJSONObject(from: decodedSource.rawJSON)
        rootObject["dashboard"] = .string(newName)
        rootObject["title"] = .string(validatedTitle)
        let duplicatedJSON = try DashboardCanonicalCompiler.encodeCanonicalJSON(
            rootObject,
            entity: .board(field: nil)
        )
        return try DashboardEditSession(
            rawJSON: duplicatedJSON,
            revision: nil,
            origin: .duplicate(sourceEntry: sourceCatalogID)
        )
    }

    /// Creates a lossless duplicate edit session from a decoded ``DashboardDocument``.
    public static func makeDuplicate(
        from sourceDocument: DashboardDocument,
        newName: String,
        newTitle: String,
        sourceCatalogID: DashboardCatalogID? = nil
    ) throws -> DashboardEditSession {
        try makeDuplicate(
            from: sourceDocument.rawJSON,
            newName: newName,
            newTitle: newTitle,
            sourceCatalogID: sourceCatalogID
        )
    }

    private static func requireReadableBytes(
        from entry: DashboardCatalogEntry,
        label: String
    ) throws -> Data {
        if let localRawJSON = entry.localRawJSON {
            return localRawJSON
        }
        if let document = entry.effectiveDocument {
            return document.rawJSON
        }
        throw DashboardEditError.invalidBaseline(
            message: "\(label) dashboard '\(entry.dashboardName)' has no readable document."
        )
    }
}
