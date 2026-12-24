// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Enrolment setup view supporting manual URL/token/fingerprint entry on iOS and the primary
/// Enrollment Link + manual disclosure workflow on macOS (§3.3).
@MainActor
public struct ManualEnrollView: View {
    internal static let enrollmentCommand = "observe enroll --link"

    @Bindable internal var store: EnrollmentStore
    internal let bannerGuidance: ObserveErrorGuidance?
    internal let onCancel: (() -> Void)?
    internal let pasteboard: any ObservePasteboardProviding

    #if os(macOS)
        @SceneStorage("observe.window.enrollDisclosure") internal var storedManualExpanded: Bool = false
        @State internal var manualExpandedOverride: Bool?
        @State internal var didCopyCommand: Bool = false
    #endif

    public init(
        store: EnrollmentStore,
        bannerGuidance: ObserveErrorGuidance? = nil,
        onCancel: (() -> Void)? = nil,
        pasteboard: any ObservePasteboardProviding = SystemObservePasteboard.shared,
        initialManualEntryExpanded: Bool? = nil
    ) {
        self.store = store
        self.bannerGuidance = bannerGuidance
        self.onCancel = onCancel
        self.pasteboard = pasteboard
        #if os(macOS)
            _manualExpandedOverride = State(initialValue: initialManualEntryExpanded)
        #else
            _ = initialManualEntryExpanded
        #endif
    }

    public var body: some View {
        #if os(macOS)
            macOSBody
        #else
            iOSBody
        #endif
    }

    // MARK: - iOS Body (Unchanged)

    private var iOSBody: some View {
        VStack(spacing: 0) {
            headerBar

            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                    introSection

                    if let validationError = store.manualValidationError {
                        validationErrorBanner(validationError)
                    }

                    formFieldsCard

                    securityNotice
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.bottom, ObserveSpacing.xl)
            }

            footerActions
        }
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
    }

    private var headerBar: some View {
        HStack {
            #if os(iOS)
                Button("Scanner") {
                    store.returnToScanner()
                }
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.accentText)
            #else
                Color.clear
                    .frame(width: 60, height: 24)
                    .accessibilityHidden(true)
            #endif

            Spacer()

            Text("Manual setup")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            Spacer()

            Color.clear
                .frame(width: 60, height: 24)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.top, ObserveSpacing.md)
        .padding(.bottom, ObserveSpacing.sm)
    }

    private var introSection: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("Enter URL and token")
                .font(ObserveTypography.detailTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            Text(
                "Connect manually with an HTTPS server URL, a device bearer token, and the server's "
                    + "SHA-256 TLS certificate fingerprint."
            )
            .font(ObserveTypography.bodySecondary)
            .foregroundStyle(ObserveColors.textSecondary)
            .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var formFieldsCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            fieldGroup(label: "SERVER URL") {
                TextField("https://observe.example.com:8443", text: $store.manualServerURL)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .observeKeyboard(.url)
                    .observePlainTextEntry()
                    .padding(ObserveSpacing.md)
                    .background(ObserveColors.surfaceRecessed)
                    .overlay(fieldBorder)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }

            fieldGroup(label: "PROFILE NAME (OPTIONAL)") {
                TextField("prod", text: $store.manualProfileName)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .observePlainTextEntry()
                    .padding(ObserveSpacing.md)
                    .background(ObserveColors.surfaceRecessed)
                    .overlay(fieldBorder)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }

            fieldGroup(label: "DEVICE TOKEN") {
                SecureField("obs_dev_…", text: $store.manualToken)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .observePlainTextEntry()
                    .padding(ObserveSpacing.md)
                    .background(ObserveColors.surfaceRecessed)
                    .overlay(fieldBorder)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }

            fieldGroup(label: "CERTIFICATE FINGERPRINT (SHA-256)") {
                TextField("sha256:0123456789abcdef…", text: $store.manualFingerprint)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .observePlainTextEntry()
                    .padding(ObserveSpacing.md)
                    .background(ObserveColors.surfaceRecessed)
                    .overlay(fieldBorder)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
        }
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func fieldGroup<Content: View>(
        label: String,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(label)
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
            content()
        }
    }

    private var fieldBorder: some View {
        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
            .stroke(ObserveColors.borderSubtle, lineWidth: 1)
    }

    internal func validationErrorBanner(_ message: String) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            Text(message)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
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

    private var securityNotice: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            Image(systemName: "lock.shield")
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.severityHealthy)
                .accessibilityHidden(true)

            Text(
                "Stored in this \(ObserveDeviceNoun.current)'s Keychain only (never backed up or synced) "
                    + "and verified against the pinned certificate fingerprint on every request."
            )
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textTertiary)
            .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var footerActions: some View {
        VStack(spacing: ObserveSpacing.md) {
            Button {
                store.saveManualEnrollment()
            } label: {
                Text("Save server")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textOnAccent)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md + ObserveSpacing.xxs)
                    .background(ObserveColors.accent)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            }
            .buttonStyle(.plain)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.top, ObserveSpacing.sm)
        .padding(.bottom, ObserveSpacing.xl)
        .background(ObserveColors.backgroundPrimary)
    }
}
