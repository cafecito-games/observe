// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Pure coordinate projection between a SwiftUI `Canvas` size and a scope's normalized `[0, 1] x [0, 1/aspect]` space.
public struct ObserveGeoMapViewport: Sendable, Hashable {
    public let originX: Double
    public let originY: Double
    public let scale: Double
    public let normalizedHeight: Double

    public init(canvasSize: CGSize, aspectRatio: Double) {
        let safeAspect = aspectRatio.isFinite && aspectRatio > 0 ? aspectRatio : 1.0
        let normHeight = 1.0 / safeAspect
        let width = max(Double(canvasSize.width), 1.0)
        let height = max(Double(canvasSize.height), 1.0)
        let computedScale = min(width, height / normHeight)
        let renderedWidth = computedScale
        let renderedHeight = normHeight * computedScale

        self.originX = (width - renderedWidth) * 0.5
        self.originY = (height - renderedHeight) * 0.5
        self.scale = computedScale
        self.normalizedHeight = normHeight
    }

    public func canvasPoint(for normalizedPoint: ObserveGeoMapPoint) -> CGPoint {
        CGPoint(
            x: originX + (normalizedPoint.x * scale),
            y: originY + (normalizedPoint.y * scale)
        )
    }

    public func normalizedPoint(for canvasPoint: CGPoint) -> ObserveGeoMapPoint {
        ObserveGeoMapPoint(
            x: (Double(canvasPoint.x) - originX) / scale,
            y: (Double(canvasPoint.y) - originY) / scale
        )
    }
}

/// Offline vector polygon `Canvas` rendering bundled Natural Earth boundaries with zero network calls.
internal struct ObserveGeoMapCanvasView: View {
    let model: ObserveGeoMapModel
    let selectedCode: String?
    let isInteractive: Bool
    let onTapRegion: (String) -> Void

    @Environment(\.colorScheme) private var colorScheme
    @State private var canvasSize: CGSize = .zero

    private var accessibilityModel: ObserveGeoMapAccessibilityModel {
        ObserveGeoMapAccessibilityModel(model: model)
    }

    var body: some View {
        Canvas(opaque: false, rendersAsynchronously: false) { context, size in
            let viewport = ObserveGeoMapViewport(
                canvasSize: size,
                aspectRatio: model.scopeCatalog.aspectRatio
            )
            drawMap(in: &context, viewport: viewport)
        }
        .aspectRatio(model.scopeCatalog.aspectRatio, contentMode: .fit)
        .frame(maxWidth: .infinity)
        .background(
            ObserveColors.backgroundSecondary.opacity(0.45), in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .strokeBorder(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .onGeometryChange(for: CGSize.self) { proxy in
            proxy.size
        } action: { size in
            canvasSize = size
        }
        .contentShape(Rectangle())
        .gesture(
            SpatialTapGesture()
                .onEnded { value in
                    guard isInteractive, canvasSize.width > 1, canvasSize.height > 1 else {
                        return
                    }
                    let viewport = ObserveGeoMapViewport(
                        canvasSize: canvasSize,
                        aspectRatio: model.scopeCatalog.aspectRatio
                    )
                    let normalized = viewport.normalizedPoint(for: value.location)
                    let preferredCodes = Set(model.mappedRegionsByCode.keys)
                    if let hit = model.scopeCatalog.hitTest(
                        normalizedPoint: normalized,
                        preferredCodes: preferredCodes
                    ) {
                        onTapRegion(hit.code)
                    }
                }
        )
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(accessibilityModel.scopeDisplayName) choropleth map")
        .accessibilityValue(accessibilityModel.makeSummary())
        .accessibilityChartDescriptor(ObserveGeoMapAXBridge(model: accessibilityModel))
    }

    private func drawMap(
        in context: inout GraphicsContext,
        viewport: ObserveGeoMapViewport
    ) {
        let baseStrokeColor =
            colorScheme == .dark
            ? Color.white.opacity(0.14)
            : Color.black.opacity(0.18)
        let mappedStrokeColor =
            colorScheme == .dark
            ? Color.black.opacity(0.35)
            : Color.white.opacity(0.65)
        let noDataFill = ObserveColors.surfaceRecessed

        // Draw unmapped (no-data) regions back-to-front, then mapped regions back-to-front,
        // then selected highlight on top so enclaves and small territories stay visible and selectable.
        var selectedRegion: ObserveGeoMapBoundaryRegion?
        var mappedBoundaries: [(ObserveGeoMapBoundaryRegion, ObserveGeoMapMappedRegion)] = []

        for region in model.scopeCatalog.regionsInDrawingOrder {
            if region.code == selectedCode {
                selectedRegion = region
            }
            if let mapped = model.mappedRegionsByCode[region.code] {
                mappedBoundaries.append((region, mapped))
            } else {
                let path = polygonPath(for: region, viewport: viewport)
                context.fill(path, with: .color(noDataFill))
                context.stroke(path, with: .color(baseStrokeColor), lineWidth: 0.65)
            }
        }

        for (region, mapped) in mappedBoundaries {
            let path = polygonPath(for: region, viewport: viewport)
            context.fill(path, with: .color(mapped.fillStyle.fillColor))
            context.stroke(path, with: .color(mappedStrokeColor), lineWidth: 0.75)
        }

        if let selectedRegion {
            let path = polygonPath(for: selectedRegion, viewport: viewport)
            context.stroke(
                path,
                with: .color(ObserveColors.textPrimary),
                style: StrokeStyle(lineWidth: 2.0, lineJoin: .round)
            )
        }
    }

    private func polygonPath(
        for region: ObserveGeoMapBoundaryRegion,
        viewport: ObserveGeoMapViewport
    ) -> Path {
        var path = Path()
        for ring in region.polygons {
            guard let first = ring.first else {
                continue
            }
            path.move(to: viewport.canvasPoint(for: first))
            for vertex in ring.dropFirst() {
                path.addLine(to: viewport.canvasPoint(for: vertex))
            }
            path.closeSubpath()
        }
        return path
    }
}
