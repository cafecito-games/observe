// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: camera QR scanning is iOS-only; macOS enrolls via
    // enrollment links or manual setup and never imports AVFoundation or UIKit.
    import AVFoundation
    import SwiftUI
    import UIKit

    /// Selects the best back-facing camera for QR scanning, preferring multi-camera virtual devices
    /// that automatically engage macro autofocus on modern iPhone Pro hardware.
    internal enum ObserveCameraDeviceSelector {
        static let preferredDeviceTypes: [AVCaptureDevice.DeviceType] = [
            .builtInTripleCamera,
            .builtInDualWideCamera,
            .builtInDualCamera,
            .builtInWideAngleCamera,
        ]

        static func preferredBackCamera() -> AVCaptureDevice? {
            for deviceType in preferredDeviceTypes {
                if let device = AVCaptureDevice.default(deviceType, for: .video, position: .back) {
                    return device
                }
            }
            return AVCaptureDevice.default(for: .video)
        }
    }

    /// SwiftUI wrapper around an `AVFoundation` `AVCaptureSession` configured for QR code detection.
    ///
    /// All `AVCaptureSession` configuration, start, and stop work is serialized off the main thread
    /// on a dedicated session queue so camera bring-up never races configuration or stalls the UI.
    @MainActor
    public struct AVFoundationQRScannerView: UIViewRepresentable {
        public let isScanning: Bool
        public let isTorchEnabled: Bool
        public let onCodeScanned: @MainActor (String) -> Void
        public let onCameraUnavailable: @MainActor () -> Void

        public init(
            isScanning: Bool,
            isTorchEnabled: Bool,
            onCodeScanned: @escaping @MainActor (String) -> Void,
            onCameraUnavailable: @escaping @MainActor () -> Void
        ) {
            self.isScanning = isScanning
            self.isTorchEnabled = isTorchEnabled
            self.onCodeScanned = onCodeScanned
            self.onCameraUnavailable = onCameraUnavailable
        }

        public func makeCoordinator() -> Coordinator {
            Coordinator(
                onCodeScanned: onCodeScanned,
                onCameraUnavailable: onCameraUnavailable
            )
        }

        public func makeUIView(context: Context) -> CameraPreviewContainerView {
            let view = CameraPreviewContainerView()
            context.coordinator.configure(in: view, startScanning: isScanning, torchEnabled: isTorchEnabled)
            return view
        }

        public func updateUIView(_ uiView: CameraPreviewContainerView, context: Context) {
            context.coordinator.onCodeScanned = onCodeScanned
            context.coordinator.onCameraUnavailable = onCameraUnavailable
            context.coordinator.setScanning(isScanning)
            context.coordinator.setTorchEnabled(isTorchEnabled)
        }

        public static func dismantleUIView(_ uiView: CameraPreviewContainerView, coordinator: Coordinator) {
            coordinator.teardown()
        }

        @MainActor
        public final class Coordinator: NSObject, AVCaptureMetadataOutputObjectsDelegate {
            fileprivate var onCodeScanned: @MainActor (String) -> Void
            fileprivate var onCameraUnavailable: @MainActor () -> Void

            private let sessionController = CaptureSessionController()
            private var hasRequestedConfigure = false
            private var isScanningDesired = false
            private var appliedTorchEnabled = false

            init(
                onCodeScanned: @escaping @MainActor (String) -> Void,
                onCameraUnavailable: @escaping @MainActor () -> Void
            ) {
                self.onCodeScanned = onCodeScanned
                self.onCameraUnavailable = onCameraUnavailable
                super.init()
            }

            fileprivate func configure(
                in view: CameraPreviewContainerView,
                startScanning: Bool,
                torchEnabled: Bool
            ) {
                guard !hasRequestedConfigure else {
                    return
                }
                hasRequestedConfigure = true
                isScanningDesired = startScanning
                appliedTorchEnabled = torchEnabled

                view.previewLayer.session = sessionController.session
                view.previewLayer.videoGravity = .resizeAspectFill

                sessionController.configure(
                    delegate: self,
                    startScanning: startScanning,
                    torchEnabled: torchEnabled
                ) { [weak self] succeeded in
                    guard !succeeded else {
                        return
                    }
                    Task { @MainActor [weak self] in
                        self?.onCameraUnavailable()
                    }
                }
            }

            fileprivate func setScanning(_ active: Bool) {
                guard isScanningDesired != active else {
                    return
                }
                isScanningDesired = active
                sessionController.setRunning(active)
            }

            fileprivate func setTorchEnabled(_ enabled: Bool) {
                guard appliedTorchEnabled != enabled else {
                    return
                }
                appliedTorchEnabled = enabled
                sessionController.setTorchEnabled(enabled)
            }

            fileprivate func teardown() {
                isScanningDesired = false
                appliedTorchEnabled = false
                sessionController.teardown()
            }

            public nonisolated func metadataOutput(
                _ output: AVCaptureMetadataOutput,
                didOutput metadataObjects: [AVMetadataObject],
                from connection: AVCaptureConnection
            ) {
                guard
                    let readable = metadataObjects.first(where: { object in
                        guard let code = object as? AVMetadataMachineReadableCodeObject else {
                            return false
                        }
                        return code.type == .qr && !(code.stringValue ?? "").isEmpty
                    }) as? AVMetadataMachineReadableCodeObject,
                    let payload = readable.stringValue
                else {
                    return
                }
                MainActor.assumeIsolated {
                    guard self.isScanningDesired else {
                        return
                    }
                    let feedback = UINotificationFeedbackGenerator()
                    feedback.notificationOccurred(.success)
                    self.onCodeScanned(payload)
                }
            }
        }
    }

    /// Backing `UIView` hosting `AVCaptureVideoPreviewLayer` so the preview resizes automatically
    /// with SwiftUI layout updates.
    @MainActor
    public final class CameraPreviewContainerView: UIView {
        override public static var layerClass: AnyClass {
            AVCaptureVideoPreviewLayer.self
        }

        public var previewLayer: AVCaptureVideoPreviewLayer {
            guard let preview = layer as? AVCaptureVideoPreviewLayer else {
                preconditionFailure("CameraPreviewContainerView layer must be AVCaptureVideoPreviewLayer")
            }
            return preview
        }
    }

    /// Serializes `AVCaptureSession` configuration, start/stop, and torch updates on one serial queue.
    private final class CaptureSessionController: @unchecked Sendable {
        let session = AVCaptureSession()
        private let queue = DispatchQueue(label: "games.cafecito.platform.observe.camera.session")
        private var activeDevice: AVCaptureDevice?
        private var metadataOutput: AVCaptureMetadataOutput?
        private var isConfigured = false

        func configure(
            delegate: AVCaptureMetadataOutputObjectsDelegate,
            startScanning: Bool,
            torchEnabled: Bool,
            completion: @escaping @Sendable (Bool) -> Void
        ) {
            queue.async { [weak self, weak delegate] in
                guard let self, let delegate else {
                    completion(false)
                    return
                }
                guard !self.isConfigured else {
                    completion(true)
                    return
                }
                let configured = self.configureSessionOnQueue(delegate: delegate)
                if configured {
                    if startScanning, !self.session.isRunning {
                        self.session.startRunning()
                    }
                    if torchEnabled {
                        self.applyTorch(true)
                    }
                }
                completion(configured)
            }
        }

        private func configureSessionOnQueue(delegate: AVCaptureMetadataOutputObjectsDelegate) -> Bool {
            guard let captureDevice = ObserveCameraDeviceSelector.preferredBackCamera() else {
                return false
            }
            configureFocus(on: captureDevice)

            session.beginConfiguration()
            if session.canSetSessionPreset(.hd1920x1080) {
                session.sessionPreset = .hd1920x1080
            }

            do {
                let videoInput = try AVCaptureDeviceInput(device: captureDevice)
                guard session.canAddInput(videoInput) else {
                    session.commitConfiguration()
                    return false
                }
                session.addInput(videoInput)
            } catch {
                session.commitConfiguration()
                return false
            }

            let output = AVCaptureMetadataOutput()
            guard session.canAddOutput(output) else {
                session.commitConfiguration()
                return false
            }
            session.addOutput(output)
            output.setMetadataObjectsDelegate(delegate, queue: DispatchQueue.main)
            guard output.availableMetadataObjectTypes.contains(.qr) else {
                session.commitConfiguration()
                return false
            }
            output.metadataObjectTypes = [.qr]
            session.commitConfiguration()

            activeDevice = captureDevice
            metadataOutput = output
            isConfigured = true
            return true
        }

        func setRunning(_ running: Bool) {
            queue.async { [weak self] in
                guard let self, self.isConfigured else {
                    return
                }
                if running, !self.session.isRunning {
                    self.session.startRunning()
                } else if !running, self.session.isRunning {
                    self.session.stopRunning()
                }
            }
        }

        func setTorchEnabled(_ enabled: Bool) {
            queue.async { [weak self] in
                guard let self, self.isConfigured else {
                    return
                }
                self.applyTorch(enabled)
            }
        }

        func teardown() {
            queue.async { [weak self] in
                guard let self else {
                    return
                }
                self.applyTorch(false)
                self.metadataOutput?.setMetadataObjectsDelegate(nil, queue: nil)
                if self.session.isRunning {
                    self.session.stopRunning()
                }
            }
        }

        private func configureFocus(on device: AVCaptureDevice) {
            do {
                try device.lockForConfiguration()
                defer { device.unlockForConfiguration() }
                if device.isFocusModeSupported(.continuousAutoFocus) {
                    device.focusMode = .continuousAutoFocus
                }
                if device.isAutoFocusRangeRestrictionSupported {
                    device.autoFocusRangeRestriction = .near
                }
                if device.isSmoothAutoFocusSupported {
                    device.isSmoothAutoFocusEnabled = true
                }
            } catch {
                // Device focus tuning is best-effort; continue with camera defaults.
            }
        }

        private func applyTorch(_ enabled: Bool) {
            guard let device = activeDevice, device.hasTorch else {
                return
            }
            let targetMode: AVCaptureDevice.TorchMode = enabled ? .on : .off
            guard device.torchMode != targetMode else {
                return
            }
            do {
                try device.lockForConfiguration()
                defer { device.unlockForConfiguration() }
                device.torchMode = targetMode
            } catch {
                // Torch lock can fail under thermal throttling; ignore without halting scanning.
            }
        }
    }
#endif
