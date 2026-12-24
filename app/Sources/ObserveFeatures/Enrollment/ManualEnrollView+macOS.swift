// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(macOS)
    import AppKit
    import ObserveKit
    import ObserveUI
    import SwiftUI

    extension ManualEnrollView {
        internal var isManualExpanded: Bool {
            manualExpandedOverride ?? (storedManualExpanded || store.manualValidationError != nil)
        }

        private var manualExpandedBinding: Binding<Bool> {
            Binding(
                get: { isManualExpanded },
                set: { newValue in
                    manualExpandedOverride = newValue
                    storedManualExpanded = newValue
                }
            )
        }

        private var isEnrollmentLinkEmpty: Bool {
            store.enrollmentLinkInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }

        internal var macOSBody: some View {
            ScrollView {
                VStack(alignment: .center, spacing: 0) {
                    macOSHeroHeader
                        .padding(.bottom, ObserveSpacing.lg)

                    if let bannerGuidance {
                        ObserveReenrollmentBanner(guidance: bannerGuidance)
                            .padding(.bottom, ObserveSpacing.md)
                    }

                    macOSEnrollmentLinkCard

                    macOSOrDivider
                        .padding(.vertical, ObserveSpacing.md)

                    macOSManualDisclosureSection

                    macOSKeychainFooter
                        .padding(.top, ObserveSpacing.md)

                    if let onCancel {
                        HStack {
                            Spacer()
                            Button("Cancel", role: .cancel, action: onCancel)
                                .keyboardShortcut(.cancelAction)
                        }
                        .padding(.top, ObserveSpacing.md)
                    }
                }
                .frame(maxWidth: 560, alignment: .leading)
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, onCancel == nil ? (isManualExpanded ? 32 : 64) : 28)
                .padding(.bottom, ObserveSpacing.xl)
                .frame(maxWidth: .infinity, alignment: .top)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .tint(ObserveColors.accent)
            .modifier(MacOSRootTitleModifier(title: onCancel == nil ? "Observe" : nil))
            .task(id: didCopyCommand) {
                guard didCopyCommand else {
                    return
                }
                try? await Task.sleep(for: .seconds(1.5))
                if !Task.isCancelled {
                    didCopyCommand = false
                }
            }
        }

        private var macOSHeroHeader: some View {
            VStack(spacing: ObserveSpacing.md) {
                macOSAppIcon

                Text("Connect to an Observe server")
                    .font(.title.weight(.semibold))
                    .foregroundStyle(ObserveColors.textPrimary)
                    .multilineTextAlignment(.center)

                Text(
                    "Observe uses a device token minted by the observe CLI. "
                        + "Your CLI login is never shared with this \(ObserveDeviceNoun.current)."
                )
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.center)
                .lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity)
        }

        @ViewBuilder
        private var macOSAppIcon: some View {
            let isBundledApp = Bundle.main.bundleURL.pathExtension == "app"
            if isBundledApp, let appIcon = NSApp?.applicationIconImage {
                Image(nsImage: appIcon)
                    .resizable()
                    .interpolation(.high)
                    .frame(width: 64, height: 64)
                    .accessibilityHidden(true)
            } else {
                ZStack {
                    RoundedRectangle(cornerRadius: 16, style: .continuous)
                        .fill(ObserveColors.accentSurface)
                        .frame(width: 64, height: 64)
                        .overlay(
                            RoundedRectangle(cornerRadius: 16, style: .continuous)
                                .stroke(ObserveColors.accentBorder, lineWidth: 1)
                        )

                    Image(systemName: "chart.line.uptrend.xyaxis")
                        .font(.system(size: 28, weight: .semibold))
                        .foregroundStyle(ObserveColors.accent)
                }
                .accessibilityHidden(true)
            }
        }

        private var macOSEnrollmentLinkCard: some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                HStack(alignment: .center, spacing: ObserveSpacing.sm) {
                    Text("ENROLLMENT LINK")
                        .font(ObserveTypography.sectionHeader)
                        .tracking(ObserveTypography.sectionHeaderTracking)
                        .foregroundStyle(ObserveColors.textTertiary)

                    Spacer()

                    Text("Recommended")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)
                        .padding(.horizontal, ObserveSpacing.sm)
                        .padding(.vertical, 2)
                        .background(ObserveColors.accentSurface)
                        .overlay(
                            Capsule()
                                .stroke(ObserveColors.accentBorder, lineWidth: 1)
                        )
                        .clipShape(Capsule())
                }

                Text("On any machine where the observe CLI is signed in, run:")
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)

                macOSCommandWellRow

                Text("⌘-click the printed observe://enroll link to open it here, or paste it below.")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .fixedSize(horizontal: false, vertical: true)

                macOSEnrollmentLinkInputRow

                if let linkError = store.enrollmentLinkError {
                    HStack(alignment: .top, spacing: ObserveSpacing.xs) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.severityWarning)
                            .accessibilityHidden(true)

                        Text(linkError)
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.textPrimary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(.top, ObserveSpacing.xxs)
                }
            }
            .padding(20)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }

        private var macOSCommandWellRow: some View {
            HStack(spacing: ObserveSpacing.sm) {
                Text(Self.enrollmentCommand)
                    .font(.system(size: 12, design: .monospaced))
                    .foregroundStyle(ObserveColors.textPrimary)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(ObserveSpacing.md)
                    .background(ObserveColors.surfaceRecessed)
                    .overlay(
                        RoundedRectangle(cornerRadius: 10, style: .continuous)
                            .stroke(ObserveColors.borderSubtle, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))

                Button {
                    pasteboard.writeString(Self.enrollmentCommand)
                    didCopyCommand = true
                } label: {
                    Label(
                        didCopyCommand ? "Copied" : "Copy",
                        systemImage: didCopyCommand ? "checkmark" : "doc.on.doc"
                    )
                    .font(ObserveTypography.bodySecondary)
                }
                .buttonStyle(.borderless)
                .foregroundStyle(
                    didCopyCommand ? ObserveColors.severityHealthy : ObserveColors.textSecondary
                )
                .help("Copy command")
                .accessibilityLabel("Copy observe enroll command")
            }
        }

        private var macOSEnrollmentLinkInputRow: some View {
            HStack(spacing: ObserveSpacing.sm) {
                ObserveASCIITextField(
                    placeholder: "observe://enroll?…",
                    text: $store.enrollmentLinkInput,
                    isMonospaced: true,
                    isMultiline: false,
                    fontSize: 12,
                    accessibilityLabelText: "Enrollment link",
                    accessibilityHintText: "Paste an observe://enroll link from the CLI",
                    onSubmit: {
                        _ = store.submitEnrollmentLink()
                    }
                )
                .frame(height: 24)

                PasteButton(payloadType: String.self) { pastedStrings in
                    guard let first = pastedStrings.first else {
                        return
                    }
                    _ = store.submitEnrollmentLink(first)
                }
                .labelStyle(.titleOnly)
                .help("Paste enrollment link from clipboard")

                macOSContinueButton
            }
        }

        @ViewBuilder
        private var macOSContinueButton: some View {
            if isManualExpanded {
                Button("Continue") {
                    _ = store.submitEnrollmentLink()
                }
                .buttonStyle(.bordered)
                .disabled(isEnrollmentLinkEmpty)
            } else {
                Button("Continue") {
                    _ = store.submitEnrollmentLink()
                }
                .buttonStyle(.borderedProminent)
                .keyboardShortcut(.defaultAction)
                .disabled(isEnrollmentLinkEmpty)
            }
        }

        private var macOSOrDivider: some View {
            HStack(spacing: ObserveSpacing.md) {
                Rectangle()
                    .fill(ObserveColors.borderSubtle)
                    .frame(height: 1)

                Text("or")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textTertiary)

                Rectangle()
                    .fill(ObserveColors.borderSubtle)
                    .frame(height: 1)
            }
        }

        private var macOSManualDisclosureSection: some View {
            DisclosureGroup(isExpanded: manualExpandedBinding) {
                VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                    if let validationError = store.manualValidationError {
                        validationErrorBanner(validationError)
                    }

                    macOSManualFormCard

                    HStack {
                        Spacer()
                        Button("Save Server") {
                            store.saveManualEnrollment()
                        }
                        .buttonStyle(.borderedProminent)
                        .keyboardShortcut(.defaultAction)
                    }
                }
                .padding(.top, ObserveSpacing.md)
            } label: {
                Text("Enter server details manually")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }

        private var macOSKeychainFooter: some View {
            HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                Image(systemName: "lock.shield")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.severityHealthy)
                    .accessibilityHidden(true)

                Text(
                    "Stored in this \(ObserveDeviceNoun.current)'s data-protection Keychain only — "
                        + "never synced or backed up — and verified against the pinned certificate "
                        + "on every request."
                )
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textTertiary)
                .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
#endif
