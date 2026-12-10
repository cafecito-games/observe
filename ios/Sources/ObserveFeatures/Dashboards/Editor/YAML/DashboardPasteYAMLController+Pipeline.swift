// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardPasteYAMLController {
    internal struct LocalCandidate {
        let canonicalJSON: Data
        let document: DashboardDocument
    }

    internal func runLocalChecks(candidateText: String, expectedName: String) -> LocalCandidate? {
        guard let rootObject = parseCandidateYAML(candidateText) else {
            return nil
        }
        guard let compiled = decodeAndVerifyIdentity(rootObject: rootObject, expectedName: expectedName) else {
            return nil
        }
        let formulaFindings = collectLocalFormulaFindings(in: compiled.document)
        if !formulaFindings.isEmpty {
            phase = .localFailure(
                source: .localFormula,
                summary: "Local formula check found issues. Fix them before running server validation.",
                findings: formulaFindings
            )
            return nil
        }
        return compiled
    }

    internal func handleDryRunError(_ error: any Error) {
        if Task.isCancelled {
            phase = .idle
            return
        }
        guard let observeError = error as? ObserveError else {
            phase = .serverFailure(message: error.localizedDescription)
            return
        }
        switch observeError {
        case .cancelled:
            phase = .idle
        case .dashboardValidationFailed(let failure):
            let findings = mapServerValidationFindings(failure)
            let summary =
                failure.message?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
                ? failure.message!
                : "Server dry-run validation rejected the pasted dashboard."
            phase = .serverValidationFailure(summary: summary, findings: findings)
        case .dashboardConflict(let metadata):
            phase = .serverConflict(metadata)
        case .unauthorized(_, let message):
            let detail = message?.isEmpty == false ? message! : "Your device credentials were rejected."
            phase = .serverAuthFailure(
                message: "Paste YAML requires an authenticated server connection. \(detail)",
                requiresReenrollment: true
            )
        case .fingerprintMismatch:
            phase = .serverAuthFailure(
                message:
                    "Paste YAML requires a trusted server connection. "
                    + "The server certificate fingerprint no longer matches your enrolled pin.",
                requiresReenrollment: true
            )
        case .unreachable(let message):
            phase = .serverConnectivityFailure(
                message:
                    "Paste YAML requires a server connection to run dry-run validation. "
                    + "Check your network connection and retry (\(message))."
            )
        case .transport(let message):
            phase = .serverConnectivityFailure(
                message: "Paste YAML requires a reachable server to run dry-run validation (\(message))."
            )
        case .rateLimited, .serverError, .badRequest, .notFound, .decodingFailed, .mappingFailed,
            .indeterminateWriteOutcome:
            phase = .serverFailure(message: observeError.localizedDescription)
        }
    }

    private func parseCandidateYAML(_ candidateText: String) -> [String: JSONValue]? {
        do {
            return try DashboardYAMLCodec.parseToJSONObject(candidateText, limits: limits)
        } catch let yamlError as DashboardYAMLParseError {
            let findings = yamlError.diagnostics.enumerated().map { index, diagnostic in
                DashboardPasteFinding(
                    id: "local_yaml:\(index):\(diagnostic.kind.rawValue)",
                    source: .localYAML,
                    line: diagnostic.location?.line,
                    column: diagnostic.location?.column,
                    message: diagnostic.message
                )
            }
            phase = .localFailure(
                source: .localYAML,
                summary: "YAML parsing failed before server validation.",
                findings: findings
            )
            return nil
        } catch {
            phase = .localFailure(
                source: .localYAML,
                summary: "YAML parsing failed before server validation.",
                findings: [DashboardPasteFinding(source: .localYAML, message: "Unable to parse pasted YAML.")]
            )
            return nil
        }
    }

    private func decodeAndVerifyIdentity(
        rootObject: [String: JSONValue],
        expectedName: String
    ) -> LocalCandidate? {
        let candidateDraft: DashboardDocumentDraft
        let candidateSnapshot: DashboardCompiledSnapshot
        do {
            let rawCanonicalJSON = try DashboardCanonicalCompiler.encodeCanonicalJSON(rootObject)
            candidateDraft = try DashboardCanonicalCompiler.decodeDraft(from: rawCanonicalJSON)
            candidateSnapshot = try DashboardCanonicalCompiler.compile(candidateDraft)
        } catch let editError as DashboardEditError {
            recordLocalSchemaError(
                locationLabel: editError.offendingEntity?.description,
                field: editError.offendingEntity?.field,
                message: editError.localizedDescription
            )
            return nil
        } catch {
            recordLocalSchemaError(locationLabel: nil, field: nil, message: error.localizedDescription)
            return nil
        }

        guard candidateDraft.dashboard == expectedName else {
            let message =
                "Pasted dashboard '\(candidateDraft.dashboard)' does not match the open board "
                + "'\(expectedName)'. Use Duplicate or New Board to import under a different name."
            phase = .localFailure(
                source: .localSchema,
                summary: "Dashboard identity mismatch.",
                findings: [
                    DashboardPasteFinding(
                        source: .localSchema,
                        locationLabel: "board",
                        field: "dashboard",
                        message: message
                    )
                ]
            )
            return nil
        }

        return LocalCandidate(
            canonicalJSON: candidateSnapshot.canonicalJSON,
            document: candidateSnapshot.document
        )
    }

    private func recordLocalSchemaError(locationLabel: String?, field: String?, message: String) {
        phase = .localFailure(
            source: .localSchema,
            summary: "Dashboard structure decoding failed before server validation.",
            findings: [
                DashboardPasteFinding(
                    source: .localSchema,
                    locationLabel: locationLabel,
                    field: field,
                    message: message
                )
            ]
        )
    }

    private func collectLocalFormulaFindings(in document: DashboardDocument) -> [DashboardPasteFinding] {
        let symbols = DashboardFormulaSymbols(document: document)
        let boardReport = DashboardFormulaLinter.lintBoard(symbols: symbols)
        var findings = collectBoardFormulaFindings(from: boardReport)
        findings.append(contentsOf: collectInlineWidgetFormulaFindings(in: document, symbols: symbols))
        return findings
    }

    private func collectBoardFormulaFindings(
        from boardReport: DashboardBoardFormulaReport
    ) -> [DashboardPasteFinding] {
        var findings: [DashboardPasteFinding] = []
        for queryName in boardReport.queryDiagnostics.keys.sorted() {
            let diagnostics = boardReport.queryDiagnostics[queryName] ?? []
            for (index, diagnostic) in diagnostics.enumerated() {
                findings.append(
                    DashboardPasteFinding(
                        id: "formula:query:\(queryName):\(index)",
                        source: .localFormula,
                        locationLabel: "query '\(queryName)'",
                        field: "queries.\(queryName)",
                        message: diagnostic.localizedDescription,
                        formulaSpan: diagnostic.span
                    )
                )
            }
        }
        for formulaName in boardReport.formulaAnalyses.keys.sorted() {
            let diagnostics = boardReport.formulaAnalyses[formulaName]?.diagnostics ?? []
            for (index, diagnostic) in diagnostics.enumerated() {
                findings.append(
                    DashboardPasteFinding(
                        id: "formula:named:\(formulaName):\(index)",
                        source: .localFormula,
                        locationLabel: "formula '\(formulaName)'",
                        field: "formulas.\(formulaName)",
                        message: diagnostic.localizedDescription,
                        formulaSpan: diagnostic.span
                    )
                )
            }
        }
        return findings
    }

    private func collectInlineWidgetFormulaFindings(
        in document: DashboardDocument,
        symbols: DashboardFormulaSymbols
    ) -> [DashboardPasteFinding] {
        var findings: [DashboardPasteFinding] = []
        for section in document.sections {
            for (rowIndex, row) in section.rows.enumerated() {
                for (widgetIndex, widget) in row.widgets.enumerated() {
                    guard let expression = widget.formula,
                        !expression.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    else {
                        continue
                    }
                    let analysis = DashboardFormulaLinter.analyze(expression, symbols: symbols)
                    for (diagIndex, diagnostic) in analysis.diagnostics.enumerated() {
                        findings.append(
                            DashboardPasteFinding(
                                id: "formula:widget:\(section.id):\(rowIndex):\(widgetIndex):\(diagIndex)",
                                source: .localFormula,
                                locationLabel: "section \"\(section.id)\" row \(rowIndex) widget \(widgetIndex)",
                                field: "formula",
                                message: diagnostic.localizedDescription,
                                formulaSpan: diagnostic.span
                            )
                        )
                    }
                }
            }
        }
        return findings
    }

    private func mapServerValidationFindings(_ failure: DashboardValidationFailure) -> [DashboardPasteFinding] {
        if failure.findings.isEmpty {
            let detail =
                failure.message?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
                ? failure.message!
                : "Server validation failed."
            return [
                DashboardPasteFinding(
                    id: "server_validation:summary",
                    source: .serverValidation,
                    message: detail
                )
            ]
        }
        return failure.findings.enumerated().map { index, finding in
            var locationParts: [String] = []
            if let sectionID = finding.sectionID, !sectionID.isEmpty {
                locationParts.append("section \"\(sectionID)\"")
            }
            if let rowIndex = finding.rowIndex {
                locationParts.append("row \(rowIndex)")
            }
            if let widgetIndex = finding.widgetIndex {
                locationParts.append("widget \(widgetIndex)")
            }
            let location = locationParts.isEmpty ? nil : locationParts.joined(separator: " ")
            return DashboardPasteFinding(
                id: "server_validation:\(index):\(finding.formattedDescription)",
                source: .serverValidation,
                locationLabel: location,
                field: finding.field,
                message: finding.message
            )
        }
    }
}
