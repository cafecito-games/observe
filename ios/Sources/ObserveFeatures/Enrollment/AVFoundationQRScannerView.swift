// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import AVFoundation
import SwiftUI
import UIKit

/// SwiftUI wrapper around an `AVFoundation` `AVCaptureSession` configured for QR code detection.
///
/// Camera session start/stop runs off the main thread on a dedicated serial queue while scanned
/// QR payloads are delivered back on `@MainActor`.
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
        context.coordinator.configure(in: view)
        context.coordinator.setScanning(isScanning)
        context.coordinator.setTorchEnabled(isTorchEnabled)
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
        private var isConfigured = false
        private var isScanning = false

        init(
            onCodeScanned: @escaping @MainActor (String) -> Void,
            onCameraUnavailable: @escaping @MainActor () -> Void
        ) {
            self.onCodeScanned = onCodeScanned
            self.onCameraUnavailable = onCameraUnavailable
            super.init()
        }

        fileprivate func configure(in view: CameraPreviewContainerView) {
            guard !isConfigured else {
                return
            }
            guard let captureDevice = AVCaptureDevice.default(for: .video) else {
                onCameraUnavailable()
                return
            }

            let session = sessionController.session
            session.beginConfiguration()
            defer { session.commitConfiguration() }

            do {
                let videoInput = try AVCaptureDeviceInput(device: captureDevice)
                guard session.canAddInput(videoInput) else {
                    onCameraUnavailable()
                    return
                }
                session.addInput(videoInput)
            } catch {
                onCameraUnavailable()
                return
            }

            let metadataOutput = AVCaptureMetadataOutput()
            guard session.canAddOutput(metadataOutput) else {
                onCameraUnavailable()
                return
            }
            session.addOutput(metadataOutput)
            metadataOutput.setMetadataObjectsDelegate(self, queue: DispatchQueue.main)
            guard metadataOutput.availableMetadataObjectTypes.contains(.qr) else {
                onCameraUnavailable()
                return
            }
            metadataOutput.metadataObjectTypes = [.qr]

            view.previewLayer.session = session
            view.previewLayer.videoGravity = .resizeAspectFill
            isConfigured = true
        }

        fileprivate func setScanning(_ active: Bool) {
            guard isConfigured else {
                return
            }
            guard isScanning != active else {
                return
            }
            isScanning = active
            if active {
                sessionController.startRunning()
            } else {
                sessionController.stopRunning()
            }
        }

        fileprivate func setTorchEnabled(_ enabled: Bool) {
            guard isConfigured,
                let device = AVCaptureDevice.default(for: .video),
                device.hasTorch
            else {
                return
            }
            do {
                try device.lockForConfiguration()
                defer { device.unlockForConfiguration() }
                device.torchMode = enabled ? .on : .off
            } catch {
                // Torch hardware may refuse lock during thermal throttling; ignore silently.
            }
        }

        fileprivate func teardown() {
            setTorchEnabled(false)
            isScanning = false
            sessionController.stopRunning()
        }

        public nonisolated func metadataOutput(
            _ output: AVCaptureMetadataOutput,
            didOutput metadataObjects: [AVMetadataObject],
            from connection: AVCaptureConnection
        ) {
            guard
                let readable = metadataObjects.first(where: { $0 is AVMetadataMachineReadableCodeObject })
                    as? AVMetadataMachineReadableCodeObject,
                readable.type == .qr,
                let payload = readable.stringValue
            else {
                return
            }
            MainActor.assumeIsolated {
                guard self.isScanning else {
                    return
                }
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

/// Serializes `AVCaptureSession` start/stop calls off the main thread.
private final class CaptureSessionController: @unchecked Sendable {
    let session = AVCaptureSession()
    private let queue = DispatchQueue(label: "games.cafecito.platform.observe.camera.session")

    func startRunning() {
        let captureSession = session
        queue.async {
            guard !captureSession.isRunning else {
                return
            }
            captureSession.startRunning()
        }
    }

    func stopRunning() {
        let captureSession = session
        queue.async {
            guard captureSession.isRunning else {
                return
            }
            captureSession.stopRunning()
        }
    }
}
