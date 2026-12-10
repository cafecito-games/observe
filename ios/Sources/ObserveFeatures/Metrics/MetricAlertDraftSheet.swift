// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Focused alert creation flow prefilled from the metric explorer's canonical query.
@MainActor
internal struct MetricAlertDraftSheet: View {
    @Environment(\.dismiss) var dismiss
    @FocusState var focusedField: Field?

    @State var draft: MetricAlertRuleDraft
    @State var thresholdText: String
    @State var destinations: [AlertDestination] = []
    @State var selectedDestination: String?
    @State var isLoadingDestinations: Bool = true
    @State var destinationErrorMessage: String?
    @State var isSubmitting: Bool = false
    @State var submissionErrorMessage: String?
    @State var creationResult: AlertRuleCreationResult?

    let alertRuleService: any AlertRuleService
    let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?

    static let windowOptions = ["1m", "5m", "15m", "30m", "1h"]
    static let forDurationOptions = ["0s", "1m", "2m", "5m", "10m", "15m"]

    enum Field: Hashable {
        case threshold
        case name
    }

    init(
        draft: MetricAlertRuleDraft,
        alertRuleService: any AlertRuleService,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        _draft = State(initialValue: draft)
        _thresholdText = State(initialValue: Self.formatThreshold(draft.threshold))
        self.alertRuleService = alertRuleService
        self.onReenrollmentRequired = onReenrollmentRequired
    }

    var body: some View {
        NavigationStack {
            Group {
                if let creationResult {
                    successView(result: creationResult)
                } else {
                    editor
                }
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle(creationResult == nil ? "Create alert" : "Alert created")
            .navigationBarTitleDisplayMode(.inline)
            .interactiveDismissDisabled(isSubmitting)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(creationResult == nil ? "Cancel" : "Done") {
                        dismiss()
                    }
                    .disabled(isSubmitting)
                }
            }
        }
        .task {
            await loadDestinations()
        }
    }

    private var editor: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxl) {
                metricHero
                conditionSection
                deliverySection
                detailsSection
                if let submissionErrorMessage {
                    errorBanner(message: submissionErrorMessage)
                }
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.lg)
            .padding(.bottom, ObserveSpacing.xxl)
        }
        .scrollDismissesKeyboard(.interactively)
        .safeAreaInset(edge: .bottom) {
            actionBar
        }
    }

    var conditionSummary: String {
        "\(draft.aggregation.rawValue.uppercased()) \(draft.comparisonOperator.displayName.lowercased()) "
            + "\(Self.formatThreshold(draft.threshold)) for "
            + (draft.forDuration == "0s" ? "one evaluation" : Self.durationLabel(draft.forDuration))
    }

    var filterSummary: String {
        draft.query.whereFilters.keys.sorted().compactMap { key in
            draft.query.whereFilters[key].map { "\(key)=\($0)" }
        }.joined(separator: ", ")
    }

    var canSubmit: Bool {
        !isSubmitting
            && !isLoadingDestinations
            && destinationErrorMessage == nil
            && selectedDestination != nil
            && !draft.ruleID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && Double(thresholdText.trimmingCharacters(in: .whitespacesAndNewlines))?.isFinite == true
    }

    func loadDestinations() async {
        isLoadingDestinations = true
        destinationErrorMessage = nil
        do {
            let loaded = try await alertRuleService.listAlertDestinations()
            destinations = loaded.sorted { lhs, rhs in
                if lhs.isDefault != rhs.isDefault { return lhs.isDefault }
                return lhs.name.localizedStandardCompare(rhs.name) == .orderedAscending
            }
            if selectedDestination == nil || !loaded.contains(where: { $0.name == selectedDestination }) {
                selectedDestination = loaded.first(where: \.isDefault)?.name ?? loaded.first?.name
            }
        } catch let error as ObserveError {
            handleAuthorizationError(error)
            destinationErrorMessage = message(for: error)
        } catch {
            destinationErrorMessage = "Check your connection and try again."
        }
        isLoadingDestinations = false
    }

    func createAlert() async {
        guard let selectedDestination else { return }
        updateThreshold(thresholdText)
        guard let request = draft.makeRequest(notificationDestination: selectedDestination) else {
            submissionErrorMessage = "Check the threshold and timing values, then try again."
            return
        }

        isSubmitting = true
        submissionErrorMessage = nil
        do {
            creationResult = try await alertRuleService.createMetricAlert(request)
        } catch let error as ObserveError {
            handleAuthorizationError(error)
            submissionErrorMessage = message(for: error)
        } catch {
            submissionErrorMessage = "The server couldn't create this alert. Check your connection and try again."
        }
        isSubmitting = false
    }

    private func handleAuthorizationError(_ error: ObserveError) {
        // Older Observe servers (prior to #283) rejected device tokens on /v1/alerts/notifiers and
        // /v1/alerts/rulesets/* with 401/403 even while the device token remained valid for query
        // endpoints, and pre-#283 devices lack the alert_rules grant (403). Keep authorization
        // failures inline in this modal sheet rather than wiping the enrolled server profile;
        // TLS certificate pin mismatches still escalate immediately.
        if case .fingerprintMismatch = error {
            onReenrollmentRequired?(error)
        }
    }

    private func message(for error: ObserveError) -> String {
        switch error {
        case .unauthorized(let statusCode, _) where statusCode == 403:
            return "This device doesn't have permission to manage alerts. Re-enrol it with alert management enabled."
        case .unauthorized(let statusCode, _) where statusCode == 401:
            return "The server didn't accept this device for alert management. "
                + "Upgrade your Observe server or re-enrol this device if its token was revoked."
        default:
            return error.presentationGuidance(context: .authenticatedRequest).message
        }
    }

    func updateThreshold(_ rawValue: String) {
        let trimmed = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
        if let parsed = Double(trimmed), parsed.isFinite {
            draft.threshold = parsed
        }
    }

    func successMessage(result: AlertRuleCreationResult) -> String {
        let ruleID = MetricAlertRuleDraft.sanitizeIdentifier(draft.ruleID, fallback: "metric-alert")
        if result.updatedRuleIDs.contains(ruleID) {
            return "Your alert was updated and is already being evaluated."
        }
        return "Your alert is live and will be evaluated on the next cycle."
    }

    static func destinationLabel(_ destination: AlertDestination) -> String {
        if destination.isDefault {
            return "Default · \(destination.type.capitalized)"
        }
        return destination.name
    }

    static func durationLabel(_ value: String) -> String {
        guard let suffix = value.last, let amount = Int(value.dropLast()) else { return value }
        let unit: String
        switch suffix {
        case "s": unit = amount == 1 ? "second" : "seconds"
        case "m": unit = amount == 1 ? "minute" : "minutes"
        case "h": unit = amount == 1 ? "hour" : "hours"
        case "d": unit = amount == 1 ? "day" : "days"
        default: return value
        }
        return "\(amount) \(unit)"
    }

    static func formatThreshold(_ value: Double) -> String {
        guard value.isFinite else { return "" }
        if abs(value.rounded() - value) < 1e-9 {
            return String(format: "%.0f", value)
        }
        return String(format: "%.2f", value)
            .replacingOccurrences(of: #"0+$"#, with: "", options: .regularExpression)
            .replacingOccurrences(of: #"\.$"#, with: "", options: .regularExpression)
    }
}
