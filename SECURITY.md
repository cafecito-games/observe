# Security Policy

## Reporting a Vulnerability

Please report security vulnerabilities privately to **support@cafecito.games**.

Do not open a public issue, pull request, or discussion for a suspected
vulnerability. Public reports expose operators who have not yet upgraded.

A report is most useful when it includes:

- the affected component (`observe-server`, `observe`, `observe-scout`,
  `sdk/go`, or the iOS client) and the version or commit,
- what an attacker gains, and what access they need to begin,
- the smallest input or sequence that reproduces it, and
- the configuration it was observed under, since most resource limits are
  operator-tunable.

Observe is maintained by a small team, so please allow a few days for an initial
reply. We will confirm receipt, tell you whether we can reproduce the issue, and
keep you informed while a fix is prepared. We are glad to credit you when a fix
ships; tell us the name you would like used, or that you would rather not be
named.

## Supported Versions

Observe is pre-1.0 and moves quickly. Only the most recent release receives
security fixes, so upgrading is the supported path. Fixes land on `main` first
and then in the next tagged release.

## Scope

In scope is anything that lets an attacker read or alter telemetry they should
not reach, escalate privileges, break out of a project's isolation, or exhaust a
server's memory, disk, or CPU beyond the limits its configuration sets.

The following are design characteristics rather than vulnerabilities, and are
worth knowing before you file:

- **Ingest authenticates with a DSN carried in the payload.** Anyone holding a
  project's public DSN key can submit telemetry for it; this is how
  Sentry-compatible SDKs work. Treat a DSN as a write credential and rotate it
  if it leaks. A report that an attacker who already holds the DSN can send
  telemetry is expected behavior.
- **Resource ceilings are configuration, not constants.** Envelope size, record
  counts, JSON structure, in-flight bytes, and query result size are all
  bounded, but the defaults are chosen for a single modest VM and the worst case
  scales with them. `server/configs/example.yaml` documents the measured cost of
  each. A report that a limit set higher than its default consumes more memory
  is a tuning question; a report that a limit can be exceeded, or that the work
  happens before the limit is applied, is a vulnerability and we want it.
- **The query API trusts its authenticated callers.** With `query_auth: none`
  the query and Grafana-compatible endpoints are unauthenticated by design, and
  are meant to sit behind a trusted network boundary.

If you are unsure whether something qualifies, send it anyway. We would rather
read a report that turns out to be by-design than miss one that is not.
