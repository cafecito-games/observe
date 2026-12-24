// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import SwiftUI

/// Horizontally scrolling chip rail designed for telemetry filter bars under Dynamic Type
/// and hardware keyboard focus.
///
/// Set `bleedsToHorizontalEdges` to `true` when embedding inside a horizontally padded parent
/// container so chips scroll edge-to-edge while keeping their resting horizontal inset aligned
/// with sibling controls.
@MainActor
public struct ObserveFilterChipRail<Content: View>: View {
    public let spacing: CGFloat
    public let horizontalInset: CGFloat
    public let bleedsToHorizontalEdges: Bool
    public let accessibilityLabel: String?
    private let content: () -> Content

    public init(
        spacing: CGFloat = ObserveFilterMetrics.chipSpacing,
        horizontalInset: CGFloat = ObserveSpacing.xl,
        bleedsToHorizontalEdges: Bool = false,
        accessibilityLabel: String? = nil,
        @ViewBuilder content: @escaping () -> Content
    ) {
        self.spacing = spacing
        self.horizontalInset = horizontalInset
        self.bleedsToHorizontalEdges = bleedsToHorizontalEdges
        self.accessibilityLabel = accessibilityLabel
        self.content = content
    }

    public var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: spacing) {
                content()
            }
            .padding(.horizontal, horizontalInset)
            .padding(.vertical, ObserveSpacing.xxs)
        }
        .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
        .padding(.horizontal, bleedsToHorizontalEdges ? -horizontalInset : 0)
        .accessibilityElement(children: .contain)
        .modifier(RailAccessibilityLabelModifier(label: accessibilityLabel))
    }
}

@MainActor
private struct RailAccessibilityLabelModifier: ViewModifier {
    let label: String?

    func body(content: Content) -> some View {
        if let label, !label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            content.accessibilityLabel(label)
        } else {
            content
        }
    }
}
