// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Fail-closed validation errors raised when decoding or loading the bundled offline boundary catalog.
public enum ObserveGeoMapCatalogError: Error, Sendable, Hashable, LocalizedError {
    case missingBundledResource
    case invalidJSON(String)
    case unsupportedSchemaVersion(Int)
    case missingScope(DashboardGeoMapScope)
    case invalidAspectRatio(scope: String, value: Double)
    case emptyRegions(scope: String)
    case duplicateRegionCode(scope: String, code: String)
    case invalidRegionGeometry(scope: String, code: String, reason: String)

    public var errorDescription: String? {
        switch self {
        case .missingBundledResource:
            return "Bundled offline geographic boundary catalog is missing."
        case .invalidJSON(let message):
            return "Bundled geographic boundary catalog is corrupt: \(message)"
        case .unsupportedSchemaVersion(let version):
            return "Unsupported geographic boundary schema version \(version) (expected 1)."
        case .missingScope(let scope):
            return "Geographic boundary catalog is missing required scope '\(scope.rawValue)'."
        case .invalidAspectRatio(let scope, let value):
            return "Geographic boundary scope '\(scope)' has invalid aspect ratio \(value)."
        case .emptyRegions(let scope):
            return "Geographic boundary scope '\(scope)' contains no regions."
        case .duplicateRegionCode(let scope, let code):
            return "Geographic boundary scope '\(scope)' contains duplicate region code '\(code)'."
        case .invalidRegionGeometry(let scope, let code, let reason):
            return "Geographic boundary region '\(code)' in '\(scope)' has invalid geometry: \(reason)."
        }
    }
}

/// Normalized 2D coordinate inside a scope's `[0, 1] x [0, 1 / aspectRatio]` viewport.
public struct ObserveGeoMapPoint: Sendable, Hashable {
    public let x: Double
    public let y: Double

    public init(x: Double, y: Double) {
        self.x = x
        self.y = y
    }
}

/// Normalized axis-aligned bounding box for a geographic region.
public struct ObserveGeoMapBounds: Sendable, Hashable {
    public let minX: Double
    public let minY: Double
    public let maxX: Double
    public let maxY: Double

    public init(minX: Double, minY: Double, maxX: Double, maxY: Double) {
        self.minX = minX
        self.minY = minY
        self.maxX = maxX
        self.maxY = maxY
    }

    public func contains(_ point: ObserveGeoMapPoint, tolerance: Double = 0) -> Bool {
        point.x >= (minX - tolerance) && point.x <= (maxX + tolerance)
            && point.y >= (minY - tolerance) && point.y <= (maxY + tolerance)
    }
}

/// One pre-projected geographic region polygon set inside a scope catalog.
public struct ObserveGeoMapBoundaryRegion: Sendable, Hashable, Identifiable {
    public var id: String { code }
    public let code: String
    public let name: String
    public let centroid: ObserveGeoMapPoint
    public let bounds: ObserveGeoMapBounds
    public let polygons: [[ObserveGeoMapPoint]]

    public init(
        code: String,
        name: String,
        centroid: ObserveGeoMapPoint,
        bounds: ObserveGeoMapBounds,
        polygons: [[ObserveGeoMapPoint]]
    ) {
        self.code = code
        self.name = name
        self.centroid = centroid
        self.bounds = bounds
        self.polygons = polygons
    }

    /// Reports whether `point` lies inside any polygon ring of this region using even-odd ray casting.
    public func contains(normalizedPoint point: ObserveGeoMapPoint) -> Bool {
        guard bounds.contains(point) else {
            return false
        }
        return polygons.contains { ring in
            Self.ringContains(ring, point: point)
        }
    }

    /// Squared Euclidean distance from `point` to this region's centroid.
    public func squaredDistanceToCentroid(from point: ObserveGeoMapPoint) -> Double {
        let deltaX = point.x - centroid.x
        let deltaY = point.y - centroid.y
        return (deltaX * deltaX) + (deltaY * deltaY)
    }

    private static func ringContains(_ ring: [ObserveGeoMapPoint], point: ObserveGeoMapPoint) -> Bool {
        guard ring.count >= 4 else {
            return false
        }
        var inside = false
        var previousIndex = ring.count - 1
        for currentIndex in 0..<ring.count {
            let current = ring[currentIndex]
            let previous = ring[previousIndex]
            let crossesY = (current.y > point.y) != (previous.y > point.y)
            if crossesY {
                let denominator = previous.y - current.y
                let intersectX = ((previous.x - current.x) * (point.y - current.y) / denominator) + current.x
                if point.x < intersectX {
                    inside.toggle()
                }
            }
            previousIndex = currentIndex
        }
        return inside
    }
}

/// Pre-projected boundary catalog for a single ``DashboardGeoMapScope``.
public struct ObserveGeoMapScopeCatalog: Sendable, Hashable {
    public let scope: DashboardGeoMapScope
    public let aspectRatio: Double
    public let codeStandard: String
    public let regions: [ObserveGeoMapBoundaryRegion]
    public let regionsByCode: [String: ObserveGeoMapBoundaryRegion]
    /// Regions sorted in canonical back-to-front drawing order.
    public let regionsInDrawingOrder: [ObserveGeoMapBoundaryRegion]

    public var normalizedHeight: Double {
        1.0 / aspectRatio
    }

    public init(
        scope: DashboardGeoMapScope,
        aspectRatio: Double,
        codeStandard: String,
        regions: [ObserveGeoMapBoundaryRegion]
    ) {
        self.scope = scope
        self.aspectRatio = aspectRatio
        self.codeStandard = codeStandard
        self.regions = regions
        self.regionsByCode = Dictionary(uniqueKeysWithValues: regions.map { ($0.code, $0) })
        self.regionsInDrawingOrder = regions.sorted(by: Self.drawingOrderCompare)
    }

    public func region(forCode code: String) -> ObserveGeoMapBoundaryRegion? {
        regionsByCode[code]
    }

    /// Orders regions back-to-front for drawing so smaller/enclosed polygons (such as enclaves or
    /// island city-states) render cleanly on top of larger overlapping regions.
    public static func drawingOrderCompare(
        _ lhs: ObserveGeoMapBoundaryRegion,
        _ rhs: ObserveGeoMapBoundaryRegion
    ) -> Bool {
        let lhsArea = (lhs.bounds.maxX - lhs.bounds.minX) * (lhs.bounds.maxY - lhs.bounds.minY)
        let rhsArea = (rhs.bounds.maxX - rhs.bounds.minX) * (rhs.bounds.maxY - rhs.bounds.minY)
        return lhsArea != rhsArea ? lhsArea > rhsArea : lhs.code < rhs.code
    }

    /// Resolves a normalized viewport tap point to the matching region, matching visual z-order
    /// (reverse drawing order so topmost painted mapped polygon wins) and falling back to nearest
    /// small-region centroid within a modest touch radius.
    public func hitTest(
        normalizedPoint point: ObserveGeoMapPoint,
        preferredCodes: Set<String> = [],
        fallbackRadius: Double = 0.018
    ) -> ObserveGeoMapBoundaryRegion? {
        guard point.x.isFinite, point.y.isFinite else {
            return nil
        }

        let exactMatches = regionsInDrawingOrder.filter { $0.contains(normalizedPoint: point) }
        if !exactMatches.isEmpty {
            if let topmostPreferred = exactMatches.last(where: { preferredCodes.contains($0.code) }) {
                return topmostPreferred
            }
            return exactMatches.last
        }

        let maxSquaredDistance = fallbackRadius * fallbackRadius
        let candidates = regions.filter { region in
            let width = region.bounds.maxX - region.bounds.minX
            let height = region.bounds.maxY - region.bounds.minY
            return width <= 0.04 && height <= 0.04
                && region.squaredDistanceToCentroid(from: point) <= maxSquaredDistance
        }
        if let preferred = candidates.filter({ preferredCodes.contains($0.code) }).min(by: {
            $0.squaredDistanceToCentroid(from: point) < $1.squaredDistanceToCentroid(from: point)
        }) {
            return preferred
        }
        return candidates.min {
            $0.squaredDistanceToCentroid(from: point) < $1.squaredDistanceToCentroid(from: point)
        }
    }
}

/// Versioned offline geographic boundary catalog bundled inside `ObserveUI`.
public struct ObserveGeoMapBoundaryCatalog: Sendable, Hashable {
    public static let expectedSchemaVersion = 1

    public let schemaVersion: Int
    public let datasetVersion: String
    public let license: String
    public let scopes: [DashboardGeoMapScope: ObserveGeoMapScopeCatalog]

    /// Cached result of loading and fail-closed validating `Resources/GeoMap/boundaries_v1.json`.
    public static let bundledResult: Result<ObserveGeoMapBoundaryCatalog, ObserveGeoMapCatalogError> = loadBundled()

    public init(
        schemaVersion: Int,
        datasetVersion: String,
        license: String,
        scopes: [DashboardGeoMapScope: ObserveGeoMapScopeCatalog]
    ) {
        self.schemaVersion = schemaVersion
        self.datasetVersion = datasetVersion
        self.license = license
        self.scopes = scopes
    }

    public func catalog(for scope: DashboardGeoMapScope) -> ObserveGeoMapScopeCatalog? {
        scopes[scope]
    }

    /// Reports whether `code` is a known ISO 3166-1 alpha-2 country code in the bundled `world` catalog.
    public func containsWorldCountryCode(_ code: String) -> Bool {
        scopes[.world]?.regionsByCode[code] != nil
    }
}
