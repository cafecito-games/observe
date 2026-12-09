// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

extension FileGitHubIssueSheetView {
    internal var inlineRepoLinkView: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("Choose a GitHub repository")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(
                    "Link project \(store.issue.projectID) to a repository so Observe knows where "
                        + "to file issues."
                )
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
            }

            GitHubRepositoryPickerView(
                searchText: $store.repositorySearchText,
                repositoriesState: store.repositoriesState,
                filteredRepositories: store.filteredRepositories,
                selectedFullName: store.selectedRepositoryFullName,
                onSelect: { repository in
                    store.selectRepository(repository)
                },
                onRetry: {
                    Task { await store.reloadRepositories() }
                }
            )

            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("Default labels (optional, comma-separated)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)

                TextField("bug, production", text: $store.defaultLabelsText)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .padding(.horizontal, ObserveSpacing.md)
                    .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
                    .background(ObserveColors.surfaceControl)
                    .overlay(inputBorder)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }

            Button {
                Task { await store.linkSelectedRepositoryAndContinue() }
            } label: {
                HStack(spacing: ObserveSpacing.sm) {
                    if store.isLinkingRepository {
                        ProgressView()
                            .tint(ObserveColors.textOnAccent)
                    }
                    Text(store.isLinkingRepository ? "Linking…" : "Link Repository & Continue")
                        .font(ObserveTypography.bodySemibold)
                }
                .foregroundStyle(ObserveColors.textOnAccent)
                .frame(maxWidth: .infinity)
                .frame(minHeight: 46)
                .background(store.canLinkRepository ? ObserveColors.accent : ObserveColors.surfaceTrack)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!store.canLinkRepository)
        }
    }

    internal var filingFormView: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
            targetRepositoryField
            titleField
            labelsField
            triageNoteField

            if let preview = store.preview {
                diagnosticSectionsCard(preview: preview)
            }

            Button {
                Task { await store.submit() }
            } label: {
                HStack(spacing: ObserveSpacing.sm) {
                    if store.isSubmitting {
                        ProgressView()
                            .tint(ObserveColors.textOnAccent)
                    }
                    Text(store.isSubmitting ? "Filing GitHub Issue…" : "File GitHub Issue")
                        .font(ObserveTypography.bodySemibold)
                }
                .foregroundStyle(ObserveColors.textOnAccent)
                .frame(maxWidth: .infinity)
                .frame(minHeight: 48)
                .background(store.canSubmit ? ObserveColors.accent : ObserveColors.surfaceTrack)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!store.canSubmit)
        }
    }

    private var targetRepositoryField: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("TARGET REPOSITORY")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            if store.targetRepositoryOptions.count > 1 {
                Menu {
                    ForEach(store.targetRepositoryOptions, id: \.self) { repoFullName in
                        Button {
                            store.selectedRepositoryFullName = repoFullName
                        } label: {
                            if repoFullName == store.selectedRepositoryFullName {
                                Label(repoFullName, systemImage: "checkmark")
                            } else {
                                Text(repoFullName)
                            }
                        }
                    }
                } label: {
                    HStack {
                        Text(store.selectedRepositoryFullName ?? "Select repository")
                            .font(ObserveTypography.code)
                            .foregroundStyle(ObserveColors.textPrimary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        Spacer()
                        Image(systemName: "chevron.up.chevron.down")
                            .font(ObserveTypography.microLabel)
                            .foregroundStyle(ObserveColors.textTertiary)
                    }
                    .padding(.horizontal, ObserveSpacing.md)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.surfaceControl)
                    .overlay(inputBorder)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                }
            } else {
                Text(store.selectedRepositoryFullName ?? "")
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, ObserveSpacing.md)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.surfaceCard)
                    .overlay(cardBorder)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
        }
    }

    private var titleField: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("ISSUE TITLE")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            TextField("Issue title", text: $store.titleText)
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
                .background(ObserveColors.surfaceControl)
                .overlay(inputBorder)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
    }

    private var labelsField: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("LABELS (COMMA-SEPARATED)")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            TextField("bug, on-call", text: $store.labelsText)
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textPrimary)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
                .background(ObserveColors.surfaceControl)
                .overlay(inputBorder)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))

            if !store.parsedLabels.isEmpty {
                ObserveFlowLayout(horizontalSpacing: ObserveSpacing.xs, verticalSpacing: ObserveSpacing.xs) {
                    ForEach(store.parsedLabels, id: \.self) { label in
                        Text(label)
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.accentText)
                            .padding(.horizontal, ObserveSpacing.sm)
                            .padding(.vertical, ObserveSpacing.xs)
                            .background(ObserveColors.accentSurface)
                            .overlay(
                                Capsule()
                                    .stroke(ObserveColors.accentBorder, lineWidth: 1)
                            )
                            .clipShape(Capsule())
                    }
                }
                .padding(.top, ObserveSpacing.xxs)
            }
        }
    }

    private var triageNoteField: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("TRIAGE NOTE FOR AGENT (OPTIONAL)")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            TextField(
                "Add deployment context, repro hints, or priority notes…",
                text: $store.additionalNotes,
                axis: .vertical
            )
            .font(ObserveTypography.body)
            .foregroundStyle(ObserveColors.textPrimary)
            .lineLimit(3...6)
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
            .background(ObserveColors.surfaceControl)
            .overlay(inputBorder)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
    }

    private func diagnosticSectionsCard(preview: ObserveDiagnosticBundlePreview) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack {
                Text("ATTACHED DIAGNOSTICS")
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)
                Spacer()
                if preview.redactionsApplied > 0 {
                    Text("\(preview.redactionsApplied) scrubbed")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }

            VStack(spacing: 0) {
                ForEach(Array(preview.sections.enumerated()), id: \.element.id) { index, section in
                    diagnosticSectionRow(section)
                    if index + 1 < preview.sections.count {
                        Rectangle()
                            .fill(ObserveColors.borderSubtle)
                            .frame(height: 1)
                    }
                }
            }
            .background(ObserveColors.surfaceCard)
            .overlay(cardBorder)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))

            if preview.truncated {
                truncationNoticeRow
            }
        }
    }

    private func diagnosticSectionRow(_ section: ObserveDiagnosticBundleSection) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: section.included ? "checkmark.circle.fill" : "minus.circle")
                .font(ObserveTypography.caption)
                .foregroundStyle(section.included ? ObserveColors.severityHealthy : ObserveColors.textMuted)
                .accessibilityHidden(true)

            Text(section.title)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(section.included ? ObserveColors.textPrimary : ObserveColors.textTertiary)

            Spacer()

            if section.truncated {
                Text("trimmed")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.severityWarning)
            } else if section.itemCount > 0 {
                Text("\(section.itemCount)")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
    }

    private var truncationNoticeRow: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            Image(systemName: "info.circle.fill")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            Text(
                "Some lower-priority diagnostic sections were shortened to fit GitHub's "
                    + "issue body size limit."
            )
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textSecondary)
        }
    }

    internal func filedOutcomeView(
        iconName: String,
        iconColor: Color,
        title: String,
        subtitle: String,
        links: [ObserveIssueGitHubLink]
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Image(systemName: iconName)
                    .font(.title2)
                    .foregroundStyle(iconColor)
                    .accessibilityHidden(true)

                Text(title)
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(subtitle)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            VStack(spacing: ObserveSpacing.sm) {
                ForEach(links) { link in
                    outcomeLinkRow(link)
                }
            }

            Button {
                onDismiss()
            } label: {
                Text("Done")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textOnAccent)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 46)
                    .background(ObserveColors.accent)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            }
            .buttonStyle(.plain)
        }
    }

    private func outcomeLinkRow(_ link: ObserveIssueGitHubLink) -> some View {
        Link(destination: link.htmlURL) {
            HStack(spacing: ObserveSpacing.md) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(link.reference)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.accentText)

                    Text(link.title)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                }
                Spacer()
                Image(systemName: "arrow.up.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
            .padding(ObserveSpacing.md)
            .background(ObserveColors.surfaceCard)
            .overlay(cardBorder)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }
        .buttonStyle(.plain)
    }

    internal var cardBorder: some View {
        RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
            .stroke(ObserveColors.borderDefault, lineWidth: 1)
    }

    internal var inputBorder: some View {
        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
            .stroke(ObserveColors.borderDefault, lineWidth: 1)
    }
}
