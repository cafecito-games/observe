// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Public cursor-paginated `AsyncSequence` yielding domain ``LogPage`` values from `GET /v1/logs`.
public struct ObserveLogPageSequence: AsyncSequence, Sendable {
    public typealias Element = LogPage

    private let rawSequence: LogPageSequence

    internal init(client: ObserveClient, query: Operations.queryLogs.Input.Query) {
        self.rawSequence = LogPageSequence(client: client, query: query)
    }

    public struct AsyncIterator: AsyncIteratorProtocol {
        private var rawIterator: LogPageSequence.AsyncIterator

        internal init(rawIterator: LogPageSequence.AsyncIterator) {
            self.rawIterator = rawIterator
        }

        public mutating func next() async throws -> LogPage? {
            do {
                guard let rawPage = try await rawIterator.next() else {
                    return nil
                }
                return try DomainMapper.mapLogPage(rawPage)
            } catch {
                throw ObserveError.classify(error)
            }
        }
    }

    public func makeAsyncIterator() -> AsyncIterator {
        AsyncIterator(rawIterator: rawSequence.makeAsyncIterator())
    }
}

/// Public cursor-paginated `AsyncSequence` yielding domain ``LogRecord`` values across pages
/// from `GET /v1/logs`.
public struct ObserveLogRecordSequence: AsyncSequence, Sendable {
    public typealias Element = LogRecord

    private let pageSequence: ObserveLogPageSequence

    internal init(client: ObserveClient, query: Operations.queryLogs.Input.Query) {
        self.pageSequence = ObserveLogPageSequence(client: client, query: query)
    }

    public struct AsyncIterator: AsyncIteratorProtocol {
        private var pageIterator: ObserveLogPageSequence.AsyncIterator
        private var currentRecords: [LogRecord] = []
        private var currentIndex = 0
        private var isFinished = false

        internal init(pageIterator: ObserveLogPageSequence.AsyncIterator) {
            self.pageIterator = pageIterator
        }

        public mutating func next() async throws -> LogRecord? {
            while !isFinished {
                if currentIndex < currentRecords.count {
                    let record = currentRecords[currentIndex]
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
                    currentRecords = page.logs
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
