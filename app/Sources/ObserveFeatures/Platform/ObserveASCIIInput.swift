// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

#if canImport(AppKit) && !canImport(UIKit)
    import AppKit

    /// AppKit configuration helpers that turn off macOS smart quotes, smart dashes, and automatic
    /// text replacements on code/formula/YAML/URL/fingerprint fields so ASCII operators (`-`, `"`)
    /// are never silently rewritten into Unicode typography.
    @MainActor
    public enum ObserveAppKitTextConfiguration {
        /// Disables all automatic typography and spelling substitutions on `textView`.
        public static func disableSmartSubstitutions(on textView: NSTextView) {
            textView.isAutomaticQuoteSubstitutionEnabled = false
            textView.isAutomaticDashSubstitutionEnabled = false
            textView.isAutomaticTextReplacementEnabled = false
            textView.isAutomaticSpellingCorrectionEnabled = false
            textView.isContinuousSpellCheckingEnabled = false
            textView.isGrammarCheckingEnabled = false
            textView.isAutomaticLinkDetectionEnabled = false
            textView.isAutomaticDataDetectionEnabled = false
            textView.smartInsertDeleteEnabled = false
        }
    }

    /// `NSTextField` subclass that disables smart quotes, smart dashes, and automatic text
    /// replacements whenever its field editor activates.
    @MainActor
    internal final class ObserveASCIIAppKitTextField: NSTextField {
        override func becomeFirstResponder() -> Bool {
            let becameResponder = super.becomeFirstResponder()
            if becameResponder, let fieldEditor = currentEditor() as? NSTextView {
                ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: fieldEditor)
            }
            return becameResponder
        }

        override func textDidBeginEditing(_ notification: Notification) {
            super.textDidBeginEditing(notification)
            if let fieldEditor = currentEditor() as? NSTextView {
                ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: fieldEditor)
            }
        }
    }

    /// macOS `NSViewRepresentable` text field guaranteed to preserve literal ASCII quotes and
    /// hyphens even when System Settings ▸ Keyboard ▸ "Use smart quotes and dashes" is enabled.
    @MainActor
    internal struct ObserveASCIITextField: NSViewRepresentable {
        let placeholder: String
        @Binding var text: String
        var isMonospaced: Bool = true
        var isMultiline: Bool = false
        var fontSize: CGFloat = 12
        var accessibilityLabelText: String?
        var accessibilityHintText: String?
        var onSubmit: (() -> Void)?

        func makeCoordinator() -> Coordinator {
            Coordinator(parent: self)
        }

        func makeNSView(context: Context) -> ObserveASCIIAppKitTextField {
            let textField = ObserveASCIIAppKitTextField()
            textField.delegate = context.coordinator
            textField.placeholderString = placeholder
            textField.stringValue = text
            textField.isBezeled = true
            textField.bezelStyle = .roundedBezel
            textField.drawsBackground = true
            textField.isEditable = true
            textField.isSelectable = true
            textField.font = resolvedFont
            textField.usesSingleLineMode = !isMultiline
            textField.lineBreakMode = isMultiline ? .byWordWrapping : .byTruncatingTail
            textField.cell?.wraps = isMultiline
            textField.cell?.isScrollable = !isMultiline
            textField.allowsEditingTextAttributes = false
            textField.setContentHuggingPriority(.defaultLow, for: .horizontal)
            textField.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
            if let accessibilityLabelText {
                textField.setAccessibilityLabel(accessibilityLabelText)
            }
            if let accessibilityHintText {
                textField.setAccessibilityHelp(accessibilityHintText)
            }
            return textField
        }

        func updateNSView(_ textField: ObserveASCIIAppKitTextField, context: Context) {
            context.coordinator.parent = self
            if textField.stringValue != text {
                textField.stringValue = text
            }
            if textField.placeholderString != placeholder {
                textField.placeholderString = placeholder
            }
            if let fieldEditor = textField.currentEditor() as? NSTextView {
                ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: fieldEditor)
            }
            if let accessibilityLabelText {
                textField.setAccessibilityLabel(accessibilityLabelText)
            }
            if let accessibilityHintText {
                textField.setAccessibilityHelp(accessibilityHintText)
            }
        }

        private var resolvedFont: NSFont {
            if isMonospaced {
                return NSFont.monospacedSystemFont(ofSize: fontSize, weight: .regular)
            }
            return NSFont.systemFont(ofSize: fontSize, weight: .regular)
        }

        @MainActor
        internal final class Coordinator: NSObject, NSTextFieldDelegate {
            var parent: ObserveASCIITextField

            init(parent: ObserveASCIITextField) {
                self.parent = parent
            }

            func controlTextDidBeginEditing(_ notification: Notification) {
                if let textView = notification.userInfo?["NSFieldEditor"] as? NSTextView {
                    ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: textView)
                }
            }

            func controlTextDidChange(_ notification: Notification) {
                guard let field = notification.object as? NSTextField else {
                    return
                }
                if let fieldEditor = field.currentEditor() as? NSTextView {
                    ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: fieldEditor)
                }
                if parent.text != field.stringValue {
                    parent.text = field.stringValue
                }
            }

            func control(
                _ control: NSControl,
                textView: NSTextView,
                doCommandBy commandSelector: Selector
            ) -> Bool {
                _ = control
                ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: textView)
                let isReturnKey = commandSelector == #selector(NSResponder.insertNewline(_:))
                if !parent.isMultiline, isReturnKey, let onSubmit = parent.onSubmit {
                    onSubmit()
                    return true
                }
                return false
            }
        }
    }

    /// macOS `NSViewRepresentable` multi-line plain-text editor (for YAML input) with smart quotes,
    /// smart dashes, and automatic text replacements permanently disabled.
    @MainActor
    internal struct ObserveASCIITextEditor: NSViewRepresentable {
        @Binding var text: String
        var fontSize: CGFloat = 12
        var accessibilityLabelText: String?

        func makeCoordinator() -> Coordinator {
            Coordinator(parent: self)
        }

        func makeNSView(context: Context) -> NSScrollView {
            let scrollView = NSScrollView()
            scrollView.hasVerticalScroller = true
            scrollView.hasHorizontalScroller = false
            scrollView.drawsBackground = false
            scrollView.borderType = .noBorder

            let textView = NSTextView()
            textView.delegate = context.coordinator
            textView.string = text
            textView.isEditable = true
            textView.isSelectable = true
            textView.isRichText = false
            textView.importsGraphics = false
            textView.allowsUndo = true
            textView.drawsBackground = false
            textView.font = NSFont.monospacedSystemFont(ofSize: fontSize, weight: .regular)
            textView.textColor = NSColor.labelColor
            textView.insertionPointColor = NSColor.controlAccentColor
            textView.isVerticallyResizable = true
            textView.isHorizontallyResizable = false
            textView.autoresizingMask = [.width]
            textView.textContainer?.widthTracksTextView = true
            textView.textContainer?.containerSize = NSSize(
                width: CGFloat.greatestFiniteMagnitude,
                height: CGFloat.greatestFiniteMagnitude
            )
            ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: textView)
            if let accessibilityLabelText {
                textView.setAccessibilityLabel(accessibilityLabelText)
            }

            scrollView.documentView = textView
            return scrollView
        }

        func updateNSView(_ scrollView: NSScrollView, context: Context) {
            context.coordinator.parent = self
            guard let textView = scrollView.documentView as? NSTextView else {
                return
            }
            ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: textView)
            if textView.string != text {
                textView.string = text
            }
            if let accessibilityLabelText {
                textView.setAccessibilityLabel(accessibilityLabelText)
            }
        }

        @MainActor
        internal final class Coordinator: NSObject, NSTextViewDelegate {
            var parent: ObserveASCIITextEditor

            init(parent: ObserveASCIITextEditor) {
                self.parent = parent
            }

            func textDidChange(_ notification: Notification) {
                guard let textView = notification.object as? NSTextView else {
                    return
                }
                ObserveAppKitTextConfiguration.disableSmartSubstitutions(on: textView)
                if parent.text != textView.string {
                    parent.text = textView.string
                }
            }
        }
    }
#endif
