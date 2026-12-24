// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension EnrollmentStore {
    /// Switches into the manual fallback entry flow.
    public func openManualEntry() {
        clearPendingPersistence()
        #if os(iOS)
            isTorchEnabled = false
        #endif
        manualValidationError = nil
        enrollmentLinkError = nil
        errorGuidance = nil
        step = .manualEntry
    }

    #if os(iOS)
        /// Returns to the QR scanner screen, clearing transient error and manual secret inputs.
        ///
        /// Reviewed omission on macOS: camera QR scanning is iOS-only; macOS uses `openManualEntry()`.
        public func returnToScanner() {
            clearManualForm()
            resetScannedCode()
            step = .scanner
        }
    #endif

    /// Validates manual server URL, token, and pinned certificate fingerprint strictly, saves the
    /// server profile and Keychain credentials, clears the raw token from form state, and advances
    /// to confirmation.
    public func saveManualEnrollment() {
        manualValidationError = nil
        let validated: ValidatedManualInput
        do {
            validated = try ManualEnrollmentValidator.validate(
                serverURL: manualServerURL,
                profileName: manualProfileName,
                token: manualToken,
                fingerprint: manualFingerprint
            )
        } catch let error as ManualInputValidationError {
            manualValidationError = error.localizedDescription
            return
        } catch {
            manualValidationError = "Manual configuration is invalid."
            return
        }

        persistManualInput(validated)
    }

    /// Resets transient enrolment state so the user can enrol an additional server without
    /// overwriting previously enrolled servers.
    public func startAddingAnotherServer() {
        clearManualForm()
        resetScannedCode()
        step = Self.defaultInitialStep
    }

    internal func clearManualForm() {
        enrollmentLinkInput = ""
        enrollmentLinkError = nil
        manualToken = ""
        manualServerURL = ""
        manualProfileName = ""
        manualFingerprint = ""
        manualValidationError = nil
    }

    private func persistManualInput(_ validated: ValidatedManualInput) {
        let registration = EnrolledServerRegistration(
            displayName: validated.serverName,
            serverURL: validated.serverURL,
            deviceID: "manual",
            deviceDisplayName: resolvedDeviceDisplayName,
            token: validated.token,
            pinnedFingerprint: validated.fingerprint,
            grants: DeviceGrant.knownGrants,
            createdAt: now()
        )
        do {
            let summary = try saveRegistrationAndSummarize(
                registration,
                serverURL: validated.serverURL,
                pinnedFingerprint: validated.fingerprint,
                grants: DeviceGrant.knownGrants,
                isManualEntry: true
            )
            clearManualForm()
            claimPhase = .loaded(summary)
            step = .confirmed(summary)
        } catch {
            manualValidationError = ObserveTokenRedactor.scrub(
                validated.token,
                from: "Could not save server credentials securely: \(error.localizedDescription)"
            )
        }
    }
}

private struct ValidatedManualInput: Sendable {
    let serverURL: URL
    let serverName: String
    let token: String
    let fingerprint: CertificateFingerprint
}

private struct ManualInputValidationError: Error, LocalizedError {
    let message: String

    var errorDescription: String? {
        message
    }
}

private enum ManualEnrollmentValidator {
    static func validate(
        serverURL rawServerURL: String,
        profileName rawProfileName: String,
        token rawToken: String,
        fingerprint rawFingerprint: String
    ) throws -> ValidatedManualInput {
        let normalizedURL: URL
        do {
            normalizedURL = try ObserveServerURLValidator.normalize(rawServerURL, httpsRequirement: .enrolment)
        } catch let error as ObserveServerURLValidationError {
            #if os(macOS)
                if error == .insecureSchemeForEnrollment {
                    throw ManualInputValidationError(
                        message: "Enrollment requires an https:// server URL. "
                            + "Over http the device token would be sent in cleartext."
                    )
                }
            #endif
            throw ManualInputValidationError(message: error.errorDescription ?? "Server URL is invalid.")
        }

        let trimmedToken = rawToken.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedToken.isEmpty else {
            throw ManualInputValidationError(message: "Device bearer token is required.")
        }
        let hasInvalidTokenCharacters = trimmedToken.unicodeScalars.contains { scalar in
            CharacterSet.whitespacesAndNewlines.contains(scalar)
                || CharacterSet.controlCharacters.contains(scalar)
        }
        guard !hasInvalidTokenCharacters else {
            throw ManualInputValidationError(
                message: "Device bearer token must not contain whitespace or control characters."
            )
        }

        let trimmedFingerprint = rawFingerprint.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedFingerprint.isEmpty else {
            throw ManualInputValidationError(
                message: "Pinned certificate fingerprint is required (sha256:<64 hex characters>)."
            )
        }
        guard let fingerprint = CertificateFingerprint(rawValue: trimmedFingerprint) else {
            throw ManualInputValidationError(
                message: "Certificate fingerprint is invalid. Expected sha256:<64 hex characters>."
            )
        }

        let trimmedProfileName = rawProfileName.trimmingCharacters(in: .whitespacesAndNewlines)
        let serverName =
            trimmedProfileName.isEmpty
            ? ObserveServerURLValidator.hostDisplay(for: normalizedURL)
            : trimmedProfileName

        return ValidatedManualInput(
            serverURL: normalizedURL,
            serverName: serverName,
            token: trimmedToken,
            fingerprint: fingerprint
        )
    }
}
