// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package zapobserve_test

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/cafecito-games/observe/integrations/zapobserve"
	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

func ExampleWithClient() {
	server := observetest.NewRecorder()
	defer server.Close()

	client, err := observe.New(server.Config("1", "test-key"))
	if err != nil {
		panic(err)
	}
	// Applications own client.Shutdown and should run it after the final Sync.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	}()

	config := zap.NewProductionConfig()
	// Disable per-branch sampling on Config if you plan to wrap the combined
	// core in a single sampler, and share cfg.Level with zapobserve.
	config.Sampling = nil
	config.OutputPaths = []string{"stderr"}

	logger, err := config.Build(zapobserve.WithClient(client, &zapobserve.Options{
		Level: config.Level,
	}))
	if err != nil {
		panic(err)
	}
	// Attach shared fields after WithClient so both outputs receive them.
	logger = logger.Named("checkout").With(zap.String("service.tier", "edge"))

	ctx, span, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "place-order"})
	if err != nil {
		panic(err)
	}
	logger.With(zapobserve.Context(ctx)).Info("order placed", zap.Int64("order.id", 4711))
	_ = span.End(observe.SpanStatusOK)

	_ = logger.Sync()
	logs := server.Logs()
	fmt.Println(logs[0].Message, logs[0].Attributes["order.id"], logs[0].TraceID == span.TraceID())
	// Output: order placed 4711 true
}

func ExampleNewCore() {
	server := observetest.NewRecorder()
	defer server.Close()

	client, err := observe.New(server.Config("1", "test-key"))
	if err != nil {
		panic(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	}()

	// Independent filters: local observer keeps Debug+, Observe receives Warn+.
	localCore, observed := observer.New(zapcore.DebugLevel)
	observeCore := zapobserve.NewCore(client, &zapobserve.Options{
		Level: zapcore.WarnLevel,
	})

	// Combine cores before sampling so sampling decisions apply uniformly, and
	// redact sensitive values before fan-out rather than inside one branch.
	combined := zapcore.NewSamplerWithOptions(
		zapcore.NewTee(localCore, observeCore),
		time.Minute,
		10,
		0,
	)
	logger := zap.New(combined)

	redact := func(key, _ string) zap.Field {
		return zap.String(key, "[REDACTED]")
	}

	logger.Debug("cache miss", redact("api_key", "secret"))
	logger.Warn("retrying upstream", redact("api_key", "secret"))
	_ = logger.Sync()

	fmt.Println(observed.Len(), len(server.Logs()), server.Logs()[0].Attributes["api_key"])
	// Output: 2 1 [REDACTED]
}
