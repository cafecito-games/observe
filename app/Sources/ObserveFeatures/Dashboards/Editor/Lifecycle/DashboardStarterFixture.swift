// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Single canonical minimal valid starter fixture for newly created version-1 local dashboards.
///
/// Both the New Board UI and tests derive from this one fixture so starter defaults (`version: 1`,
/// `range: "1h"`, `refresh: "30s"`, one `overview` section, one `medium` row, and one 12-column
/// starter `note` widget containing `"Add widgets from the palette."`) never diverge.
public enum DashboardStarterFixture: Sendable {
    /// Canonical default storage identifier used by ``canonicalTemplateJSON``.
    public static let templateDashboardName = "new-board"
    /// Canonical default display title used by ``canonicalTemplateJSON``.
    public static let templateTitle = "New Board"
    /// Canonical starter section identifier.
    public static let starterSectionID = "overview"
    /// Canonical starter section title.
    public static let starterSectionTitle = "Overview"
    /// Canonical starter note Markdown text.
    public static let starterNoteMarkdown = "Add widgets from the palette."

    /// Canonical compact UTF-8 JSON template for a minimal valid version-1 dashboard.
    public static let canonicalTemplateJSONString: String =
        #"{"dashboard":"new-board","range":"1h","refresh":"30s","sections":["#
        + #"{"id":"overview","rows":[{"height":"medium","widgets":["#
        + #"{"markdown":"Add widgets from the palette.","span":12,"type":"note"}"#
        + #"]}],"title":"Overview"}],"title":"New Board","version":1}"#

    /// Canonical UTF-8 bytes for ``canonicalTemplateJSONString``.
    public static let canonicalTemplateJSON: Data = Data(canonicalTemplateJSONString.utf8)

    /// Compiles a canonical version-1 starter dashboard JSON payload from the single starter
    /// fixture, substituting only the validated immutable `name`, non-empty `title`, and optional
    /// `project`.
    public static func makeCanonicalJSON(
        name: String,
        title: String,
        project: String? = nil
    ) throws -> Data {
        guard DashboardNameValidator.isValid(name) else {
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

        var rootObject = try DashboardCanonicalCompiler.decodeRootJSONObject(from: canonicalTemplateJSON)
        rootObject["dashboard"] = .string(name)
        rootObject["title"] = .string(validatedTitle)
        if let normalizedProject {
            rootObject["project"] = .string(normalizedProject)
        } else {
            rootObject.removeValue(forKey: "project")
        }

        let candidateJSON = try DashboardCanonicalCompiler.encodeCanonicalJSON(
            rootObject,
            entity: .board(field: nil)
        )
        let draft = try DashboardCanonicalCompiler.decodeDraft(from: candidateJSON)
        return try DashboardCanonicalCompiler.compile(draft).canonicalJSON
    }
}
