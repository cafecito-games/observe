// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(macOS)
    import ObserveKit
    import ObserveUI
    import SwiftUI

    extension EnrollmentLinkConfirmationView {
        internal var macOSBody: some View {
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.xl) {
                    if let bannerGuidance, store.errorGuidance == nil {
                        ObserveReenrollmentBanner(guidance: bannerGuidance)
                    }

                    if let payload = store.scannedPayload {
                        macOSValidLinkHero
                        serverDetailsCard(for: payload)

                        if payload.pinnedFingerprint == nil {
                            warningCallout(
                                title: "Unpinned TLS certificate",
                                message:
                                    "This enrollment link does not include a pinned certificate fingerprint. "
                                    + "Observe will rely on system certificate authorities only."
                            )
                        }
                    } else if let parseError = store.qrParseError {
                        warningCallout(
                            title: "Invalid enrollment link",
                            message: EnrollmentStore.linkErrorMessage(for: parseError),
                            footnote:
                                "Generate a new link with 'observe enroll --link' or enter server details manually."
                        )
                    } else {
                        macOSExpiredOrMissingLinkCard
                    }

                    if let guidance = store.errorGuidance {
                        ObserveReenrollmentBanner(guidance: guidance) {
                            handleGuidanceAction(guidance)
                        }
                    }

                    macOSFooterActions
                }
                .frame(maxWidth: 560, alignment: .leading)
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, onCancel == nil ? 64 : 32)
                .padding(.bottom, ObserveSpacing.xxl)
                .frame(maxWidth: .infinity)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .tint(ObserveColors.accent)
        }

        private var macOSValidLinkHero: some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                ZStack {
                    RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                        .fill(ObserveColors.accentSurface)
                        .frame(width: 48, height: 48)
                        .overlay(
                            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                                .stroke(ObserveColors.accentBorder, lineWidth: 1)
                        )

                    Image(systemName: "link.badge.plus")
                        .font(.system(size: 20, weight: .semibold))
                        .foregroundStyle(ObserveColors.accentText)
                }
                .accessibilityHidden(true)

                Text("Confirm server enrollment")
                    .font(.title.weight(.semibold))
                    .foregroundStyle(ObserveColors.textPrimary)
                    .padding(.top, ObserveSpacing.xs)

                Text(
                    "Review the server URL and TLS certificate below before claiming this single-use "
                        + "enrollment code. Nothing is sent until you choose Enroll."
                )
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
            }
        }

        private var macOSExpiredOrMissingLinkCard: some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("Enrollment link unavailable")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text("Generate a fresh link with 'observe enroll --link' or enter server details manually.")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(ObserveSpacing.md)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }

        private var macOSFooterActions: some View {
            HStack(spacing: ObserveSpacing.md) {
                Button(onCancel == nil ? "Back" : "Cancel", role: .cancel, action: handleCancelAction)
                    .keyboardShortcut(.cancelAction)
                    .disabled(store.claimPhase.isLoading)

                Spacer()

                if store.scannedPayload != nil {
                    Button {
                        Task { await store.claimScannedPayload() }
                    } label: {
                        HStack(spacing: ObserveSpacing.xs) {
                            if store.claimPhase.isLoading {
                                ProgressView()
                                    .controlSize(.small)
                            }
                            Text(store.claimPhase.isLoading ? "Enrolling…" : "Enroll")
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
                    .disabled(!store.canClaimScannedPayload)
                } else {
                    Button("Enter Server Details") {
                        store.openManualEntry()
                    }
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
                }
            }
            .padding(.top, ObserveSpacing.xs)
        }
    }
#endif
