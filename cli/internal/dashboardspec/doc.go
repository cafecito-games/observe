// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package dashboardspec parses, validates, compiles to JSON, and projects back
// to canonical YAML local dashboard files offline for the Observe CLI.
//
// Counterpart: server/internal/dashboard mirrors this document schema, formula
// grammar, validation rule set, and error wording on the server side. The CLI
// module must not import server/internal/, and sdk/go must remain free of
// third-party runtime dependencies such as YAML parsers, so any schema or
// validation change must be kept in sync between both packages.
package dashboardspec
