// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure builder reconstructing a contiguous ``AlertStateTimeline`` across a time window from
/// an alert rule's transition history and current evaluated state.
public enum AlertDetailTimelineBuilder: Sendable {
    /// Builds contiguous `ok`, `pending`, and `firing` segments spanning `[windowStart, windowEnd]`.
    ///
    /// Transitions outside the window anchor the starting status at `windowStart` so the returned
    /// segments always cover the entire window without gaps or overlaps.
    public static func build(
        transitions: [AlertTransition],
        currentState: AlertState?,
        windowStart: Date,
        windowEnd: Date
    ) -> AlertStateTimeline {
        guard windowEnd > windowStart else {
            return AlertStateTimeline(windowStart: windowStart, windowEnd: windowEnd, segments: [])
        }

        let sorted = transitions.sorted { lhs, rhs in
            lhs.transitionedAt != rhs.transitionedAt ? lhs.transitionedAt < rhs.transitionedAt : lhs.id < rhs.id
        }
        let partition = TransitionPartition(transitions: sorted, windowStart: windowStart, windowEnd: windowEnd)
        let rawSegments =
            partition.insideWindow.isEmpty
            ? buildSegmentsWithoutInWindowTransitions(
                partition: partition,
                currentState: currentState,
                windowStart: windowStart,
                windowEnd: windowEnd
            )
            : buildSegmentsWithInWindowTransitions(
                partition: partition,
                currentState: currentState,
                windowStart: windowStart,
                windowEnd: windowEnd
            )
        return AlertStateTimeline(
            windowStart: windowStart,
            windowEnd: windowEnd,
            segments: coalesce(rawSegments)
        )
    }

    private struct TransitionPartition: Sendable {
        let beforeWindow: [AlertTransition]
        let insideWindow: [AlertTransition]
        let afterWindow: [AlertTransition]

        init(transitions: [AlertTransition], windowStart: Date, windowEnd: Date) {
            self.beforeWindow = transitions.filter { $0.transitionedAt <= windowStart }
            self.insideWindow = transitions.filter {
                $0.transitionedAt > windowStart && $0.transitionedAt < windowEnd
            }
            self.afterWindow = transitions.filter { $0.transitionedAt >= windowEnd }
        }
    }

    private static func buildSegmentsWithInWindowTransitions(
        partition: TransitionPartition,
        currentState: AlertState?,
        windowStart: Date,
        windowEnd: Date
    ) -> [AlertStateTimelineSegment] {
        var segments: [AlertStateTimelineSegment] = []
        var cursor = windowStart
        var activeStatus = partition.beforeWindow.last?.toStatus ?? partition.insideWindow[0].fromStatus

        for transition in partition.insideWindow {
            if transition.transitionedAt > cursor {
                segments.append(
                    AlertStateTimelineSegment(status: activeStatus, start: cursor, end: transition.transitionedAt)
                )
            }
            cursor = transition.transitionedAt
            activeStatus = transition.toStatus
        }

        if cursor < windowEnd {
            let tailSplit = tailSplitDate(
                currentState: currentState,
                activeStatus: activeStatus,
                hasAfterWindowTransitions: !partition.afterWindow.isEmpty,
                cursor: cursor,
                windowEnd: windowEnd
            )
            if let currentState, let tailSplit {
                segments.append(AlertStateTimelineSegment(status: activeStatus, start: cursor, end: tailSplit))
                segments.append(
                    AlertStateTimelineSegment(status: currentState.status, start: tailSplit, end: windowEnd)
                )
            } else {
                segments.append(AlertStateTimelineSegment(status: activeStatus, start: cursor, end: windowEnd))
            }
        }
        return segments
    }

    private static func buildSegmentsWithoutInWindowTransitions(
        partition: TransitionPartition,
        currentState: AlertState?,
        windowStart: Date,
        windowEnd: Date
    ) -> [AlertStateTimelineSegment] {
        if let lastBefore = partition.beforeWindow.last {
            let split = tailSplitDate(
                currentState: currentState,
                activeStatus: lastBefore.toStatus,
                hasAfterWindowTransitions: !partition.afterWindow.isEmpty,
                cursor: windowStart,
                windowEnd: windowEnd
            )
            if let currentState, let split {
                return [
                    AlertStateTimelineSegment(status: lastBefore.toStatus, start: windowStart, end: split),
                    AlertStateTimelineSegment(status: currentState.status, start: split, end: windowEnd),
                ]
            }
            return [AlertStateTimelineSegment(status: lastBefore.toStatus, start: windowStart, end: windowEnd)]
        }

        if let firstAfter = partition.afterWindow.first {
            return [AlertStateTimelineSegment(status: firstAfter.fromStatus, start: windowStart, end: windowEnd)]
        }

        if let currentState {
            let isInWindowActiveTransition =
                currentState.status != .ok
                && currentState.since > windowStart
                && currentState.since < windowEnd
            if isInWindowActiveTransition {
                return [
                    AlertStateTimelineSegment(status: .ok, start: windowStart, end: currentState.since),
                    AlertStateTimelineSegment(status: currentState.status, start: currentState.since, end: windowEnd),
                ]
            }
            let status: AlertStatus = currentState.since <= windowStart ? currentState.status : .ok
            return [AlertStateTimelineSegment(status: status, start: windowStart, end: windowEnd)]
        }

        return [AlertStateTimelineSegment(status: .ok, start: windowStart, end: windowEnd)]
    }

    private static func tailSplitDate(
        currentState: AlertState?,
        activeStatus: AlertStatus,
        hasAfterWindowTransitions: Bool,
        cursor: Date,
        windowEnd: Date
    ) -> Date? {
        guard let currentState, !hasAfterWindowTransitions else {
            return nil
        }
        guard currentState.status != activeStatus, currentState.since > cursor, currentState.since < windowEnd else {
            return nil
        }
        return currentState.since
    }

    private static func coalesce(_ segments: [AlertStateTimelineSegment]) -> [AlertStateTimelineSegment] {
        var merged: [AlertStateTimelineSegment] = []
        for segment in segments where segment.end > segment.start {
            if let previous = merged.last, previous.status == segment.status {
                merged[merged.count - 1] = AlertStateTimelineSegment(
                    status: previous.status,
                    start: previous.start,
                    end: segment.end
                )
            } else {
                merged.append(segment)
            }
        }
        return merged
    }
}
