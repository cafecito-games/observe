// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Reusable project picker menu that loads projects from ``SystemService`` and stays usable even
/// when the project catalog cannot load.
@MainActor
struct ProjectPickerMenu<LabelContent: View>: View {
    let project: String?
    let system: any SystemService
    var discoveredIDs: [String] = []
    let onSelect: (String?) -> Void
    let labelContent: (_ resolvedSelectedLabel: String?) -> LabelContent

    @State private var projects: [ProjectSummary] = []
    @State private var failed = false
    @State private var retry = 0

    init(
        project: String?,
        system: any SystemService,
        discoveredIDs: [String] = [],
        onSelect: @escaping (String?) -> Void,
        @ViewBuilder labelContent: @escaping (_ resolvedSelectedLabel: String?) -> LabelContent
    ) {
        self.project = project
        self.system = system
        self.discoveredIDs = discoveredIDs
        self.onSelect = onSelect
        self.labelContent = labelContent
    }

    var body: some View {
        Menu {
            Picker("Project", selection: Binding(get: { project }, set: onSelect)) {
                Text("All projects").tag(String?.none)
                ForEach(projectIDs, id: \.self) { identifier in
                    Text(label(for: identifier)).tag(Optional(identifier))
                }
            }
            if failed {
                Button("Retry loading projects") { retry += 1 }
            }
        } label: {
            labelContent(project.map { label(for: $0) })
        }
        .observeChipMenuStyle()
        #if os(macOS)
            .focusedSceneValue(
                \.observeProjectCommandContext,
                ObserveProjectCommandContext(
                    projects: projectIDs,
                    selectedProject: project,
                    selectProject: { @MainActor selected in
                        onSelect(selected)
                    }
                )
            )
        #endif
        .task(id: retry) {
            failed = false
            do {
                projects = try await system.fetchProjects()
            } catch {
                failed = !Task.isCancelled
            }
        }
    }

    private var projectIDs: [String] {
        var identifiers = Set(projects.map(\.id) + discoveredIDs)
        if let project { identifiers.insert(project) }
        return identifiers.sorted()
    }

    private func label(for identifier: String) -> String {
        guard let slug = projects.first(where: { $0.id == identifier })?.slug,
            !slug.isEmpty, slug != identifier
        else { return identifier }
        return "\(slug) (\(identifier))"
    }
}

/// Project selection stays available even when the project catalog cannot load.
struct ProjectFilterChip: View {
    let project: String?
    let system: any SystemService
    var discoveredIDs: [String] = []
    let onSelect: (String?) -> Void

    var body: some View {
        ProjectPickerMenu(
            project: project,
            system: system,
            discoveredIDs: discoveredIDs,
            onSelect: onSelect
        ) { selectedLabel in
            ObserveFilterChipLabel(
                title: selectedLabel.map { "Project: \($0)" } ?? "All projects",
                isSelected: project != nil,
                trailingSystemImage: "chevron.down"
            )
        }
    }
}
