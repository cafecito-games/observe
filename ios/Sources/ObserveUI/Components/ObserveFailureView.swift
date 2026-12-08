// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

/// Primary recovery action surfaced by ``ObserveFailureView`` for a classified ``ObserveError``.
public enum ObserveFailureActionKind: Sendable, Hashable {
    /// Retry the failed request (for transient network, rate-limit, or 5xx errors).
    case retry
    /// Prompt the user to re-enrol the server (for certificate fingerprint mismatch or revoked token).
    case reenroll
    /// No automatic recovery action is applicable.
    case none
}

/// Pure presentation model derived from ``ObserveError`` via ``ObserveErrorGuidance`` so failure
/// handling logic is shared and unit-testable without rendering SwiftUI views.
public struct ObserveFailurePresentation: Sendable, Hashable {
    public let guidance: ObserveErrorGuidance
    public let actionKind: ObserveFailureActionKind

    public var title: String {
        guidance.title
    }

    public var message: String {
        guidance.message
    }

    public var detail: String? {
        guidance.detail
    }

    public var primaryActionTitle: String? {
        switch actionKind {
        case .retry,
            .reenroll:
            return guidance.primaryActionTitle
        case .none:
            return nil
        }
    }

    public var requiresReenrollment: Bool {
        actionKind == .reenroll
    }

    public var offersRetry: Bool {
        actionKind == .retry
    }

    public init(
        error: ObserveError,
        serverURL: URL? = nil,
        context: ObserveErrorContext = .authenticatedRequest
    ) {
        let guidance = error.presentationGuidance(serverURL: serverURL, context: context)
        self.init(guidance: guidance)
    }

    public init(guidance: ObserveErrorGuidance) {
        self.guidance = guidance
        if guidance.requiresReenrollment {
            self.actionKind = .reenroll
        } else if guidance.isRetryable {
            self.actionKind = .retry
        } else {
            self.actionKind = .none
        }
    }
}

/// Shared failure state view that maps an ``ObserveError`` through ``ObserveErrorGuidance``,
/// offering a **Retry** action for transient failures and an explicit **Re-enrol** action for
/// certificate fingerprint mismatches and revoked tokens.
@MainActor
public struct ObserveFailureView: View {
    public let presentation: ObserveFailurePresentation
    private let onRetry: (() -> Void)?
    private let onReenroll: (() -> Void)?

    public init(
        error: ObserveError,
        serverURL: URL? = nil,
        context: ObserveErrorContext = .authenticatedRequest,
        onRetry: (() -> Void)? = nil,
        onReenroll: (() -> Void)? = nil
    ) {
        self.presentation = ObserveFailurePresentation(
            error: error,
            serverURL: serverURL,
            context: context
        )
        self.onRetry = onRetry
        self.onReenroll = onReenroll
    }

    public init(
        guidance: ObserveErrorGuidance,
        onRetry: (() -> Void)? = nil,
        onReenroll: (() -> Void)? = nil
    ) {
        self.presentation = ObserveFailurePresentation(guidance: guidance)
        self.onRetry = onRetry
        self.onReenroll = onReenroll
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
            Spacer(minLength: 0)

            ObserveReenrollmentBanner(
                guidance: presentation.guidance,
                onPrimaryAction: resolvedPrimaryAction
            )

            Spacer(minLength: 0)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.vertical, ObserveSpacing.lg)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var resolvedPrimaryAction: (() -> Void)? {
        switch presentation.actionKind {
        case .retry:
            return onRetry
        case .reenroll:
            return onReenroll
        case .none:
            return nil
        }
    }
}
