// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

#if os(macOS)
    extension MetricsView {
        internal var macNavigationSubtitle: String {
            let range = ObserveRangeSubtitleFormatter.subtitle(for: store.query.timeRange)
            return "\(context.activeServer.displayName) · \(range)"
        }

        @ViewBuilder
        internal var macMetricsToolbarActions: some View {
            Menu {
                ForEach(TimeRange.standardPresets, id: \.self) { preset in
                    Button {
                        if syncsWithShellTimeRange {
                            context.setTimeRange(preset)
                        }
                        Task { await store.setTimeRange(preset) }
                    } label: {
                        let label = ObserveRangeSubtitleFormatter.subtitle(for: preset)
                        if store.query.timeRange == preset {
                            Label(label, systemImage: "checkmark")
                        } else {
                            Text(label)
                        }
                    }
                }
            } label: {
                Label(
                    ObserveRangeSubtitleFormatter.subtitle(for: store.query.timeRange),
                    systemImage: "clock"
                )
                .labelStyle(.titleAndIcon)
            }
            .help("Time Range (⌃⌘1–⌃⌘5)")

            Button {
                Task { await store.refresh() }
            } label: {
                Label("Refresh", systemImage: "arrow.clockwise")
            }
            .help("Refresh (⌘R)")
        }
    }
#endif
