// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Namespace for feature stores and screen modules.
public enum ObserveFeaturesModule: Sendable {
    public static let name = "ObserveFeatures"
    public static let coreModuleName = ObserveKitModule.name
    public static let uiModuleName = ObserveUIModule.name
}

/// Empty shell root view rendered by the app target until feature screens arrive.
@MainActor
public struct ObserveRootView: View {
    public init() {}

    public var body: some View {
        Color(.systemBackground)
            .ignoresSafeArea()
    }
}
