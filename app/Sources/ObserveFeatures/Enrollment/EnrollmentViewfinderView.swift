// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: camera QR viewfinder is iOS-only; macOS enrolls via
    // enrollment links or manual setup.
    import ObserveKit
    import ObserveUI
    import SwiftUI
    import UIKit

    /// Square QR camera viewfinder card with corner reticle, detected host pill, and camera-blocked
    /// fallback into manual entry.
    @MainActor
    internal struct EnrollmentViewfinderView: View {
        @Bindable var store: EnrollmentStore
        @State private var useAVFoundationFallback = false

        var body: some View {
            ZStack {
                ObserveColors.surfaceRecessed

                if store.cameraAuthorization == .authorized {
                    if VisionKitQRScannerView.isSupportedOnDevice && !useAVFoundationFallback {
                        VisionKitQRScannerView(
                            isScanning: store.isScannerActive,
                            isTorchEnabled: store.isTorchEnabled,
                            onCodeScanned: { rawPayload in
                                store.handleScannedQRString(rawPayload)
                            },
                            onScannerUnavailable: {
                                useAVFoundationFallback = true
                            }
                        )
                    } else {
                        AVFoundationQRScannerView(
                            isScanning: store.isScannerActive,
                            isTorchEnabled: store.isTorchEnabled,
                            onCodeScanned: { rawPayload in
                                store.handleScannedQRString(rawPayload)
                            },
                            onCameraUnavailable: {
                                store.reportCameraUnavailable()
                            }
                        )
                    }

                    ViewfinderReticleOverlay()
                        .stroke(
                            ObserveColors.accent,
                            style: StrokeStyle(lineWidth: 3, lineCap: .round, lineJoin: .round)
                        )
                        .padding(ObserveSpacing.xxl)
                        .accessibilityHidden(true)
                } else if store.isCameraBlockedOrUnavailable {
                    cameraBlockedState
                } else {
                    VStack(spacing: ObserveSpacing.sm) {
                        ProgressView()
                            .tint(ObserveColors.accent)
                        Text("Requesting camera access…")
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.textSecondary)
                    }
                }

                if let payload = store.scannedPayload {
                    VStack {
                        Spacer()
                        detectedCodePill(for: payload)
                            .padding(.bottom, ObserveSpacing.md)
                    }
                }
            }
            .frame(maxWidth: .infinity)
            .aspectRatio(1, contentMode: .fit)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous)
                    .stroke(ObserveColors.borderSubtle, lineWidth: 1)
            )
        }

        private var cameraBlockedState: some View {
            VStack(spacing: ObserveSpacing.md) {
                Image(systemName: "camera.fill")
                    .font(ObserveTypography.screenTitle)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)

                Text(cameraBlockedTitle)
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(cameraBlockedMessage)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, ObserveSpacing.lg)

                Button {
                    store.openManualEntry()
                } label: {
                    Text("Enter URL and token")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textOnAccent)
                        .padding(.horizontal, ObserveSpacing.lg)
                        .padding(.vertical, ObserveSpacing.sm)
                        .background(ObserveColors.accent)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                }
                .buttonStyle(.plain)

                if let openSettingsURL {
                    Link("Open iOS Settings", destination: openSettingsURL)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)
                }
            }
            .padding(ObserveSpacing.lg)
        }

        private var openSettingsURL: URL? {
            guard store.cameraAuthorization == .denied else {
                return nil
            }
            return URL(string: UIApplication.openSettingsURLString)
        }

        private var cameraBlockedTitle: String {
            switch store.cameraAuthorization {
            case .denied:
                return "Camera blocked?"
            case .restricted:
                return "Camera restricted"
            case .unavailable,
                .notDetermined,
                .authorized:
                return "Camera unavailable"
            }
        }

        private var cameraBlockedMessage: String {
            switch store.cameraAuthorization {
            case .denied:
                return
                    "Allow camera access in Settings to scan the QR code, or enter your server URL, "
                    + "token, and certificate fingerprint manually."
            case .restricted:
                return
                    "Camera access is restricted on this device. Enter your server URL, token, and "
                    + "certificate fingerprint manually."
            case .unavailable,
                .notDetermined,
                .authorized:
                return
                    "No camera is available on this device. Enter your server URL, token, and "
                    + "certificate fingerprint manually."
            }
        }

        private func detectedCodePill(for payload: EnrollmentQRPayload) -> some View {
            HStack(spacing: ObserveSpacing.sm) {
                Circle()
                    .fill(ObserveColors.severityHealthy)
                    .frame(width: 7, height: 7)

                Text(detectedCodeBadgeText(for: payload))
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.severityHealthy)
                    .lineLimit(1)
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.xs + ObserveSpacing.xxs)
            .background(ObserveColors.backgroundPrimary.opacity(0.9))
            .overlay(
                Capsule()
                    .stroke(ObserveColors.severityHealthyBorder, lineWidth: 1)
            )
            .clipShape(Capsule())
        }

        private func detectedCodeBadgeText(for payload: EnrollmentQRPayload) -> String {
            if let label = payload.label, !label.isEmpty {
                return "\(payload.hostDisplay) · \(label)"
            }
            return payload.hostDisplay
        }
    }

    private struct ViewfinderReticleOverlay: Shape {
        func path(in rect: CGRect) -> Path {
            let cornerLength = min(rect.width, rect.height) * 0.14
            let radius: CGFloat = 10
            var path = Path()

            path.move(to: CGPoint(x: rect.minX, y: rect.minY + cornerLength))
            path.addLine(to: CGPoint(x: rect.minX, y: rect.minY + radius))
            path.addQuadCurve(
                to: CGPoint(x: rect.minX + radius, y: rect.minY),
                control: CGPoint(x: rect.minX, y: rect.minY)
            )
            path.addLine(to: CGPoint(x: rect.minX + cornerLength, y: rect.minY))

            path.move(to: CGPoint(x: rect.maxX - cornerLength, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX - radius, y: rect.minY))
            path.addQuadCurve(
                to: CGPoint(x: rect.maxX, y: rect.minY + radius),
                control: CGPoint(x: rect.maxX, y: rect.minY)
            )
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY + cornerLength))

            path.move(to: CGPoint(x: rect.maxX, y: rect.maxY - cornerLength))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY - radius))
            path.addQuadCurve(
                to: CGPoint(x: rect.maxX - radius, y: rect.maxY),
                control: CGPoint(x: rect.maxX, y: rect.maxY)
            )
            path.addLine(to: CGPoint(x: rect.maxX - cornerLength, y: rect.maxY))

            path.move(to: CGPoint(x: rect.minX + cornerLength, y: rect.maxY))
            path.addLine(to: CGPoint(x: rect.minX + radius, y: rect.maxY))
            path.addQuadCurve(
                to: CGPoint(x: rect.minX, y: rect.maxY - radius),
                control: CGPoint(x: rect.minX, y: rect.maxY)
            )
            path.addLine(to: CGPoint(x: rect.minX, y: rect.maxY - cornerLength))

            return path
        }
    }
#endif
