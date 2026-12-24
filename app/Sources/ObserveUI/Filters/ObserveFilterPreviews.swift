// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

#if DEBUG
    @MainActor
    private struct ObserveFilterPrimitivesGallery: View {
        @State private var searchText = "checkout-api"
        @State private var invalidSearchText = "invalid:query["
        @State private var errorsOnly = true

        var body: some View {
            NavigationStack {
                ScrollView {
                    VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                        ObserveTelemetrySearchField(
                            text: $searchText,
                            prompt: "Search transaction names…",
                            accessibilityLabel: "Search transaction names"
                        )

                        ObserveTelemetrySearchField(
                            text: $invalidSearchText,
                            prompt: "Search logs…",
                            validation: .invalid(message: "Unclosed bracket in filter expression"),
                            accessibilityLabel: "Search logs"
                        )

                        ObserveTelemetrySearchField(
                            text: .constant("loading query"),
                            prompt: "Search…",
                            isLoading: true,
                            accessibilityLabel: "Search telemetry"
                        )

                        ObserveFilterChipRail(bleedsToHorizontalEdges: true, accessibilityLabel: "Active filters") {
                            ObserveFilterChip.toggle("error", isSelected: true, selectedTone: .severity(.critical)) {}
                            ObserveFilterChip.toggle("warn", isSelected: true, selectedTone: .severity(.warning)) {}
                            ObserveFilterChip.toggle("info", isSelected: false, selectedTone: .accent) {}
                            ObserveFilterChip.removable(
                                "errors",
                                tone: .severity(.critical),
                                isMonospaced: false,
                                removeAccessibilityLabel: "Remove filter errors only",
                                onRemove: {}
                            )
                            ObserveFilterChip.removable(
                                "service=checkout-api",
                                isMonospaced: true,
                                removeAccessibilityLabel: "Remove filter service equals checkout-api",
                                onRemove: {}
                            )
                            ObserveFilterChip.addFilter(accessibilityLabel: "Add filter") {}
                            ObserveFilterChip.clear(style: .inlineText) {}
                        }

                        VStack(spacing: ObserveSpacing.xs) {
                            ObserveFilterRow(
                                title: "Errors only",
                                subtitle: "Any transaction or child span failed",
                                countText: "3",
                                accessory: .checkmark(isSelected: errorsOnly),
                                action: { errorsOnly.toggle() }
                            )

                            ObserveFilterRow(
                                title: "Service",
                                value: "checkout-api",
                                countText: "18",
                                isValueMonospaced: true,
                                accessory: .disclosure,
                                action: {}
                            )

                            ObserveFilterRow(
                                title: "Environment",
                                value: "Loading values…",
                                isLoading: true,
                                action: {}
                            )

                            ObserveFilterRow(
                                title: "Release",
                                value: "Unavailable",
                                isDisabled: true,
                                action: {}
                            )

                            ObserveFilterRow(
                                title: "Add tag filter",
                                subtitle: "Region, route, customer tier…",
                                accessory: .add,
                                action: {}
                            )
                        }
                        .padding(ObserveSpacing.md)
                        .background(ObserveColors.surfaceCard)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
                    }
                    .padding(ObserveSpacing.xl)
                }
                .background(ObserveColors.backgroundPrimary)
                .navigationTitle("Filter Primitives")
            }
        }
    }

    #Preview("Filter Primitives — Dark") {
        ObserveFilterPrimitivesGallery()
            .preferredColorScheme(.dark)
    }

    #Preview("Filter Primitives — Light") {
        ObserveFilterPrimitivesGallery()
            .preferredColorScheme(.light)
    }

    #Preview("Filter Primitives — Accessibility XXL") {
        ObserveFilterPrimitivesGallery()
            .preferredColorScheme(.dark)
            .environment(\.dynamicTypeSize, .accessibility5)
    }
#endif
