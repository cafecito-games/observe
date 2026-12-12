// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observerecovery_test

import (
	"context"
	"log"
	"os"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observerecovery"
)

// ExampleRecover defers panic capture and bounded delivery at the boundary of
// a function while preserving default panic propagation.
func ExampleRecover() {
	client, ctx := exampleRecoveryClient()

	runScheduledStep := func(stepCtx context.Context) {
		defer observerecovery.Recover(stepCtx, client, observerecovery.Options{
			Name:         "inventory-reconciler",
			FlushTimeout: 2 * time.Second,
			OnError:      func(err error) { log.Println("observe recovery:", err) },
		})

		// A panic here is captured, flushed, and re-panicked so the caller (or
		// runtime if unhandled) still observes the original failure.
	}

	runScheduledStep(ctx)
}

// ExampleGo runs a noncritical background writer with Suppress explicitly set
// to true so a panic is reported, flushed, and contained to that goroutine
// without restarting it.
func ExampleGo() {
	client, ctx := exampleRecoveryClient()

	observerecovery.Go(ctx, client, observerecovery.Options{
		Name:         "noncritical-metrics-writer",
		Suppress:     true,
		FlushTimeout: 2 * time.Second,
		OnError:      func(err error) { log.Println("observe recovery:", err) },
	}, func(workerCtx context.Context) {
		_ = workerCtx
		// Noncritical background work. If this panics, the panic is captured
		// and flushed, and the goroutine exits without restarting.
	})
}

func exampleRecoveryClient() (*observe.Client, context.Context) {
	client, err := observe.New(observe.Config{
		Endpoint:   "http://127.0.0.1:8080",
		ProjectID:  "1",
		ProjectKey: os.Getenv("OBSERVE_PROJECT_KEY"),
		Service:    "game-server",
	})
	if err != nil {
		log.Fatal(err)
	}
	return client, context.Background()
}
