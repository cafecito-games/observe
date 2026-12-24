// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Adaptive top-level navigation container mode selected from the horizontal size class.
public enum ObserveShellLayoutMode: Sendable, Hashable {
    /// Compact widths (iPhone, narrow iPad Slide Over): five-tab `TabView` (Dashboards, Issues,
    /// Logs, Metrics, Traces), each with its own `NavigationStack`.
    case compactTabs
    /// Regular widths (iPad): `NavigationSplitView` sidebar with `DASHBOARDS` catalog rows above
    /// `EXPLORE` destinations (Issues, Logs, Metrics, Traces) and the active stack in detail.
    case regularSplitView

    /// Resolves the shell layout mode for the given horizontal size class.
    ///
    /// Always resolves to ``regularSplitView`` on macOS regardless of input size class; uses
    /// iPhone-first `.compactTabs` fallback when unspecified on iOS.
    public static func resolve(horizontalSizeClass: UserInterfaceSizeClass?) -> ObserveShellLayoutMode {
        #if os(macOS)
            // macOS always uses the regular split-view shell; compact tab shell is iOS-only.
            _ = horizontalSizeClass
            return .regularSplitView
        #else
            switch horizontalSizeClass {
            case .regular:
                return .regularSplitView
            case .compact,
                .none:
                return .compactTabs
            @unknown default:
                return .compactTabs
            }
        #endif
    }
}
