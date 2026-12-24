// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import AuthenticationServices
import Foundation
import ObserveKit
import ObserveTestKit
import SwiftData
import SwiftUI
import Testing

@testable import ObserveFeatures

#if canImport(AppKit) && !canImport(UIKit)
    import AppKit
#endif

@Suite("Platform Portability & macOS Seams (#510)")
struct PlatformPortabilityTests {
    @Test("ObserveShellLayoutMode always resolves regularSplitView on macOS regardless of size class")
    func shellLayoutModeResolution() {
        #if os(macOS)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: nil) == .regularSplitView)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: .compact) == .regularSplitView)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: .regular) == .regularSplitView)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: nil) == .regular)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: .compact) == .regular)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: .regular) == .regular)
        #else
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: nil) == .compactTabs)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: .compact) == .compactTabs)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: .regular) == .regularSplitView)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: nil) == .compact)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: .compact) == .compact)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: .regular) == .regular)
        #endif
    }

    @Test("ObserveDeviceNoun resolves Mac, iPad, and iPhone cleanly")
    func deviceNounResolution() {
        #expect(ObserveDeviceNoun.resolve(isMacOS: true, isPadIdiom: false) == "Mac")
        #expect(ObserveDeviceNoun.resolve(isMacOS: true, isPadIdiom: true) == "Mac")
        #expect(ObserveDeviceNoun.resolve(isMacOS: false, isPadIdiom: true) == "iPad")
        #expect(ObserveDeviceNoun.resolve(isMacOS: false, isPadIdiom: false) == "iPhone")

        #if os(macOS)
            #expect(ObserveDeviceNoun.current == "Mac")
        #else
            #expect(ObserveDeviceNoun.current == "iPad" || ObserveDeviceNoun.current == "iPhone")
        #endif
    }

    @Test("Pasteboard seam routes read and write operations cleanly without UIKit coupling")
    @MainActor
    func pasteboardSeamReadsAndWrites() {
        let spy = SpyObservePasteboard(initialText: "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=ABCD")
        #expect(spy.readString() == "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=ABCD")
        spy.writeString("trace-deadbeef-01")
        #expect(spy.readString() == "trace-deadbeef-01")
        #expect(spy.writtenStrings == ["trace-deadbeef-01"])
    }

    @Test("Default haptics resolve to NoOpDashboardEditHaptics on macOS and UIKit haptics on iOS")
    @MainActor
    func defaultHapticsResolution() {
        let haptics = SystemDashboardEditHaptics.makeDefault()
        #if os(macOS)
            #expect(haptics is NoOpDashboardEditHaptics)
        #elseif canImport(UIKit)
            #expect(haptics is UIKitDashboardEditHaptics)
        #endif
        haptics.prepareDividerDrag()
        haptics.emitColumnCrossed()
    }

    @Test("Default accessibility announcer resolves to AppKit on macOS and UIKit on iOS")
    @MainActor
    func defaultAccessibilityAnnouncerResolution() {
        let announcer = SystemDashboardAccessibilityAnnouncer.makeDefault()
        #if os(macOS)
            #expect(announcer is AppKitDashboardAccessibilityAnnouncer)
        #elseif canImport(UIKit)
            #expect(announcer is UIKitDashboardAccessibilityAnnouncer)
        #endif
    }

    #if os(macOS)
        @Test("AppKitDashboardAccessibilityAnnouncer posts high-priority NSAccessibility announcement")
        @MainActor
        func appKitAccessibilityAnnouncerPostsHighPriorityAnnouncement() {
            var capturedAnnouncement: String?
            var capturedPriority: Int?

            let announcer = AppKitDashboardAccessibilityAnnouncer { _, userInfo in
                capturedAnnouncement = userInfo[.announcement] as? String
                capturedPriority = userInfo[.priority] as? Int
            }
            announcer.announce("Saved on this Mac.")

            #expect(capturedAnnouncement == "Saved on this Mac.")
            #expect(capturedPriority == NSAccessibilityPriorityLevel.high.rawValue)
        }

        @Test("AppKit presentation anchor prefers keyWindow, then mainWindow, then windows.first")
        @MainActor
        func appKitPresentationAnchorPreferenceOrder() {
            _ = NSApplication.shared
            let first = NSWindow(
                contentRect: CGRect(x: 0, y: 0, width: 200, height: 120),
                styleMask: [.borderless],
                backing: .buffered,
                defer: false
            )
            let main = NSWindow(
                contentRect: CGRect(x: 0, y: 0, width: 200, height: 120),
                styleMask: [.borderless],
                backing: .buffered,
                defer: false
            )
            let key = NSWindow(
                contentRect: CGRect(x: 0, y: 0, width: 200, height: 120),
                styleMask: [.borderless],
                backing: .buffered,
                defer: false
            )

            #expect(
                SystemObservePresentationAnchorProvider.selectAppKitWindow(
                    keyWindow: key,
                    mainWindow: main,
                    windows: [first]
                ) === key
            )
            #expect(
                SystemObservePresentationAnchorProvider.selectAppKitWindow(
                    keyWindow: nil,
                    mainWindow: main,
                    windows: [first]
                ) === main
            )
            #expect(
                SystemObservePresentationAnchorProvider.selectAppKitWindow(
                    keyWindow: nil,
                    mainWindow: nil,
                    windows: [first]
                ) === first
            )
            #expect(
                SystemObservePresentationAnchorProvider.selectAppKitWindow(
                    keyWindow: nil,
                    mainWindow: nil,
                    windows: []
                ) == nil
            )
        }
    #endif

    @Test("Enrollment starts directly at manualEntry on macOS and parses pasted enrollment links without QR copy")
    @MainActor
    func enrollmentInitialStepAndLinkParsing() throws {
        let store = try EnrollmentTestFixtures.makeStore(service: FakeEnrollmentService.empty())

        #if os(macOS)
            #expect(store.step == .manualEntry)
        #else
            #expect(store.step == .scanner)
        #endif

        // Invalid non-Observe link surfaces the Mac-specific error copy without mentioning QR.
        let rejected = store.submitEnrollmentLink("https://example.com/not-observe")
        #expect(!rejected)
        #expect(
            store.enrollmentLinkError
                == "That isn't an Observe enrollment link. It should start with observe://enroll."
        )
        #expect(store.enrollmentLinkError?.localizedCaseInsensitiveContains("qr") == false)

        // Every EnrollmentQRPayloadError maps to link-specific copy containing zero "QR" mentions.
        let allErrors: [EnrollmentQRPayloadError] = [
            .emptyPayload,
            .foreignPayload,
            .malformedPayload(reason: "bad query"),
            .missingServerURL,
            .invalidServerURL(.insecureSchemeForEnrollment),
            .missingCode,
            .invalidCode(reason: "empty"),
            .invalidFingerprint(reason: "short"),
            .invalidLabel(reason: "control char"),
        ]
        for error in allErrors {
            let message = EnrollmentStore.linkErrorMessage(for: error)
            #expect(!message.isEmpty)
            #expect(
                !message.localizedCaseInsensitiveContains("qr"),
                "Unexpected QR mention in link error copy: \(message)"
            )
        }

        // Valid enrollment link advances straight to explicit confirmation without claiming.
        let accepted = store.submitEnrollmentLink(EnrollmentTestFixtures.prodQRPayload)
        #expect(accepted)
        #expect(store.step == .linkConfirmation)
        #expect(store.enrollmentLinkError == nil)
        #expect(store.scannedPayload?.serverURL.absoluteString == "https://observe.lhr:8081")

        // Starting another server returns to defaultInitialStep (.manualEntry on macOS).
        store.startAddingAnotherServer()
        #expect(store.step == EnrollmentStore.defaultInitialStep)
    }

    #if os(macOS)
        @Test("macOS ASCII text configuration suppresses smart quotes and smart dashes for formulas and YAML")
        @MainActor
        func macOSSmartQuotesAndDashesAreSuppressed() {
            _ = NSApplication.shared

            let textView = NSTextView(frame: CGRect(x: 0, y: 0, width: 320, height: 120))
            // Simulate macOS System Settings -> Keyboard -> "Use smart quotes and dashes" enabled.
            textView.isAutomaticQuoteSubstitutionEnabled = true
            textView.isAutomaticDashSubstitutionEnabled = true
            textView.isAutomaticTextReplacementEnabled = true
            textView.isAutomaticSpellingCorrectionEnabled = true

            ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: textView)

            #expect(!textView.isAutomaticQuoteSubstitutionEnabled)
            #expect(!textView.isAutomaticDashSubstitutionEnabled)
            #expect(!textView.isAutomaticTextReplacementEnabled)
            #expect(!textView.isAutomaticSpellingCorrectionEnabled)
            #expect(!textView.isContinuousSpellCheckingEnabled)
            #expect(!textView.isGrammarCheckingEnabled)

            let sampleInputs = [
                "errors - total",
                "errors -- total",
                "\"x\"",
                "title: \"Checkout Health\"",
            ]
            for input in sampleInputs {
                textView.string = ""
                textView.insertText(input, replacementRange: NSRange(location: 0, length: 0))
                textView.checkTextInDocument(nil)
                let resulting = textView.string
                #expect(resulting == input, "Expected literal ASCII '\(input)', got '\(resulting)'")
                #expect(!resulting.contains("\u{2013}"))  // en-dash
                #expect(!resulting.contains("\u{2014}"))  // em-dash
                #expect(!resulting.contains("\u{201C}"))  // left double smart quote
                #expect(!resulting.contains("\u{201D}"))  // right double smart quote
                #expect(!resulting.contains("\u{2018}"))  // left single smart quote
                #expect(!resulting.contains("\u{2019}"))  // right single smart quote
            }

            // Confirm the literal formula expression parses cleanly with zero syntax diagnostics.
            let symbols = DashboardFormulaSymbols(queries: ["errors", "total"], formulas: [:])
            let analysis = DashboardFormulaLinter.analyze("errors - total", symbols: symbols)
            #expect(analysis.diagnostics.isEmpty)
            #expect(analysis.parsedExpression != nil)
        }
    #endif
}

@MainActor
private final class SpyObservePasteboard: ObservePasteboardProviding, @unchecked Sendable {
    private var currentText: String?
    private(set) var writtenStrings: [String] = []

    init(initialText: String? = nil) {
        self.currentText = initialText
    }

    func readString() -> String? {
        currentText
    }

    func writeString(_ string: String) {
        currentText = string
        writtenStrings.append(string)
    }
}
