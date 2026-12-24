// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: VisionKit camera QR scanning is iOS-only; macOS enrolls via
    // enrollment links or manual setup and never imports VisionKit or AVFoundation.
    import AVFoundation
    import SwiftUI
    import UIKit
    import VisionKit

    /// SwiftUI wrapper around VisionKit's `DataScannerViewController` for QR code recognition.
    ///
    /// Preferred on supported iOS 18+ hardware because VisionKit automatically manages multi-camera
    /// macro lens switching, screen-glare autofocus, live QR highlighting, and pinch-to-zoom.
    @MainActor
    public struct VisionKitQRScannerView: UIViewControllerRepresentable {
        public let isScanning: Bool
        public let isTorchEnabled: Bool
        public let onCodeScanned: @MainActor (String) -> Void
        public let onScannerUnavailable: @MainActor () -> Void

        /// `true` when the current device supports VisionKit live barcode scanning.
        public static var isSupportedOnDevice: Bool {
            DataScannerViewController.isSupported && DataScannerViewController.isAvailable
        }

        public init(
            isScanning: Bool,
            isTorchEnabled: Bool,
            onCodeScanned: @escaping @MainActor (String) -> Void,
            onScannerUnavailable: @escaping @MainActor () -> Void
        ) {
            self.isScanning = isScanning
            self.isTorchEnabled = isTorchEnabled
            self.onCodeScanned = onCodeScanned
            self.onScannerUnavailable = onScannerUnavailable
        }

        public func makeCoordinator() -> Coordinator {
            Coordinator(
                onCodeScanned: onCodeScanned,
                onScannerUnavailable: onScannerUnavailable
            )
        }

        public func makeUIViewController(context: Context) -> DataScannerHostViewController {
            let scannerController = DataScannerViewController(
                recognizedDataTypes: [.barcode(symbologies: [.qr])],
                qualityLevel: .accurate,
                recognizesMultipleItems: false,
                isHighFrameRateTrackingEnabled: true,
                isPinchToZoomEnabled: true,
                isGuidanceEnabled: false,
                isHighlightingEnabled: true
            )
            scannerController.delegate = context.coordinator
            let hostController = DataScannerHostViewController(scannerController: scannerController)
            hostController.onStartScanningFailed = { [weak coordinator = context.coordinator] in
                coordinator?.onScannerUnavailable()
            }
            hostController.setScanningDesired(isScanning)
            context.coordinator.setScanningDesired(isScanning)
            context.coordinator.setTorchEnabled(isTorchEnabled)
            return hostController
        }

        public func updateUIViewController(_ uiViewController: DataScannerHostViewController, context: Context) {
            context.coordinator.onCodeScanned = onCodeScanned
            context.coordinator.onScannerUnavailable = onScannerUnavailable
            uiViewController.onStartScanningFailed = { [weak coordinator = context.coordinator] in
                coordinator?.onScannerUnavailable()
            }
            context.coordinator.setScanningDesired(isScanning)
            uiViewController.setScanningDesired(isScanning)
            context.coordinator.setTorchEnabled(isTorchEnabled)
        }

        public static func dismantleUIViewController(
            _ uiViewController: DataScannerHostViewController,
            coordinator: Coordinator
        ) {
            coordinator.teardown(uiViewController)
        }

        @MainActor
        public final class Coordinator: NSObject, DataScannerViewControllerDelegate {
            fileprivate var onCodeScanned: @MainActor (String) -> Void
            fileprivate var onScannerUnavailable: @MainActor () -> Void

            private var isScanningDesired = false
            private var appliedTorchEnabled = false

            init(
                onCodeScanned: @escaping @MainActor (String) -> Void,
                onScannerUnavailable: @escaping @MainActor () -> Void
            ) {
                self.onCodeScanned = onCodeScanned
                self.onScannerUnavailable = onScannerUnavailable
                super.init()
            }

            fileprivate func setScanningDesired(_ active: Bool) {
                isScanningDesired = active
            }

            fileprivate func setTorchEnabled(_ enabled: Bool) {
                guard appliedTorchEnabled != enabled else {
                    return
                }
                appliedTorchEnabled = enabled
                guard let device = ObserveCameraDeviceSelector.preferredBackCamera(), device.hasTorch else {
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
                    // Torch lock can fail under thermal pressure; ignore without interrupting scanning.
                }
            }

            fileprivate func teardown(_ hostController: DataScannerHostViewController) {
                setTorchEnabled(false)
                isScanningDesired = false
                hostController.teardown()
            }

            public func dataScanner(
                _ dataScanner: DataScannerViewController,
                didAdd addedItems: [RecognizedItem],
                allItems: [RecognizedItem]
            ) {
                deliverFirstQRPayload(from: addedItems)
            }

            public func dataScanner(
                _ dataScanner: DataScannerViewController,
                didUpdate updatedItems: [RecognizedItem],
                allItems: [RecognizedItem]
            ) {
                deliverFirstQRPayload(from: updatedItems)
            }

            public func dataScanner(
                _ dataScanner: DataScannerViewController,
                didTapOn item: RecognizedItem
            ) {
                deliverFirstQRPayload(from: [item])
            }

            public func dataScanner(
                _ dataScanner: DataScannerViewController,
                becameUnavailableWithError error: DataScannerViewController.ScanningUnavailable
            ) {
                onScannerUnavailable()
            }

            private func deliverFirstQRPayload(from items: [RecognizedItem]) {
                guard isScanningDesired else {
                    return
                }
                for item in items {
                    guard case .barcode(let barcode) = item,
                        let payload = barcode.payloadStringValue,
                        !payload.isEmpty
                    else {
                        continue
                    }
                    let feedback = UINotificationFeedbackGenerator()
                    feedback.notificationOccurred(.success)
                    onCodeScanned(payload)
                    return
                }
            }
        }
    }

    /// Container view controller ensuring `DataScannerViewController.startScanning()` runs only after
    /// the scanner view has actually appeared in the window hierarchy.
    @MainActor
    public final class DataScannerHostViewController: UIViewController {
        private let scannerController: DataScannerViewController
        private var isVisible = false
        private var isScanningDesired = false
        fileprivate var onStartScanningFailed: (@MainActor () -> Void)?

        public init(scannerController: DataScannerViewController) {
            self.scannerController = scannerController
            super.init(nibName: nil, bundle: nil)
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) {
            fatalError("init(coder:) is not supported")
        }

        override public func viewDidLoad() {
            super.viewDidLoad()
            addChild(scannerController)
            scannerController.view.translatesAutoresizingMaskIntoConstraints = false
            view.addSubview(scannerController.view)
            NSLayoutConstraint.activate([
                scannerController.view.leadingAnchor.constraint(equalTo: view.leadingAnchor),
                scannerController.view.trailingAnchor.constraint(equalTo: view.trailingAnchor),
                scannerController.view.topAnchor.constraint(equalTo: view.topAnchor),
                scannerController.view.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            ])
            scannerController.didMove(toParent: self)
        }

        override public func viewDidAppear(_ animated: Bool) {
            super.viewDidAppear(animated)
            isVisible = true
            syncScanningState()
        }

        override public func viewWillDisappear(_ animated: Bool) {
            super.viewWillDisappear(animated)
            isVisible = false
            if scannerController.isScanning {
                scannerController.stopScanning()
            }
        }

        fileprivate func setScanningDesired(_ active: Bool) {
            isScanningDesired = active
            syncScanningState()
        }

        fileprivate func teardown() {
            isScanningDesired = false
            isVisible = false
            if scannerController.isScanning {
                scannerController.stopScanning()
            }
            scannerController.delegate = nil
        }

        private func syncScanningState() {
            let shouldScan = isVisible && isScanningDesired
            if shouldScan {
                guard !scannerController.isScanning else {
                    return
                }
                do {
                    try scannerController.startScanning()
                } catch {
                    onStartScanningFailed?()
                }
            } else if scannerController.isScanning {
                scannerController.stopScanning()
            }
        }
    }
#endif
