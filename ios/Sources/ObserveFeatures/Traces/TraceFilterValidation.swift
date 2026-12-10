// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Preset whole-trace minimum-duration options surfaced in the trace filter editor.
public enum TraceDurationPreset: Sendable, Hashable, CaseIterable, Identifiable {
    case any
    case milliseconds100
    case milliseconds500
    case second1

    public var id: String {
        title
    }

    public var title: String {
        switch self {
        case .any:
            return "Any"
        case .milliseconds100:
            return "100 ms"
        case .milliseconds500:
            return "500 ms"
        case .second1:
            return "1 s"
        }
    }

    public var minimumDurationMilliseconds: Double? {
        switch self {
        case .any:
            return nil
        case .milliseconds100:
            return 100
        case .milliseconds500:
            return 500
        case .second1:
            return 1_000
        }
    }

    /// Returns the matching preset when `maximumDurationMilliseconds` is unset and
    /// `minimumDurationMilliseconds` matches one of the standard thresholds.
    public static func matching(
        minimumMilliseconds: Double?,
        maximumMilliseconds: Double?
    ) -> TraceDurationPreset? {
        guard maximumMilliseconds == nil else {
            return nil
        }
        guard let minimumMilliseconds else {
            return .any
        }
        for preset in allCases where preset.minimumDurationMilliseconds == minimumMilliseconds {
            return preset
        }
        return nil
    }
}

/// Error raised when parsing user-entered duration bounds text in the filter editor.
public enum TraceDurationInputError: Error, Sendable, Hashable, LocalizedError {
    case invalidFormat(String)
    case negativeValue

    public var errorDescription: String? {
        switch self {
        case .invalidFormat:
            return "Enter a duration in milliseconds (for example, 250 or 1.5s)."
        case .negativeValue:
            return "Duration must be 0 ms or greater."
        }
    }
}

/// Field-level validation result for ``TraceFilterState`` drafts prior to committing an Apply intent.
public struct TraceFilterValidation: Sendable, Hashable {
    public let minimumDurationError: String?
    public let maximumDurationError: String?
    public let durationRangeError: String?
    public let serviceError: String?
    public let operationError: String?
    public let tagError: String?

    public static let valid = TraceFilterValidation()

    public init(
        minimumDurationError: String? = nil,
        maximumDurationError: String? = nil,
        durationRangeError: String? = nil,
        serviceError: String? = nil,
        operationError: String? = nil,
        tagError: String? = nil
    ) {
        self.minimumDurationError = minimumDurationError
        self.maximumDurationError = maximumDurationError
        self.durationRangeError = durationRangeError
        self.serviceError = serviceError
        self.operationError = operationError
        self.tagError = tagError
    }

    public var isValid: Bool {
        minimumDurationError == nil
            && maximumDurationError == nil
            && durationRangeError == nil
            && serviceError == nil
            && operationError == nil
            && tagError == nil
    }

    public var firstErrorMessage: String? {
        minimumDurationError
            ?? maximumDurationError
            ?? durationRangeError
            ?? serviceError
            ?? operationError
            ?? tagError
    }
}
