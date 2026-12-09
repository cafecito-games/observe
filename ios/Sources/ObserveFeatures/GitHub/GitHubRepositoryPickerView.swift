// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Searchable repository picker backed by `GET /v1/integrations/github/repositories`.
@MainActor
public struct GitHubRepositoryPickerView: View {
    @Binding private var searchText: String
    private let repositoriesState: Loadable<[ObserveGitHubRepository]>
    private let filteredRepositories: [ObserveGitHubRepository]
    private let selectedFullName: String?
    private let onSelect: (ObserveGitHubRepository) -> Void
    private let onRetry: () -> Void

    public init(
        searchText: Binding<String>,
        repositoriesState: Loadable<[ObserveGitHubRepository]>,
        filteredRepositories: [ObserveGitHubRepository],
        selectedFullName: String?,
        onSelect: @escaping (ObserveGitHubRepository) -> Void,
        onRetry: @escaping () -> Void
    ) {
        self._searchText = searchText
        self.repositoriesState = repositoriesState
        self.filteredRepositories = filteredRepositories
        self.selectedFullName = selectedFullName
        self.onSelect = onSelect
        self.onRetry = onRetry
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            searchField

            switch repositoriesState {
            case .idle,
                .loading:
                HStack(spacing: ObserveSpacing.sm) {
                    ProgressView()
                        .tint(ObserveColors.accent)
                    Text("Loading accessible repositories…")
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(ObserveSpacing.md)
                .background(ObserveColors.surfaceCard)
                .overlay(cardBorder)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))

            case .failed(let error):
                VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                    Text("Could not load repositories")
                        .font(ObserveTypography.cardTitle)
                        .foregroundStyle(ObserveColors.severityWarning)

                    Text(GitHubErrorClassifier.displayMessage(for: error))
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)

                    Button("Retry") {
                        onRetry()
                    }
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .buttonStyle(.plain)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(ObserveSpacing.md)
                .background(ObserveColors.severityWarningSurface)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                        .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))

            case .loaded:
                if filteredRepositories.isEmpty {
                    Text(
                        searchText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                            ? "No accessible repositories were returned for this GitHub connection."
                            : "No repositories match \"\(searchText)\"."
                    )
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(ObserveSpacing.md)
                    .background(ObserveColors.surfaceCard)
                    .overlay(cardBorder)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
                } else {
                    repositoryList
                }
            }
        }
    }

    private var searchField: some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "magnifyingglass")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)

            TextField("Filter repositories (owner/repo)", text: $searchText)
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textPrimary)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()

            if !searchText.isEmpty {
                Button {
                    searchText = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Clear repository filter")
            }
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
        .background(ObserveColors.surfaceControl)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private var repositoryList: some View {
        ScrollView {
            LazyVStack(spacing: 0) {
                ForEach(Array(filteredRepositories.enumerated()), id: \.element.id) { index, repository in
                    repositoryRow(repository)
                    if index + 1 < filteredRepositories.count {
                        Rectangle()
                            .fill(ObserveColors.borderSubtle)
                            .frame(height: 1)
                    }
                }
            }
        }
        .frame(maxHeight: 220)
        .background(ObserveColors.surfaceCard)
        .overlay(cardBorder)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func repositoryRow(_ repository: ObserveGitHubRepository) -> some View {
        let isSelected = repository.fullName == selectedFullName
        return Button {
            onSelect(repository)
        } label: {
            HStack(spacing: ObserveSpacing.sm) {
                Image(systemName: repository.isPrivate ? "lock.fill" : "globe")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(isSelected ? ObserveColors.accent : ObserveColors.textTertiary)
                    .frame(width: 16)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(repository.fullName)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                        .truncationMode(.middle)

                    Text(repository.isPrivate ? "Private" : "Public")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textTertiary)
                }

                Spacer(minLength: ObserveSpacing.sm)

                if isSelected {
                    Image(systemName: "checkmark.circle.fill")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.accent)
                }
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
            .background(isSelected ? ObserveColors.accentSurface : Color.clear)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(repository.fullName), \(repository.isPrivate ? "private" : "public") repository")
        .accessibilityAddTraits(isSelected ? [.isSelected] : [])
    }

    private var cardBorder: some View {
        RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
            .stroke(ObserveColors.borderDefault, lineWidth: 1)
    }
}
