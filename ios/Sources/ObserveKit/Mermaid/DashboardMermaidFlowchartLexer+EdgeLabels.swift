// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidFlowchartCursor {
    mutating func tryReadPipeLabel(into op: inout ParsedFlowchartEdgeOp) throws {
        let saved = offset
        skipHorizontalSpace()
        guard peek() == "|" else {
            offset = saved
            return
        }
        let pipeStart = offset
        offset += 1
        skipHorizontalSpace()

        if peek() == "\"" {
            let label = try readQuotedOrMarkdownString()
            skipHorizontalSpace()
            guard peek() == "|" else {
                throw DashboardMermaidDiagnostic(
                    kind: .unclosedString,
                    message: "unclosed pipe edge label",
                    span: index.span(startOffset: pipeStart, endOffset: pipeStart + 1),
                    token: "|"
                )
            }
            offset += 1
            op.label = label
            return
        }

        let contentStart = offset
        var scan = contentStart
        while scan < scalars.count, scalars[scan] != "\n", scalars[scan] != "\r" {
            if scalars[scan] == "|" {
                let raw = sliceScalars(scalars, contentStart, scan).trimmingCharacters(in: .whitespaces)
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: contentStart,
                    index: index,
                    limits: limits
                )
                op.label = DashboardMermaidLabel(text: normalized, kind: .text)
                offset = scan + 1
                return
            }
            scan += 1
        }
        throw DashboardMermaidDiagnostic(
            kind: .unclosedString,
            message: "unclosed pipe edge label",
            span: index.span(startOffset: pipeStart, endOffset: pipeStart + 1),
            token: "|"
        )
    }

    mutating func tryReadInlineEdgeLabel(
        closePrefix: String,
        repeatChar: Unicode.Scalar
    ) throws -> FlowchartInlineLabelParts? {
        let textStart = offset
        var scan = textStart
        while scan < scalars.count, scalars[scan] != "\n", scalars[scan] != "\r", scalars[scan] != ";" {
            let matchesClose =
                scan > textStart && isSpaceOrTab(scalars[scan - 1])
                && hasScalarPrefix(scalars, at: scan, prefix: closePrefix)
            if matchesClose {
                var runEnd = scan
                while runEnd < scalars.count, scalars[runEnd] == repeatChar { runEnd += 1 }
                let repeatCount = runEnd - scan
                var endHead: Unicode.Scalar?
                if runEnd < scalars.count, Self.isEndHead(scalars[runEnd]) {
                    endHead = scalars[runEnd]
                    runEnd += 1
                } else if repeatCount < 3 {
                    scan += 1
                    continue
                }
                let raw = sliceScalars(scalars, textStart, scan).trimmingCharacters(in: .whitespaces)
                guard !raw.isEmpty else { return nil }
                let label = try parseInlineLabelText(raw, baseOffset: textStart)
                offset = runEnd
                let length = endHead == nil ? max(repeatCount - 2, 1) : max(repeatCount - 1, 1)
                return FlowchartInlineLabelParts(label: label, endHead: endHead, length: length)
            }
            scan += 1
        }
        return nil
    }

    mutating func tryReadDottedInlineEdgeLabel() throws -> FlowchartInlineLabelParts? {
        let textStart = offset
        var scan = textStart
        while scan < scalars.count, scalars[scan] != "\n", scalars[scan] != "\r", scalars[scan] != ";" {
            if scalars[scan] == ".", scan + 1 < scalars.count, scalars[scan + 1] == "-" {
                let dotStart = scan
                var dotEnd = dotStart
                while dotEnd < scalars.count, scalars[dotEnd] == "." { dotEnd += 1 }
                guard dotEnd < scalars.count, scalars[dotEnd] == "-" else {
                    scan += 1
                    continue
                }
                var runEnd = dotEnd
                while runEnd < scalars.count, scalars[runEnd] == "-" { runEnd += 1 }
                var endHead: Unicode.Scalar?
                if runEnd < scalars.count, Self.isEndHead(scalars[runEnd]) {
                    endHead = scalars[runEnd]
                    runEnd += 1
                }
                let raw = sliceScalars(scalars, textStart, dotStart).trimmingCharacters(in: .whitespaces)
                guard !raw.isEmpty else { return nil }
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: textStart,
                    index: index,
                    limits: limits
                )
                offset = runEnd
                return FlowchartInlineLabelParts(
                    label: DashboardMermaidLabel(text: normalized, kind: .text),
                    endHead: endHead,
                    length: max(dotEnd - dotStart, 1)
                )
            }
            scan += 1
        }
        return nil
    }

    private func parseInlineLabelText(_ raw: String, baseOffset: Int) throws -> DashboardMermaidLabel {
        if raw.hasPrefix("\"`"), raw.hasSuffix("`\""), raw.count >= 4 {
            let inner = String(raw.dropFirst(2).dropLast(2))
            let normalized = try MermaidSecurity.validateAndNormalizeText(
                inner,
                baseOffset: baseOffset,
                index: index,
                limits: limits
            )
            return DashboardMermaidLabel(text: normalized, kind: .markdown)
        }
        if raw.hasPrefix("\""), raw.hasSuffix("\""), raw.count >= 2 {
            let inner = String(raw.dropFirst().dropLast())
            let normalized = try MermaidSecurity.validateAndNormalizeText(
                inner,
                baseOffset: baseOffset,
                index: index,
                limits: limits
            )
            return DashboardMermaidLabel(text: normalized, kind: .string)
        }
        let normalized = try MermaidSecurity.validateAndNormalizeText(
            raw,
            baseOffset: baseOffset,
            index: index,
            limits: limits
        )
        return DashboardMermaidLabel(text: normalized, kind: .text)
    }
}
