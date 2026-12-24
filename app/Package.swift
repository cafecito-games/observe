// swift-tools-version: 6.0
// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import PackageDescription

let package = Package(
    name: "Observe",
    platforms: [
        .iOS(.v18),
        .macOS("26.0"),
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
    dependencies: [
        .package(url: "https://github.com/apple/swift-openapi-generator", from: "1.14.0"),
        .package(url: "https://github.com/apple/swift-openapi-runtime", from: "1.13.0"),
        .package(url: "https://github.com/apple/swift-openapi-urlsession", from: "1.4.0"),
        .package(url: "https://github.com/gonzalezreal/textual", .upToNextMinor(from: "0.5.0")),
        .package(url: "https://github.com/jpsim/Yams", from: "6.3.0"),
    ],
    targets: [
        .target(
            name: "ObserveKit",
            dependencies: [
                .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
                .product(name: "OpenAPIURLSession", package: "swift-openapi-urlsession"),
            ],
            plugins: [
                .plugin(name: "OpenAPIGenerator", package: "swift-openapi-generator")
            ]
        ),
        .target(
            name: "ObserveUI",
            dependencies: ["ObserveKit"],
            resources: [
                .copy("Resources/GeoMap")
            ]
        ),
        .target(
            name: "ObserveFeatures",
            dependencies: [
                "ObserveKit",
                "ObserveUI",
                .product(name: "Textual", package: "textual"),
                .product(name: "Yams", package: "Yams"),
            ]
        ),
        .target(
            name: "ObserveTestKit",
            dependencies: ["ObserveKit"],
            resources: [
                .copy("Fixtures"),
                .copy("DashboardFixtures"),
            ]
        ),
        .testTarget(
            name: "ObserveKitTests",
            dependencies: [
                "ObserveKit",
                "ObserveTestKit",
                .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
            ]
        ),
        .testTarget(
            name: "ObserveUITests",
            dependencies: ["ObserveUI", "ObserveKit"]
        ),
        .testTarget(
            name: "ObserveFeaturesTests",
            dependencies: [
                "ObserveFeatures",
                "ObserveTestKit",
                .product(name: "OpenAPIRuntime", package: "swift-openapi-runtime"),
            ]
        ),
        .testTarget(
            name: "ObserveTestKitTests",
            dependencies: ["ObserveTestKit", "ObserveKit"]
        ),
    ],
    swiftLanguageModes: [.v6]
)
