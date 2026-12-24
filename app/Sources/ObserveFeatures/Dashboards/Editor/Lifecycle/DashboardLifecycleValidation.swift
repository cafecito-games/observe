// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Result of validating a candidate dashboard title and storage name for Create or Duplicate.
public struct DashboardBoardIdentityValidation: Sendable, Hashable {
    public let trimmedTitle: String
    public let storageName: String
    public let titleError: String?
    public let storageNameError: String?
    public let publishedCollisionWarning: String?

    /// `true` when title and storage name pass grammar and local-source uniqueness checks.
    public var isFormValid: Bool {
        titleError == nil && storageNameError == nil
    }

    /// `true` when a same-name published board already exists and requires explicit acknowledgement.
    public var requiresCollisionAcknowledgement: Bool {
        publishedCollisionWarning != nil
    }

    /// `true` when creation/duplication may proceed given `acknowledgedPublishedCollision`.
    public func canSubmit(acknowledgedPublishedCollision: Bool) -> Bool {
        guard isFormValid else {
            return false
        }
        if requiresCollisionAcknowledgement {
            return acknowledgedPublishedCollision
        }
        return true
    }

    public init(
        trimmedTitle: String,
        storageName: String,
        titleError: String?,
        storageNameError: String?,
        publishedCollisionWarning: String?
    ) {
        self.trimmedTitle = trimmedTitle
        self.storageName = storageName
        self.titleError = titleError
        self.storageNameError = storageNameError
        self.publishedCollisionWarning = publishedCollisionWarning
    }
}

/// Pure slugging, storage-name grammar validation, and source-scoped collision checks shared by
/// New Board and Duplicate Board flows (`#247`).
public enum DashboardLifecycleValidation: Sendable {
    /// Maximum byte length allowed by `sdk/go/dashboard`'s storage-name grammar.
    public static let maxStorageNameLength = 64

    /// Exact explanation shown when Publish is disabled for the synthesized built-in *On call* board.
    public static let onCallPublishBlockedMessage =
        "Duplicate On call to publish a shared board"

    /// Derives a lowercase storage-name slug matching `^[a-z0-9][a-z0-9_-]{0,63}$` from `title`.
    /// Returns an empty string when `title` contains no ASCII alphanumeric characters.
    public static func suggestStorageName(from title: String) -> String {
        let folded = title.folding(options: [.diacriticInsensitive, .caseInsensitive], locale: .current)
            .lowercased()

        var scalars: [UnicodeScalar] = []
        scalars.reserveCapacity(min(folded.unicodeScalars.count, maxStorageNameLength))
        var pendingDash = false

        for scalar in folded.unicodeScalars {
            let isASCIIAlphaNum =
                (scalar >= "a" && scalar <= "z") || (scalar >= "0" && scalar <= "9")
            if isASCIIAlphaNum {
                if pendingDash, !scalars.isEmpty {
                    scalars.append("-")
                }
                pendingDash = false
                scalars.append(scalar)
            } else if scalar == "_" {
                if !scalars.isEmpty {
                    pendingDash = false
                    scalars.append("_")
                }
            } else if !scalars.isEmpty {
                pendingDash = true
            }
        }

        while let last = scalars.last, last == "-" || last == "_" {
            scalars.removeLast()
        }

        if scalars.count > maxStorageNameLength {
            scalars = Array(scalars.prefix(maxStorageNameLength))
            while let last = scalars.last, last == "-" || last == "_" {
                scalars.removeLast()
            }
        }

        let candidate = String(String.UnicodeScalarView(scalars))
        return DashboardNameValidator.isValid(candidate) ? candidate : ""
    }

    /// Returns a unique local storage-name suggestion by appending `-copy` or `-2`, `-3`, ... when
    /// `baseName` is already taken by an existing `.local` board.
    public static func suggestUniqueLocalStorageName(
        fromBase baseName: String,
        existingEntries: [DashboardCatalogEntry],
        preferCopySuffix: Bool = false
    ) -> String {
        let localNames = Set(existingEntries.filter { $0.source == .local }.map(\.dashboardName))
        let sanitizedBase =
            DashboardNameValidator.isValid(baseName)
            ? baseName
            : suggestStorageName(from: baseName)
        let fallbackBase = sanitizedBase.isEmpty ? "dashboard" : sanitizedBase

        if preferCopySuffix {
            let copyCandidate = truncateWithSuffix(base: fallbackBase, suffix: "-copy")
            if !localNames.contains(copyCandidate) {
                return copyCandidate
            }
            var index = 2
            while true {
                let candidate = truncateWithSuffix(base: fallbackBase, suffix: "-copy-\(index)")
                if !localNames.contains(candidate) {
                    return candidate
                }
                index += 1
            }
        }

        if !localNames.contains(fallbackBase) {
            return fallbackBase
        }
        var index = 2
        while true {
            let candidate = truncateWithSuffix(base: fallbackBase, suffix: "-\(index)")
            if !localNames.contains(candidate) {
                return candidate
            }
            index += 1
        }
    }

    /// Validates `title` and `storageName` against the Go storage-name grammar, local-source
    /// uniqueness, and same-name published collision disclosure rules.
    public static func validateBoardIdentity(
        title: String,
        storageName: String,
        catalogEntries: [DashboardCatalogEntry]
    ) -> DashboardBoardIdentityValidation {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let titleError: String? = trimmedTitle.isEmpty ? "Board title is required." : nil

        let storageNameError: String?
        if storageName.isEmpty {
            storageNameError = "Storage name is required."
        } else if !DashboardNameValidator.isValid(storageName) {
            storageNameError =
                "Use 1–64 lowercase letters, digits, hyphens, or underscores, starting with a letter or digit."
        } else if catalogEntries.contains(where: { $0.source == .local && $0.dashboardName == storageName }) {
            storageNameError =
                "A local dashboard named '\(storageName)' already exists on this \(ObserveDeviceNoun.current)."
        } else {
            storageNameError = nil
        }

        let publishedMatch =
            storageNameError == nil
            ? catalogEntries.first(where: {
                $0.source == .published && $0.dashboardName == storageName
            })
            : nil
        let publishedCollisionWarning: String?
        if let publishedMatch {
            let revSuffix = publishedMatch.revision.map { " (rev \($0))" } ?? ""
            publishedCollisionWarning =
                "A published dashboard named '\(storageName)'\(revSuffix) already exists on the server. "
                + "Your new board will stay local, and publishing later will conflict unless you "
                + "reload or overwrite it."
        } else {
            publishedCollisionWarning = nil
        }

        return DashboardBoardIdentityValidation(
            trimmedTitle: trimmedTitle,
            storageName: storageName,
            titleError: titleError,
            storageNameError: storageNameError,
            publishedCollisionWarning: publishedCollisionWarning
        )
    }

    /// Reports whether `entry` can be published directly from edit mode.
    public static func isPublishAllowed(for source: DashboardSource) -> Bool {
        source != .builtIn
    }

    /// Reports whether `entry` can be deleted (never `true` for built-in *On call*).
    public static func isDeleteAllowed(for entry: DashboardCatalogEntry) -> Bool {
        entry.source != .builtIn
    }

    /// Reports whether Reset to Default is available (ONLY for overridden built-in *On call*).
    public static func isResetAllowed(for entry: DashboardCatalogEntry) -> Bool {
        entry.id == .builtInOnCall && entry.hasBuiltInOverride
    }

    private static func truncateWithSuffix(base: String, suffix: String) -> String {
        let maxBaseCount = max(1, maxStorageNameLength - suffix.utf8.count)
        let truncated = String(base.prefix(maxBaseCount))
        let trimmed = truncated.trimmingCharacters(in: CharacterSet(charactersIn: "-_"))
        let safeBase = trimmed.isEmpty ? "b" : trimmed
        return safeBase + suffix
    }
}
