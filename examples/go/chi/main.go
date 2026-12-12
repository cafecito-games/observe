// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
)

func chiRouteNamer(request *http.Request) string {
	routeContext := chi.RouteContext(request.Context())
	if routeContext == nil {
		return ""
	}
	return strings.TrimSpace(routeContext.RoutePattern())
}

func newRouter(client *observe.Client) http.Handler {
	router := chi.NewRouter()

	// Register observehttp.Middleware inside the Chi router before handlers and
	// before middleware.Recoverer so RouteNamer runs after Chi dispatch and
	// recovered panics write HTTP 500 through the middleware's response writer.
	router.Use(observehttp.Middleware(client, &observehttp.MiddlewareOptions{
		RouteNamer: chiRouteNamer,
		Skip: func(request *http.Request) bool {
			return request.URL.Path == "/healthz"
		},
	}))
	router.Use(middleware.Recoverer)

	router.Get("/healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("ok"))
	})

	router.Get("/accounts/{id}", handleGetAccount(client))
	router.Mount("/api/v1/accounts", newAccountsRouter(client))

	return router
}

func newAccountsRouter(client *observe.Client) http.Handler {
	subrouter := chi.NewRouter()
	subrouter.Get("/{id}", handleGetAccount(client))
	subrouter.Get("/{id}/panic", func(_ http.ResponseWriter, _ *http.Request) {
		panic("simulated handler panic")
	})
	return subrouter
}

func handleGetAccount(client *observe.Client) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		_, childSpan, err := client.StartSpan(request.Context(), observe.SpanOptions{
			Name:      "accounts.load",
			Operation: "db.query",
		})
		if err == nil {
			_ = childSpan.SetAttribute("db.system", "sqlite")
			_ = childSpan.End(observe.SpanStatusOK)
		}

		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("account ok"))
	}
}

func main() {
	endpoint := os.Getenv("OBSERVE_ENDPOINT")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8080"
	}
	projectID := os.Getenv("OBSERVE_PROJECT_ID")
	if projectID == "" {
		projectID = "1"
	}

	client, err := observe.New(observe.Config{
		Endpoint:   endpoint,
		ProjectID:  projectID,
		ProjectKey: os.Getenv("OBSERVE_PROJECT_KEY"),
		Service:    "chi-example",
		OnError:    func(err error) { log.Println("observe:", err) },
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if shutdownErr := client.Shutdown(ctx); shutdownErr != nil {
			log.Println("observe shutdown:", shutdownErr)
		}
	}()

	address := os.Getenv("ADDR")
	if address == "" {
		address = ":8082"
	}
	httpServer := &http.Server{
		Addr:              address,
		Handler:           newRouter(client),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("listening on %s", address)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
