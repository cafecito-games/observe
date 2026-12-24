// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

/// Descriptor for a modal sheet's header or footer action button in ``ObserveSheetChromeModifier``.
@MainActor
public struct ObserveSheetAction {
    public let title: String
    public let role: ButtonRole?
    public let isDisabled: Bool
    public let action: () -> Void

    public init(
        _ title: String,
        role: ButtonRole? = nil,
        isDisabled: Bool = false,
        action: @escaping () -> Void
    ) {
        self.title = title
        self.role = role
        self.isDisabled = isDisabled
        self.action = action
    }
}

/// Platform-native modal sheet chrome.
///
/// - On iOS/iPadOS: wraps the sheet content in a standard `NavigationStack` with an inline
///   navigation title and top-bar `.cancellationAction` / `.confirmationAction` toolbar items.
/// - On macOS: renders native macOS sheet chrome with no `NavigationStack` bar — a single
///   top-leading `.title3` semibold title with 20pt padding, sheet-matched content background,
///   and a hairline divider above a trailing bottom action bar (`Esc` cancel, `⏎` bordered
///   prominent confirmation) with 20pt horizontal padding.
@MainActor
private struct ObserveSheetChromeModifier: ViewModifier {
    let title: String
    let cancellation: ObserveSheetAction?
    let secondary: ObserveSheetAction?
    let confirmation: ObserveSheetAction?

    func body(content: Content) -> some View {
        #if os(macOS)
            VStack(spacing: 0) {
                HStack(alignment: .center) {
                    Text(title)
                        .font(.title3.weight(.semibold))
                        .foregroundStyle(ObserveColors.textPrimary)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 20)
                .padding(.top, 20)
                .padding(.bottom, 12)

                content
                    .frame(maxWidth: .infinity, maxHeight: .infinity)

                if cancellation != nil || secondary != nil || confirmation != nil {
                    Rectangle()
                        .fill(ObserveColors.borderDefault)
                        .frame(height: 1)

                    macOSActionBar
                }
            }
            .background(ObserveColors.backgroundPrimary)
            .tint(ObserveColors.accent)
        #else
            NavigationStack {
                content
                    .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
                    .navigationTitle(title)
                    .observeNavigationTitleDisplayMode(.inline)
                    .toolbar {
                        iOSToolbarContent
                    }
            }
        #endif
    }

    #if !os(macOS)
        @ToolbarContentBuilder
        private var iOSToolbarContent: some ToolbarContent {
            if let cancellation {
                ToolbarItem(placement: .cancellationAction) {
                    Button(cancellation.title, role: cancellation.role, action: cancellation.action)
                        .disabled(cancellation.isDisabled)
                }
            }
            if secondary != nil || confirmation != nil {
                ToolbarItemGroup(placement: .confirmationAction) {
                    if let secondary {
                        Button(secondary.title, role: secondary.role, action: secondary.action)
                            .disabled(secondary.isDisabled)
                    }
                    if let confirmation {
                        Button(confirmation.title, role: confirmation.role, action: confirmation.action)
                            .fontWeight(.semibold)
                            .disabled(confirmation.isDisabled)
                    }
                }
            }
        }
    #endif

    #if os(macOS)
        private var macOSActionBar: some View {
            HStack(spacing: ObserveSpacing.sm) {
                Spacer(minLength: 0)

                if let cancellation {
                    Button(
                        cancellation.title,
                        role: cancellation.role ?? .cancel,
                        action: cancellation.action
                    )
                    .buttonStyle(.bordered)
                    .keyboardShortcut(.cancelAction)
                    .disabled(cancellation.isDisabled)
                }

                if let secondary {
                    Button(
                        secondary.title,
                        role: secondary.role,
                        action: secondary.action
                    )
                    .buttonStyle(.bordered)
                    .disabled(secondary.isDisabled)
                }

                if let confirmation {
                    Button(
                        confirmation.title,
                        role: confirmation.role,
                        action: confirmation.action
                    )
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
                    .disabled(confirmation.isDisabled)
                }
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 16)
        }
    #endif
}

extension View {
    /// Applies platform-native modal sheet chrome: `NavigationStack` top toolbar on iOS/iPadOS,
    /// and native macOS title + bottom action bar with no navigation bar on macOS.
    @MainActor
    public func observeSheetChrome(
        title: String,
        cancellation: ObserveSheetAction? = nil,
        secondary: ObserveSheetAction? = nil,
        confirmation: ObserveSheetAction? = nil
    ) -> some View {
        modifier(
            ObserveSheetChromeModifier(
                title: title,
                cancellation: cancellation,
                secondary: secondary,
                confirmation: confirmation
            )
        )
    }

    /// Applies card row background on iOS grouped lists while keeping macOS inset sheet rows
    /// seamlessly matched to the sheet surface background.
    @MainActor
    public func observeSheetListRowBackground() -> some View {
        #if os(macOS)
            listRowBackground(Color.clear)
        #else
            listRowBackground(ObserveColors.surfaceCard)
        #endif
    }
}
