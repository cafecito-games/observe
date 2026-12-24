// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveUI

extension ObserveTreemapChartTests {
    internal struct RGBAPixel: Equatable {
        let red: UInt8
        let green: UInt8
        let blue: UInt8
        let alpha: UInt8
    }

    internal struct DepthNodeSpec {
        let path: [String]
        let dimension: String
        let value: Double
        let parentTotal: Double
        let rootTotal: Double
        var siblingIndex: Int = 0
        var children: [ObserveTreemapNode] = []
    }

    internal static func rgbaPixel(in image: CGImage, x: Int, y: Int) throws -> RGBAPixel {
        var bytes: [UInt8] = [0, 0, 0, 0]
        let colorSpace = CGColorSpaceCreateDeviceRGB()
        let bitmapInfo = CGImageAlphaInfo.premultipliedLast.rawValue
        guard
            let context = CGContext(
                data: &bytes,
                width: 1,
                height: 1,
                bitsPerComponent: 8,
                bytesPerRow: 4,
                space: colorSpace,
                bitmapInfo: bitmapInfo
            )
        else {
            throw NSError(domain: "ObserveTreemapChartTests", code: 1)
        }
        context.draw(image, in: CGRect(x: -x, y: -(image.height - 1 - y), width: image.width, height: image.height))
        return RGBAPixel(red: bytes[0], green: bytes[1], blue: bytes[2], alpha: bytes[3])
    }

    internal static func makeThreeLevelSmallIntermediateRoots() -> [ObserveTreemapNode] {
        let mountLarge = makeDepthNode(
            DepthNodeSpec(
                path: ["us-east", "host-large", "mount-main"], dimension: "mount", value: 90, parentTotal: 90,
                rootTotal: 100)
        )
        let mountSmall = makeDepthNode(
            DepthNodeSpec(
                path: ["us-east", "host-tiny", "mount-small"], dimension: "mount", value: 10, parentTotal: 10,
                rootTotal: 100)
        )
        let hostLarge = makeDepthNode(
            DepthNodeSpec(
                path: ["us-east", "host-large"],
                dimension: "host",
                value: 90,
                parentTotal: 100,
                rootTotal: 100,
                siblingIndex: 0,
                children: [mountLarge]
            )
        )
        let hostTiny = makeDepthNode(
            DepthNodeSpec(
                path: ["us-east", "host-tiny"],
                dimension: "host",
                value: 10,
                parentTotal: 100,
                rootTotal: 100,
                siblingIndex: 1,
                children: [mountSmall]
            )
        )
        return [
            makeDepthNode(
                DepthNodeSpec(
                    path: ["us-east"],
                    dimension: "region",
                    value: 100,
                    parentTotal: 100,
                    rootTotal: 100,
                    children: [hostLarge, hostTiny]
                )
            )
        ]
    }

    internal static func makeDepthNode(_ spec: DepthNodeSpec) -> ObserveTreemapNode {
        let shareTotal = spec.value / spec.rootTotal
        let shareParent = spec.value / spec.parentTotal
        return ObserveTreemapNode(
            id: spec.path.map { "v:\($0)" }.joined(separator: "\u{001F}"),
            name: spec.path.last ?? "",
            dimensionName: spec.dimension,
            path: spec.path,
            value: spec.value,
            shareOfTotal: shareTotal,
            shareOfParent: shareParent,
            formattedValue: "\(Int(spec.value))",
            formattedShareOfTotal: ObservePieFormatting.formatPercentage(share: shareTotal, locale: posix),
            formattedShareOfParent: ObservePieFormatting.formatPercentage(share: shareParent, locale: posix),
            depth: spec.path.count - 1,
            paletteIndex: spec.siblingIndex,
            siblingIndex: spec.siblingIndex,
            children: spec.children
        )
    }
}
