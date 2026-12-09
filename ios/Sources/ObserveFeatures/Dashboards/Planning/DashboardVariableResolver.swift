// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure variable discovery, selection, and `$name` interpolation helper for ``DashboardQueryPlanner``.
internal enum DashboardVariableResolver: Sendable {
    internal struct Resolution: Sendable {
        let variables: [DashboardResolvedVariable]
        let selectedValues: [String: String]
        let declaredNames: Set<String>
    }

    internal struct MetricReference: Sendable, Hashable {
        let metricName: String
        let rawProject: String?
    }

    internal enum SubstitutionOutcome: Sendable, Equatable {
        case resolved(String)
        case failure(DashboardPlanningError)
    }

    internal struct DimensionContext: Sendable {
        let viewerState: DashboardViewerState
        let metricReferences: [MetricReference]
        let metricDiscovery: DashboardMetricDiscovery
        let selectedValues: [String: String]
        let declaredNames: Set<String>
    }

    /// Resolves all declared template variables in `document`:
    /// 1. Validates declarations and marks duplicate/malformed variables fail-closed.
    /// 2. Resolves explicit `values:` variables first in declared order so `project: $var`
    ///    is available for `from: dimension` discovery.
    /// 3. Resolves `from: dimension` variables in declared order across metric names actually
    ///    referenced by the board, scoped to each query's effective project.
    /// 4. Returns resolved variables in the exact declared order of `document.variables`.
    internal static func resolve(
        document: DashboardDocument,
        viewerState: DashboardViewerState,
        metricDiscovery: DashboardMetricDiscovery
    ) -> Resolution {
        let duplicateNames = findDuplicateVariableNames(in: document.variables)
        let declaredNames = Set(document.variables.map(\.name).filter(isValidVariableName))

        var resolvedByIndex: [Int: DashboardResolvedVariable] = [:]
        var selectedValues: [String: String] = [:]

        resolveExplicitPass(
            variables: document.variables,
            duplicateNames: duplicateNames,
            viewerState: viewerState,
            resolvedByIndex: &resolvedByIndex,
            selectedValues: &selectedValues
        )

        let metricReferences = collectReferencedMetrics(in: document)
        for (index, variable) in document.variables.enumerated() where resolvedByIndex[index] == nil {
            let context = DimensionContext(
                viewerState: viewerState,
                metricReferences: metricReferences,
                metricDiscovery: metricDiscovery,
                selectedValues: selectedValues,
                declaredNames: declaredNames
            )
            let resolved = resolveDimensionVariable(variable, context: context)
            resolvedByIndex[index] = resolved
            if let value = resolved.selectedValue {
                selectedValues[variable.name] = value
            }
        }

        let orderedVariables = document.variables.indices.compactMap { resolvedByIndex[$0] }
        return Resolution(
            variables: orderedVariables,
            selectedValues: selectedValues,
            declaredNames: declaredNames
        )
    }

    /// Computes the distinct effective project scopes needed to fetch `MetricNameInfo`
    /// before compiling a board that uses `from: dimension` variables.
    internal static func requiredDiscoveryProjects(
        for document: DashboardDocument,
        viewerState: DashboardViewerState
    ) -> [String?] {
        guard document.variables.contains(where: { $0.from == .dimension }) else {
            return []
        }

        let duplicateNames = findDuplicateVariableNames(in: document.variables)
        let declaredNames = Set(document.variables.map(\.name).filter(isValidVariableName))
        var resolvedByIndex: [Int: DashboardResolvedVariable] = [:]
        var explicitSelected: [String: String] = [:]

        resolveExplicitPass(
            variables: document.variables,
            duplicateNames: duplicateNames,
            viewerState: viewerState,
            resolvedByIndex: &resolvedByIndex,
            selectedValues: &explicitSelected
        )

        return collectDiscoveryProjectScopes(
            references: collectReferencedMetrics(in: document),
            selectedValues: explicitSelected,
            declaredNames: declaredNames
        )
    }

    private static func resolveExplicitPass(
        variables: [DashboardVariable],
        duplicateNames: Set<String>,
        viewerState: DashboardViewerState,
        resolvedByIndex: inout [Int: DashboardResolvedVariable],
        selectedValues: inout [String: String]
    ) {
        for (index, variable) in variables.enumerated() {
            if let invalid = validateVariableDeclaration(variable, duplicateNames: duplicateNames) {
                resolvedByIndex[index] = invalid
                continue
            }
            guard variable.from == nil else {
                continue
            }
            let resolved = resolveExplicitVariable(variable, viewerState: viewerState)
            resolvedByIndex[index] = resolved
            if let value = resolved.selectedValue {
                selectedValues[variable.name] = value
            }
        }
    }

    private static func collectDiscoveryProjectScopes(
        references: [MetricReference],
        selectedValues: [String: String],
        declaredNames: Set<String>
    ) -> [String?] {
        var needsUnscoped = false
        var scopedProjects: Set<String> = []

        for reference in references {
            guard let rawProject = reference.rawProject, !rawProject.isEmpty else {
                needsUnscoped = true
                continue
            }
            if case .resolved(let resolvedProject) = substitute(
                rawProject,
                selectedValues: selectedValues,
                declaredNames: declaredNames
            ) {
                let trimmed = resolvedProject.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmed.isEmpty {
                    scopedProjects.insert(trimmed)
                }
            }
        }

        var projects: [String?] = needsUnscoped ? [nil] : []
        projects.append(contentsOf: scopedProjects.sorted().map(Optional.some))
        return projects
    }

    private static func findDuplicateVariableNames(in variables: [DashboardVariable]) -> Set<String> {
        var seen: Set<String> = []
        var duplicates: Set<String> = []
        for variable in variables where !seen.insert(variable.name).inserted {
            duplicates.insert(variable.name)
        }
        return duplicates
    }

    private static func validateVariableDeclaration(
        _ variable: DashboardVariable,
        duplicateNames: Set<String>
    ) -> DashboardResolvedVariable? {
        guard isValidVariableName(variable.name) else {
            return makeInvalidVariable(variable, reason: "invalid variable name '\(variable.name)'")
        }
        if duplicateNames.contains(variable.name) {
            return makeInvalidVariable(variable, reason: "duplicate variable name '\(variable.name)'")
        }

        let hasFrom = variable.from != nil
        let hasValues = !variable.values.isEmpty
        if hasFrom && hasValues {
            return makeInvalidVariable(
                variable,
                reason: "variable '\(variable.name)' cannot specify both from and values"
            )
        }
        if !hasFrom && !hasValues {
            return makeInvalidVariable(
                variable,
                reason: "variable '\(variable.name)' must specify either from or non-empty values"
            )
        }
        let hasBlankValue = variable.values.contains {
            $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
        if hasValues && hasBlankValue {
            return makeInvalidVariable(variable, reason: "variable '\(variable.name)' contains an empty value")
        }
        return nil
    }

    private static func makeInvalidVariable(
        _ variable: DashboardVariable,
        reason: String
    ) -> DashboardResolvedVariable {
        DashboardResolvedVariable(
            name: variable.name,
            source: variable.from,
            candidates: [],
            defaultValue: variable.defaultValue,
            status: .invalid(reason: reason)
        )
    }

    private static func resolveExplicitVariable(
        _ variable: DashboardVariable,
        viewerState: DashboardViewerState
    ) -> DashboardResolvedVariable {
        var seen: Set<String> = []
        var candidates: [String] = []
        for value in variable.values where seen.insert(value).inserted {
            candidates.append(value)
        }
        let candidateSet = Set(candidates)
        let validDefault = variable.defaultValue.flatMap { candidateSet.contains($0) ? $0 : nil }
        let selected = selectCandidate(
            variableName: variable.name,
            candidates: candidates,
            validDefault: validDefault,
            viewerState: viewerState
        )
        return DashboardResolvedVariable(
            name: variable.name,
            source: nil,
            candidates: candidates,
            defaultValue: validDefault,
            status: selected.map(DashboardVariableStatus.resolved) ?? .unresolved
        )
    }

    private static func resolveDimensionVariable(
        _ variable: DashboardVariable,
        context: DimensionContext
    ) -> DashboardResolvedVariable {
        var discoveredValues = discoverDimensionValues(for: variable.name, context: context)
        let validDefault = normalizedDefaultValue(variable.defaultValue)
        if let validDefault {
            discoveredValues.insert(validDefault)
        }

        let sortedCandidates = discoveredValues.sorted()
        let selected = selectCandidate(
            variableName: variable.name,
            candidates: sortedCandidates,
            validDefault: validDefault,
            viewerState: context.viewerState
        )

        return DashboardResolvedVariable(
            name: variable.name,
            source: variable.from,
            candidates: sortedCandidates,
            defaultValue: validDefault,
            status: selected.map(DashboardVariableStatus.resolved) ?? .unresolved
        )
    }
}

extension DashboardVariableResolver {
    private static func discoverDimensionValues(
        for variableName: String,
        context: DimensionContext
    ) -> Set<String> {
        var discovered: Set<String> = []
        for reference in context.metricReferences {
            guard let effectiveProject = resolveReferenceProject(reference.rawProject, context: context) else {
                continue
            }
            let matchingInfos = context.metricDiscovery.matchingMetrics(
                named: reference.metricName,
                effectiveProject: effectiveProject
            )
            for info in matchingInfos {
                for rawValue in info.attributes[variableName] ?? []
                where !rawValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    discovered.insert(rawValue)
                }
            }
        }
        return discovered
    }

    private static func resolveReferenceProject(
        _ rawProject: String?,
        context: DimensionContext
    ) -> String?? {
        guard let rawProject, !rawProject.isEmpty else {
            return .some(nil)
        }
        guard
            case .resolved(let substituted) = substitute(
                rawProject,
                selectedValues: context.selectedValues,
                declaredNames: context.declaredNames
            )
        else {
            return nil
        }
        let trimmed = substituted.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return nil
        }
        return .some(trimmed)
    }

    private static func normalizedDefaultValue(_ rawDefault: String?) -> String? {
        guard let rawDefault else {
            return nil
        }
        return rawDefault.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : rawDefault
    }

    private static func selectCandidate(
        variableName: String,
        candidates: [String],
        validDefault: String?,
        viewerState: DashboardViewerState
    ) -> String? {
        guard !candidates.isEmpty else {
            return nil
        }
        let candidateSet = Set(candidates)
        if let persisted = viewerState.selectedVariables[variableName], candidateSet.contains(persisted) {
            return persisted
        }
        if let validDefault, candidateSet.contains(validDefault) {
            return validDefault
        }
        return candidates.sorted().first
    }
}
