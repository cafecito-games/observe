// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

#if canImport(UIKit)
    import UIKit
#endif

@Suite("ObserveFeatures — SystemRemoteNotificationRegistrar")
struct SystemRemoteNotificationRegistrarTests {
    private static func requireSendable<T: Sendable>(_: T.Type) {}

    @Test("SystemRemoteNotificationRegistrar is public, Sendable, and conforms to RemoteNotificationRegistering")
    func conformsToProtocolAndSendable() {
        Self.requireSendable(SystemRemoteNotificationRegistrar.self)
        let registrar: any RemoteNotificationRegistering = SystemRemoteNotificationRegistrar()
        #expect(registrar is SystemRemoteNotificationRegistrar)
    }

    @Test("iOS settings opener prefers the first supported URL and falls back in order")
    @MainActor
    func opensFirstSupportedCandidateAndFallsBack() async {
        let primary = "app-settings:notifications"
        let fallback = "app-settings:general"

        var openedPrimary: [URL] = []
        let primarySucceeded = await SystemRemoteNotificationRegistrar.openFirstSupportedURL(
            candidates: [primary, fallback],
            canOpenURL: { $0.absoluteString == primary },
            openURL: { url in
                openedPrimary.append(url)
                return true
            }
        )
        #expect(primarySucceeded)
        #expect(openedPrimary.map(\.absoluteString) == [primary])

        var checkedURLs: [String] = []
        var openedFallback: [URL] = []
        let fallbackSucceeded = await SystemRemoteNotificationRegistrar.openFirstSupportedURL(
            candidates: [primary, fallback],
            canOpenURL: { url in
                checkedURLs.append(url.absoluteString)
                return url.absoluteString == fallback
            },
            openURL: { url in
                openedFallback.append(url)
                return true
            }
        )
        #expect(fallbackSucceeded)
        #expect(checkedURLs == [primary, fallback])
        #expect(openedFallback.map(\.absoluteString) == [fallback])

        let propagatedFailure = await SystemRemoteNotificationRegistrar.openFirstSupportedURL(
            candidates: [primary, fallback],
            canOpenURL: { $0.absoluteString == primary },
            openURL: { _ in false }
        )
        #expect(!propagatedFailure)

        var openedWhenUnsupported: [URL] = []
        let noneSupported = await SystemRemoteNotificationRegistrar.openFirstSupportedURL(
            candidates: ["", primary, fallback],
            canOpenURL: { _ in false },
            openURL: { url in
                openedWhenUnsupported.append(url)
                return true
            }
        )
        #expect(!noneSupported)
        #expect(openedWhenUnsupported.isEmpty)
    }

    #if canImport(UIKit)
        @Test("iOS candidate list resolves UIApplication notification settings before general settings")
        @MainActor
        func iOSCandidateURLsMatchUIApplicationConstants() async {
            let candidates = [
                UIApplication.openNotificationSettingsURLString,
                UIApplication.openSettingsURLString,
            ]
            var openedURLs: [String] = []
            let result = await SystemRemoteNotificationRegistrar.openFirstSupportedURL(
                candidates: candidates,
                canOpenURL: { _ in true },
                openURL: { url in
                    openedURLs.append(url.absoluteString)
                    return true
                }
            )
            #expect(result)
            #expect(openedURLs == [UIApplication.openNotificationSettingsURLString])
        }
    #endif

    @Test("macOS settings deep link targets the Notifications extension pane and propagates result")
    @MainActor
    func macOSNotificationSettingsDeepLinkPropagatesResult() throws {
        let expectedURLString = "x-apple.systempreferences:com.apple.Notifications-Settings.extension"
        #expect(SystemRemoteNotificationRegistrar.macOSNotificationSettingsURLString == expectedURLString)

        let parsed = try #require(URL(string: SystemRemoteNotificationRegistrar.macOSNotificationSettingsURLString))
        #expect(parsed.scheme == "x-apple.systempreferences")

        var openedURLs: [URL] = []
        let opened = SystemRemoteNotificationRegistrar.openNotificationSettingsURL(
            urlString: SystemRemoteNotificationRegistrar.macOSNotificationSettingsURLString,
            openURL: { url in
                openedURLs.append(url)
                return true
            }
        )
        #expect(opened)
        #expect(openedURLs == [parsed])

        let declined = SystemRemoteNotificationRegistrar.openNotificationSettingsURL(
            urlString: SystemRemoteNotificationRegistrar.macOSNotificationSettingsURLString,
            openURL: { _ in false }
        )
        #expect(!declined)

        var openedInvalid: [URL] = []
        let invalidResult = SystemRemoteNotificationRegistrar.openNotificationSettingsURL(
            urlString: "",
            openURL: { url in
                openedInvalid.append(url)
                return true
            }
        )
        #expect(!invalidResult)
        #expect(openedInvalid.isEmpty)
    }
}
