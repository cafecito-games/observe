// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI
import UniformTypeIdentifiers

/// Drag payload transported by SwiftUI edit-mode drag gestures.
///
/// Strictly carries ephemeral edit UUIDs or a palette widget type — never positional paths or
/// serialized dashboard documents.
public enum DashboardEditDragPayload: Sendable, Hashable, Codable, Transferable {
    case paletteWidget(DashboardWidgetType)
    case widget(UUID)
    case row(UUID)
    case section(UUID)

    public static var transferRepresentation: some TransferRepresentation {
        CodableRepresentation(contentType: .json)
    }
}

/// Line-only drop targets shown during edit-mode drag interactions.
///
/// Every target is a 1D line (vertical insertion caret between widgets, horizontal new-row rule,
/// or horizontal section reorder rule) rather than a 2D rectangular drop zone.
public enum DashboardDropTarget: Sendable, Hashable {
    /// Vertical insertion caret before/between/after widgets inside an existing row.
    case inRowWidgetSlot(sectionID: UUID, rowID: UUID, insertionIndex: Int)
    /// Full-width horizontal rule creating a new medium row (or moving a row) inside a section.
    case newRow(sectionID: UUID, rowInsertionIndex: Int)
    /// Full-width horizontal rule reordering a section relative to other sections.
    case sectionReorder(sectionInsertionIndex: Int)
}
