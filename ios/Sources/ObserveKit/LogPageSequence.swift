// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Cursor-paginated `AsyncSequence` yielding ``Components/Schemas/LogPage`` pages from `GET /v1/logs`
/// until the server reports `has_more == false` or stops advancing `next_cursor`.
internal struct LogPageSequence: AsyncSequence, Sendable {
    internal typealias Element = Components.Schemas.LogPage

    private let client: ObserveClient
    private let initialQuery: Operations.queryLogs.Input.Query

    internal init(client: ObserveClient, query: Operations.queryLogs.Input.Query) {
        self.client = client
        self.initialQuery = query
    }

    internal struct AsyncIterator: AsyncIteratorProtocol {
        private let client: ObserveClient
        private var nextQuery: Operations.queryLogs.Input.Query
        private var seenCursors: Set<String>
        private var isFinished = false

        internal init(client: ObserveClient, query: Operations.queryLogs.Input.Query) {
            self.client = client
            self.nextQuery = query
            if let initialCursor = Self.nonEmptyCursor(query.cursor) {
                self.seenCursors = [initialCursor]
            } else {
                self.seenCursors = []
            }
        }

        internal mutating func next() async throws -> Components.Schemas.LogPage? {
            guard !isFinished else {
                return nil
            }
            if Task.isCancelled {
                isFinished = true
                throw ObserveError.cancelled
            }

            do {
                let page = try await client.queryLogs(query: nextQuery)
                if !page.has_more {
                    isFinished = true
                } else if let nextCursor = Self.nonEmptyCursor(page.next_cursor) {
                    if seenCursors.insert(nextCursor).inserted {
                        nextQuery.cursor = nextCursor
                    } else {
                        isFinished = true
                    }
                } else {
                    isFinished = true
                }
                return page
            } catch {
                isFinished = true
                throw ObserveError.classify(error)
            }
        }

        private static func nonEmptyCursor(_ raw: String?) -> String? {
            guard let raw, !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                return nil
            }
            return raw
        }
    }

    internal func makeAsyncIterator() -> AsyncIterator {
        AsyncIterator(client: client, query: initialQuery)
    }
}

/// Cursor-paginated `AsyncSequence` yielding individual ``Components/Schemas/LogRecord`` elements
/// lazily across pages from `GET /v1/logs`.
internal struct LogRecordSequence: AsyncSequence, Sendable {
    internal typealias Element = Components.Schemas.LogRecord

    private let pageSequence: LogPageSequence

    internal init(client: ObserveClient, query: Operations.queryLogs.Input.Query) {
        self.pageSequence = LogPageSequence(client: client, query: query)
    }

    internal struct AsyncIterator: AsyncIteratorProtocol {
        private var pageIterator: LogPageSequence.AsyncIterator
        private var currentLogs: [Components.Schemas.LogRecord] = []
        private var currentIndex = 0
        private var isFinished = false

        internal init(pageIterator: LogPageSequence.AsyncIterator) {
            self.pageIterator = pageIterator
        }

        internal mutating func next() async throws -> Components.Schemas.LogRecord? {
            while !isFinished {
                if currentIndex < currentLogs.count {
                    let record = currentLogs[currentIndex]
                    currentIndex += 1
                    return record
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
                    currentLogs = page.logs
                    currentIndex = 0
                } catch {
                    isFinished = true
                    throw ObserveError.classify(error)
                }
            }
            return nil
        }
    }

    internal func makeAsyncIterator() -> AsyncIterator {
        AsyncIterator(pageIterator: pageSequence.makeAsyncIterator())
    }
}
