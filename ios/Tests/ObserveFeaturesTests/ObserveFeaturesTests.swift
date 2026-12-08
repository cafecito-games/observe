// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("ObserveFeatures")
struct ObserveFeaturesTests {
    @Test("Links against ObserveKit and ObserveUI")
    func linksAgainstCoreAndUI() {
        #expect(ObserveFeaturesModule.name == "ObserveFeatures")
        #expect(ObserveFeaturesModule.coreModuleName == ObserveKitModule.name)
        #expect(ObserveFeaturesModule.uiModuleName == ObserveUIModule.name)
        #expect(ObserveTestKitModule.name == "ObserveTestKit")
    }

    @Test("Constructs empty root view on MainActor")
    @MainActor
    func constructsEmptyRootView() {
        let rootView = ObserveRootView()
        let viewType = String(describing: type(of: rootView))
        #expect(viewType == "ObserveRootView")
    }
}
