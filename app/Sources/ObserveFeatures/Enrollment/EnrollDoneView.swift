// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Enrolment confirmation screen matching `EnrollDone.html`, displaying server details,
/// non-secret token prefix, expiry, pinned certificate fingerprint, granted capabilities,
/// and explicit non-grants (no rule editing, no server admin, no ingest config).
@MainActor
public struct EnrollDoneView: View {
    public let summary: EnrolledServerSummary
    public let onStartTriaging: () -> Void
    public let onAddAnotherServer: () -> Void

    public init(
        summary: EnrolledServerSummary,
        onStartTriaging: @escaping () -> Void,
        onAddAnotherServer: @escaping () -> Void
    ) {
        self.summary = summary
        self.onStartTriaging = onStartTriaging
        self.onAddAnotherServer = onAddAnotherServer
    }

    public var body: some View {
        #if os(macOS)
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.xl) {
                    heroHeader
                    metadataCard
                    capabilitiesSection
                    if !summary.projects.isEmpty {
                        projectsSection
                    }
                    macOSFooterActions
                }
                .frame(maxWidth: 560, alignment: .leading)
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, 48)
                .padding(.bottom, ObserveSpacing.xxl)
                .frame(maxWidth: .infinity)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        #else
            VStack(spacing: 0) {
                ScrollView {
                    VStack(alignment: .leading, spacing: ObserveSpacing.xl) {
                        heroHeader

                        metadataCard

                        capabilitiesSection

                        if !summary.projects.isEmpty {
                            projectsSection
                        }
                    }
                    .padding(.horizontal, ObserveSpacing.xl)
                    .padding(.top, ObserveSpacing.xxl)
                    .padding(.bottom, ObserveSpacing.xl)
                }

                footerActions
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        #endif
    }

    private var heroHeader: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            ZStack {
                Circle()
                    .fill(ObserveColors.severityHealthySurface)
                    .frame(width: 64, height: 64)
                    .overlay(
                        Circle()
                            .stroke(ObserveColors.severityHealthyBorder, lineWidth: 1)
                    )

                Image(systemName: "checkmark")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.severityHealthy)
            }
            .accessibilityHidden(true)

            Text("Connected to \(summary.serverName)")
                .font(ObserveTypography.screenTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.top, ObserveSpacing.xs)

            Text(summary.serverURL.absoluteString)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textTertiary)
        }
    }

    private var metadataCard: some View {
        VStack(spacing: 0) {
            metadataRow(
                label: "Token",
                value: "\(summary.tokenPrefix) · scoped",
                valueFont: ObserveTypography.code,
                valueColor: ObserveColors.textPrimary
            )

            dividerLine

            metadataRow(
                label: "Expires",
                value: expiryDisplayText,
                valueFont: ObserveTypography.caption,
                valueColor: ObserveColors.textPrimary
            )

            dividerLine

            metadataRow(
                label: "Certificate",
                value: certificateDisplayText,
                valueFont: ObserveTypography.code,
                valueColor: summary.pinnedFingerprint != nil
                    ? ObserveColors.severityHealthy
                    : ObserveColors.severityWarning
            )

            dividerLine

            metadataRow(
                label: "Stored in",
                value: "Keychain · this \(ObserveDeviceNoun.current) only",
                valueFont: ObserveTypography.caption,
                valueColor: ObserveColors.textPrimary
            )
        }
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func metadataRow(
        label: String,
        value: String,
        valueFont: Font,
        valueColor: Color
    ) -> some View {
        HStack(spacing: ObserveSpacing.md) {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)

            Spacer(minLength: ObserveSpacing.sm)

            Text(value)
                .font(valueFont)
                .foregroundStyle(valueColor)
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.md)
    }

    private var dividerLine: some View {
        Rectangle()
            .fill(ObserveColors.borderSubtle)
            .frame(height: 1)
    }

    private var capabilitiesSection: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("THIS \(ObserveDeviceNoun.current.uppercased()) MAY")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                ForEach(summary.allowedCapabilityDescriptions, id: \.self) { capability in
                    HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                        Image(systemName: "checkmark")
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.severityHealthy)
                            .frame(width: 16)
                            .accessibilityHidden(true)

                        Text(capability)
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.textPrimary)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("Allowed: \(capability)")
                }

                ForEach(summary.deniedCapabilityDescriptions, id: \.self) { denied in
                    HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                        Image(systemName: "minus")
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.textMuted)
                            .frame(width: 16)
                            .accessibilityHidden(true)

                        Text(denied)
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.textTertiary)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("Not allowed: \(denied)")
                }
            }
        }
    }

    private var projectsSection: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("PROJECTS · \(summary.projects.count)")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            LazyVGrid(
                columns: [GridItem(.adaptive(minimum: 96), spacing: ObserveSpacing.xs)],
                alignment: .leading,
                spacing: ObserveSpacing.xs
            ) {
                ForEach(summary.projects, id: \.self) { project in
                    Text(project)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .padding(.horizontal, ObserveSpacing.sm)
                        .padding(.vertical, ObserveSpacing.xs)
                        .background(ObserveColors.surfaceCard)
                        .overlay(
                            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                                .stroke(ObserveColors.borderDefault, lineWidth: 1)
                        )
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                }
            }
        }
    }

    private var expiryDisplayText: String {
        guard let expiresAt = summary.expiresAt else {
            return "No expiry · revoke via CLI"
        }
        let relative = ObserveRelativeTimestampFormatter.format(expiresAt, relativeTo: summary.createdAt)
        return "\(relative) · revoke via CLI"
    }
}

extension EnrollDoneView {
    #if os(macOS)
        internal var macOSFooterActions: some View {
            HStack(spacing: ObserveSpacing.md) {
                Button("Add Another Server", action: onAddAnotherServer)
                    .buttonStyle(.bordered)

                Spacer()

                Button("Open Dashboards", action: onStartTriaging)
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
            }
            .padding(.top, ObserveSpacing.xs)
        }
    #endif

    internal var footerActions: some View {
        VStack(spacing: ObserveSpacing.md) {
            Button(action: onStartTriaging) {
                Text("Start triaging")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textOnAccent)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md + ObserveSpacing.xxs)
                    .background(ObserveColors.accent)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            }
            .buttonStyle(.plain)

            Button("Add another server", action: onAddAnotherServer)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.accentText)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.top, ObserveSpacing.sm)
        .padding(.bottom, ObserveSpacing.xl)
        .background(ObserveColors.backgroundPrimary)
    }

    internal var certificateDisplayText: String {
        if let fingerprint = summary.pinnedFingerprint {
            return "pinned · \(fingerprint.shortDisplay)"
        }
        return "unpinned"
    }
}
