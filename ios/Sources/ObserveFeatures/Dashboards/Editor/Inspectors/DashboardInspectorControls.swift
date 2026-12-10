// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Styled inspector section container adapting cleanly to Dynamic Type and dark/light palettes.
@MainActor
internal struct DashboardInspectorSectionCard<Content: View>: View {
    let title: String
    let subtitle: String?
    @ViewBuilder let content: () -> Content

    init(
        title: String,
        subtitle: String? = nil,
        @ViewBuilder content: @escaping () -> Content
    ) {
        self.title = title
        self.subtitle = subtitle
        self.content = content
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(title.uppercased())
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityAddTraits(.isHeader)

                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }

            content()
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceCard, in: RoundedRectangle(cornerRadius: ObserveRadius.lg))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
    }
}

/// Labeled inspector field wrapper with server-finding focus highlighting and provenance-tagged
/// local vs. server diagnostics.
@MainActor
internal struct DashboardInspectorFieldRow<Control: View>: View {
    let label: String
    let hint: String?
    let isHighlighted: Bool
    let diagnostics: [DashboardInspectorDiagnostic]
    @ViewBuilder let control: () -> Control

    init(
        label: String,
        hint: String? = nil,
        isHighlighted: Bool = false,
        diagnostics: [DashboardInspectorDiagnostic] = [],
        @ViewBuilder control: @escaping () -> Control
    ) {
        self.label = label
        self.hint = hint
        self.isHighlighted = isHighlighted
        self.diagnostics = diagnostics
        self.control = control
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(label)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)

            control()

            if let hint, !hint.isEmpty {
                Text(hint)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if !diagnostics.isEmpty {
                DashboardInspectorDiagnosticListView(diagnostics: diagnostics)
            }
        }
        .padding(isHighlighted ? ObserveSpacing.xs : 0)
        .background(
            isHighlighted ? ObserveColors.severityCriticalSurface : Color.clear,
            in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(isHighlighted ? ObserveColors.severityCriticalBorder : Color.clear, lineWidth: 1.5)
        )
    }
}

/// Renders local advisory diagnostics and authoritative server dry-run findings with distinct labels.
@MainActor
internal struct DashboardInspectorDiagnosticListView: View {
    let diagnostics: [DashboardInspectorDiagnostic]

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            ForEach(diagnostics) { diagnostic in
                let isServer = diagnostic.source == .server
                let color =
                    diagnostic.severity == .error
                    ? ObserveColors.severityCritical
                    : ObserveColors.severityWarning
                let prefix = isServer ? "Server validation" : "Local hint"

                HStack(alignment: .top, spacing: ObserveSpacing.xs) {
                    Image(
                        systemName: isServer
                            ? "exclamationmark.octagon.fill"
                            : (diagnostic.severity == .error
                                ? "exclamationmark.triangle.fill"
                                : "info.circle.fill")
                    )
                    .font(ObserveTypography.caption)
                    .foregroundStyle(color)
                    .accessibilityHidden(true)

                    Text("\(prefix): \(diagnostic.message)")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(color)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .accessibilityElement(children: .combine)
                .accessibilityLabel("\(prefix): \(diagnostic.message)")
            }
        }
    }
}

/// Read-only disclosure banner confirming untouched unknown keys remain preserved verbatim.
@MainActor
internal struct DashboardInspectorUnknownFieldsBanner: View {
    let keys: [String]

    var body: some View {
        if !keys.isEmpty {
            HStack(alignment: .top, spacing: ObserveSpacing.xs) {
                Image(systemName: "lock.shield")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .accessibilityHidden(true)
                Text("Preserving unknown fields: \(keys.joined(separator: ", "))")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(ObserveSpacing.sm)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ObserveColors.surfaceRecessed, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
            .accessibilityElement(children: .combine)
        }
    }
}

/// Finite numeric text input that retains uncommitted invalid text locally without mutating the
/// edit session until the text parses as a valid finite `Double` matching optional constraints.
@MainActor
internal struct DashboardInspectorFiniteDoubleField: View {
    internal enum InputEvaluation: Equatable {
        case commit(Double?)
        case invalid(String)
    }

    let label: String
    let placeholder: String
    let value: Double?
    let allowEmpty: Bool
    let requirePositive: Bool
    let requireNonNegative: Bool
    let onCommit: (Double?) -> Void
    let onValidationStateChanged: ((String?) -> Void)?

    @State private var draftText: String
    @State private var localError: String?

    init(
        label: String,
        placeholder: String = "Number",
        value: Double?,
        allowEmpty: Bool = true,
        requirePositive: Bool = false,
        requireNonNegative: Bool = false,
        onCommit: @escaping (Double?) -> Void,
        onValidationStateChanged: ((String?) -> Void)? = nil
    ) {
        self.label = label
        self.placeholder = placeholder
        self.value = value
        self.allowEmpty = allowEmpty
        self.requirePositive = requirePositive
        self.requireNonNegative = requireNonNegative
        self.onCommit = onCommit
        self.onValidationStateChanged = onValidationStateChanged
        _draftText = State(initialValue: Self.formatValue(value))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            TextField(placeholder, text: $draftText)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .keyboardType(.numbersAndPunctuation)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel(label)
                .onChange(of: draftText) { _, newValue in
                    validateAndMaybeCommit(newValue)
                }
                .onChange(of: value) { _, newExternal in
                    let formatted = Self.formatValue(newExternal)
                    if localError == nil && draftText != formatted {
                        draftText = formatted
                    }
                }

            if let localError {
                DashboardInspectorDiagnosticListView(
                    diagnostics: [DashboardInspectorDiagnostic(field: label, message: localError)]
                )
            }
        }
    }

    private func validateAndMaybeCommit(_ text: String) {
        switch Self.evaluateInput(
            text,
            label: label,
            allowEmpty: allowEmpty,
            requirePositive: requirePositive,
            requireNonNegative: requireNonNegative
        ) {
        case .commit(let parsed):
            localError = nil
            onValidationStateChanged?(nil)
            onCommit(parsed)
        case .invalid(let message):
            localError = message
            onValidationStateChanged?(message)
        }
    }

    internal static func evaluateInput(
        _ text: String,
        label: String,
        allowEmpty: Bool = true,
        requirePositive: Bool = false,
        requireNonNegative: Bool = false
    ) -> InputEvaluation {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            return allowEmpty ? .commit(nil) : .invalid("\(label) is required.")
        }
        guard let parsed = DashboardInspectorValidation.parseFiniteDouble(trimmed) else {
            return .invalid("\(label) must be a finite number.")
        }
        if requirePositive && parsed <= 0 {
            return .invalid("\(label) must be greater than 0.")
        }
        if requireNonNegative && parsed < 0 {
            return .invalid("\(label) must be 0 or greater.")
        }
        return .commit(parsed)
    }

    internal static func formatValue(_ value: Double?) -> String {
        guard let value, value.isFinite else { return "" }
        if value.rounded(.towardZero) == value, abs(value) < Double(Int64.max / 2) {
            return String(Int64(value))
        }
        return String(value)
    }
}

/// Non-negative integer input that retains invalid draft text locally without committing.
@MainActor
internal struct DashboardInspectorNonNegativeIntField: View {
    let label: String
    let placeholder: String
    let value: Int?
    let onCommit: (Int?) -> Void
    let onValidationStateChanged: ((String?) -> Void)?

    @State private var draftText: String
    @State private var localError: String?

    init(
        label: String,
        placeholder: String = "Optional",
        value: Int?,
        onCommit: @escaping (Int?) -> Void,
        onValidationStateChanged: ((String?) -> Void)? = nil
    ) {
        self.label = label
        self.placeholder = placeholder
        self.value = value
        self.onCommit = onCommit
        self.onValidationStateChanged = onValidationStateChanged
        _draftText = State(initialValue: value.map(String.init) ?? "")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            TextField(placeholder, text: $draftText)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .keyboardType(.numberPad)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel(label)
                .onChange(of: draftText) { _, newValue in
                    validateAndMaybeCommit(newValue)
                }
                .onChange(of: value) { _, newExternal in
                    let formatted = newExternal.map(String.init) ?? ""
                    if localError == nil && draftText != formatted {
                        draftText = formatted
                    }
                }

            if let localError {
                DashboardInspectorDiagnosticListView(
                    diagnostics: [DashboardInspectorDiagnostic(field: label, message: localError)]
                )
            }
        }
    }

    private func validateAndMaybeCommit(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            localError = nil
            onValidationStateChanged?(nil)
            onCommit(nil)
            return
        }
        guard let parsed = DashboardInspectorValidation.parseNonNegativeInt(trimmed) else {
            let message = "\(label) must be a whole number (0 or greater)."
            localError = message
            onValidationStateChanged?(message)
            return
        }
        localError = nil
        onValidationStateChanged?(nil)
        onCommit(parsed)
    }
}
