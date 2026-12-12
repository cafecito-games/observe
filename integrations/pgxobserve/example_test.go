// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve_test

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/multitracer"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cafecito-games/observe/integrations/pgxobserve"
	observe "github.com/cafecito-games/observe/sdk/go"
)

func ExampleNewTracer() {
	var client *observe.Client // constructed with observe.New(...)

	cfg, err := pgxpool.ParseConfig("postgres://user:pass@localhost:5432/app")
	if err != nil {
		return
	}

	// Nil options enable query tracing and pool acquisition tracing.
	cfg.ConnConfig.Tracer = pgxobserve.NewTracer(client, nil)

	fmt.Println(cfg.ConnConfig.Tracer != nil)
	// Output:
	// true
}

func ExampleNewTracer_multitracer() {
	var client *observe.Client
	var existingTracer pgx.QueryTracer = pgxobserve.NewTracer(nil, nil)

	cfg, err := pgxpool.ParseConfig("postgres://user:pass@localhost:5432/app")
	if err != nil {
		return
	}

	cfg.ConnConfig.Tracer = multitracer.New(
		existingTracer,
		pgxobserve.NewTracer(client, &pgxobserve.Options{
			PoolName:      "primary",
			TraceAcquire:  true,
			TraceConnect:  true,
			TraceBatch:    true,
			TraceCopyFrom: true,
		}),
	)

	// Without an active span in ctx, pgxobserve is a no-op.
	_ = context.Background()
	fmt.Println(cfg.ConnConfig.Tracer != nil)
	// Output:
	// true
}
