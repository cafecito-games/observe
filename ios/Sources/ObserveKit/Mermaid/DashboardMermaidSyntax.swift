// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Supported Mermaid diagram syntax families matching Go `mermaid.Syntax`.
public enum DashboardMermaidSyntax: String, Sendable, Hashable, CaseIterable, Codable {
    case flowchart
    case architecture
    case sequence
    case state
}
