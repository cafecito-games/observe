// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: QR scanner screen is iOS-only; macOS starts at ManualEnrollView.
    import ObserveKit
    import ObserveUI
    import SwiftUI

    /// QR enrolment scanner screen matching `Enroll.html`, using `ObserveUI` semantic design tokens.
    @MainActor
    public struct EnrollmentScannerView: View {
        @Bindable private var store: EnrollmentStore
        private let bannerGuidance: ObserveErrorGuidance?
        private let onCancel: (() -> Void)?

        public init(
            store: EnrollmentStore,
            bannerGuidance: ObserveErrorGuidance? = nil,
            onCancel: (() -> Void)? = nil
        ) {
            self.store = store
            self.bannerGuidance = bannerGuidance
            self.onCancel = onCancel
        }

        public var body: some View {
            VStack(spacing: 0) {
                headerBar

                ScrollView {
                    VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                        if let bannerGuidance, store.errorGuidance == nil {
                            ObserveReenrollmentBanner(guidance: bannerGuidance)
                        }

                        EnrollmentViewfinderView(store: store)

                        statusSummarySection

                        if let parseError = store.qrParseError {
                            parseErrorCard(parseError)
                        }

                        if let guidance = store.errorGuidance {
                            ObserveReenrollmentBanner(guidance: guidance) {
                                handleGuidanceAction(guidance)
                            }
                        }

                        cliCommandWell
                    }
                    .padding(.horizontal, ObserveSpacing.xl)
                    .padding(.bottom, ObserveSpacing.lg)
                }

                footerSection
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        }

        private var headerBar: some View {
            HStack {
                if let onCancel {
                    Button("Cancel", action: onCancel)
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.accentText)
                } else {
                    Color.clear
                        .frame(width: 52, height: 24)
                        .accessibilityHidden(true)
                }

                Spacer()

                Text("Add a server")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Spacer()

                if store.cameraAuthorization == .authorized {
                    Button {
                        store.toggleTorch()
                    } label: {
                        Image(systemName: store.isTorchEnabled ? "bolt.fill" : "bolt")
                            .font(ObserveTypography.bodySemibold)
                            .foregroundStyle(
                                store.isTorchEnabled ? ObserveColors.accentText : ObserveColors.textSecondary
                            )
                            .frame(width: 52, height: 32, alignment: .trailing)
                    }
                    .accessibilityLabel(store.isTorchEnabled ? "Turn off torch" : "Turn on torch")
                } else {
                    Color.clear
                        .frame(width: 52, height: 32)
                        .accessibilityHidden(true)
                }
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.md)
            .padding(.bottom, ObserveSpacing.sm)
        }

        private var statusSummarySection: some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text(store.scannedPayload == nil ? "Scan enrolment QR" : "Code found")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(
                    "One-time code, valid 5 minutes. The app trades it for a token of its own — "
                        + "revocable without touching your CLI profile — and pins this server's "
                        + "certificate fingerprint."
                )
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
            }
        }

        private func parseErrorCard(_ error: EnrollmentQRPayloadError) -> some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                    Image(systemName: "qrcode.viewfinder")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.severityWarning)
                        .accessibilityHidden(true)

                    VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                        Text("Invalid QR code")
                            .font(ObserveTypography.cardTitle)
                            .foregroundStyle(ObserveColors.textPrimary)

                        Text(error.localizedDescription)
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }

                Button {
                    store.resetScannedCode()
                } label: {
                    Text("Scan another code")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)
                }
                .buttonStyle(.plain)
            }
            .padding(ObserveSpacing.md)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ObserveColors.severityWarningSurface)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }

        private var cliCommandWell: some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("anywhere your observe CLI is signed in — laptop is fine")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textMuted)

                HStack(spacing: ObserveSpacing.xs) {
                    Text("$")
                        .foregroundStyle(ObserveColors.severityHealthy)
                    Text("observe enroll --profile prod --qr")
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                .font(ObserveTypography.code)
            }
            .padding(ObserveSpacing.md)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ObserveColors.surfaceRecessed)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.borderSubtle, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }

        private var footerSection: some View {
            VStack(spacing: ObserveSpacing.md) {
                HStack {
                    Text("Camera blocked?")
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textTertiary)

                    Spacer()

                    Button("Enter URL and token") {
                        store.openManualEntry()
                    }
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.accentText)
                }

                Button {
                    Task {
                        await store.claimScannedPayload()
                    }
                } label: {
                    HStack(spacing: ObserveSpacing.sm) {
                        if store.claimPhase.isLoading {
                            ProgressView()
                                .tint(ObserveColors.textOnAccent)
                        }
                        Text(store.claimPhase.isLoading ? "Enrolling…" : "Enrol this \(ObserveDeviceNoun.current)")
                            .font(ObserveTypography.bodySemibold)
                    }
                    .foregroundStyle(
                        store.canClaimScannedPayload ? ObserveColors.textOnAccent : ObserveColors.textMuted
                    )
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md + ObserveSpacing.xxs)
                    .background(
                        store.canClaimScannedPayload ? ObserveColors.accent : ObserveColors.surfaceControl
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
                }
                .buttonStyle(.plain)
                .disabled(!store.canClaimScannedPayload)
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.sm)
            .padding(.bottom, ObserveSpacing.xl)
            .background(ObserveColors.backgroundPrimary)
        }

        private func handleGuidanceAction(_ guidance: ObserveErrorGuidance) {
            if store.hasPendingPersistence {
                store.retryPendingPersistence()
                return
            }
            switch guidance.kind {
            case .invalidEnrollmentCode,
                .reenrollmentRequired,
                .validationFailure:
                store.resetScannedCode()
            case .unreachableServer,
                .retryableFailure:
                Task {
                    await store.claimScannedPayload()
                }
            }
        }
    }
#endif
