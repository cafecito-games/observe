// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

#if os(macOS)
    extension LogsView {
        internal var macNavigationSubtitle: String {
            if store.isScoped {
                return "\(context.activeServer.displayName) · Logs"
            }
            let range = ObserveRangeSubtitleFormatter.subtitle(for: store.activeTimeRange)
            return "\(context.activeServer.displayName) · \(range)"
        }

        @ViewBuilder
        internal var macLogsToolbarActions: some View {
            Button {
                store.reload()
            } label: {
                Label("Refresh", systemImage: "arrow.clockwise")
            }
            .help("Refresh (⌘R)")

            Button {
                store.togglePause()
            } label: {
                Label(
                    store.isPaused ? "Resume Live Updates" : "Pause Live Updates",
                    systemImage: store.isPaused ? "play" : "pause"
                )
            }
            .help(store.isPaused ? "Resume Live Updates (⌥⌘R)" : "Pause Live Updates (⌥⌘R)")

            Menu {
                ForEach(LogLevel.allCases, id: \.self) { level in
                    Button {
                        store.toggleLevel(level)
                    } label: {
                        if store.filter.selectedLevels.contains(level) {
                            Label(level.rawValue.uppercased(), systemImage: "checkmark")
                        } else {
                            Text(level.rawValue.uppercased())
                        }
                    }
                }
            } label: {
                Label("Level", systemImage: "line.3.horizontal.decrease.circle")
            }
            .help("Filter by Log Level")
        }
    }
#endif
