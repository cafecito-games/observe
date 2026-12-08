// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

const queryAPIDescription = "HTTP/JSON read, triage, alerts management, device enrolment, and push registration contract for Observe's Query API (`/v1/*`).\n\n" +
	"### Authentication\n" +
	"Operations default to Bearer token authentication (`Authorization: Bearer <token>`), accepting the configured query token, admin token, or scoped enrolled device token depending on the endpoint. " +
	"Unauthenticated operations (`/v1/healthz`, `/v1/readyz`, `POST /v1/enroll/claim`) override the default security requirement with an empty security array (`security: []`).\n\n" +
	"### Deliberate Exclusions\n" +
	"- Sentry ingest (`:8080`, binary/NDJSON Sentry envelope protocol) runs on a separate listener outside this specification.\n" +
	"- Grafana compatibility routes (`/prom/api/v1/*` and `/loki/api/v1/*`) remain standard `http.Handler` routes outside Huma so Prometheus and Loki wire contracts are preserved verbatim.\n" +
	"- `GET /v1/logs/tail` (`text/event-stream` Server-Sent Events) remains a standard `http.HandlerFunc` outside Huma."

func newQueryHumaConfig() huma.Config {
	humaConfig := huma.DefaultConfig("Observe Query API", "1.0.0")
	// Disable built-in doc, spec, and schema routes and omit the SchemaLinkTransformer
	// so unauthenticated documentation routes are never mounted and response payloads
	// are not augmented with synthetic $schema properties or Link headers.
	humaConfig.OpenAPIPath = ""
	humaConfig.DocsPath = ""
	humaConfig.SchemasPath = ""
	humaConfig.CreateHooks = nil

	humaConfig.Info.Description = queryAPIDescription
	humaConfig.Info.License = &huma.License{
		Name:       "MIT",
		Identifier: "MIT",
	}
	humaConfig.Servers = []*huma.Server{
		{
			URL:         "http://127.0.0.1:8081",
			Description: "Default local Observe Query API listener",
		},
	}
	humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearerAuth": {
			Type:        "http",
			Scheme:      "bearer",
			Description: "Bearer token passed in the Authorization header (`Authorization: Bearer <token>`).",
		},
	}
	humaConfig.Security = []map[string][]string{
		{"bearerAuth": {}},
	}
	return humaConfig
}

func newQueryHumaAPI(mux *http.ServeMux) huma.API {
	if mux == nil {
		mux = http.NewServeMux()
	}
	return humago.New(mux, newQueryHumaConfig())
}

func (s *Server) newQueryHumaAPI(mux *http.ServeMux) huma.API {
	api := newQueryHumaAPI(mux)
	s.registerQueryHumaOperations(api)
	return api
}

func (s *Server) registerQueryHumaOperations(_ huma.API) {}

// QueryOpenAPI returns the Huma OpenAPI 3.1 specification for the Query API
// without starting network listeners.
func (s *Server) QueryOpenAPI() *huma.OpenAPI {
	return s.newQueryHumaAPI(http.NewServeMux()).OpenAPI()
}

// NewQueryOpenAPI builds the Query API OpenAPI 3.1 specification without
// requiring a running Server or storage backend.
func NewQueryOpenAPI() *huma.OpenAPI {
	return (&Server{}).QueryOpenAPI()
}

func (s *Server) humaBearerAuth(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(_ context.Context, authHeader string) authOutcome {
			return s.authorizeBearer(authHeader)
		})
	}
}

func (s *Server) humaAdminAuth(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(_ context.Context, authHeader string) authOutcome {
			return s.authorizeAdmin(authHeader)
		})
	}
}

func (s *Server) humaQueryOrAdminAuth(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(_ context.Context, authHeader string) authOutcome {
			return s.authorizeQueryOrAdmin(authHeader)
		})
	}
}

func (s *Server) humaQueryOrDeviceAuth(api huma.API, requiredGrant string) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(requestContext context.Context, authHeader string) authOutcome {
			return s.authorizeQueryOrDevice(requestContext, authHeader, requiredGrant)
		})
	}
}

func (s *Server) humaDeviceOnlyAuth(api huma.API, requiredGrant string) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		serveHumaAuth(api, ctx, next, func(requestContext context.Context, authHeader string) authOutcome {
			return s.authorizeDeviceOnly(requestContext, authHeader, requiredGrant)
		})
	}
}

func serveHumaAuth(
	api huma.API,
	ctx huma.Context,
	next func(huma.Context),
	authorize func(context.Context, string) authOutcome,
) {
	outcome := authorize(ctx.Context(), ctx.Header("Authorization"))
	if outcome.status != 0 {
		if outcome.bearerChallenge {
			ctx.SetHeader("WWW-Authenticate", "Bearer")
		}
		writeHumaAuthError(api, ctx, outcome.status, outcome.message)
		return
	}
	if outcome.updatedContext != nil {
		ctx = huma.WithContext(ctx, outcome.updatedContext)
	}
	next(ctx)
}

func writeHumaAuthError(api huma.API, ctx huma.Context, status int, message string) {
	if api != nil {
		_ = huma.WriteErr(api, ctx, status, message)
		return
	}
	statusError := huma.NewError(status, message)
	ctx.SetHeader("Content-Type", "application/problem+json")
	ctx.SetStatus(status)
	encoder := json.NewEncoder(ctx.BodyWriter())
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(statusError)
}
