// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveTestKit
import Testing

@Suite("ObserveKit")
struct ObserveKitTests {
    @Test("Exposes module metadata under Swift 6 strict concurrency")
    func exposesModuleMetadata() {
        #expect(ObserveKitModule.name == "ObserveKit")
        #expect(ObserveTestKitModule.coreModuleName == ObserveKitModule.name)
    }
}
