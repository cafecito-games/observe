// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveTestKit
import Testing

@Suite("ObserveTestKit")
struct ObserveTestKitTests {
    @Test("Links against ObserveKit for test fixtures")
    func linksAgainstObserveKit() {
        #expect(ObserveTestKitModule.name == "ObserveTestKit")
        #expect(ObserveTestKitModule.coreModuleName == ObserveKitModule.name)
    }
}
