// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Project selection stays available even when the project catalog cannot load.
struct ProjectFilterChip: View {
    let project: String?
    let system: any SystemService
    var discoveredIDs: [String] = []
    let onSelect: (String?) -> Void

    @State private var projects: [ProjectSummary] = []
    @State private var failed = false
    @State private var retry = 0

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
            ObserveFilterChipLabel(
                title: project.map { "Project: \(label(for: $0))" } ?? "All projects",
                isSelected: project != nil,
                trailingSystemImage: "chevron.down"
            )
        }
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
