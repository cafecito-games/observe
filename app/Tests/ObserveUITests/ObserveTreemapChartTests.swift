// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import ObserveUI
import SwiftUI
import Testing

#if canImport(UIKit)
    import UIKit
#endif

@Suite("ObserveTreemapChart Layout, Elision, Accessibility & Rendering")
struct ObserveTreemapChartTests {
    internal static let posix = Locale(identifier: "en_US_POSIX")

    private struct LayoutVariant {
        let labelMode: ObserveTreemapLabelMode
        let colourMode: ObserveTreemapColourMode
        let sizeClass: UserInterfaceSizeClass
    }

    private static func makeLeaf(
        parent: String,
        name: String,
        value: Double,
        parentTotal: Double,
        siblingIndex: Int
    ) -> ObserveTreemapNode {
        let rootTotal = 10.0
        let shareTotal = value / rootTotal
        let shareParent = value / parentTotal
        return ObserveTreemapNode(
            id: "v:\(parent)\u{001F}v:\(name)",
            name: name,
            dimensionName: "directory",
            path: [parent, name],
            value: value,
            shareOfTotal: shareTotal,
            shareOfParent: shareParent,
            formattedValue: "\(Int(value))",
            formattedShareOfTotal: ObservePieFormatting.formatPercentage(share: shareTotal, locale: posix),
            formattedShareOfParent: ObservePieFormatting.formatPercentage(share: shareParent, locale: posix),
            depth: 1,
            paletteIndex: siblingIndex,
            siblingIndex: siblingIndex
        )
    }

    private static func makeParent(
        name: String,
        value: Double,
        rootTotal: Double,
        siblingIndex: Int,
        children: [ObserveTreemapNode]
    ) -> ObserveTreemapNode {
        let share = value / rootTotal
        let formattedShare = ObservePieFormatting.formatPercentage(share: share, locale: posix)
        return ObserveTreemapNode(
            id: "v:\(name)",
            name: name,
            dimensionName: "host",
            path: [name],
            value: value,
            shareOfTotal: share,
            shareOfParent: share,
            formattedValue: "\(Int(value))",
            formattedShareOfTotal: formattedShare,
            formattedShareOfParent: formattedShare,
            depth: 0,
            paletteIndex: siblingIndex,
            siblingIndex: siblingIndex,
            children: children
        )
    }

    private static func makeReferenceRoots() -> [ObserveTreemapNode] {
        let leafAY = makeLeaf(parent: "A", name: "y", value: 3, parentTotal: 5, siblingIndex: 0)
        let leafAX = makeLeaf(parent: "A", name: "x", value: 2, parentTotal: 5, siblingIndex: 1)
        let leafBX = makeLeaf(parent: "B", name: "x", value: 5, parentTotal: 5, siblingIndex: 0)
        let parentA = makeParent(name: "A", value: 5, rootTotal: 10, siblingIndex: 0, children: [leafAY, leafAX])
        let parentB = makeParent(name: "B", value: 5, rootTotal: 10, siblingIndex: 1, children: [leafBX])
        return [parentA, parentB]
    }

    @Test("Squarified layout preserves exact parent area proportionality, total area, and zero overlap")
    func squarifiedAreaProportionalityAndZeroOverlap() throws {
        let roots = Self.makeReferenceRoots()
        let bounds = CGRect(x: 0, y: 0, width: 400, height: 200)
        let rects = ObserveTreemapLayout.layout(nodes: roots, in: bounds, colourMode: .parent)

        let parentRects = rects.filter { $0.node.depth == 0 }
        #expect(parentRects.count == 2)

        let rectA = try #require(parentRects.first { $0.node.id == "v:A" })
        let rectB = try #require(parentRects.first { $0.node.id == "v:B" })

        let areaA = Double(rectA.outerFrame.width * rectA.outerFrame.height)
        let areaB = Double(rectB.outerFrame.width * rectB.outerFrame.height)
        let totalContainerArea = Double(bounds.width * bounds.height)

        #expect(abs(areaA - areaB) <= 1e-6)
        #expect(abs((areaA + areaB) - totalContainerArea) <= 1e-6)
        let parentIntersection = rectA.outerFrame.intersection(rectB.outerFrame)
        let parentOverlapArea =
            parentIntersection.isNull ? 0 : Double(parentIntersection.width * parentIntersection.height)
        #expect(parentOverlapArea <= 1e-9)

        let childrenA = rects.filter { $0.node.depth == 1 && $0.node.path.first == "A" }
        #expect(childrenA.count == 2)
        let rectAY = try #require(childrenA.first { $0.node.id == "v:A\u{001F}v:y" })
        let rectAX = try #require(childrenA.first { $0.node.id == "v:A\u{001F}v:x" })
        let areaAY = Double(rectAY.outerFrame.width * rectAY.outerFrame.height)
        let areaAX = Double(rectAX.outerFrame.width * rectAX.outerFrame.height)
        let innerAreaA = Double(rectA.innerContentFrame.width * rectA.innerContentFrame.height)
        #expect(abs((areaAY + areaAX) - innerAreaA) <= 1e-6)
        #expect(abs((areaAY / innerAreaA) - 0.6) <= 1e-6)
        #expect(abs((areaAX / innerAreaA) - 0.4) <= 1e-6)
        let childIntersection = rectAY.outerFrame.intersection(rectAX.outerFrame)
        let overlapArea = childIntersection.isNull ? 0 : Double(childIntersection.width * childIntersection.height)
        #expect(overlapArea <= 1e-9)
    }

    @Test("Tile label elision adapts cleanly to tile dimensions and label modes")
    func tileLabelElisionByModeAndFrameSize() {
        let leaf = Self.makeReferenceRoots()[0].children[0]
        let large = CGRect(x: 0, y: 0, width: 120, height: 60)
        let compact = CGRect(x: 0, y: 0, width: 52, height: 24)
        let tiny = CGRect(x: 0, y: 0, width: 20, height: 14)

        #expect(ObserveTreemapChart.visibleLabelLines(for: leaf, in: large, mode: .both) == ["y", "3 · 30%"])
        #expect(ObserveTreemapChart.visibleLabelLines(for: leaf, in: large, mode: .value) == ["y", "3"])
        #expect(ObserveTreemapChart.visibleLabelLines(for: leaf, in: large, mode: .percent) == ["y", "30%"])
        #expect(ObserveTreemapChart.visibleLabelLines(for: leaf, in: large, mode: .name) == ["y"])
        #expect(ObserveTreemapChart.visibleLabelLines(for: leaf, in: large, mode: .none).isEmpty)

        #expect(ObserveTreemapChart.visibleLabelLines(for: leaf, in: compact, mode: .both) == ["y"])
        #expect(ObserveTreemapChart.visibleLabelLines(for: leaf, in: tiny, mode: .both).isEmpty)
    }

    @Test("Accessibility model exposes parent/leaf path summaries and AXChartDescriptor Audio Graphs")
    func accessibilityModelAndAudioGraphsBridge() {
        let roots = Self.makeReferenceRoots()
        let model = ObserveTreemapAccessibilityModel(
            title: "Disk usage",
            roots: roots,
            dimensions: ["host", "directory"],
            total: 10,
            formattedTotal: "10",
            unit: .count,
            locale: Self.posix
        )

        #expect(model.parentSummaries.count == 2)
        #expect(model.parentSummaries[0].contains("A, total 5, 50% of total, 2 children"))
        #expect(model.parentSummaries[1].contains("B, total 5, 50% of total, 1 child"))

        #expect(model.leafSummaries.count == 3)
        #expect(model.leafSummaries[0].contains("A / y: 3, 60% of parent, 30% of total"))
        #expect(model.leafSummaries[1].contains("A / x: 2, 40% of parent, 20% of total"))
        #expect(model.leafSummaries[2].contains("B / x: 5, 100% of parent, 50% of total"))

        let summary = model.makeSummary()
        #expect(summary.contains("Disk usage, treemap"))
        #expect(summary.contains("2 top-level groups"))
        #expect(summary.contains("3 tiles"))
        #expect(summary.contains("total 10"))

        let descriptor = model.makeChartDescriptor()
        #expect(descriptor.title == "Disk usage")
        #expect(descriptor.series.count == 1)
        #expect(descriptor.series[0].dataPoints.count == 3)
        let categoricalAxis = descriptor.xAxis as? AXCategoricalDataAxisDescriptor
        #expect(categoricalAxis?.categoryOrder == ["A / y", "A / x", "B / x"])

        let bridge = ObserveTreemapAXBridge(model: model)
        #expect(bridge.makeChartDescriptor().title == "Disk usage")
    }

    @Test("ObserveTreemapChart hosts cleanly in compact and regular layouts across modes")
    @MainActor
    func hostsCleanlyInCompactAndRegularLayouts() {
        let roots = Self.makeReferenceRoots()
        let variants: [LayoutVariant] = [
            LayoutVariant(labelMode: .both, colourMode: .parent, sizeClass: .regular),
            LayoutVariant(labelMode: .value, colourMode: .leaf, sizeClass: .compact),
            LayoutVariant(labelMode: .percent, colourMode: .parent, sizeClass: .compact),
            LayoutVariant(labelMode: .name, colourMode: .leaf, sizeClass: .regular),
            LayoutVariant(labelMode: .none, colourMode: .parent, sizeClass: .regular),
        ]

        for variant in variants {
            let chart = ObserveTreemapChart(
                roots: roots,
                dimensions: ["host", "directory"],
                labelMode: variant.labelMode,
                colourMode: variant.colourMode,
                total: 10,
                formattedTotal: "10",
                unit: .count,
                accessibilityTitle: "Disk usage"
            )
            let descriptor = chart.makeAccessibilityDescriptor(locale: Self.posix)
            #expect(descriptor.series.first?.dataPoints.count == 3)

            let width: CGFloat = variant.sizeClass == .regular ? 540 : 320
            let fit = ObserveUITestHost.sizeThatFits(
                chart.environment(\.horizontalSizeClass, variant.sizeClass),
                in: CGSize(width: width, height: 1_000),
                layoutSize: CGSize(width: width, height: 380)
            )
            #expect(fit.height > 0)
        }
    }
}

extension ObserveTreemapChartTests {
    @Test("Two equal-weight parents in a 400x228 canvas render unclipped across full width")
    @MainActor
    func equalWeightParentsRenderUnclippedAcrossFullCanvas() throws {
        let roots = Self.makeReferenceRoots()
        let canvasBounds = CGRect(x: 0, y: 0, width: 400, height: 228)
        let rects = ObserveTreemapLayout.layout(nodes: roots, in: canvasBounds, colourMode: .parent)
        let parentRects = rects.filter { $0.node.depth == 0 }
        #expect(parentRects.count == 2)
        for rect in parentRects {
            #expect(canvasBounds.contains(rect.outerFrame))
        }

        let chart = ObserveTreemapChart(
            roots: roots,
            dimensions: ["host", "directory"],
            labelMode: .none,
            colourMode: .parent,
            total: 10,
            formattedTotal: "10",
            unit: .count,
            accessibilityTitle: "Disk usage"
        )
        let renderedView =
            chart
            .environment(\.horizontalSizeClass, .regular)
            .frame(width: 400)
        // Render in-process via CALayer.render(in:) on iOS so iOS 27 Simulator software Metal
        // cannot time out in CoreAnimation's out-of-process ImageRenderer render server.
        let cgImage = try #require(Self.renderInProcessCGImage(renderedView, targetWidth: 400))
        #expect(cgImage.width == 400)
        #expect(cgImage.height >= 228)

        let leftPixel = try Self.rgbaPixel(in: cgImage, x: 100, y: 114)
        let rightPixel = try Self.rgbaPixel(in: cgImage, x: 300, y: 114)
        #expect(leftPixel.alpha > 200)
        #expect(rightPixel.alpha > 200)
        #expect(leftPixel != rightPixel)
    }

    @MainActor
    private static func renderInProcessCGImage<Content: View>(
        _ content: Content,
        targetWidth: CGFloat
    ) -> CGImage? {
        #if canImport(UIKit)
            let traits = UITraitCollection(traitsFrom: [
                UITraitCollection(horizontalSizeClass: .regular),
                UITraitCollection(displayScale: 1.0),
            ])

            var renderedImage = UIImage()
            traits.performAsCurrent {
                let hostingController = UIHostingController(rootView: content)
                hostingController.traitOverrides.horizontalSizeClass = .regular
                hostingController.safeAreaRegions = []
                hostingController.view.backgroundColor = .clear

                let measuredSize = hostingController.sizeThatFits(
                    in: CGSize(width: targetWidth, height: CGFloat.greatestFiniteMagnitude)
                )
                let renderSize = CGSize(
                    width: ceil(targetWidth),
                    height: max(1, ceil(measuredSize.height))
                )

                let window = UIWindow(frame: CGRect(origin: .zero, size: renderSize))
                window.backgroundColor = .clear
                window.rootViewController = hostingController
                window.isHidden = false

                hostingController.view.frame = CGRect(origin: .zero, size: renderSize)
                window.setNeedsLayout()
                window.layoutIfNeeded()
                hostingController.view.setNeedsLayout()
                hostingController.view.layoutIfNeeded()
                RunLoop.main.run(until: Date().addingTimeInterval(0.05))
                hostingController.view.layoutIfNeeded()

                let format = UIGraphicsImageRendererFormat()
                format.scale = 1.0
                format.opaque = false
                format.preferredRange = .standard

                let renderer = UIGraphicsImageRenderer(size: renderSize, format: format)
                renderedImage = renderer.image { rendererContext in
                    hostingController.view.layer.render(in: rendererContext.cgContext)
                }

                window.isHidden = true
                window.rootViewController = nil
            }

            return renderedImage.cgImage
        #else
            let renderer = ImageRenderer(content: content)
            renderer.scale = 1.0
            return renderer.cgImage
        #endif
    }

    @Test("Small intermediate parent without header remains reachable in regular-layout VoiceOver tree")
    @MainActor
    func smallIntermediateParentRemainsAccessibleInRegularLayout() throws {
        let roots = Self.makeThreeLevelSmallIntermediateRoots()
        let canvasBounds = CGRect(x: 0, y: 0, width: 400, height: 228)
        let rects = ObserveTreemapLayout.layout(nodes: roots, in: canvasBounds, colourMode: .parent)
        let tinyHostRect = try #require(rects.first { $0.node.name == "host-tiny" })
        #expect(!tinyHostRect.node.isLeaf)
        #expect(tinyHostRect.headerFrame == nil)

        let chart = ObserveTreemapChart(
            roots: roots,
            dimensions: ["region", "host", "mount"],
            labelMode: .both,
            colourMode: .parent,
            total: 100,
            formattedTotal: "100",
            unit: .count,
            accessibilityTitle: "Regional disk"
        )
        let model = chart.accessibilityModel(locale: Self.posix)
        #expect(model.parentSummaries.contains { $0.contains("us-east / host-tiny") })

        let descriptors = rects.map { ObserveTreemapChart.canvasAccessibilityDescriptor(for: $0) }
        let tinyHostDescriptor = try #require(descriptors.first { $0.nodeID == tinyHostRect.node.id })
        let tinyMountRect = try #require(rects.first { $0.node.name == "mount-small" })
        let tinyMountDescriptor = try #require(descriptors.first { $0.nodeID == tinyMountRect.node.id })
        #expect(!tinyHostDescriptor.isLeaf)
        #expect(!tinyHostDescriptor.usesHeaderButton)
        #expect(tinyHostDescriptor.label == tinyHostRect.node.accessibilitySummary)
        #expect(tinyHostDescriptor.hint == "Select to inspect parent path and totals")
        #expect(tinyMountDescriptor.isLeaf)
        #expect(tinyMountDescriptor.label == tinyMountRect.node.accessibilitySummary)

        let fitted = ObserveUITestHost.sizeThatFits(
            chart.environment(\.horizontalSizeClass, .regular),
            in: CGSize(width: 400, height: 1_000),
            layoutSize: CGSize(width: 400, height: 320)
        )
        #expect(fitted.height > 0)
    }
}
