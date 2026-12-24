// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Platform-neutral navigation title display mode matching iOS `.inline`/`.large`/`.automatic`.
public enum ObserveNavigationTitleDisplayMode: Sendable, Hashable {
    case automatic
    case inline
    case large
}

/// Platform-neutral sheet sizing preset replacing iOS `.presentationDetents` with macOS
/// `.presentationSizing` and explicit desktop sheet dimensions.
public enum ObserveSheetSizing: Sendable, Hashable {
    /// Compact modal form such as direct trace lookup or rename filter (`440 pt` wide on macOS).
    case compactForm
    /// Standard resizable form sheet such as saved filters (`520–560 × 420–520 pt` on macOS).
    case form
    /// Larger resizable workflow sheet such as filter builders (`640 × 560 pt` on macOS).
    case page
    /// Add-server enrollment sheet (`560 × 640 pt` ideal on macOS; default sheet on iOS).
    case enrollment
    /// Paste YAML replacement sheet (`720 × 560 pt` page on macOS; default sheet on iOS).
    case pasteYAML
    /// Metric picker sheet (`560 × 600 pt` form on macOS; default sheet on iOS).
    case metricPicker
    /// File GitHub issue sheet (`560 × 520 pt` form on macOS; default sheet on iOS).
    case gitHubIssue
}

/// Platform-neutral keyboard intent replacing iOS-only `UIKeyboardType`.
public enum ObserveKeyboardKind: Sendable, Hashable {
    case url
    case numberPad
    case decimalPad
    case numbersAndPunctuation
}

/// Focused-scene refresh action published by `.observeRefreshable` so macOS View ▸ Refresh (⌘R)
/// and toolbar refresh buttons invoke the same async refresh as pull-to-refresh on iOS.
public struct ObserveRefreshAction: Sendable {
    private let handler: @MainActor @Sendable () async -> Void

    public init(_ handler: @escaping @MainActor @Sendable () async -> Void) {
        self.handler = handler
    }

    @MainActor
    public func callAsFunction() async {
        await handler()
    }
}

private struct ObserveRefreshActionFocusedValueKey: FocusedValueKey {
    typealias Value = ObserveRefreshAction
}

extension FocusedValues {
    /// Active screen's refresh handler published via `.observeRefreshable`.
    public var observeRefreshAction: ObserveRefreshAction? {
        get { self[ObserveRefreshActionFocusedValueKey.self] }
        set { self[ObserveRefreshActionFocusedValueKey.self] = newValue }
    }
}

extension EnvironmentValues {
    /// Platform-portable horizontal size class.
    ///
    /// Proxies SwiftUI's `horizontalSizeClass` on iOS/iPadOS so simulator and unit-test overrides
    /// work transparently, and always returns `.regular` on macOS where `horizontalSizeClass` is
    /// unavailable and windows always render the regular split-view layout.
    public var observeHorizontalSizeClass: UserInterfaceSizeClass? {
        #if os(macOS)
            // macOS windows always render the regular split-view shell; horizontalSizeClass is iOS-only.
            return .regular
        #else
            return horizontalSizeClass
        #endif
    }
}

extension View {
    /// Applies `.navigationBarTitleDisplayMode` on iOS; reviewed no-op on macOS where window
    /// titles always live in the unified toolbar without inline/large display modes.
    @ViewBuilder
    public func observeNavigationTitleDisplayMode(_ mode: ObserveNavigationTitleDisplayMode) -> some View {
        #if os(iOS)
            switch mode {
            case .automatic:
                self.navigationBarTitleDisplayMode(.automatic)
            case .inline:
                self.navigationBarTitleDisplayMode(.inline)
            case .large:
                self.navigationBarTitleDisplayMode(.large)
            }
        #else
            // Reviewed omission: macOS titles live in the unified toolbar and have no display modes.
            self
        #endif
    }

    /// Presents a persistent search field in the navigation bar drawer on iOS and in the unified
    /// window toolbar (⌘F-focusable) on macOS.
    @ViewBuilder
    public func observeSearchable(
        text: Binding<String>,
        prompt: String
    ) -> some View {
        #if os(iOS)
            self.searchable(
                text: text,
                placement: .navigationBarDrawer(displayMode: .always),
                prompt: prompt
            )
        #else
            self.searchable(
                text: text,
                placement: .toolbar,
                prompt: prompt
            )
        #endif
    }

    /// Applies sheet detents (and optional drag indicator) on iOS, and `.presentationSizing` plus
    /// desktop frame bounds on macOS without touch detent/grabber artefacts.
    @ViewBuilder
    public func observeSheetSizing(
        _ sizing: ObserveSheetSizing,
        showDragIndicatorOnIOS: Bool = true
    ) -> some View {
        #if os(iOS)
            observeIOSSheetSizing(sizing, showDragIndicator: showDragIndicatorOnIOS)
        #elseif os(macOS)
            observeMacOSSheetSizing(sizing)
        #else
            self
        #endif
    }

    #if os(iOS)
        @ViewBuilder
        private func observeIOSSheetSizing(
            _ sizing: ObserveSheetSizing,
            showDragIndicator: Bool
        ) -> some View {
            switch sizing {
            case .compactForm:
                self
                    .presentationDetents([.medium])
                    .presentationDragIndicator(showDragIndicator ? .visible : .automatic)
            case .form,
                .page:
                self
                    .presentationDetents([.medium, .large])
                    .presentationDragIndicator(showDragIndicator ? .visible : .automatic)
            case .enrollment,
                .pasteYAML,
                .metricPicker,
                .gitHubIssue:
                self
            }
        }
    #endif

    #if os(macOS)
        @ViewBuilder
        private func observeMacOSSheetSizing(_ sizing: ObserveSheetSizing) -> some View {
            switch sizing {
            case .compactForm:
                self.presentationSizing(.form).frame(width: 440)
            case .form:
                self.presentationSizing(.form)
                    .frame(minWidth: 520, idealWidth: 560, minHeight: 420, idealHeight: 520)
            case .page:
                self.presentationSizing(.page)
                    .frame(minWidth: 640, idealWidth: 640, minHeight: 560, idealHeight: 560)
            case .enrollment:
                self.presentationSizing(.form)
                    .frame(minWidth: 560, idealWidth: 560, minHeight: 640, idealHeight: 640)
            case .pasteYAML:
                self.presentationSizing(.page)
                    .frame(minWidth: 720, idealWidth: 720, minHeight: 560, idealHeight: 560)
            case .metricPicker:
                self.presentationSizing(.form)
                    .frame(minWidth: 520, idealWidth: 560, minHeight: 520, idealHeight: 600)
            case .gitHubIssue:
                self.presentationSizing(.form)
                    .frame(minWidth: 520, idealWidth: 560, minHeight: 480, idealHeight: 520)
            }
        }
    #endif

    /// Combines SwiftUI `.refreshable` with `.focusedSceneValue(\.observeRefreshAction, ...)` so
    /// every pull-to-refresh screen on iOS also exposes a keyboard/toolbar refresh action on macOS.
    public func observeRefreshable(
        _ action: @escaping @MainActor @Sendable () async -> Void
    ) -> some View {
        self
            .refreshable {
                await action()
            }
            .focusedSceneValue(\.observeRefreshAction, ObserveRefreshAction(action))
    }

    /// Disables auto-capitalization (iOS) and autocorrection/spelling substitutions (iOS + macOS)
    /// for identifiers, queries, URLs, tokens, and filter values.
    @ViewBuilder
    public func observePlainTextEntry(enabled: Bool = true) -> some View {
        #if os(iOS)
            if enabled {
                self
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            } else {
                self.textInputAutocapitalization(.sentences)
            }
        #else
            self.autocorrectionDisabled(enabled)
        #endif
    }

    /// Hints a specialized virtual keyboard on iOS; reviewed no-op on macOS where hardware
    /// keyboards are used and explicit validators enforce URL/numeric/duration input formats
    /// (`ObserveServerURLValidator`, `ManualEnrollmentValidator`, `TraceFilterEditorSheet`,
    /// `MetricAlertDraftSheet`, `DashboardInspectorControls`).
    @ViewBuilder
    public func observeKeyboard(_ kind: ObserveKeyboardKind) -> some View {
        #if os(iOS)
            switch kind {
            case .url:
                self.keyboardType(.URL)
            case .numberPad:
                self.keyboardType(.numberPad)
            case .decimalPad:
                self.keyboardType(.decimalPad)
            case .numbersAndPunctuation:
                self.keyboardType(.numbersAndPunctuation)
            }
        #else
            // Reviewed omission: macOS has no soft keyboard; input formats are enforced by explicit validators.
            self
        #endif
    }

    /// Applies `.listStyle(.insetGrouped)` on iOS and `.listStyle(.inset)` on macOS.
    @ViewBuilder
    public func observeGroupedListStyle() -> some View {
        #if os(iOS)
            self.listStyle(.insetGrouped)
        #else
            self.listStyle(.inset)
        #endif
    }

    /// Applies `.formStyle(.grouped)` on macOS while keeping default SwiftUI `Form` styling on iOS.
    @ViewBuilder
    public func observeGroupedFormStyle() -> some View {
        #if os(macOS)
            self.formStyle(.grouped)
        #else
            // Reviewed omission: iOS Form already uses inset-grouped presentation by default.
            self
        #endif
    }

    /// Removes macOS's default `NSPopUpButton` chrome and duplicate disclosure chevron from `Menu`
    /// controls whose custom label already draws an Observe chip pill (`ObserveFilterChipLabel`).
    @ViewBuilder
    public func observeChipMenuStyle() -> some View {
        #if os(macOS)
            self
                .menuStyle(.button)
                .buttonStyle(.plain)
                .menuIndicator(.hidden)
                .fixedSize()
        #else
            // Reviewed omission on iOS: SwiftUI Menus render custom labels directly without extra bezel chrome.
            self
        #endif
    }
}
