HTTP/JSON read, triage, alerts management, device enrolment, and push registration contract for Observe's Query API (`/v1/*`).

### Authentication
Operations default to Bearer token authentication (`Authorization: Bearer <token>`), accepting the configured query token, admin token, or scoped enrolled device token depending on the endpoint. Unauthenticated operations (`/v1/healthz`, `/v1/readyz`, `POST /v1/enroll/claim`) override the default security requirement with an empty security array (`security: []`).

### Deliberate Exclusions
- Sentry ingest (`:8080`, binary/NDJSON Sentry envelope protocol) runs on a separate listener outside this specification.
- Grafana compatibility routes (`/prom/api/v1/*` and `/loki/api/v1/*`) remain standard `http.Handler` routes outside Huma so Prometheus and Loki wire contracts are preserved verbatim.
- `GET /v1/logs/tail` (`text/event-stream` Server-Sent Events) remains a standard `http.HandlerFunc` outside Huma.
- GitHub browser HTML and redirect routes (`GET /v1/integrations/github/manifest/form`, `GET /v1/integrations/github/manifest/callback`, `GET /v1/integrations/github/callback`) remain standard `http.HandlerFunc` routes outside Huma so HTML forms and OAuth redirects work natively in browsers.
