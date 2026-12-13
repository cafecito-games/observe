// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveGeoMapBoundaryCatalog {
    /// Loads and validates `boundaries_v1.json` from `ObserveUI`'s SwiftPM resource bundle.
    public static func loadBundled(
        from bundle: Bundle? = nil
    ) -> Result<ObserveGeoMapBoundaryCatalog, ObserveGeoMapCatalogError> {
        let resolvedBundle = bundle ?? .module
        let resourceURL =
            resolvedBundle.url(forResource: "boundaries_v1", withExtension: "json", subdirectory: "GeoMap")
            ?? resolvedBundle.url(forResource: "boundaries_v1", withExtension: "json")
        guard let url = resourceURL else {
            return .failure(.missingBundledResource)
        }
        do {
            let data = try Data(contentsOf: url)
            return .success(try decode(from: data))
        } catch let catalogError as ObserveGeoMapCatalogError {
            return .failure(catalogError)
        } catch {
            return .failure(.invalidJSON(error.localizedDescription))
        }
    }

    /// Decodes and fail-closed validates a `boundaries_v1.json` payload.
    public static func decode(from data: Data) throws -> ObserveGeoMapBoundaryCatalog {
        let rawCatalog: RawBoundaryCatalog
        do {
            rawCatalog = try JSONDecoder().decode(RawBoundaryCatalog.self, from: data)
        } catch {
            throw ObserveGeoMapCatalogError.invalidJSON(error.localizedDescription)
        }

        guard rawCatalog.schemaVersion == expectedSchemaVersion else {
            throw ObserveGeoMapCatalogError.unsupportedSchemaVersion(rawCatalog.schemaVersion)
        }
        guard !rawCatalog.datasetVersion.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            !rawCatalog.license.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        else {
            throw ObserveGeoMapCatalogError.invalidJSON("missing dataset_version or license metadata")
        }

        var validatedScopes: [DashboardGeoMapScope: ObserveGeoMapScopeCatalog] = [:]
        for scope in DashboardGeoMapScope.allCases {
            guard let rawScope = rawCatalog.scopes[scope.rawValue] else {
                throw ObserveGeoMapCatalogError.missingScope(scope)
            }
            validatedScopes[scope] = try validateScope(scope, rawScope: rawScope)
        }

        return ObserveGeoMapBoundaryCatalog(
            schemaVersion: rawCatalog.schemaVersion,
            datasetVersion: rawCatalog.datasetVersion,
            license: rawCatalog.license,
            scopes: validatedScopes
        )
    }

    private static func validateScope(
        _ scope: DashboardGeoMapScope,
        rawScope: RawScopeCatalog
    ) throws -> ObserveGeoMapScopeCatalog {
        let scopeName = scope.rawValue
        guard rawScope.aspectRatio.isFinite, rawScope.aspectRatio > 0 else {
            throw ObserveGeoMapCatalogError.invalidAspectRatio(scope: scopeName, value: rawScope.aspectRatio)
        }
        guard !rawScope.codeStandard.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw ObserveGeoMapCatalogError.invalidJSON("scope '\(scopeName)' missing code_standard")
        }
        guard !rawScope.regions.isEmpty else {
            throw ObserveGeoMapCatalogError.emptyRegions(scope: scopeName)
        }

        var seenCodes: Set<String> = []
        var validatedRegions: [ObserveGeoMapBoundaryRegion] = []
        validatedRegions.reserveCapacity(rawScope.regions.count)

        for rawRegion in rawScope.regions {
            let code = rawRegion.code.trimmingCharacters(in: .whitespacesAndNewlines)
            guard rawRegion.code == code, isValidCanonicalCode(code, for: scope) else {
                throw ObserveGeoMapCatalogError.invalidRegionGeometry(
                    scope: scopeName,
                    code: rawRegion.code,
                    reason: "code must match canonical \(rawScope.codeStandard) format"
                )
            }
            guard seenCodes.insert(code).inserted else {
                throw ObserveGeoMapCatalogError.duplicateRegionCode(scope: scopeName, code: code)
            }
            validatedRegions.append(try validateRegion(rawRegion, code: code, scopeName: scopeName))
        }

        return ObserveGeoMapScopeCatalog(
            scope: scope,
            aspectRatio: rawScope.aspectRatio,
            codeStandard: rawScope.codeStandard,
            regions: validatedRegions
        )
    }

    private static func isValidCanonicalCode(_ code: String, for scope: DashboardGeoMapScope) -> Bool {
        let bytes = Array(code.utf8)
        let isUpperASCII: (UInt8) -> Bool = { $0 >= 65 && $0 <= 90 }
        switch scope {
        case .world, .europe:
            return bytes.count == 2 && isUpperASCII(bytes[0]) && isUpperASCII(bytes[1])
        case .usStates:
            return bytes.count == 5
                && bytes[0] == 85 && bytes[1] == 83 && bytes[2] == 45
                && isUpperASCII(bytes[3]) && isUpperASCII(bytes[4])
        }
    }

    private static func validateRegion(
        _ rawRegion: RawBoundaryRegion,
        code: String,
        scopeName: String
    ) throws -> ObserveGeoMapBoundaryRegion {
        let name = rawRegion.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            throw ObserveGeoMapCatalogError.invalidRegionGeometry(
                scope: scopeName, code: code, reason: "name must not be empty"
            )
        }
        guard rawRegion.centroid.count == 2, rawRegion.centroid[0].isFinite, rawRegion.centroid[1].isFinite else {
            throw ObserveGeoMapCatalogError.invalidRegionGeometry(
                scope: scopeName, code: code, reason: "centroid must contain 2 finite coordinates"
            )
        }
        guard rawRegion.bounds.count == 4, rawRegion.bounds.allSatisfy(\.isFinite),
            rawRegion.bounds[0] <= rawRegion.bounds[2], rawRegion.bounds[1] <= rawRegion.bounds[3]
        else {
            throw ObserveGeoMapCatalogError.invalidRegionGeometry(
                scope: scopeName, code: code, reason: "bounds must be [minX, minY, maxX, maxY] finite values"
            )
        }
        let polygons = try validatePolygons(rawRegion.polygons, code: code, scopeName: scopeName)
        return ObserveGeoMapBoundaryRegion(
            code: code,
            name: name,
            centroid: ObserveGeoMapPoint(x: rawRegion.centroid[0], y: rawRegion.centroid[1]),
            bounds: ObserveGeoMapBounds(
                minX: rawRegion.bounds[0], minY: rawRegion.bounds[1],
                maxX: rawRegion.bounds[2], maxY: rawRegion.bounds[3]
            ),
            polygons: polygons
        )
    }

    private static func validatePolygons(
        _ rawPolygons: [[[Double]]],
        code: String,
        scopeName: String
    ) throws -> [[ObserveGeoMapPoint]] {
        guard !rawPolygons.isEmpty else {
            throw ObserveGeoMapCatalogError.invalidRegionGeometry(
                scope: scopeName, code: code, reason: "polygons must not be empty"
            )
        }
        var validatedPolygons: [[ObserveGeoMapPoint]] = []
        validatedPolygons.reserveCapacity(rawPolygons.count)
        for rawRing in rawPolygons {
            guard rawRing.count >= 4 else {
                throw ObserveGeoMapCatalogError.invalidRegionGeometry(
                    scope: scopeName, code: code, reason: "polygon ring must have at least 4 coordinates"
                )
            }
            var points: [ObserveGeoMapPoint] = []
            points.reserveCapacity(rawRing.count)
            for pair in rawRing {
                guard pair.count == 2, pair[0].isFinite, pair[1].isFinite else {
                    throw ObserveGeoMapCatalogError.invalidRegionGeometry(
                        scope: scopeName, code: code, reason: "polygon vertex must have 2 finite coordinates"
                    )
                }
                points.append(ObserveGeoMapPoint(x: pair[0], y: pair[1]))
            }
            validatedPolygons.append(points)
        }
        return validatedPolygons
    }
}

private struct RawBoundaryCatalog: Decodable {
    let schemaVersion: Int
    let datasetVersion: String
    let license: String
    let scopes: [String: RawScopeCatalog]

    private enum CodingKeys: String, CodingKey {
        case schemaVersion = "schema_version"
        case datasetVersion = "dataset_version"
        case license
        case scopes
    }
}

private struct RawScopeCatalog: Decodable {
    let aspectRatio: Double
    let codeStandard: String
    let regions: [RawBoundaryRegion]

    private enum CodingKeys: String, CodingKey {
        case aspectRatio = "aspect_ratio"
        case codeStandard = "code_standard"
        case regions
    }
}

private struct RawBoundaryRegion: Decodable {
    let code: String
    let name: String
    let centroid: [Double]
    let bounds: [Double]
    let polygons: [[[Double]]]
}
