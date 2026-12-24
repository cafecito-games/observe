// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension EnrollmentStore {
    /// Stages an incoming `observe://enroll?...` deep link for explicit user confirmation without
    /// claiming the code automatically. Returns `false` for unrelated URLs (such as
    /// `observe://github/callback`).
    @discardableResult
    public func handleEnrollmentDeepLink(_ url: URL) -> Bool {
        guard let deepLink = PendingEnrollmentDeepLink.parse(url: url) else {
            return false
        }
        guard !claimPhase.isLoading else {
            return true
        }
        applyPendingDeepLink(deepLink)
        return true
    }

    /// Applies a pre-parsed ``PendingEnrollmentDeepLink`` directly into the explicit confirmation
    /// step without auto-claiming the single-use code.
    public func applyPendingDeepLink(_ deepLink: PendingEnrollmentDeepLink) {
        clearPendingPersistence()
        #if os(iOS)
            isTorchEnabled = false
        #endif
        errorGuidance = nil
        enrollmentLinkError = nil
        claimPhase = .idle
        switch deepLink {
        case .payload(let payload):
            scannedPayload = payload
            qrParseError = nil
        case .invalid(let error):
            scannedPayload = nil
            qrParseError = error
        }
        step = .linkConfirmation
    }

    /// Parses a pasted or typed `observe://enroll?...` link from macOS enrollment setup.
    ///
    /// Valid links route directly to `.linkConfirmation`; malformed or non-Observe links remain on
    /// `.manualEntry` and display a link-specific error message without mentioning QR scanning.
    @discardableResult
    public func submitEnrollmentLink(_ rawInput: String? = nil) -> Bool {
        let candidate = (rawInput ?? enrollmentLinkInput)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if let rawInput {
            enrollmentLinkInput = rawInput
        }
        guard !candidate.isEmpty else {
            qrParseError = .emptyPayload
            enrollmentLinkError = Self.linkErrorMessage(for: .emptyPayload)
            return false
        }
        guard
            let url = URL(string: candidate),
            let deepLink = PendingEnrollmentDeepLink.parse(url: url)
        else {
            qrParseError = .foreignPayload
            enrollmentLinkError = Self.linkErrorMessage(for: .foreignPayload)
            return false
        }
        switch deepLink {
        case .payload:
            enrollmentLinkError = nil
            applyPendingDeepLink(deepLink)
            return true
        case .invalid(let error):
            scannedPayload = nil
            qrParseError = error
            enrollmentLinkError = Self.linkErrorMessage(for: error)
            return false
        }
    }

    /// Formats an ``EnrollmentQRPayloadError`` for enrollment-link UI without mentioning QR codes.
    public static func linkErrorMessage(for error: EnrollmentQRPayloadError) -> String {
        switch error {
        case .emptyPayload:
            return "Enter an Observe enrollment link starting with observe://enroll."
        case .foreignPayload:
            return "That isn't an Observe enrollment link. It should start with observe://enroll."
        case .malformedPayload(let reason):
            return "Malformed Observe enrollment link: \(reason)"
        case .missingServerURL:
            return "This Observe enrollment link is missing the server URL."
        case .invalidServerURL(let validationError):
            return validationError.errorDescription
                ?? "This Observe enrollment link contains an invalid server URL."
        case .missingCode:
            return "This Observe enrollment link is missing the single-use claim code."
        case .invalidCode(let reason):
            return "This Observe enrollment link contains an invalid claim code: \(reason)"
        case .invalidFingerprint(let reason):
            return "This Observe enrollment link contains an invalid certificate fingerprint: \(reason)"
        case .invalidLabel(let reason):
            return "This Observe enrollment link contains an invalid server label: \(reason)"
        }
    }
}
