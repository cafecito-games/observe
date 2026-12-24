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
        isTorchEnabled = false
        errorGuidance = nil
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
}
