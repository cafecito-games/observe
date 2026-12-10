// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Convenience test harness holding all hand-written fake services alongside a typed
/// ``ObserveServiceContainer`` view for injecting into stores and app shells.
public struct FakeObserveServices: Sendable {
    public let alerts: FakeAlertService
    public let alertRules: FakeAlertRuleService
    public let issues: FakeIssueService
    public let logs: FakeLogService
    public let metrics: FakeMetricService
    public let traces: FakeTraceService
    public let sessions: FakeSessionService
    public let system: FakeSystemService
    public let dashboards: FakeDashboardService
    public let enrollment: FakeEnrollmentService
    public let push: FakePushRegistrationService
    public let github: FakeGitHubIntegrationService

    public init(
        alerts: FakeAlertService = FakeAlertService(),
        alertRules: FakeAlertRuleService = FakeAlertRuleService(),
        issues: FakeIssueService = FakeIssueService(),
        logs: FakeLogService = FakeLogService(),
        metrics: FakeMetricService = FakeMetricService(),
        traces: FakeTraceService = FakeTraceService(),
        sessions: FakeSessionService = FakeSessionService(),
        system: FakeSystemService = FakeSystemService(),
        dashboards: FakeDashboardService = FakeDashboardService(),
        enrollment: FakeEnrollmentService = FakeEnrollmentService(),
        push: FakePushRegistrationService = FakePushRegistrationService(),
        github: FakeGitHubIntegrationService = FakeGitHubIntegrationService()
    ) {
        self.alerts = alerts
        self.alertRules = alertRules
        self.issues = issues
        self.logs = logs
        self.metrics = metrics
        self.traces = traces
        self.sessions = sessions
        self.system = system
        self.dashboards = dashboards
        self.enrollment = enrollment
        self.push = push
        self.github = github
    }

    /// Creates a full set of fakes preloaded with real server-captured populated contract fixtures.
    public static func populated(delay: FakeDelay = .none) throws -> FakeObserveServices {
        FakeObserveServices(
            alerts: try .populated(delay: delay),
            alertRules: FakeAlertRuleService(),
            issues: try .populated(delay: delay),
            logs: try .populated(delay: delay),
            metrics: try .populated(delay: delay),
            traces: try .populated(delay: delay),
            sessions: try .populated(delay: delay),
            system: try .populated(delay: delay),
            dashboards: try .populated(delay: delay),
            enrollment: try .populated(delay: delay),
            push: .succeeding(delay: delay),
            github: .populated(delay: delay)
        )
    }

    /// Creates a full set of fakes preloaded with real server-captured empty contract fixtures.
    public static func empty(delay: FakeDelay = .none) throws -> FakeObserveServices {
        FakeObserveServices(
            alerts: try .empty(delay: delay),
            alertRules: FakeAlertRuleService(),
            issues: try .empty(delay: delay),
            logs: try .empty(delay: delay),
            metrics: try .empty(delay: delay),
            traces: try .empty(delay: delay),
            sessions: try .empty(delay: delay),
            system: try .empty(delay: delay),
            dashboards: try .empty(delay: delay),
            enrollment: .empty(delay: delay),
            push: .succeeding(delay: delay),
            github: .unconfigured(delay: delay)
        )
    }

    /// Creates a full set of fakes configured to fail with `error` on every endpoint.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeObserveServices {
        FakeObserveServices(
            alerts: .failing(with: error, delay: delay),
            alertRules: .failing(with: error),
            issues: .failing(with: error, delay: delay),
            logs: .failing(with: error, delay: delay),
            metrics: .failing(with: error, delay: delay),
            traces: .failing(with: error, delay: delay),
            sessions: .failing(with: error, delay: delay),
            system: .failing(with: error, delay: delay),
            dashboards: .failing(with: error, delay: delay),
            enrollment: .failing(with: error, delay: delay),
            push: .failing(with: error, delay: delay),
            github: .failing(with: error, delay: delay)
        )
    }

    /// Returns a protocol-typed ``ObserveServiceContainer`` backed by these fakes.
    public var container: ObserveServiceContainer {
        ObserveServiceContainer(
            alerts: alerts,
            alertRules: alertRules,
            issues: issues,
            logs: logs,
            metrics: metrics,
            traces: traces,
            sessions: sessions,
            system: system,
            dashboards: dashboards,
            enrollment: enrollment,
            push: push,
            github: github
        )
    }

    /// Applies the same controllable delay strategy across all fakes.
    public func setDelay(_ delay: FakeDelay) {
        alerts.setDelay(delay)
        alertRules.setDelay(delay)
        issues.setDelay(delay)
        logs.setDelay(delay)
        metrics.setDelay(delay)
        traces.setDelay(delay)
        sessions.setDelay(delay)
        system.setDelay(delay)
        dashboards.setDelay(delay)
        enrollment.setDelay(delay)
        push.setDelay(delay)
        github.setDelay(delay)
    }

    /// Clears recorded call histories on all fakes.
    public func resetRecordedCalls() {
        alerts.resetRecordedCalls()
        alertRules.resetRecordedCalls()
        issues.resetRecordedCalls()
        logs.resetRecordedCalls()
        metrics.resetRecordedCalls()
        traces.resetRecordedCalls()
        sessions.resetRecordedCalls()
        system.resetRecordedCalls()
        dashboards.resetRecordedCalls()
        enrollment.resetRecordedCalls()
        push.resetRecordedCalls()
        github.resetRecordedCalls()
    }
}
