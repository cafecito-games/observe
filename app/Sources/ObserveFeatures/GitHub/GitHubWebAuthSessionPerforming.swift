// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import AuthenticationServices
import Foundation
import UIKit

/// Shared OAuth callback constants registered in `ObserveApp`'s `CFBundleURLTypes` and accepted
/// by Observe server's `githubapp.ValidateReturnURI`.
public enum GitHubOAuthConfiguration: Sendable {
    public static let callbackScheme = "observe"
    public static let callbackReturnURI = "observe://github/callback"
}

/// Errors raised during the in-app GitHub OAuth web authentication session or callback handling.
public enum GitHubWebAuthError: Error, Sendable, Hashable, LocalizedError {
    case cancelled
    case callbackError(code: String, message: String)
    case missingCallbackURL
    case presentationFailed(message: String)

    public var errorDescription: String? {
        switch self {
        case .cancelled:
            return "GitHub sign-in was cancelled."
        case .callbackError(_, let message):
            return message
        case .missingCallbackURL:
            return "GitHub authorization did not return a callback URL."
        case .presentationFailed(let message):
            return message
        }
    }
}

/// Non-secret metadata echoed by the Observe server on a successful `observe://github/callback` redirect.
public struct GitHubOAuthCallbackOutcome: Sendable, Hashable {
    public let userLogin: String?
    public let installationID: Int64?
    public let accountLogin: String?

    public init(
        userLogin: String? = nil,
        installationID: Int64? = nil,
        accountLogin: String? = nil
    ) {
        self.userLogin = userLogin
        self.installationID = installationID
        self.accountLogin = accountLogin
    }
}

/// Pure parser for Observe server's `observe://github/callback` redirect query parameters.
public enum GitHubOAuthCallbackParser: Sendable {
    public static func parse(_ callbackURL: URL) -> Result<GitHubOAuthCallbackOutcome, GitHubWebAuthError> {
        guard
            let scheme = callbackURL.scheme?.lowercased(),
            scheme == GitHubOAuthConfiguration.callbackScheme
        else {
            return .failure(
                .callbackError(
                    code: "invalid_scheme",
                    message: "Unexpected GitHub authorization callback URL."
                )
            )
        }

        let queryItems = URLComponents(url: callbackURL, resolvingAgainstBaseURL: false)?.queryItems ?? []
        var params: [String: String] = [:]
        for item in queryItems {
            if let value = item.value {
                let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmed.isEmpty {
                    params[item.name.lowercased()] = trimmed
                }
            }
        }

        let status = params["status"]?.lowercased()
        if status == "error" || params["error"] != nil {
            let code = params["error"] ?? "oauth_error"
            return .failure(.callbackError(code: code, message: userMessage(for: code)))
        }

        if let status, status != "ok" {
            return .failure(.callbackError(code: status, message: userMessage(for: status)))
        }

        let installationID = params["installation_id"].flatMap(Int64.init)
        return .success(
            GitHubOAuthCallbackOutcome(
                userLogin: params["user_login"],
                installationID: installationID,
                accountLogin: params["account_login"]
            )
        )
    }

    public static func userMessage(for errorCode: String) -> String {
        switch errorCode.lowercased() {
        case "access_denied":
            return "GitHub authorization was denied."
        case "no_installation":
            return "Install the Observe GitHub App on at least one account or repository before connecting."
        case "installation_forbidden":
            return "The selected GitHub App installation is not accessible to your GitHub account."
        case "app_not_configured":
            return "GitHub App is not configured on this Observe server."
        case "app_changed":
            return "The configured GitHub App changed while connecting. Please try again."
        case "oauth_exchange_failed",
            "user_lookup_failed",
            "installation_lookup_failed":
            return "GitHub authorization failed. Please try again."
        case "storage_error":
            return "The Observe server could not save your GitHub connection. Please try again."
        default:
            return "GitHub connection failed (\(errorCode)). Please try again."
        }
    }
}

/// Abstraction over `ASWebAuthenticationSession` so the entire GitHub OAuth flow can be unit
/// tested deterministically without presenting system browser sheets.
@MainActor
public protocol GitHubWebAuthSessionPerforming: AnyObject {
    func authenticate(url: URL, callbackURLScheme: String) async throws -> URL
}

/// Live `ASWebAuthenticationSession` runner anchored to the active foreground key window.
@MainActor
public final class SystemGitHubWebAuthSessionPerformer: NSObject, GitHubWebAuthSessionPerforming {
    private var activeSession: ASWebAuthenticationSession?

    public override init() {
        super.init()
    }

    public func authenticate(url: URL, callbackURLScheme: String) async throws -> URL {
        try await withCheckedThrowingContinuation { continuation in
            let session = ASWebAuthenticationSession(
                url: url,
                callbackURLScheme: callbackURLScheme
            ) { [weak self] callbackURL, error in
                Task { @MainActor in
                    self?.activeSession = nil
                    if let error {
                        continuation.resume(throwing: Self.mapSessionError(error))
                        return
                    }
                    guard let callbackURL else {
                        continuation.resume(throwing: GitHubWebAuthError.missingCallbackURL)
                        return
                    }
                    continuation.resume(returning: callbackURL)
                }
            }
            session.presentationContextProvider = self
            session.prefersEphemeralWebBrowserSession = false
            self.activeSession = session

            if !session.start() {
                self.activeSession = nil
                continuation.resume(
                    throwing: GitHubWebAuthError.presentationFailed(
                        message: "Could not start the GitHub sign-in browser session."
                    )
                )
            }
        }
    }

    private static func mapSessionError(_ error: any Error) -> GitHubWebAuthError {
        if let authError = error as? ASWebAuthenticationSessionError, authError.code == .canceledLogin {
            return .cancelled
        }
        return .presentationFailed(message: error.localizedDescription)
    }
}

extension SystemGitHubWebAuthSessionPerformer: ASWebAuthenticationPresentationContextProviding {
    public func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        _ = session
        let scenes = UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }
        let foregroundScene = scenes.first { $0.activationState == .foregroundActive } ?? scenes.first
        if let keyWindow = foregroundScene?.windows.first(where: { $0.isKeyWindow }) {
            return keyWindow
        }
        if let firstWindow = foregroundScene?.windows.first {
            return firstWindow
        }
        return ASPresentationAnchor()
    }
}
