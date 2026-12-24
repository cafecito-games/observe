// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit

internal struct MermaidCorpusLimits: Decodable {
    let maxSourceBytes: Int
    let maxLines: Int
    let maxNodes: Int
    let maxEdges: Int
    let maxNestingDepth: Int
    let maxLabelBytes: Int
    let maxIdentifierBytes: Int

    enum CodingKeys: String, CodingKey {
        case maxSourceBytes = "max_source_bytes"
        case maxLines = "max_lines"
        case maxNodes = "max_nodes"
        case maxEdges = "max_edges"
        case maxNestingDepth = "max_nesting_depth"
        case maxLabelBytes = "max_label_bytes"
        case maxIdentifierBytes = "max_identifier_bytes"
    }
}

internal struct MermaidCorpusTarget: Decodable, Equatable {
    let id: String
    let kind: String
}

internal struct MermaidCorpusAmbiguousTarget: Decodable, Equatable {
    let id: String
    let kind: String
    let spanCount: Int

    enum CodingKeys: String, CodingKey {
        case id, kind
        case spanCount = "span_count"
    }
}

internal struct MermaidCorpusAcceptedCase: Decodable {
    let name: String
    let input: String
    let syntax: String
    let headerKeyword: String
    let direction: String
    let nodeCount: Int
    let edgeCount: Int
    let bindableTargets: [MermaidCorpusTarget]
    let ambiguousTargets: [MermaidCorpusAmbiguousTarget]

    enum CodingKeys: String, CodingKey {
        case name, input, syntax, direction
        case headerKeyword = "header_keyword"
        case nodeCount = "node_count"
        case edgeCount = "edge_count"
        case bindableTargets = "bindable_targets"
        case ambiguousTargets = "ambiguous_targets"
    }
}

internal struct MermaidCorpusRejectedCase: Decodable {
    let name: String
    let input: String
    let kind: String
    let startLine: Int
    let startColumn: Int
    let startOffset: Int
    let endOffset: Int

    enum CodingKeys: String, CodingKey {
        case name, input, kind
        case startLine = "start_line"
        case startColumn = "start_column"
        case startOffset = "start_offset"
        case endOffset = "end_offset"
    }
}

internal struct MermaidConformanceCorpus: Decodable {
    let version: Int
    let limits: MermaidCorpusLimits
    let accepted: [MermaidCorpusAcceptedCase]
    let rejected: [MermaidCorpusRejectedCase]
}

internal struct MermaidSplitMix64 {
    private var state: UInt64

    init(seed: UInt64) {
        self.state = seed
    }

    mutating func next() -> UInt64 {
        state &+= 0x9E37_79B9_7F4A_7C15
        var value = state
        value = (value ^ (value >> 30)) &* 0xBF58_476D_1CE4_E5B9
        value = (value ^ (value >> 27)) &* 0x94D0_49BB_1331_11EB
        return value ^ (value >> 31)
    }

    mutating func nextInt(upperBound: Int) -> Int {
        Int(next() % UInt64(upperBound))
    }
}

internal struct MermaidDocumentMetrics {
    let direction: String
    let nodeCount: Int
    let edgeCount: Int
}
