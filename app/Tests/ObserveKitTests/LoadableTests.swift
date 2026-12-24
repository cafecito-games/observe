// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("Loadable")
struct LoadableTests {
    @Test("Exposes state predicates, value, and error across all four lifecycle phases")
    func exposesPhaseHelpers() {
        let idle: Loadable<Int> = .idle
        #expect(idle.isIdle)
        #expect(!idle.isLoading)
        #expect(!idle.isLoaded)
        #expect(!idle.isFailed)
        #expect(idle.value == nil)
        #expect(idle.error == nil)

        let loading: Loadable<Int> = .loading
        #expect(!loading.isIdle)
        #expect(loading.isLoading)
        #expect(!loading.isLoaded)
        #expect(!loading.isFailed)
        #expect(loading.value == nil)
        #expect(loading.error == nil)

        let loaded: Loadable<Int> = .loaded(42)
        #expect(!loaded.isIdle)
        #expect(!loaded.isLoading)
        #expect(loaded.isLoaded)
        #expect(!loaded.isFailed)
        #expect(loaded.value == 42)
        #expect(loaded.error == nil)

        let failure = ObserveError.serverError(statusCode: 503, message: "storage busy")
        let failed: Loadable<Int> = .failed(failure)
        #expect(!failed.isIdle)
        #expect(!failed.isLoading)
        #expect(!failed.isLoaded)
        #expect(failed.isFailed)
        #expect(failed.value == nil)
        #expect(failed.error == failure)
    }

    @Test("Transforms loaded values via map and flatMap while preserving non-loaded phases")
    func transformsViaMapAndFlatMap() {
        let failure = ObserveError.mappingFailed(type: "AlertState", field: "rule_id", reason: "empty")

        #expect(Loadable<Int>.idle.map { "\($0)" } == .idle)
        #expect(Loadable<Int>.loading.map { "\($0)" } == .loading)
        #expect(Loadable<Int>.loaded(7).map { "\($0)" } == .loaded("7"))
        #expect(Loadable<Int>.failed(failure).map { "\($0)" } == .failed(failure))

        #expect(Loadable<Int>.idle.flatMap { .loaded($0 * 2) } == .idle)
        #expect(Loadable<Int>.loading.flatMap { .loaded($0 * 2) } == .loading)
        #expect(Loadable<Int>.loaded(7).flatMap { .loaded($0 * 2) } == .loaded(14))
        #expect(Loadable<Int>.loaded(7).flatMap { _ in Loadable<Int>.failed(failure) } == .failed(failure))
        #expect(Loadable<Int>.failed(failure).flatMap { .loaded($0 * 2) } == .failed(failure))
    }

    @Test("Conforms to Sendable, Equatable, and Hashable under strict concurrency")
    func conformsToSendableAndHashable() async {
        let state: Loadable<String> = .loaded("ready")
        let transferred = await Task.detached {
            state.map { $0.uppercased() }
        }.value

        #expect(transferred == .loaded("READY"))
        let uniqueStates: Set<Loadable<String>> = [.idle, .loading, state, transferred, .loaded("ready")]
        #expect(uniqueStates.count == 4)
    }
}
