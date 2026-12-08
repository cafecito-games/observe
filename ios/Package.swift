// swift-tools-version: 6.0
// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import PackageDescription

let package = Package(
    name: "Observe",
    platforms: [
        .iOS(.v18)
    ],
    products: [
        .library(
            name: "ObserveKit",
            targets: ["ObserveKit"]
        ),
        .library(
            name: "ObserveUI",
            targets: ["ObserveUI"]
        ),
        .library(
            name: "ObserveFeatures",
            targets: ["ObserveFeatures"]
        ),
    ],
    targets: [
        .target(
            name: "ObserveKit"
        ),
        .target(
            name: "ObserveUI",
            dependencies: ["ObserveKit"]
        ),
        .target(
            name: "ObserveFeatures",
            dependencies: ["ObserveKit", "ObserveUI"]
        ),
        .target(
            name: "ObserveTestKit",
            dependencies: ["ObserveKit"]
        ),
        .testTarget(
            name: "ObserveKitTests",
            dependencies: ["ObserveKit", "ObserveTestKit"]
        ),
        .testTarget(
            name: "ObserveUITests",
            dependencies: ["ObserveUI", "ObserveKit"]
        ),
        .testTarget(
            name: "ObserveFeaturesTests",
            dependencies: ["ObserveFeatures", "ObserveTestKit"]
        ),
        .testTarget(
            name: "ObserveTestKitTests",
            dependencies: ["ObserveTestKit", "ObserveKit"]
        ),
    ],
    swiftLanguageModes: [.v6]
)
