// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

/// Injectable plain-text clipboard seam isolating `UIPasteboard` on iOS and `NSPasteboard` on macOS.
@MainActor
public protocol ObservePasteboardProviding: Sendable {
    /// Reads the current plain-text string from the clipboard, if available.
    func readString() -> String?
    /// Replaces the clipboard contents with `string`.
    func writeString(_ string: String)
}

/// Production ``ObservePasteboardProviding`` backed by `UIPasteboard.general` on iOS and
/// `NSPasteboard.general` on macOS.
@MainActor
public struct SystemObservePasteboard: ObservePasteboardProviding {
    public static let shared = SystemObservePasteboard()

    public init() {}

    public func readString() -> String? {
        #if canImport(UIKit)
            return UIPasteboard.general.string
        #elseif canImport(AppKit)
            return NSPasteboard.general.string(forType: .string)
        #else
            return nil
        #endif
    }

    public func writeString(_ string: String) {
        #if canImport(UIKit)
            UIPasteboard.general.string = string
        #elseif canImport(AppKit)
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(string, forType: .string)
        #else
            _ = string
        #endif
    }
}
