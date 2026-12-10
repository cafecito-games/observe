// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

/// Verifies that all domain models, query inputs, `TimeRange`, `Loadable`, formatters,
/// `ObserveWireDecoder`, and `ObserveClient` public APIs are usable via plain `import ObserveKit`
/// without any generated OpenAPI DTO types being visible outside `ObserveKit`.
@Suite("ObserveKit Public API Boundary")
struct ObserveKitPublicAPITests {
    private static func requireSendable<T: Sendable>(_: T.Type) {}

    @Test("Telemetry domain models conform to Sendable and are public outside ObserveKit")
    func telemetryModelsArePublicAndSendable() {
        Self.requireSendable(HealthStatus.self)
        Self.requireSendable(ReadinessStatus.self)
        Self.requireSendable(PartitionInfo.self)
        Self.requireSendable(ServerStats.self)
        Self.requireSendable(ProjectSummary.self)
        Self.requireSendable(MetricType.self)
        Self.requireSendable(MetricAggregation.self)
        Self.requireSendable(MetricNameInfo.self)
        Self.requireSendable(MetricPoint.self)
        Self.requireSendable(MetricSeries.self)
        Self.requireSendable(MetricQueryResult.self)
        Self.requireSendable(MetricQuery.self)
        Self.requireSendable(LogLevel.self)
        Self.requireSendable(LogRecord.self)
        Self.requireSendable(LogPage.self)
        Self.requireSendable(LogQuery.self)
        Self.requireSendable(IssueStatus.self)
        Self.requireSendable(EventLevel.self)
        Self.requireSendable(IssueGroup.self)
        Self.requireSendable(IssueDetail.self)
        Self.requireSendable(IssueQuery.self)
        Self.requireSendable(AttachmentMetadata.self)
        Self.requireSendable(AttachmentDownload.self)
        Self.requireSendable(StackFrame.self)
        Self.requireSendable(EventException.self)
        Self.requireSendable(EventRecord.self)
        Self.requireSendable(FeedbackRecord.self)
        Self.requireSendable(FeedbackQuery.self)
    }

    @Test("Trace, session, alert, enrollment, and query value types are public and Sendable")
    func supportTypesArePublicAndSendable() {
        Self.requireSendable(SpanStatus.self)
        Self.requireSendable(TraceSpan.self)
        Self.requireSendable(TransactionRecord.self)
        Self.requireSendable(TraceBundle.self)
        Self.requireSendable(TransactionQuery.self)
        Self.requireSendable(SessionRollup.self)
        Self.requireSendable(SessionQuery.self)
        Self.requireSendable(AlertStatus.self)
        Self.requireSendable(AlertSeverity.self)
        Self.requireSendable(AlertRuleMetadata.self)
        Self.requireSendable(AlertState.self)
        Self.requireSendable(AlertTransition.self)
        Self.requireSendable(AlertsSnapshot.self)
        Self.requireSendable(DeviceGrant.self)
        Self.requireSendable(EnrollmentClaim.self)
        Self.requireSendable(EnrolledDevice.self)
        Self.requireSendable(JSONValue.self)
        Self.requireSendable(TimeRange.self)
        Self.requireSendable(TimeRange.QueryParameters.self)
        Self.requireSendable(Loadable<AlertsSnapshot>.self)
        Self.requireSendable(MappingError.self)
        Self.requireSendable(ObserveError.self)
        Self.requireSendable(ObserveLogPageSequence.self)
        Self.requireSendable(ObserveLogRecordSequence.self)
        Self.requireSendable(CoalescingTTLCache<String, Int>.self)
        Self.requireSendable(ObserveServiceCacheConfiguration.self)
        Self.requireSendable(ObserveServiceContainer.self)
        Self.requireSendable(LiveAlertService.self)
        Self.requireSendable(LiveIssueService.self)
        Self.requireSendable(LiveLogService.self)
        Self.requireSendable(LiveMetricService.self)
        Self.requireSendable(LiveTraceService.self)
        Self.requireSendable(LiveSessionService.self)
        Self.requireSendable(LiveSystemService.self)
        Self.requireSendable(LiveEnrollmentService.self)
        Self.requireSendable(LivePushRegistrationService.self)
        Self.requireSendable(PushEnvironment.self)
        Self.requireSendable(DevicePushRegistrationStatus.self)
        Self.requireSendable(AlertPushNotification.self)
        Self.requireSendable(PushAuthorizationStatus.self)
        Self.requireSendable(SystemPushNotificationCenterProvider.self)
        Self.requireSendable(SystemRemoteNotificationRegistrar.self)
        Self.requireSendable(EnrollmentQRPayload.self)
        Self.requireSendable(EnrollmentQRPayloadError.self)
        Self.requireSendable(ObserveServerURLValidationError.self)
        Self.requireSendable(ServerCredentials.self)
        Self.requireSendable(CredentialStoreError.self)
        Self.requireSendable(ObserveKeychainStore.self)
        Self.requireSendable(ObserveErrorGuidance.self)
        Self.requireSendable(LiveEnrollmentClientFactory.self)
    }

    @Test("Trace summary, filter, facet, and pagination sequence models are public and Sendable")
    func traceSummaryAndFacetModelsArePublicAndSendable() {
        Self.requireSendable(TraceSummary.self)
        Self.requireSendable(TraceTagPredicate.self)
        Self.requireSendable(TraceSummaryFilter.self)
        Self.requireSendable(TraceSummaryQuery.self)
        Self.requireSendable(TracePage.self)
        Self.requireSendable(TraceFacetFieldKind.self)
        Self.requireSendable(TracePromotedFacetField.self)
        Self.requireSendable(TraceFacetValue.self)
        Self.requireSendable(TraceFacetField.self)
        Self.requireSendable(TraceFacetsResult.self)
        Self.requireSendable(TraceFacetQuery.self)
        Self.requireSendable(TraceQueryValidationError.self)
        Self.requireSendable(TraceCanonicalQueryParameters.self)
        Self.requireSendable(ObserveTracePageSequence.self)
        Self.requireSendable(ObserveTraceSummarySequence.self)
    }

    @Test("GitHub integration and diagnostic bundle models are public and Sendable")
    func gitHubModelsArePublicAndSendable() {
        Self.requireSendable(LiveGitHubIntegrationService.self)
        Self.requireSendable(ObserveIssueGitHubLink.self)
        Self.requireSendable(ObserveGitHubMode.self)
        Self.requireSendable(ObserveGitHubStatus.self)
        Self.requireSendable(ObserveGitHubConnectMode.self)
        Self.requireSendable(ObserveGitHubConnectSession.self)
        Self.requireSendable(ObserveGitHubRepository.self)
        Self.requireSendable(ObserveProjectGitHubLink.self)
        Self.requireSendable(ObserveProjectGitHubLinkUpdate.self)
        Self.requireSendable(ObserveDiagnosticBundleSection.self)
        Self.requireSendable(ObserveDiagnosticBundlePreview.self)
        Self.requireSendable(ObserveGitHubAuthKind.self)
        Self.requireSendable(ObserveCreateGitHubIssueRequest.self)
        Self.requireSendable(ObserveCreateGitHubIssueResult.self)
    }

    @Test("Dashboard domain models, decoder, and live service are public and Sendable")
    func dashboardModelsArePublicAndSendable() {
        Self.requireSendable(DashboardSource.self)
        Self.requireSendable(DashboardVariableSource.self)
        Self.requireSendable(DashboardAlertTakeoverLevel.self)
        Self.requireSendable(DashboardQuerySource.self)
        Self.requireSendable(DashboardRowHeight.self)
        Self.requireSendable(DashboardSummary.self)
        Self.requireSendable(DashboardRecord.self)
        Self.requireSendable(DashboardDocument.self)
        Self.requireSendable(DashboardVariable.self)
        Self.requireSendable(DashboardGlanceConfig.self)
        Self.requireSendable(DashboardNamedQuery.self)
        Self.requireSendable(DashboardSection.self)
        Self.requireSendable(DashboardRow.self)
        Self.requireSendable(DashboardWidgetPosition.self)
        Self.requireSendable(DashboardWidgetType.self)
        Self.requireSendable(DashboardWidgetKind.self)
        Self.requireSendable(DashboardAggregationOrder.self)
        Self.requireSendable(DashboardCompareMode.self)
        Self.requireSendable(DashboardIssueOrderBy.self)
        Self.requireSendable(DashboardThresholdOperator.self)
        Self.requireSendable(DashboardColourThresholds.self)
        Self.requireSendable(DashboardThresholdRule.self)
        Self.requireSendable(DashboardWidget.self)
        Self.requireSendable(DashboardDecoder.self)
        Self.requireSendable(LiveDashboardService.self)
    }

    @Test("Dashboard formula and write models are public and Sendable")
    func dashboardFormulaAndWriteModelsArePublicAndSendable() {
        Self.requireSendable(DashboardNameValidator.self)
        Self.requireSendable(DashboardSubmissionIntent.self)
        Self.requireSendable(DashboardWidgetChange.self)
        Self.requireSendable(DashboardDiff.self)
        Self.requireSendable(DashboardSubmissionOutcome.self)
        Self.requireSendable(DashboardDeleteConfirmation.self)
        Self.requireSendable(DashboardValidationFinding.self)
        Self.requireSendable(DashboardConflictMetadata.self)
        Self.requireSendable(DashboardValidationFailure.self)
        Self.requireSendable(DashboardFormulaOperator.self)
        Self.requireSendable(DashboardFormulaSpan.self)
        Self.requireSendable(DashboardFormulaIdentifierReference.self)
        Self.requireSendable(DashboardFormulaExpression.self)
        Self.requireSendable(DashboardFormulaDiagnosticSource.self)
        Self.requireSendable(DashboardFormulaDiagnosticKind.self)
        Self.requireSendable(DashboardFormulaDiagnostic.self)
        Self.requireSendable(DashboardFormulaReservedNames.self)
        Self.requireSendable(DashboardFormulaParser.self)
        Self.requireSendable(DashboardFormulaFolder.self)
        Self.requireSendable(DashboardFormulaSymbols.self)
        Self.requireSendable(DashboardFormulaReferenceIssueKind.self)
        Self.requireSendable(DashboardFormulaReferenceIssue.self)
        Self.requireSendable(DashboardFormulaClassifiedReferences.self)
        Self.requireSendable(DashboardFormulaReferenceGraph.self)
        Self.requireSendable(DashboardFormulaSymbolKind.self)
        Self.requireSendable(DashboardFormulaCompletionCandidate.self)
        Self.requireSendable(DashboardFormulaAnalysis.self)
        Self.requireSendable(DashboardBoardFormulaReport.self)
        Self.requireSendable(DashboardFormulaLinter.self)
        Self.requireSendable(DashboardFormulaLiveAnalyzer.self)
        Self.requireSendable(DashboardFormulaLiveAnalyzer.Snapshot.self)
    }

    @Test("EnrollmentClaim redacts full bearer token in description and debugDescription")
    func enrollmentClaimRedactsSecretToken() {
        let secretToken = "obs_dev_super_secret_token_value_123456"
        let claim = EnrollmentClaim(
            deviceID: "dev_42",
            displayName: "On-call iPhone",
            token: secretToken,
            grants: DeviceGrant.knownGrants,
            createdAt: Date(timeIntervalSince1970: 1_765_108_800)
        )

        #expect(claim.tokenPrefix == "obs_dev_...")
        #expect(!claim.description.contains(secretToken))
        #expect(!claim.debugDescription.contains(secretToken))
        #expect(claim.description.contains("obs_dev_..."))

        let shortClaim = EnrollmentClaim(
            deviceID: "dev_43",
            displayName: "Short",
            token: "tiny",
            grants: [],
            createdAt: Date(timeIntervalSince1970: 1_765_108_800)
        )
        #expect(shortClaim.tokenPrefix == "***")
        #expect(!shortClaim.description.contains("tiny"))
    }
}
