// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import UIKit

/// `@MainActor @Observable` store owning the complete Observe iOS enrolment flow:
/// camera permission, strict QR payload parsing, single-use code claim, Keychain + SwiftData
/// persistence, manual entry fallback, multi-server enrolment, and error guidance.
@MainActor
@Observable
public final class EnrollmentStore {
    public internal(set) var step: EnrollmentStep = .scanner
    public private(set) var cameraAuthorization: CameraAuthorizationStatus = .notDetermined
    public internal(set) var scannedPayload: EnrollmentQRPayload?
    public internal(set) var qrParseError: EnrollmentQRPayloadError?
    public internal(set) var claimPhase: Loadable<EnrolledServerSummary> = .idle
    public internal(set) var errorGuidance: ObserveErrorGuidance?
    public private(set) var enrolledProfiles: [ServerProfileSnapshot] = []

    public var isTorchEnabled: Bool = false
    public var deviceDisplayName: String

    // Manual entry form fields.
    public var manualServerURL: String = ""
    public var manualProfileName: String = ""
    public var manualToken: String = ""
    public var manualFingerprint: String = ""
    public internal(set) var manualValidationError: String?

    private let enrollmentClientFactory: any EnrollmentClientFactory
    private let profileStore: ServerProfileStore
    private let cameraAuthorizationProvider: any CameraAuthorizationProviding
    private var pendingClaimPersistence: PendingClaimPersistence?
    internal let now: @Sendable () -> Date

    public init(
        enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
        profileStore: ServerProfileStore,
        cameraAuthorizationProvider: any CameraAuthorizationProviding = SystemCameraAuthorizationProvider(),
        deviceDisplayName: String? = nil,
        initialDeepLink: PendingEnrollmentDeepLink? = nil,
        now: @escaping @Sendable () -> Date = { Date() }
    ) {
        self.enrollmentClientFactory = enrollmentClientFactory
        self.profileStore = profileStore
        self.cameraAuthorizationProvider = cameraAuthorizationProvider
        let resolvedName = (deviceDisplayName ?? UIDevice.current.name).trimmingCharacters(in: .whitespacesAndNewlines)
        self.deviceDisplayName = resolvedName.isEmpty ? "iPhone" : resolvedName
        self.now = now
        if let initialDeepLink {
            applyPendingDeepLink(initialDeepLink)
        }
    }

    /// `true` when camera access was denied, restricted, or unavailable on this device/simulator.
    public var isCameraBlockedOrUnavailable: Bool {
        switch cameraAuthorization {
        case .denied,
            .restricted,
            .unavailable:
            return true
        case .notDetermined,
            .authorized:
            return false
        }
    }

    /// `true` when the viewfinder should actively scan for QR codes.
    public var isScannerActive: Bool {
        step == .scanner
            && cameraAuthorization == .authorized
            && scannedPayload == nil
            && !hasPendingPersistence
            && !claimPhase.isLoading
    }

    /// `true` when a valid QR payload is staged and ready to be claimed.
    public var canClaimScannedPayload: Bool {
        scannedPayload != nil && !claimPhase.isLoading
    }

    /// `true` when a single-use code was already redeemed on the server and its issued credentials
    /// are awaiting local Keychain/SwiftData persistence retry (without replaying the claim).
    public var hasPendingPersistence: Bool {
        pendingClaimPersistence != nil
    }

    /// Loads persisted server profiles and resolves camera permission state when scanning.
    public func onAppear() async {
        refreshProfiles()
        if step == .scanner {
            await resolveCameraAuthorization()
        }
    }

    /// Reloads the list of persisted server profiles from SwiftData.
    public func refreshProfiles() {
        enrolledProfiles = (try? profileStore.fetchSnapshots()) ?? []
    }

    /// Checks current camera authorization and requests access when `.notDetermined`.
    public func resolveCameraAuthorization() async {
        let currentStatus = cameraAuthorizationProvider.authorizationStatus()
        cameraAuthorization = currentStatus
        guard currentStatus == .notDetermined else {
            return
        }
        let granted = await cameraAuthorizationProvider.requestAccess()
        cameraAuthorization = granted ? .authorized : .denied
    }

    /// Records a runtime camera configuration failure (such as missing hardware on Simulator).
    public func reportCameraUnavailable() {
        isTorchEnabled = false
        cameraAuthorization = .unavailable
    }

    /// Toggles the scanner torch when camera scanning is active.
    public func toggleTorch() {
        guard cameraAuthorization == .authorized else {
            isTorchEnabled = false
            return
        }
        isTorchEnabled.toggle()
    }

    /// Strictly parses a scanned QR payload string, rejecting malformed or foreign codes without
    /// partial acceptance.
    public func handleScannedQRString(_ rawPayload: String) {
        guard !claimPhase.isLoading else {
            return
        }
        pendingClaimPersistence = nil
        do {
            scannedPayload = try EnrollmentQRPayload.parse(rawPayload)
            qrParseError = nil
            errorGuidance = nil
            claimPhase = .idle
        } catch let error as EnrollmentQRPayloadError {
            scannedPayload = nil
            qrParseError = error
            errorGuidance = nil
            claimPhase = .idle
        } catch {
            scannedPayload = nil
            qrParseError = .malformedPayload(reason: error.localizedDescription)
            errorGuidance = nil
            claimPhase = .idle
        }
    }

    /// Clears any staged QR payload, pending unpersisted claim, or error so the user can scan again.
    public func resetScannedCode() {
        pendingClaimPersistence = nil
        scannedPayload = nil
        qrParseError = nil
        errorGuidance = nil
        claimPhase = .idle
    }

    /// Claims the staged QR payload through ``EnrollmentService``, stores the returned bearer
    /// token and pinned fingerprint in Keychain, persists ``ServerProfile`` in SwiftData, and
    /// transitions to the confirmation screen.
    public func claimScannedPayload() async {
        guard let payload = scannedPayload, !claimPhase.isLoading else {
            return
        }
        claimPhase = .loading
        errorGuidance = nil
        qrParseError = nil

        let service = enrollmentClientFactory.makeEnrollmentService(
            serverURL: payload.serverURL,
            pinnedFingerprint: payload.pinnedFingerprint
        )
        do {
            let claim = try await service.claimEnrollment(
                code: payload.code,
                displayName: resolvedDeviceDisplayName
            )
            // The single-use code is now consumed on the server; clear it so it can never be replayed.
            scannedPayload = nil
            persistClaim(claim, for: payload)
        } catch {
            let observeError = Self.classifyObserveError(error)
            errorGuidance = observeError.presentationGuidance(
                serverURL: payload.serverURL,
                context: .enrollmentClaim
            )
            claimPhase = .failed(observeError)
        }
    }

    /// Retries local Keychain and SwiftData persistence for an already-redeemed claim without
    /// re-submitting the consumed single-use code over the network.
    public func retryPendingPersistence() {
        guard let pending = pendingClaimPersistence, !claimPhase.isLoading else {
            return
        }
        persistClaim(pending.claim, for: pending.payload)
    }

    internal var resolvedDeviceDisplayName: String {
        let trimmed = deviceDisplayName.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "iPhone" : trimmed
    }

    internal func clearPendingPersistence() {
        pendingClaimPersistence = nil
    }

    internal func saveRegistrationAndSummarize(
        _ registration: EnrolledServerRegistration,
        serverURL: URL,
        pinnedFingerprint: CertificateFingerprint?,
        grants: [DeviceGrant],
        isManualEntry: Bool
    ) throws -> EnrolledServerSummary {
        let profile = try profileStore.saveEnrolledServer(registration)
        refreshProfiles()
        return EnrolledServerSummary(
            profileID: profile.id,
            serverName: profile.displayName,
            serverURL: serverURL,
            deviceID: profile.deviceID,
            deviceDisplayName: profile.deviceDisplayName,
            tokenPrefix: profile.tokenPrefix,
            pinnedFingerprint: pinnedFingerprint,
            grants: grants,
            createdAt: profile.createdAt,
            expiresAt: profile.expiresAt,
            isManualEntry: isManualEntry
        )
    }

    private func persistClaim(_ claim: EnrollmentClaim, for payload: EnrollmentQRPayload) {
        let registration = EnrolledServerRegistration(
            displayName: payload.suggestedProfileName,
            serverURL: payload.serverURL,
            deviceID: claim.deviceID,
            deviceDisplayName: claim.displayName,
            token: claim.token,
            pinnedFingerprint: payload.pinnedFingerprint,
            grants: claim.grants,
            createdAt: claim.createdAt
        )
        do {
            let summary = try saveRegistrationAndSummarize(
                registration,
                serverURL: payload.serverURL,
                pinnedFingerprint: payload.pinnedFingerprint,
                grants: claim.grants,
                isManualEntry: false
            )
            pendingClaimPersistence = nil
            scannedPayload = nil
            isTorchEnabled = false
            errorGuidance = nil
            claimPhase = .loaded(summary)
            step = .confirmed(summary)
        } catch {
            // Retain the already-claimed credential in memory for local retry only so we never
            // replay the consumed single-use code over the network.
            pendingClaimPersistence = PendingClaimPersistence(claim: claim, payload: payload)
            let scrubbedMessage = ObserveTokenRedactor.scrub(
                claim.token,
                from: "Could not save server credentials securely: \(error.localizedDescription)"
            )
            errorGuidance = ObserveErrorGuidance(
                kind: .validationFailure,
                title: "Could not save credentials",
                message: scrubbedMessage,
                detail: nil,
                primaryActionTitle: "Retry saving credentials",
                requiresReenrollment: false,
                isRetryable: false
            )
            claimPhase = .failed(.transport(message: scrubbedMessage))
        }
    }

    private static func classifyObserveError(_ error: any Error) -> ObserveError {
        if let observeError = error as? ObserveError {
            return observeError
        }
        if error is CancellationError {
            return .cancelled
        }
        return .transport(message: error.localizedDescription)
    }
}

private struct PendingClaimPersistence: Sendable {
    let claim: EnrollmentClaim
    let payload: EnrollmentQRPayload
}
