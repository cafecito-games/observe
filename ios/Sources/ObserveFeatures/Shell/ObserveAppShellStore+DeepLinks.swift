// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension ObserveAppShellStore {
    /// Handles an incoming custom-scheme URL delivered to the app via `.onOpenURL`.
    ///
    /// Routes `observe://enroll?...` URLs directly into an explicit confirmation step without
    /// claiming the code automatically. Leaves `observe://github/callback` (handled by
    /// `ASWebAuthenticationSession`) and all unrelated URLs untouched.
    @discardableResult
    public func handleIncomingURL(_ url: URL) -> Bool {
        guard let deepLink = PendingEnrollmentDeepLink.parse(url: url) else {
            return false
        }
        pendingDeepLinkEnrollment = deepLink
        isPresentingGitHubSettings = false
        enrollmentPresentationID = UUID()

        switch rootRoute {
        case .enrollment:
            break
        case .mainShell:
            isPresentingAddServerSheet = true
        }
        return true
    }
}
