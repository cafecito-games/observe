// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

#if os(macOS)
    extension ManualEnrollView {
        internal var macOSManualFormCard: some View {
            VStack(spacing: 0) {
                macOSFormRow(label: "Server URL") {
                    ObserveASCIITextField(
                        placeholder: "https://observe.example.com:8443",
                        text: $store.manualServerURL,
                        isMonospaced: true,
                        isMultiline: false,
                        fontSize: 12,
                        accessibilityLabelText: "Server URL"
                    )
                    .frame(height: 24)
                }

                macOSFormDivider

                macOSFormRow(label: "Profile name") {
                    TextField("Optional (e.g. prod)", text: $store.manualProfileName)
                        .textFieldStyle(.roundedBorder)
                        .font(ObserveTypography.body)
                        .observePlainTextEntry()
                        .accessibilityLabel("Profile name (optional)")
                }

                macOSFormDivider

                macOSFormRow(label: "Device token") {
                    SecureField("obs_dev_…", text: $store.manualToken)
                        .textFieldStyle(.roundedBorder)
                        .font(.system(size: 12, design: .monospaced))
                        .observePlainTextEntry()
                        .accessibilityLabel("Device token")
                }

                macOSFormDivider

                macOSFormRow(label: "Fingerprint") {
                    ObserveASCIITextField(
                        placeholder: "sha256:0123456789abcdef…",
                        text: $store.manualFingerprint,
                        isMonospaced: true,
                        isMultiline: false,
                        fontSize: 12,
                        accessibilityLabelText: "Certificate fingerprint (SHA-256)",
                        onSubmit: {
                            store.saveManualEnrollment()
                        }
                    )
                    .frame(height: 24)
                }
            }
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }

        private func macOSFormRow<Control: View>(
            label: String,
            @ViewBuilder control: () -> Control
        ) -> some View {
            HStack(alignment: .center, spacing: ObserveSpacing.md) {
                Text(label)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .frame(width: 112, alignment: .leading)

                control()
                    .frame(maxWidth: .infinity)
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, 8)
        }

        private var macOSFormDivider: some View {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
                .padding(.leading, ObserveSpacing.md)
        }
    }

    internal struct MacOSRootTitleModifier: ViewModifier {
        let title: String?

        func body(content: Content) -> some View {
            if let title {
                content.navigationTitle(title)
            } else {
                content
            }
        }
    }
#endif
