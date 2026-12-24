# Observe API Specifications

This directory holds the language-neutral OpenAPI 3.1 contract for Observe's Query and Admin API:

- [`openapi.yaml`](./openapi.yaml) — generated from the Huma v2 Query API in `server/cmd/openapi-gen`.

## Regenerating & Verifying

From the repository root:

```sh
task openapi        # Regenerate api/openapi.yaml from server/cmd/openapi-gen
task openapi:check  # Fail if api/openapi.yaml has drifted from the server handlers
```

The Apple app package consumes this contract via symlink at `app/Sources/ObserveKit/openapi.yaml`.

## Consumer Guides

- [`docs/logs.md`](../docs/logs.md) — persisted vs. live log identity (`(utc_partition_day, id)`),
  UTC daily partitions, nanosecond timestamp precision, `(ts_ns DESC, id DESC)` ordering, composite
  opaque cursors and legacy numeric compatibility, and producer/agent retry and checkpointing
  guarantees.
