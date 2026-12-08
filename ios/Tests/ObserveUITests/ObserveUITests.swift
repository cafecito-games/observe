// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import Testing

@Suite("ObserveUI")
struct ObserveUITests {
    @Test("Links against ObserveKit")
    func linksAgainstObserveKit() {
        #expect(ObserveUIModule.name == "ObserveUI")
        #expect(ObserveUIModule.coreModuleName == ObserveKitModule.name)
    }
}
