// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("Issue Empty State Presentation & Window Widening")
struct IssueEmptyStatePresentationTests {
    @Test("Window exclusion reports plural and singular counts and widens narrow windows to 24 hours")
    func windowExcludedCopyHandlesPluralAndSingular() {
        let now = IssueTestFixtures.referenceDate

        let plural = IssueEmptyStatePresentation.resolve(
            query: IssueListQuery(project: "game-client", status: .unresolved, timeRange: .last1Hour),
            timeRangeExclusion: IssueTimeRangeExclusion(
                excludedCount: 6,
                hasMore: false,
                newestExcludedDate: now.addingTimeInterval(-3 * 3_600)
            ),
            isLoadingMore: false,
            referenceDate: now
        )
        #expect(
            plural.kind
                == .excludedByTimeRange(count: 6, hasMoreOutsideWindow: false, hasActiveFilters: false)
        )
        #expect(plural.title == "No issues in the last 1 hour")
        #expect(plural.subtitle == "6 issues fall outside this window.")
        #expect(plural.actionTitle == "Widen to 24 hours")
        #expect(plural.action == .widenTimeRange(.last24Hours))

        let singular = IssueEmptyStatePresentation.resolve(
            query: IssueListQuery(timeRange: .last15Minutes),
            timeRangeExclusion: IssueTimeRangeExclusion(
                excludedCount: 1,
                hasMore: false,
                newestExcludedDate: now.addingTimeInterval(-2 * 3_600)
            ),
            isLoadingMore: false,
            referenceDate: now
        )
        #expect(singular.title == "No issues in the last 15 minutes")
        #expect(singular.subtitle == "1 issue falls outside this window.")
        #expect(singular.actionTitle == "Widen to 24 hours")
        #expect(singular.action == .widenTimeRange(.last24Hours))
    }

    @Test("Widening selects next wider covering window for 24h, 7d, and narrow windows with older issues")
    func widenedTimeRangeCoversPresetBoundaries() {
        let now = IssueTestFixtures.referenceDate

        #expect(
            IssuePresentation.widenedTimeRange(
                from: .last6Hours,
                newestExcludedDate: now.addingTimeInterval(-10 * 3_600),
                referenceDate: now
            ) == .last24Hours
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: .last1Hour,
                newestExcludedDate: now.addingTimeInterval(-3 * 86_400),
                referenceDate: now
            ) == .last7Days
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: .last24Hours,
                newestExcludedDate: now.addingTimeInterval(-3 * 86_400),
                referenceDate: now
            ) == .last7Days
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: .last7Days,
                newestExcludedDate: now.addingTimeInterval(-12 * 86_400),
                referenceDate: now
            ) == .relative(30 * 86_400)
        )
    }

    @Test("Widening handles very old issues and absolute time windows cleanly")
    func widenedTimeRangeHandlesVeryOldAndAbsoluteWindows() {
        let now = IssueTestFixtures.referenceDate

        #expect(
            IssuePresentation.widenedTimeRange(
                from: .last7Days,
                newestExcludedDate: now.addingTimeInterval(-45 * 86_400),
                referenceDate: now
            ) == .relative(90 * 86_400)
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: .last7Days,
                newestExcludedDate: now.addingTimeInterval(-400 * 86_400),
                referenceDate: now
            ) == .relative(400 * 86_400)
        )

        let absoluteRange = TimeRange.absolute(
            from: now.addingTimeInterval(-6 * 3_600),
            to: now.addingTimeInterval(-5 * 3_600)
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: absoluteRange,
                newestExcludedDate: now.addingTimeInterval(-600),
                referenceDate: now
            ) == .last24Hours
        )

        let absolutePresentation = IssueEmptyStatePresentation.resolve(
            query: IssueListQuery(timeRange: absoluteRange),
            timeRangeExclusion: IssueTimeRangeExclusion(
                excludedCount: 2,
                hasMore: false,
                newestExcludedDate: now.addingTimeInterval(-600)
            ),
            isLoadingMore: false,
            referenceDate: now
        )
        #expect(absolutePresentation.title == "No issues in the selected window")
        #expect(absolutePresentation.subtitle == "2 issues fall outside this window.")
        #expect(absolutePresentation.actionTitle == "Widen to 24 hours")
        #expect(absolutePresentation.action == .widenTimeRange(.last24Hours))
    }

    @Test("Active filters with zero rows and genuinely empty lists stay distinct")
    func filterExcludedAndGenuinelyEmptyCopyAreDistinct() {
        let now = IssueTestFixtures.referenceDate

        let filtered = IssueEmptyStatePresentation.resolve(
            query: IssueListQuery(
                project: "game-client",
                status: .unresolved,
                search: "timeout",
                level: .fatal,
                service: "checkout-api",
                timeRange: .last1Hour
            ),
            timeRangeExclusion: .empty,
            isLoadingMore: false,
            referenceDate: now
        )
        #expect(filtered.kind == .excludedByActiveFilters)
        #expect(filtered.title == "No matching unresolved issues")
        #expect(
            filtered.subtitle
                == "Active filters (level: fatal, service: checkout-api, search \"timeout\") "
                + "matched no unresolved issues in game-client."
        )
        #expect(filtered.actionTitle == "Clear filters")
        #expect(filtered.action == .clearFilters)

        let projectEmpty = IssueEmptyStatePresentation.resolve(
            query: IssueListQuery(project: "game-client", status: .unresolved, timeRange: .last1Hour),
            timeRangeExclusion: .empty,
            isLoadingMore: false,
            referenceDate: now
        )
        #expect(projectEmpty.kind == .genuinelyEmpty)
        #expect(projectEmpty.title == "No unresolved issues in game-client")
        #expect(projectEmpty.subtitle == "No unresolved error groups have been recorded for game-client.")
        #expect(projectEmpty.actionTitle == nil)
        #expect(projectEmpty.action == nil)

        let unscopedEmpty = IssueEmptyStatePresentation.resolve(
            query: IssueListQuery(status: .ignored, timeRange: .last1Hour),
            timeRangeExclusion: .empty,
            isLoadingMore: false,
            referenceDate: now
        )
        #expect(unscopedEmpty.kind == .genuinelyEmpty)
        #expect(unscopedEmpty.title == "No ignored issues")
        #expect(unscopedEmpty.subtitle == "No ignored error groups have been recorded yet.")
        #expect(unscopedEmpty.actionTitle == nil)
        #expect(unscopedEmpty.action == nil)
    }

    @Test("timeRangeDurationLabel handles singular, plural, sub-second, and degenerate durations safely")
    func timeRangeDurationLabelEdgeCases() {
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(0.4)) == "1 second")
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(1)) == "1 second")
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(45)) == "45 seconds")
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(60)) == "1 minute")
        #expect(IssuePresentation.timeRangeDurationLabel(for: .last15Minutes) == "15 minutes")
        #expect(IssuePresentation.timeRangeDurationLabel(for: .last1Hour) == "1 hour")
        #expect(IssuePresentation.timeRangeDurationLabel(for: .last24Hours) == "24 hours")
        #expect(IssuePresentation.timeRangeDurationLabel(for: .last7Days) == "7 days")

        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(0)) == nil)
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(-60)) == nil)
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(.infinity)) == nil)
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(.nan)) == nil)
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(Double(Int.max))) == nil)
        #expect(IssuePresentation.timeRangeDurationLabel(for: .relative(1e20)) == nil)
    }

    @Test("widenedTimeRange fails closed on huge or infinite durations and handles negative or future dates")
    func widenedTimeRangeEdgeCases() {
        let now = IssueTestFixtures.referenceDate

        #expect(
            IssuePresentation.widenedTimeRange(
                from: .relative(1e20),
                newestExcludedDate: now.addingTimeInterval(-3_600),
                referenceDate: now
            ) == nil
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: .relative(.infinity),
                newestExcludedDate: now.addingTimeInterval(-3_600),
                referenceDate: now
            ) == nil
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: .relative(0),
                newestExcludedDate: now.addingTimeInterval(-3_600),
                referenceDate: now
            ) == .last24Hours
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: .relative(-60),
                newestExcludedDate: now.addingTimeInterval(-3_600),
                referenceDate: now
            ) == .last24Hours
        )
        #expect(
            IssuePresentation.widenedTimeRange(
                from: .relative(.nan),
                newestExcludedDate: now.addingTimeInterval(600),
                referenceDate: now
            ) == .last24Hours
        )

        let degeneratePresentation = IssueEmptyStatePresentation.resolve(
            query: IssueListQuery(timeRange: .relative(1e20)),
            timeRangeExclusion: IssueTimeRangeExclusion(
                excludedCount: 2,
                hasMore: false,
                newestExcludedDate: now.addingTimeInterval(-3_600)
            ),
            isLoadingMore: false,
            referenceDate: now
        )
        #expect(degeneratePresentation.title == "No issues in the selected window")
        #expect(degeneratePresentation.actionTitle == nil)
        #expect(degeneratePresentation.action == nil)
    }
}
