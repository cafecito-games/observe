// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Public cursor-paginated `AsyncSequence` yielding domain ``TracePage`` values from `GET /v1/traces`.
///
/// Stops cleanly when `hasMore == false`, fails closed when a page reports `hasMore == true`
/// without a non-empty cursor or repeats a previously seen cursor, respects task cancellation,
/// and never issues additional requests after reaching a terminal state.
public struct ObserveTracePageSequence: AsyncSequence, Sendable {
    public typealias Element = TracePage

    private let client: ObserveClient
    private let initialQuery: TraceSummaryQuery
    private let fixedNow: Date

    internal init(
        client: ObserveClient,
        query: TraceSummaryQuery,
        now: Date
    ) {
        self.client = client
        self.initialQuery = query
        self.fixedNow = now
    }

    public struct AsyncIterator: AsyncIteratorProtocol {
        private let client: ObserveClient
        private let fixedNow: Date
        private var nextQuery: TraceSummaryQuery
        private var seenCursors: Set<String>
        private var hasPreviousPage = false
        private var baselineCoverage: TraceQueryCoverage?
        private var isFinished = false

        internal init(
            client: ObserveClient,
            query: TraceSummaryQuery,
            now: Date
        ) {
            self.client = client
            self.fixedNow = now
            self.nextQuery = query
            if let initialCursor = query.cursor, !initialCursor.isEmpty {
                self.seenCursors = [initialCursor]
            } else {
                self.seenCursors = []
            }
        }

        public mutating func next() async throws -> TracePage? {
            guard !isFinished else {
                return nil
            }
            if Task.isCancelled {
                isFinished = true
                throw ObserveError.cancelled
            }

            do {
                let page = try await client.fetchTraces(nextQuery, now: fixedNow)
                if hasPreviousPage {
                    try TraceQueryCoverage.validateContinuation(
                        previous: baselineCoverage,
                        next: page.coverage
                    )
                } else {
                    hasPreviousPage = true
                    baselineCoverage = page.coverage
                }

                if !page.hasMore {
                    isFinished = true
                    return page
                }

                guard let nextCursor = page.nextCursor, !nextCursor.isEmpty else {
                    isFinished = true
                    throw ObserveError.mappingFailed(
                        type: "TracePage",
                        field: "next_cursor",
                        reason: "has_more is true but next_cursor is missing or empty"
                    )
                }

                guard seenCursors.insert(nextCursor).inserted else {
                    isFinished = true
                    throw ObserveError.mappingFailed(
                        type: "TracePage",
                        field: "next_cursor",
                        reason: "server repeated pagination cursor '\(nextCursor)'"
                    )
                }

                nextQuery = nextQuery.withCursor(nextCursor)
                return page
            } catch {
                isFinished = true
                throw ObserveError.classify(error)
            }
        }
    }

    public func makeAsyncIterator() -> AsyncIterator {
        AsyncIterator(client: client, query: initialQuery, now: fixedNow)
    }
}

/// Public cursor-paginated `AsyncSequence` yielding individual domain ``TraceSummary`` values
/// lazily across pages from `GET /v1/traces`.
public struct ObserveTraceSummarySequence: AsyncSequence, Sendable {
    public typealias Element = TraceSummary

    private let pageSequence: ObserveTracePageSequence

    internal init(
        client: ObserveClient,
        query: TraceSummaryQuery,
        now: Date
    ) {
        self.pageSequence = ObserveTracePageSequence(client: client, query: query, now: now)
    }

    public struct AsyncIterator: AsyncIteratorProtocol {
        private var pageIterator: ObserveTracePageSequence.AsyncIterator
        private var currentSummaries: [TraceSummary] = []
        private var currentIndex = 0
        private var isFinished = false

        internal init(pageIterator: ObserveTracePageSequence.AsyncIterator) {
            self.pageIterator = pageIterator
        }

        public mutating func next() async throws -> TraceSummary? {
            while !isFinished {
                if currentIndex < currentSummaries.count {
                    let summary = currentSummaries[currentIndex]
                    currentIndex += 1
                    return summary
                }
                if Task.isCancelled {
                    isFinished = true
                    throw ObserveError.cancelled
                }
                do {
                    guard let page = try await pageIterator.next() else {
                        isFinished = true
                        return nil
                    }
                    currentSummaries = page.traces
                    currentIndex = 0
                } catch {
                    isFinished = true
                    throw ObserveError.classify(error)
                }
            }
            return nil
        }
    }

    public func makeAsyncIterator() -> AsyncIterator {
        AsyncIterator(pageIterator: pageSequence.makeAsyncIterator())
    }
}
