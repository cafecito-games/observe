// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observeworker_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observeworker"
)

func ExampleRun_scheduledBatch() {
	client := observe.NewNoop()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Wait on the ticker outside observeworker.Run so idle time is not traced,
	// and trace each scheduled batch as its own finite transaction.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	processed := 0
	for range 2 {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := observeworker.Run(ctx, client, "billing.invoice_sync", func(workCtx context.Context) error {
				// Pass workCtx to logs, database queries, and outbound HTTP calls.
				// Close rows and join any child goroutines before returning.
				_ = workCtx
				processed++
				return nil
			})
			if err != nil {
				return
			}
		}
	}

	fmt.Println("batches:", processed)
	// Output:
	// batches: 2
}

func ExampleRun_notificationHandler() {
	client := observe.NewNoop()
	ctx := context.Background()

	notifications := make(chan string, 2)
	notifications <- "invoice.ready"
	notifications <- "invoice.ready"
	close(notifications)

	// Wait for each notification outside observeworker.Run, then trace the
	// handling of each notification with a static job kind name.
	handled := 0
	for channel := range notifications {
		err := observeworker.Run(ctx, client, "pg.notify.invoices", func(workCtx context.Context) error {
			_ = client.Log(workCtx, observe.LogRecord{
				Level:      observe.LogInfo,
				Body:       "handling notification",
				Attributes: observe.Attributes{"channel": channel},
			})
			handled++
			return nil
		})
		if err != nil {
			return
		}
	}

	fmt.Println("notifications:", handled)
	// Output:
	// notifications: 2
}

func ExampleRunWithOptions() {
	client := observe.NewNoop()
	localLogger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	err := observeworker.RunWithOptions(
		context.Background(),
		client,
		"queue.email_delivery",
		observeworker.Options{
			// Opt in to capturing non-cancellation, non-deadline failures.
			CaptureErrors: true,
			// Leave CapturePanics false when an outer observerecovery boundary
			// already captures panics for the goroutine.
			CapturePanics: false,
			// OnError receives only SDK errors (never application errors).
			OnError: func(sdkErr error) {
				localLogger.Error("observe worker telemetry failed", "err", sdkErr)
			},
		},
		func(workCtx context.Context) error {
			_ = workCtx
			return nil
		},
	)
	fmt.Println("err:", err)
	// Output:
	// err: <nil>
}
