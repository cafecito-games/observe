// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: camera authorization is iOS-only so ObserveFeatures never
    // imports AVFoundation and ObserveMacApp never requires NSCameraUsageDescription.
    import AVFoundation
    import Foundation

    /// Camera permission and hardware availability states handled by the enrolment scanner.
    public enum CameraAuthorizationStatus: Sendable, Hashable {
        case notDetermined
        case authorized
        case denied
        case restricted
        case unavailable
    }

    /// Injectable camera permission abstraction so enrolment scanner state transitions are tested
    /// without requiring physical camera hardware or simulator permission prompts.
    public protocol CameraAuthorizationProviding: Sendable {
        func authorizationStatus() -> CameraAuthorizationStatus
        func requestAccess() async -> Bool
    }

    /// Production ``CameraAuthorizationProviding`` backed by `AVFoundation`.
    public struct SystemCameraAuthorizationProvider: CameraAuthorizationProviding, Sendable {
        public init() {}

        public func authorizationStatus() -> CameraAuthorizationStatus {
            guard AVCaptureDevice.default(for: .video) != nil else {
                return .unavailable
            }
            switch AVCaptureDevice.authorizationStatus(for: .video) {
            case .notDetermined:
                return .notDetermined
            case .authorized:
                return .authorized
            case .denied:
                return .denied
            case .restricted:
                return .restricted
            @unknown default:
                return .unavailable
            }
        }

        public func requestAccess() async -> Bool {
            guard AVCaptureDevice.default(for: .video) != nil else {
                return false
            }
            return await AVCaptureDevice.requestAccess(for: .video)
        }
    }
#endif
