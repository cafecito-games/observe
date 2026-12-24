// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

#if canImport(UIKit)
    import Darwin
    import UIKit
#endif

/// Platform-aware device noun (`"iPhone"`, `"iPad"`, or `"Mac"`) used across user-facing copy
/// so macOS never refers to itself as an iPhone or iPad.
public enum ObserveDeviceNoun: Sendable {
    /// Current runtime device noun (`"Mac"` on macOS; `"iPad"` or `"iPhone"` on iOS/iPadOS).
    public static var current: String {
        #if os(macOS)
            return "Mac"
        #elseif canImport(UIKit)
            return resolveUIKitDeviceNoun()
        #else
            return "device"
        #endif
    }

    /// Pure device-noun resolver shared by production code and unit tests across platforms.
    public static func resolve(isMacOS: Bool, isPadIdiom: Bool) -> String {
        if isMacOS {
            return "Mac"
        }
        return isPadIdiom ? "iPad" : "iPhone"
    }

    #if canImport(UIKit)
        private static func resolveUIKitDeviceNoun() -> String {
            if Thread.isMainThread {
                return MainActor.assumeIsolated {
                    resolve(isMacOS: false, isPadIdiom: UIDevice.current.userInterfaceIdiom == .pad)
                }
            }
            if let simulatorModel = ProcessInfo.processInfo.environment["SIMULATOR_MODEL_IDENTIFIER"] {
                return resolve(isMacOS: false, isPadIdiom: simulatorModel.hasPrefix("iPad"))
            }
            var size = 0
            sysctlbyname("hw.machine", nil, &size, nil, 0)
            if size > 0 {
                var buffer = [CChar](repeating: 0, count: size)
                if sysctlbyname("hw.machine", &buffer, &size, nil, 0) == 0 {
                    let bytes = buffer.prefix { $0 != 0 }.map { UInt8(bitPattern: $0) }
                    let machine = String(bytes: bytes, encoding: .utf8) ?? ""
                    return resolve(isMacOS: false, isPadIdiom: machine.hasPrefix("iPad"))
                }
            }
            return resolve(isMacOS: false, isPadIdiom: false)
        }
    #endif
}
