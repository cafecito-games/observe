// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package dashboard defines the declarative dashboard document: its schema,
// its fail-closed validation, its advisory lint rules, the migration chain
// that upgrades a stored document to the current version, and the structural
// diff between two revisions.
//
// It lives in the SDK because more than one program has to agree on it. The
// server migrates and validates every submitted document before storing it,
// and the CLI validates a YAML board offline, with no server and no network,
// so an authoring mistake is reported against the file and the widget rather
// than as a rejected write. Those two answers have to be the same answer: a
// board the CLI accepts must be a board the server accepts, for the same
// reasons. A second, hand-kept copy of these rules cannot hold that property,
// so there is one copy and both import it.
//
// Validate is fail-closed and reports every error it finds rather than
// stopping at the first. Lint is separate and advisory: it reports conventions
// a board is free to ignore, and never blocks a write.
//
// Document text is parsed and emitted as JSON. YAML is the CLI's authoring
// surface, not this package's concern, which keeps the SDK free of
// third-party dependencies.
package dashboard
