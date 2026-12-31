// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package alertrule defines the declarative Observe alert rule document: its
// schema, default values, rule-type registry, comparison-operator allowlist,
// identifier rules, and fail-closed validation.
//
// It lives in the SDK because both the Observe server and the CLI must agree on
// which alert rule documents are valid. The server validates submitted rule
// sets and observe.yaml rules, while the CLI validates local alerts.yaml files
// offline with no server and no credentials. Sharing one definition guarantees
// that offline and submit-time validation produce identical verdicts and error
// messages.
//
// YAML decoding is intentionally left to callers so sdk/go retains zero
// third-party runtime dependencies.
package alertrule
