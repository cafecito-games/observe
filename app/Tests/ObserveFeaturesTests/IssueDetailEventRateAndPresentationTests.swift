// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("Issue Detail Event Rate & Presentation")
struct IssueDetailEventRateAndPresentationTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)

    private static var utcCalendar: Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .gmt
        return calendar
    }

    @Test("IssueEventRateBuilder aggregates 24 hourly buckets and highlights recent rise")
    func eventRateBuilderHighlightsRecentRise() {
        var events = makeEvents(groupID: "grp-rise", hoursAgo: 25.5, count: 10, idPrefix: "old")
        for bucket in 0..<19 {
            let hoursAgo = Double(24 - bucket) - 0.5
            events += makeEvents(groupID: "grp-rise", hoursAgo: hoursAgo, count: 1, idPrefix: "base-\(bucket)")
        }

        let surgeCounts = [4, 7, 11, 16, 22]
        for (offset, count) in surgeCounts.enumerated() {
            let hoursAgo = Double(5 - offset) - 0.5
            events += makeEvents(groupID: "grp-rise", hoursAgo: hoursAgo, count: count, idPrefix: "rise-\(offset)")
        }

        let series = IssueEventRateBuilder.build24HourSeries(
            from: events,
            level: .error,
            referenceDate: Self.referenceDate,
            calendar: Self.utcCalendar
        )

        #expect(series.buckets.count == 24)
        #expect(series.totalEventsIn24Hours == 19 + 4 + 7 + 11 + 16 + 22)
        #expect(series.peakHourlyCount == 22)
        #expect(series.hasRecentRise)
        #expect(series.highlightedBucketIndices == Set(19...23))
        #expect(series.timeRange == Self.referenceDate.addingTimeInterval(-24 * 3_600)...Self.referenceDate)

        for index in 0..<19 {
            #expect(series.buckets[index].value == 1)
            #expect(series.buckets[index].tone == .neutral)
        }
        for (offset, expected) in surgeCounts.enumerated() {
            let bucket = series.buckets[19 + offset]
            #expect(bucket.value == Double(expected))
            #expect(bucket.tone == .severity(.critical))
        }
    }

    @Test("IssueEventRateBuilder leaves flat, recovering, and empty series unhighlighted")
    func eventRateBuilderFlatRecoveringAndEmptySeries() {
        var flatEvents: [EventRecord] = []
        for hour in 0..<24 {
            let hoursAgo = Double(24 - hour) - 0.5
            flatEvents += makeEvents(
                groupID: "grp-flat",
                hoursAgo: hoursAgo,
                count: 3,
                level: .warning,
                idPrefix: "flat-\(hour)"
            )
        }

        let flatSeries = IssueEventRateBuilder.build24HourSeries(
            from: flatEvents,
            level: .warning,
            referenceDate: Self.referenceDate,
            calendar: Self.utcCalendar
        )
        #expect(flatSeries.totalEventsIn24Hours == 72)
        #expect(!flatSeries.hasRecentRise)
        #expect(flatSeries.buckets.allSatisfy { $0.tone == .neutral })

        let recoveredEvents = makeEvents(groupID: "grp-rec", hoursAgo: 12.5, count: 12, idPrefix: "rec")
        let recoveredSeries = IssueEventRateBuilder.build24HourSeries(
            from: recoveredEvents,
            level: .error,
            referenceDate: Self.referenceDate,
            calendar: Self.utcCalendar
        )
        #expect(recoveredSeries.totalEventsIn24Hours == 12)
        #expect(!recoveredSeries.hasRecentRise)
        #expect(recoveredSeries.buckets.allSatisfy { $0.tone == .neutral })

        let emptySeries = IssueEventRateBuilder.build24HourSeries(
            from: [],
            level: .info,
            referenceDate: Self.referenceDate,
            calendar: Self.utcCalendar
        )
        #expect(emptySeries.buckets.count == 24)
        #expect(emptySeries.totalEventsIn24Hours == 0)
        #expect(!emptySeries.hasRecentRise)
        #expect(emptySeries.buckets.allSatisfy { $0.value == 0 && $0.tone == .neutral })
    }

    @Test("IssueEventRateBuilder matches contract fixture timestamp and applies level-aware highlight tone")
    func eventRateBuilderMatchesContractFixtureAndLevelTones() throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let now = fixture.issue.lastSeen.addingTimeInterval(12)

        let series = IssueEventRateBuilder.build24HourSeries(
            from: fixture.events,
            level: fixture.issue.level,
            referenceDate: now,
            calendar: Self.utcCalendar
        )

        #expect(series.buckets.count == 24)
        #expect(series.totalEventsIn24Hours == 1)
        #expect(series.buckets[23].value == 1)
        #expect(series.highlightedBucketIndices == [23])
        #expect(series.buckets[23].tone == .severity(.critical))

        #expect(IssueEventRateBuilder.highlightTone(for: .fatal) == .severity(.critical))
        #expect(IssueEventRateBuilder.highlightTone(for: .error) == .severity(.critical))
        #expect(IssueEventRateBuilder.highlightTone(for: .warning) == .severity(.warning))
        #expect(IssueEventRateBuilder.highlightTone(for: .info) == .accent)
        #expect(IssueEventRateBuilder.highlightTone(for: .debug) == .accent)
    }

    @Test("IssueDetailPresentation formats contract fixture header, counts, tags, and unmangled stack frames")
    func presentationFormatsContractFixture() throws {
        let detail = try ObserveContractFixtures.populatedIssueDetail()
        let now = detail.issue.lastSeen.addingTimeInterval(12)
        let latest = try #require(IssueDetailPresentation.latestEvent(in: detail))

        let header = IssueDetailPresentation.header(for: detail.issue, latestEvent: latest)
        #expect(header.severity == .critical)
        #expect(header.eyebrowText == "ERROR · UNRESOLVED")
        #expect(header.headline == "*errors.errorString")
        #expect(header.subtitle == "physics broadphase overflow")
        #expect(header.metadataLine == "gameserver · main.func1 · production")

        let counts = IssueDetailPresentation.counts(
            for: detail.issue,
            relativeTo: now,
            calendar: Self.utcCalendar,
            timeZone: .gmt
        )
        #expect(counts.totalEventsText == "1")
        #expect(counts.firstSeenText == "12s ago")
        #expect(counts.lastSeenText == "12s ago")

        let chips = IssueDetailPresentation.tagChips(for: latest)
        #expect(chips.contains(IssueEventTagChip(key: "release", value: "game-server@1.4.2")))
        #expect(chips.contains(IssueEventTagChip(key: "env", value: "production")))
        #expect(chips.contains(IssueEventTagChip(key: "server_id", value: "node-1")))
        #expect(chips.contains(IssueEventTagChip(key: "service", value: "gameserver")))
        #expect(!chips.contains(where: { $0.key == "server" }))

        let exceptions = IssueDetailPresentation.exceptions(for: latest)
        #expect(exceptions.count == 1)
        let primaryException = try #require(exceptions.first)
        #expect(primaryException.headerLine == "*errors.errorString: physics broadphase overflow")
        #expect(primaryException.frames.count == 5)
        #expect(
            primaryException.frames[0].renderedLine
                == "at main.func1 (github.com/cafecito-games/observe/internal/tools/captureiosfixtures/main.go:728)"
        )
        #expect(
            primaryException.frames[4].renderedLine
                == "at main.main (github.com/cafecito-games/observe/internal/tools/captureiosfixtures/main.go:57)"
        )
    }

    @Test("IssueDetailPresentation selects latest event regardless of ordering and trims blank trace IDs")
    func latestEventSelectionAndTraceNormalization() {
        let older = EventRecord(
            eventID: "evt-older",
            groupID: "grp-1",
            timestamp: Self.referenceDate.addingTimeInterval(-300),
            projectID: "1",
            level: .error,
            title: "Older",
            traceID: "trace-old"
        )
        let newer = EventRecord(
            eventID: "evt-newer",
            groupID: "grp-1",
            timestamp: Self.referenceDate.addingTimeInterval(-10),
            projectID: "1",
            level: .error,
            title: "Newer",
            traceID: "   "
        )
        let issue = IssueGroup(
            groupID: "grp-1",
            projectID: "1",
            status: .unresolved,
            level: .error,
            title: "TimeoutError: query exceeded 5s",
            firstSeen: older.timestamp,
            lastSeen: newer.timestamp,
            eventCount: 2,
            lastEventID: newer.eventID
        )

        let detail = IssueDetail(issue: issue, events: [older, newer])
        let latest = IssueDetailPresentation.latestEvent(in: detail)
        #expect(latest?.eventID == "evt-newer")
        #expect(IssueDetailPresentation.normalizedTraceID(for: latest) == nil)
        #expect(IssueDetailPresentation.normalizedTraceID(for: older) == "trace-old")
    }

    private func makeEvents(
        groupID: String,
        hoursAgo: Double,
        count: Int,
        level: EventLevel = .error,
        idPrefix: String
    ) -> [EventRecord] {
        (0..<count).map { offset in
            EventRecord(
                eventID: "\(idPrefix)-\(offset)",
                groupID: groupID,
                timestamp: Self.referenceDate.addingTimeInterval(-(hoursAgo * 3_600) + Double(offset)),
                projectID: "1",
                level: level,
                title: "Event"
            )
        }
    }
}
