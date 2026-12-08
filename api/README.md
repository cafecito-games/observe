# Observe API Specifications

This directory holds the language-neutral OpenAPI 3.1 contract for Observe's Query and Admin API:

- [`openapi.yaml`](./openapi.yaml) — generated from the Huma v2 Query API in `server/cmd/openapi-gen`.

## Regenerating & Verifying

From the repository root:

```sh
task openapi        # Regenerate api/openapi.yaml from server/cmd/openapi-gen
task openapi:check  # Fail if api/openapi.yaml has drifted from the server handlers
```

The iOS client consumes this contract via symlink at `ios/Sources/ObserveKit/openapi.yaml`.
