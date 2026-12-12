// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package zapobserve_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/cafecito-games/observe/integrations/zapobserve"
	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

func flushClient(t *testing.T, client *observe.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Flush(ctx))
}

func TestConstructionStylesAndSiblingPreservation(t *testing.T) {
	t.Parallel()

	t.Run("Config.Build with WithClient", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		config := zap.NewProductionConfig()
		config.OutputPaths = []string{"stdout"}
		config.ErrorOutputPaths = []string{"stderr"}
		config.Sampling = nil

		logger, err := config.Build(zapobserve.WithClient(client, &zapobserve.Options{
			Level: config.Level,
		}))
		require.NoError(t, err)

		logger.Named("checkout").Info("order placed", zap.Int64("order.id", 4711))
		flushClient(t, client)

		logs := server.Logs()
		require.Len(t, logs, 1)
		assert.Equal(t, observe.LogInfo, logs[0].Level)
		assert.Equal(t, "order placed", logs[0].Message)
		assert.Equal(t, "checkout", logs[0].Attributes["logger.name"])
		assert.Equal(t, int64(4711), logs[0].Attributes["order.id"])
		assert.Empty(t, server.Errors(), "log writes must not create issues")
	})

	t.Run("WithOptions preserves sibling observer core", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		siblingCore, observed := observer.New(zapcore.InfoLevel)
		logger := zap.New(siblingCore).WithOptions(zapobserve.WithClient(client, nil))

		logger.Debug("filtered out", zap.String("k", "v"))
		logger.Info("accepted", zap.String("k", "v"))
		flushClient(t, client)

		require.Equal(t, 1, observed.Len())
		assert.Equal(t, "accepted", observed.All()[0].Message)
		assert.Equal(t, "v", observed.All()[0].ContextMap()["k"])

		logs := server.Logs()
		require.Len(t, logs, 1)
		assert.Equal(t, "accepted", logs[0].Message)
		assert.Equal(t, "v", logs[0].Attributes["k"])
		assert.Empty(t, server.Errors())
	})

	t.Run("standalone NewCore, custom tee, and Sugar", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		siblingCore, observed := observer.New(zapcore.DebugLevel)
		observeCore := zapobserve.NewCore(client, &zapobserve.Options{Level: zapcore.DebugLevel})
		logger := zap.New(zapcore.NewTee(siblingCore, observeCore))

		logger.Sugar().Warnw("sugared warning", "attempts", 3)
		flushClient(t, client)

		require.Equal(t, 1, observed.Len())
		assert.Equal(t, "sugared warning", observed.All()[0].Message)
		assert.Equal(t, int64(3), observed.All()[0].ContextMap()["attempts"])

		logs := server.Logs()
		require.Len(t, logs, 1)
		assert.Equal(t, observe.LogWarn, logs[0].Level)
		assert.Equal(t, "sugared warning", logs[0].Message)
		assert.Equal(t, int64(3), logs[0].Attributes["attempts"])
		assert.Empty(t, server.Errors())
	})
}

type sampleObject struct {
	name  string
	count int
}

func (s sampleObject) MarshalLogObject(encoder zapcore.ObjectEncoder) error {
	encoder.AddString("name", s.name)
	encoder.AddInt("count", s.count)
	encoder.OpenNamespace("inner")
	encoder.AddBool("active", true)
	return nil
}

type inlineObject struct {
	region string
}

func (i inlineObject) MarshalLogObject(encoder zapcore.ObjectEncoder) error {
	encoder.AddString("region", i.region)
	return nil
}

type sampleArray struct{}

func (sampleArray) MarshalLogArray(encoder zapcore.ArrayEncoder) error {
	encoder.AppendString("alpha")
	encoder.AppendInt64(42)
	encoder.AppendBool(true)
	encoder.AppendUint64(uint64(math.MaxInt64) + 5)
	encoder.AppendFloat64(math.NaN())
	encoder.AppendFloat32(float32(math.Inf(-1)))
	encoder.AppendComplex128(complex(1, 2))
	encoder.AppendDuration(250 * time.Millisecond)
	encoder.AppendTime(time.Date(2026, 5, 1, 10, 0, 0, 0, time.FixedZone("EDT", -4*3600)))
	encoder.AppendByteString([]byte("bytes"))
	if err := encoder.AppendObject(zapcore.ObjectMarshalerFunc(func(obj zapcore.ObjectEncoder) error {
		obj.AddString("nested", "yes")
		return nil
	})); err != nil {
		return err
	}
	if err := encoder.AppendArray(zapcore.ArrayMarshalerFunc(func(arr zapcore.ArrayEncoder) error {
		arr.AppendInt(7)
		return nil
	})); err != nil {
		return err
	}
	return encoder.AppendReflected(map[string]int{"x": 1})
}

type emptyArray struct{}

func (emptyArray) MarshalLogArray(zapcore.ArrayEncoder) error { return nil }

func TestFieldConversions(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	logger := zap.New(zapobserve.NewCore(client, &zapobserve.Options{Level: zapcore.DebugLevel}))

	zone := time.FixedZone("UTC+2", 2*3600)
	sampleTime := time.Date(2026, 6, 15, 14, 30, 0, 123456789, zone)
	type composite struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	pointerVal := &composite{Host: "api.local", Port: 8080}

	logger.Info("conversion check",
		zap.String("str", "hello"),
		zap.Bool("bool", true),
		zap.Int("int", -7),
		zap.Int8("int8", -8),
		zap.Int16("int16", -16),
		zap.Int32("int32", -32),
		zap.Int64("int64", -64),
		zap.Uint("uint_fit", 10),
		zap.Uint8("uint8", 8),
		zap.Uint16("uint16", 16),
		zap.Uint32("uint32", 32),
		zap.Uint64("uint64_fit", math.MaxInt64),
		zap.Uint64("uint64_overflow", uint64(math.MaxInt64)+1),
		zap.Uintptr("uintptr_fit", 128),
		zap.Float32("float32", 1.5),
		zap.Float64("float64", 2.25),
		zap.Float64("float64_nan", math.NaN()),
		zap.Float64("float64_posinf", math.Inf(1)),
		zap.Float64("float64_neginf", math.Inf(-1)),
		zap.Float32("float32_nan", float32(math.NaN())),
		zap.Complex128("complex128", complex(3, 4)),
		zap.Complex64("complex64", complex(float32(1), float32(-2))),
		zap.Time("time", sampleTime),
		zap.Duration("duration", 1500*time.Millisecond),
		zap.Error(errors.New("disk full")),
		zap.NamedError("cause", errors.New("timeout")),
		zap.Binary("binary", []byte{0x01, 0x02, 0x03}),
		zap.ByteString("bytestring", []byte("utf8-text")),
		zap.Object("obj", sampleObject{name: "worker", count: 3}),
		zap.String("after_obj", "top-level"),
		zap.Inline(inlineObject{region: "us-east"}),
		zap.Array("arr", sampleArray{}),
		zap.Array("empty_arr", emptyArray{}),
		zap.Reflect("reflected", pointerVal),
		zap.Skip(),
	)
	flushClient(t, client)

	logs := server.Logs()
	require.Len(t, logs, 1)
	attrs := logs[0].Attributes

	assert.Equal(t, "hello", attrs["str"])
	assert.Equal(t, true, attrs["bool"])
	assert.Equal(t, int64(-7), attrs["int"])
	assert.Equal(t, int64(-8), attrs["int8"])
	assert.Equal(t, int64(-16), attrs["int16"])
	assert.Equal(t, int64(-32), attrs["int32"])
	assert.Equal(t, int64(-64), attrs["int64"])
	assert.Equal(t, int64(10), attrs["uint_fit"])
	assert.Equal(t, int64(8), attrs["uint8"])
	assert.Equal(t, int64(16), attrs["uint16"])
	assert.Equal(t, int64(32), attrs["uint32"])
	assert.Equal(t, int64(math.MaxInt64), attrs["uint64_fit"])
	assert.Equal(t, "9223372036854775808", attrs["uint64_overflow"])
	assert.Equal(t, int64(128), attrs["uintptr_fit"])
	assert.InDelta(t, 1.5, attrs["float32"], 0)
	assert.InDelta(t, 2.25, attrs["float64"], 0)
	assert.Equal(t, "NaN", attrs["float64_nan"])
	assert.Equal(t, "+Inf", attrs["float64_posinf"])
	assert.Equal(t, "-Inf", attrs["float64_neginf"])
	assert.Equal(t, "NaN", attrs["float32_nan"])
	assert.Equal(t, "(3+4i)", attrs["complex128"])
	assert.Equal(t, "(1-2i)", attrs["complex64"])
	assert.Equal(t, "2026-06-15T12:30:00.123456789Z", attrs["time"])
	assert.Equal(t, "1.5s", attrs["duration"])
	assert.Equal(t, "disk full", attrs["error"])
	assert.Equal(t, "timeout", attrs["cause"])
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte{0x01, 0x02, 0x03}), attrs["binary"])
	assert.Equal(t, "utf8-text", attrs["bytestring"])
	assert.Equal(t, "worker", attrs["obj.name"])
	assert.Equal(t, int64(3), attrs["obj.count"])
	assert.Equal(t, true, attrs["obj.inner.active"])
	assert.Equal(t, "top-level", attrs["after_obj"], "object namespace must not leak to siblings")
	assert.Equal(t, "us-east", attrs["region"])
	assert.Equal(t, "[]", attrs["empty_arr"])
	reflectedJSON, ok := attrs["reflected"].(string)
	require.True(t, ok, "reflected composite must be encoded as JSON string")
	assert.JSONEq(t, `{"host":"api.local","port":8080}`, reflectedJSON)

	arrJSON, ok := attrs["arr"].(string)
	require.True(t, ok, "array must be encoded as JSON string")
	var decoded []any
	require.NoError(t, json.Unmarshal([]byte(arrJSON), &decoded))
	require.Len(t, decoded, 13)
	assert.Equal(t, "alpha", decoded[0])
	assert.InDelta(t, float64(42), decoded[1], 0)
	assert.Equal(t, true, decoded[2])
	assert.Equal(t, "9223372036854775812", decoded[3])
	assert.Equal(t, "NaN", decoded[4])
	assert.Equal(t, "-Inf", decoded[5])
	assert.Equal(t, "(1+2i)", decoded[6])
	assert.Equal(t, "250ms", decoded[7])
	assert.Equal(t, "2026-05-01T14:00:00Z", decoded[8])
	assert.Equal(t, "bytes", decoded[9])
	assert.Equal(t, map[string]any{"nested": "yes"}, decoded[10])
	assert.Equal(t, []any{float64(7)}, decoded[11])
	assert.Equal(t, map[string]any{"x": float64(1)}, decoded[12])
}

func TestPrecedenceMetadataSourceAndOptionsSnapshot(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	baseAttrs := observe.Attributes{
		"shared":      "from-base",
		"logger.name": "from-base",
		"only-base":   "kept",
	}
	options := &zapobserve.Options{
		Level:      zapcore.DebugLevel,
		Attributes: baseAttrs,
		AddSource:  true,
	}
	core := zapobserve.NewCore(client, options)

	// Mutate caller-owned options and map after construction to prove snapshotting.
	baseAttrs["only-base"] = "mutated"
	baseAttrs["injected"] = "should-not-appear"
	options.AddSource = false

	logger := zap.New(core, zap.AddCaller(), zap.AddStacktrace(zapcore.InfoLevel)).
		Named("orders").
		With(zap.String("shared", "from-bound"), zap.String("bound-key", "bound-val"))

	logger.Info("precedence test", zap.String("shared", "from-call"))
	flushClient(t, client)

	logs := server.Logs()
	require.Len(t, logs, 1)
	attrs := logs[0].Attributes

	assert.Equal(t, "from-call", attrs["shared"], "call field must override bound and base")
	assert.Equal(t, "orders", attrs["logger.name"], "metadata must override base")
	assert.Equal(t, "kept", attrs["only-base"], "base attributes must be snapshotted")
	assert.NotContains(t, attrs, "injected")
	assert.Equal(t, "bound-val", attrs["bound-key"])

	filePath, _ := attrs["code.file.path"].(string)
	assert.True(t, strings.HasSuffix(filePath, "core_test.go"), "code.file.path = %q", filePath)
	fnName, _ := attrs["code.function.name"].(string)
	assert.Contains(t, fnName, "TestPrecedenceMetadataSourceAndOptionsSnapshot")
	lineNum, _ := attrs["code.line.number"].(int64)
	assert.Positive(t, lineNum)
	assert.NotContains(t, attrs, "stacktrace", "automatic stacks must be omitted")

	// Bound field overrides metadata.
	logger.With(zap.String("logger.name", "override-bound")).Info("metadata override")
	flushClient(t, client)
	logs = server.Logs()
	require.Len(t, logs, 2)
	assert.Equal(t, "override-bound", logs[1].Attributes["logger.name"])
}

func TestAddSourceOptInAndAbsentMetadata(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	// AddSource false with AddCaller enabled: must omit code.* attributes.
	noSourceLogger := zap.New(zapobserve.NewCore(client, &zapobserve.Options{AddSource: false}), zap.AddCaller())
	noSourceLogger.Info("no source")

	// AddSource true without AddCaller: undefined caller must omit code.* attributes.
	noCallerLogger := zap.New(zapobserve.NewCore(client, &zapobserve.Options{AddSource: true}))
	noCallerLogger.Info("no caller")

	flushClient(t, client)

	logs := server.Logs()
	require.Len(t, logs, 2)
	for _, record := range logs {
		assert.NotContains(t, record.Attributes, "logger.name")
		assert.NotContains(t, record.Attributes, "code.file.path")
		assert.NotContains(t, record.Attributes, "code.function.name")
		assert.NotContains(t, record.Attributes, "code.line.number")
	}
}

func TestNamespacePersistenceAndIsolation(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	base := zap.New(zapobserve.NewCore(client, &zapobserve.Options{
		Level:      zapcore.DebugLevel,
		Attributes: observe.Attributes{"service.role": "api"},
	})).Named("gateway")

	httpLogger := base.With(zap.String("top", "yes"), zap.Namespace("http"), zap.String("method", "GET"))
	reqLogger := httpLogger.With(zap.String("path", "/v1/orders"))

	reqLogger.Info("handled", zap.Int("status", 200))
	base.Info("parent untouched", zap.String("plain", "ok"))
	flushClient(t, client)

	logs := server.Logs()
	require.Len(t, logs, 2)

	first := logs[0].Attributes
	assert.Equal(t, "api", first["service.role"])
	assert.Equal(t, "gateway", first["logger.name"])
	assert.Equal(t, "yes", first["top"])
	assert.Equal(t, "GET", first["http.method"])
	assert.Equal(t, "/v1/orders", first["http.path"])
	assert.Equal(t, int64(200), first["http.status"])

	second := logs[1].Attributes
	assert.Equal(t, "ok", second["plain"])
	assert.NotContains(t, second, "http.plain")
	assert.NotContains(t, second, "http.method")
}

func TestDynamicLevelAndCombinedSampling(t *testing.T) {
	t.Parallel()

	t.Run("dynamic AtomicLevel", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		atomicLevel := zap.NewAtomicLevelAt(zapcore.WarnLevel)
		siblingCore, observed := observer.New(atomicLevel)
		logger := zap.New(siblingCore).WithOptions(zapobserve.WithClient(client, &zapobserve.Options{
			Level: atomicLevel,
		}))

		logger.Info("suppressed")
		atomicLevel.SetLevel(zapcore.DebugLevel)
		logger.Debug("enabled now")
		flushClient(t, client)

		require.Equal(t, 1, observed.Len())
		assert.Equal(t, "enabled now", observed.All()[0].Message)

		logs := server.Logs()
		require.Len(t, logs, 1)
		assert.Equal(t, observe.LogDebug, logs[0].Level)
		assert.Equal(t, "enabled now", logs[0].Message)

		// Raising the dynamic level between Check and CheckedEntry.Write must not
		// drop an already accepted entry.
		checked := logger.Check(zapcore.InfoLevel, "accepted before threshold raise")
		require.NotNil(t, checked)
		atomicLevel.SetLevel(zapcore.ErrorLevel)
		checked.Write(zap.String("phase", "post-check"))
		flushClient(t, client)

		require.Equal(t, 2, observed.Len())
		assert.Equal(t, "accepted before threshold raise", observed.All()[1].Message)
		logs = server.Logs()
		require.Len(t, logs, 2)
		assert.Equal(t, "accepted before threshold raise", logs[1].Message)
		assert.Equal(t, "post-check", logs[1].Attributes["phase"])
	})

	t.Run("uniform sampling wraps combined core", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		siblingCore, observed := observer.New(zapcore.InfoLevel)
		combined := zapcore.NewTee(siblingCore, zapobserve.NewCore(client, &zapobserve.Options{
			Level: zapcore.InfoLevel,
		}))
		sampled := zapcore.NewSamplerWithOptions(combined, time.Minute, 2, 0)
		logger := zap.New(sampled)

		for range 5 {
			logger.Info("repeated message")
		}
		flushClient(t, client)

		assert.Equal(t, 2, observed.Len())
		assert.Len(t, server.Logs(), 2)
	})
}

func TestContextCorrelationOverridesAndSiblingSilence(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	siblingCore, observed := observer.New(zapcore.DebugLevel)
	var jsonOutput strings.Builder
	jsonCore := zapcore.NewCore(
		zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(&jsonOutput),
		zapcore.DebugLevel,
	)
	logger := zap.New(zapcore.NewTee(siblingCore, jsonCore)).WithOptions(zapobserve.WithClient(client, &zapobserve.Options{
		Level: zapcore.DebugLevel,
	}))

	ctx1, span1, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "span-1"})
	require.NoError(t, err)
	ctx2, span2, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "span-2"})
	require.NoError(t, err)

	// Inherited context via With.
	bound := logger.With(zapobserve.Context(ctx1))
	bound.Info("inherited", zap.String("k", "1"))

	// Per-call overrides inherited; last marker wins.
	bound.Info("overridden", zapobserve.Context(ctx1), zapobserve.Context(ctx2))

	// Nil context resets to background.
	var nilContext context.Context
	bound.Info("reset", zapobserve.Context(nilContext))

	// Parent logger remains uncorrelated.
	logger.Info("uncorrelated")

	require.NoError(t, span1.End(observe.SpanStatusOK))
	require.NoError(t, span2.End(observe.SpanStatusOK))
	flushClient(t, client)

	// Sibling observer ContextMap and JSON output must never encode the context marker.
	require.Equal(t, 4, observed.Len())
	assert.Equal(t, map[string]any{"k": "1"}, observed.All()[0].ContextMap())
	assert.Empty(t, observed.All()[1].ContextMap())
	assert.Empty(t, observed.All()[2].ContextMap())
	assert.Empty(t, observed.All()[3].ContextMap())
	assert.NotContains(t, jsonOutput.String(), span1.TraceID())
	assert.NotContains(t, jsonOutput.String(), span2.TraceID())

	logs := server.Logs()
	require.Len(t, logs, 4)

	assert.Equal(t, span1.TraceID(), logs[0].TraceID)
	assert.Equal(t, span1.SpanID(), logs[0].SpanID)

	assert.Equal(t, span2.TraceID(), logs[1].TraceID)
	assert.Equal(t, span2.SpanID(), logs[1].SpanID)

	assert.Empty(t, logs[2].TraceID, "Context(nil) must reset trace correlation")
	assert.Empty(t, logs[2].SpanID)

	assert.Empty(t, logs[3].TraceID)
	assert.Empty(t, logs[3].SpanID)
}

func TestParallelDerivedLoggersIsolationRace(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	base := zap.New(zapobserve.NewCore(client, &zapobserve.Options{
		Level:      zapcore.DebugLevel,
		Attributes: observe.Attributes{"base": "ok"},
	}))

	const workers = 12
	type expected struct {
		traceID string
		spanID  string
	}
	expectedByWorker := make([]expected, workers)

	var waitGroup sync.WaitGroup
	for workerID := range workers {
		ctx, span, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "worker"})
		require.NoError(t, err)
		expectedByWorker[workerID] = expected{traceID: span.TraceID(), spanID: span.SpanID()}

		waitGroup.Add(1)
		go func(id int, spanCtx context.Context, activeSpan *observe.Span) {
			defer waitGroup.Done()
			defer func() { _ = activeSpan.End(observe.SpanStatusOK) }()

			derived := base.With(
				zapobserve.Context(spanCtx),
				zap.Namespace("worker"),
				zap.Int("id", id),
			)
			for step := range 5 {
				derived.Info("tick", zap.Int("step", step))
			}
		}(workerID, ctx, span)
	}
	waitGroup.Wait()
	flushClient(t, client)

	logs := server.Logs()
	require.Len(t, logs, workers*5)
	for _, record := range logs {
		workerID, ok := record.Attributes["worker.id"].(int64)
		require.True(t, ok)
		want := expectedByWorker[workerID]
		assert.Equal(t, want.traceID, record.TraceID)
		assert.Equal(t, want.spanID, record.SpanID)
		assert.Equal(t, "ok", record.Attributes["base"])
	}
}

func TestDisabledLevelAndNilClient(t *testing.T) {
	t.Parallel()

	t.Run("nil client in WithClient preserves sibling", func(t *testing.T) {
		t.Parallel()
		siblingCore, observed := observer.New(zapcore.InfoLevel)
		var callbackCalls atomic.Int32
		logger := zap.New(siblingCore).WithOptions(zapobserve.WithClient(nil, &zapobserve.Options{
			OnError: func(error) { callbackCalls.Add(1) },
		}))
		logger.Info("hello")
		require.NoError(t, logger.Sync())
		assert.Equal(t, 1, observed.Len())
		assert.Zero(t, callbackCalls.Load())
	})

	t.Run("nil client in NewCore returns nop core", func(t *testing.T) {
		t.Parallel()
		var callbackCalls atomic.Int32
		core := zapobserve.NewCore(nil, &zapobserve.Options{
			Level:   zapcore.DebugLevel,
			OnError: func(error) { callbackCalls.Add(1) },
		})
		assert.False(t, core.Enabled(zapcore.FatalLevel))
		assert.Nil(t, core.Check(zapcore.Entry{Level: zapcore.FatalLevel, Message: "x"}, nil))
		assert.NoError(t, core.Write(zapcore.Entry{Level: zapcore.FatalLevel, Message: ""}, nil))
		assert.NoError(t, core.Sync())
		assert.Zero(t, callbackCalls.Load())
	})

	t.Run("disabled level performs no write, flush, or callback", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)
		var callbackCalls atomic.Int32
		siblingCore, observed := observer.New(zapcore.DebugLevel)
		core := zapobserve.NewCore(client, &zapobserve.Options{
			Level:   zapcore.ErrorLevel,
			OnError: func(error) { callbackCalls.Add(1) },
		})
		assert.False(t, core.Enabled(zapcore.InfoLevel))
		assert.Nil(t, core.Check(zapcore.Entry{Level: zapcore.InfoLevel, Message: ""}, nil))

		logger := zap.New(zapcore.NewTee(siblingCore, core))
		logger.Info("only sibling receives info")
		logger.Warn("")
		flushClient(t, client)

		assert.Equal(t, 2, observed.Len(), "sibling core must still receive entries below Observe threshold")
		assert.Empty(t, server.Logs())
		assert.Zero(t, callbackCalls.Load())
	})
}

type failingObject struct{}

func (failingObject) MarshalLogObject(encoder zapcore.ObjectEncoder) error {
	encoder.AddString("partial", "ok")
	return errors.New("object boom")
}

type panickingObject struct{}

func (panickingObject) MarshalLogObject(zapcore.ObjectEncoder) error {
	panic("object panic")
}

type failingArray struct{}

func (failingArray) MarshalLogArray(zapcore.ArrayEncoder) error {
	return errors.New("array boom")
}

func TestEncoderFailuresPreserveSiblingsAndNeverDumpContextOrAddresses(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	logger := zap.New(zapobserve.NewCore(client, &zapobserve.Options{Level: zapcore.DebugLevel}))

	ctx := t.Context()

	logger.Info("encoding failures",
		zap.String("before", "kept"),
		zap.Object("bad_obj", failingObject{}),
		zap.Object("panic_obj", panickingObject{}),
		zap.Array("bad_arr", failingArray{}),
		zap.Reflect("bad_chan", make(chan int)),
		zap.Reflect("raw_ctx", ctx),
		zap.String("after", "kept"),
	)
	flushClient(t, client)

	logs := server.Logs()
	require.Len(t, logs, 1)
	attrs := logs[0].Attributes

	assert.Equal(t, "kept", attrs["before"])
	assert.Equal(t, "kept", attrs["after"])
	assert.Equal(t, "ok", attrs["bad_obj.partial"])
	assert.Equal(t, "object boom", attrs["bad_objError"])
	assert.Contains(t, attrs["panic_objError"], "PANIC=object panic")
	assert.Equal(t, "array boom", attrs["bad_arrError"])
	assert.Contains(t, attrs["bad_chanError"], "chan int")
	assert.NotContains(t, attrs["bad_chanError"], "0x")
	assert.Contains(t, attrs["raw_ctxError"], "context.Context")
	assert.NotContains(t, attrs, "raw_ctx")
}

func TestErrorIdentityOnErrorCallbackAndQueuePressure(t *testing.T) {
	t.Parallel()

	t.Run("default returns SDK errors directly", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)
		core := zapobserve.NewCore(client, &zapobserve.Options{Level: zapcore.DebugLevel})

		err := core.Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: "   "}, nil)
		require.ErrorIs(t, err, observe.ErrInvalidTelemetry)

		err = core.Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: "bad key"}, []zap.Field{
			zap.String("   ", "val"),
		})
		require.ErrorIs(t, err, observe.ErrInvalidTelemetry)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, client.Shutdown(ctx))

		err = core.Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: "closed"}, nil)
		assert.ErrorIs(t, err, observe.ErrClosed)
	})

	t.Run("OnError receives enqueue error once and suppresses return", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		var mu sync.Mutex
		var captured []error
		core := zapobserve.NewCore(client, &zapobserve.Options{
			Level: zapcore.DebugLevel,
			OnError: func(err error) {
				mu.Lock()
				captured = append(captured, err)
				mu.Unlock()
			},
		})

		require.NoError(t, core.Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: "ok"}, nil))
		require.NoError(t, core.Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: ""}, nil))

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, client.Shutdown(ctx))

		require.NoError(t, core.Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: "after close"}, nil))

		mu.Lock()
		defer mu.Unlock()
		require.Len(t, captured, 2)
		require.ErrorIs(t, captured[0], observe.ErrInvalidTelemetry)
		assert.ErrorIs(t, captured[1], observe.ErrClosed)
	})

	t.Run("queue full under blocked delivery", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		entered := make(chan struct{}, 1)
		blocker := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write([]byte("{}"))
		}))
		defer blocker.Close()

		client, err := observe.New(observe.Config{
			Endpoint:       blocker.URL,
			ProjectID:      "1",
			ProjectKey:     "test-key",
			HTTPClient:     blocker.Client(),
			QueueSize:      1,
			BatchSize:      1,
			FlushInterval:  time.Hour,
			RequestTimeout: 5 * time.Second,
			MaxAttempts:    1,
		})
		require.NoError(t, err)
		defer func() {
			close(release)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = client.Shutdown(ctx)
		}()

		core := zapobserve.NewCore(client, &zapobserve.Options{Level: zapcore.DebugLevel})
		require.NoError(t, core.Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: "first"}, nil))
		<-entered

		// QueueSize is 1 and 1 record is in flight; next write must fail with ErrQueueFull.
		err = core.Write(zapcore.Entry{Level: zapcore.InfoLevel, Message: "overflow"}, nil)
		assert.ErrorIs(t, err, observe.ErrQueueFull)
	})
}

func TestTerminalWritesDPanicPanicAndFatalSubprocess(t *testing.T) {
	t.Parallel()

	t.Run("DPanic non-development flushes without panicking", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		logger := zap.New(zapobserve.NewCore(client, &zapobserve.Options{
			Level:        zapcore.DebugLevel,
			FlushTimeout: 5 * time.Second,
		}))
		logger.DPanic("dpanic prod")

		// No manual Flush: Write must have synced before returning.
		logs := server.Logs()
		require.Len(t, logs, 1)
		assert.Equal(t, observe.LogError, logs[0].Level)
		assert.Equal(t, "dpanic prod", logs[0].Message)
	})

	t.Run("DPanic development flushes then panics", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		logger := zap.New(
			zapobserve.NewCore(client, &zapobserve.Options{
				Level:        zapcore.DebugLevel,
				FlushTimeout: 5 * time.Second,
			}),
			zap.Development(),
		)

		assert.Panics(t, func() {
			logger.DPanic("dpanic dev")
		})

		logs := server.Logs()
		require.Len(t, logs, 1)
		assert.Equal(t, observe.LogError, logs[0].Level)
		assert.Equal(t, "dpanic dev", logs[0].Message)
	})

	t.Run("Panic flushes then panics", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)
		client := server.Client(t)

		logger := zap.New(zapobserve.NewCore(client, &zapobserve.Options{
			Level:        zapcore.DebugLevel,
			FlushTimeout: 5 * time.Second,
		}))

		assert.Panics(t, func() {
			logger.Panic("panic boom")
		})

		logs := server.Logs()
		require.Len(t, logs, 1)
		assert.Equal(t, observe.LogFatal, logs[0].Level)
		assert.Equal(t, "panic boom", logs[0].Message)
	})

	t.Run("terminal Write still attempts Sync after enqueue failure and joins errors", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		blocker := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			<-release
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write([]byte("{}"))
		}))
		defer blocker.Close()

		client, err := observe.New(observe.Config{
			Endpoint:       blocker.URL,
			ProjectID:      "1",
			ProjectKey:     "test-key",
			HTTPClient:     blocker.Client(),
			FlushInterval:  time.Hour,
			RequestTimeout: 5 * time.Second,
			MaxAttempts:    1,
		})
		require.NoError(t, err)
		defer func() {
			close(release)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = client.Shutdown(ctx)
		}()

		// Enqueue one pending record so Sync blocks and times out.
		require.NoError(t, client.Log(context.Background(), observe.LogRecord{
			Level: observe.LogInfo,
			Body:  "prior",
		}))

		coreNoCallback := zapobserve.NewCore(client, &zapobserve.Options{
			Level:        zapcore.DebugLevel,
			FlushTimeout: 40 * time.Millisecond,
		})
		joinedErr := coreNoCallback.Write(zapcore.Entry{Level: zapcore.DPanicLevel, Message: ""}, nil)
		require.ErrorIs(t, joinedErr, observe.ErrInvalidTelemetry)
		require.ErrorIs(t, joinedErr, context.DeadlineExceeded)

		var callbackErr error
		coreWithCallback := zapobserve.NewCore(client, &zapobserve.Options{
			Level:        zapcore.DebugLevel,
			FlushTimeout: 40 * time.Millisecond,
			OnError:      func(err error) { callbackErr = err },
		})
		syncOnlyErr := coreWithCallback.Write(zapcore.Entry{Level: zapcore.DPanicLevel, Message: ""}, nil)
		require.ErrorIs(t, callbackErr, observe.ErrInvalidTelemetry)
		require.NotErrorIs(t, syncOnlyErr, observe.ErrInvalidTelemetry)
		require.ErrorIs(t, syncOnlyErr, context.DeadlineExceeded)
	})

	t.Run("real Fatal exits subprocess after flushing log", func(t *testing.T) {
		t.Parallel()
		server := observetest.NewServer(t)

		cmd := exec.Command(os.Args[0], "-test.run=^TestFatalSubprocessHelper$")
		cmd.Env = append(os.Environ(),
			"ZAPOBSERVE_FATAL_HELPER=1",
			"ZAPOBSERVE_TEST_ENDPOINT="+server.URL(),
		)
		err := cmd.Run()
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.Equal(t, 1, exitErr.ExitCode())

		logs := server.Logs()
		require.Len(t, logs, 1)
		assert.Equal(t, observe.LogFatal, logs[0].Level)
		assert.Equal(t, "fatal crash", logs[0].Message)
		assert.Equal(t, "crash", logs[0].Attributes["reason"])
	})
}

func TestFatalSubprocessHelper(t *testing.T) {
	if os.Getenv("ZAPOBSERVE_FATAL_HELPER") != "1" {
		return
	}
	endpoint := os.Getenv("ZAPOBSERVE_TEST_ENDPOINT")
	client, err := observe.New(observe.Config{
		Endpoint:       endpoint,
		ProjectID:      "1",
		ProjectKey:     "test-key",
		FlushInterval:  time.Hour,
		RequestTimeout: 5 * time.Second,
		MaxAttempts:    1,
	})
	if err != nil {
		t.Fatalf("observe.New: %v", err)
	}
	logger := zap.New(zapobserve.NewCore(client, &zapobserve.Options{
		Level:        zapcore.DebugLevel,
		FlushTimeout: 5 * time.Second,
	}))
	logger.Fatal("fatal crash", zap.String("reason", "crash"))
}

func TestSyncTimeoutRecoveryAndContinuedClientUse(t *testing.T) {
	t.Parallel()

	var block atomic.Bool
	block.Store(true)
	unblock := make(chan struct{})

	server := observetest.NewServer(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if block.Load() {
			<-unblock
		}
		forward, err := http.NewRequestWithContext(request.Context(), request.Method, server.URL()+request.URL.RequestURI(), request.Body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}
		forward.Header = request.Header.Clone()
		resp, err := http.DefaultClient.Do(forward)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		writer.WriteHeader(resp.StatusCode)
		_, _ = writer.Write([]byte("{}"))
	}))
	defer proxy.Close()

	client, err := observe.New(observe.Config{
		Endpoint:       proxy.URL,
		ProjectID:      "1",
		ProjectKey:     "test-key",
		HTTPClient:     proxy.Client(),
		FlushInterval:  time.Hour,
		RequestTimeout: 5 * time.Second,
		MaxAttempts:    1,
	})
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	}()

	core := zapobserve.NewCore(client, &zapobserve.Options{
		Level:        zapcore.DebugLevel,
		FlushTimeout: 50 * time.Millisecond,
	})
	logger := zap.New(core)
	logger.Info("pending message")

	// First Sync times out while delivery is blocked.
	err = logger.Sync()
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// Unblock delivery; subsequent Sync delivers retained work without losing it.
	block.Store(false)
	close(unblock)
	require.NoError(t, logger.Sync())

	// Sync must never shut down the client; subsequent logging continues to work.
	logger.Info("after sync")
	require.NoError(t, logger.Sync())

	logs := server.Logs()
	require.Len(t, logs, 2)
	assert.Equal(t, "pending message", logs[0].Message)
	assert.Equal(t, "after sync", logs[1].Message)
}
