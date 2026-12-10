// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	transactionSummaryVersionLegacy  = 0
	transactionSummaryVersionCurrent = 1

	// maxSafeUnixSeconds is the largest whole-second Unix timestamp whose
	// nanosecond representation fits in a positive int64 without overflowing.
	maxSafeUnixSeconds = math.MaxInt64/1_000_000_000 - 1

	// maxSafeUnixMillis is the largest millisecond Unix timestamp whose
	// nanosecond representation fits in a positive int64 without overflowing.
	maxSafeUnixMillis = math.MaxInt64 / 1_000_000

	// maxSafeDurationNSFloat is the largest float64 value strictly less than 2^63
	// so converting to int64 never overflows.
	maxSafeDurationNSFloat = 9223372036854774784.0
)

var (
	// ErrCorruptTransactionData indicates that a stored or incoming transaction
	// payload or derived summary column is malformed, negative, or overflowing.
	ErrCorruptTransactionData = errors.New("corrupt transaction data")

	// ErrUnsupportedTransactionSummaryVersion indicates that a stored
	// transaction row carries an unrecognized summary_version.
	ErrUnsupportedTransactionSummaryVersion = errors.New("unsupported transaction summary version")
)

// transactionContribution holds the immutable derived whole-trace contribution
// metadata for a single transaction row.
type transactionContribution struct {
	version      int
	startNS      int64
	errorCount   int
	services     []string
	servicesJSON string
}

// Version returns the summary schema version that produced this contribution.
func (contribution transactionContribution) Version() int {
	return contribution.version
}

// StartNS returns the derived transaction start timestamp in Unix nanoseconds.
func (contribution transactionContribution) StartNS() int64 {
	return contribution.startNS
}

// ErrorCount returns the total number of error outcomes across the root
// transaction and its nested child spans.
func (contribution transactionContribution) ErrorCount() int {
	return contribution.errorCount
}

// HasError reports whether the transaction or any nested child span errored.
func (contribution transactionContribution) HasError() bool {
	return contribution.errorCount > 0
}

// Services returns a defensive copy of the sorted unique non-empty services
// participating in this transaction.
func (contribution transactionContribution) Services() []string {
	if len(contribution.services) == 0 {
		return []string{}
	}
	return slices.Clone(contribution.services)
}

// ServicesJSON returns the canonical JSON array encoding of Services.
func (contribution transactionContribution) ServicesJSON() string {
	if contribution.servicesJSON == "" {
		return "[]"
	}
	return contribution.servicesJSON
}

// transactionContributionInput is the common input shared by ingest-time
// persistence and read-time legacy fallback derivation.
type transactionContributionInput struct {
	PartitionDay string
	EventID      string
	EndNS        int64
	DurationMs   float64
	RootStatus   string
	RootService  string
	RawPayload   []byte
}

// storedTransactionSummaryRow holds the stored columns required to resolve a
// transaction's whole-trace contribution, either from versioned columns or via
// bounded legacy derivation from payload_zstd.
type storedTransactionSummaryRow struct {
	PartitionDay   string
	EventID        string
	EndNS          int64
	DurationMs     float64
	RootStatus     string
	RootService    string
	SummaryVersion int
	StartNS        int64
	ErrorCount     int
	ServicesJSON   string
	PayloadZstd    []byte
}

// legacyTransactionDerivationBudget tracks caller-provided work limits for
// read-only derivation of legacy (summary_version=0) transaction rows.
// A negative limit disables that dimension; zero disallows any legacy work.
type legacyTransactionDerivationBudget struct {
	maxRows           int
	maxPayloadBytes   int64
	derivedRows       int
	decompressedBytes int64
}

func newLegacyTransactionDerivationBudget(maxRows int, maxPayloadBytes int64) *legacyTransactionDerivationBudget {
	return &legacyTransactionDerivationBudget{
		maxRows:         maxRows,
		maxPayloadBytes: maxPayloadBytes,
	}
}

func (budget *legacyTransactionDerivationBudget) chargeRow() error {
	if budget == nil {
		return nil
	}
	if budget.maxRows >= 0 && budget.derivedRows >= budget.maxRows {
		return fmt.Errorf(
			"%w: legacy transaction derivation exceeded row budget (%d)",
			ErrQueryBudgetExceeded, budget.maxRows,
		)
	}
	budget.derivedRows++
	return nil
}

func (budget *legacyTransactionDerivationBudget) chargePayloadBytes(byteCount int64) error {
	if budget == nil {
		return nil
	}
	if byteCount < 0 {
		return fmt.Errorf("%w: negative legacy payload size %d", ErrCorruptTransactionData, byteCount)
	}
	if budget.maxPayloadBytes >= 0 && byteCount > budget.maxPayloadBytes-budget.decompressedBytes {
		return fmt.Errorf(
			"%w: legacy transaction derivation exceeded payload byte budget (%d)",
			ErrQueryBudgetExceeded, budget.maxPayloadBytes,
		)
	}
	budget.decompressedBytes += byteCount
	return nil
}

func (budget *legacyTransactionDerivationBudget) remainingPayloadBytes() (int64, bool) {
	if budget == nil || budget.maxPayloadBytes < 0 {
		return 0, false
	}
	remaining := budget.maxPayloadBytes - budget.decompressedBytes
	if remaining < 0 {
		return 0, true
	}
	return remaining, true
}

func (budget *legacyTransactionDerivationBudget) DerivedRows() int {
	if budget == nil {
		return 0
	}
	return budget.derivedRows
}

func (budget *legacyTransactionDerivationBudget) DecompressedBytes() int64 {
	if budget == nil {
		return 0
	}
	return budget.decompressedBytes
}

// isErrorTransactionStatus classifies a transaction or child-span status using
// the canonical Observe/iOS trace semantics. Empty, "ok", "unknown", and
// "unset" (after whitespace trimming and lowercasing) are non-errors; every
// other status is an error.
func isErrorTransactionStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "ok", "unknown", "unset":
		return false
	default:
		return true
	}
}

// deriveTransactionContribution computes the deterministic whole-trace
// contribution metadata for a transaction from its stored columns and raw JSON
// payload. Both the writer and legacy fallback call this single helper.
func deriveTransactionContribution(input transactionContributionInput) (transactionContribution, error) {
	if input.EndNS < 0 {
		return transactionContribution{}, corruptTransactionError(
			input.PartitionDay, input.EventID,
			"negative end timestamp %d", input.EndNS,
		)
	}

	durationNS, err := deriveDurationNS(input.DurationMs)
	if err != nil {
		return transactionContribution{}, corruptTransactionError(
			input.PartitionDay, input.EventID,
			"invalid duration_ms: %v", err,
		)
	}

	payloadMap, err := decodeTransactionPayloadObject(input.RawPayload)
	if err != nil {
		return transactionContribution{}, corruptTransactionError(
			input.PartitionDay, input.EventID,
			"malformed transaction payload: %v", err,
		)
	}

	startNS, err := deriveStartNS(payloadMap, input.EndNS, durationNS)
	if err != nil {
		return transactionContribution{}, corruptTransactionError(
			input.PartitionDay, input.EventID,
			"invalid start timestamp: %v", err,
		)
	}

	rootStatus := strings.TrimSpace(input.RootStatus)
	if rootStatus == "" {
		extractedStatus, statusErr := extractPayloadTraceContextStatus(payloadMap)
		if statusErr != nil {
			return transactionContribution{}, corruptTransactionError(
				input.PartitionDay, input.EventID,
				"invalid root trace status: %v", statusErr,
			)
		}
		rootStatus = extractedStatus
	}

	errorCount := 0
	if isErrorTransactionStatus(rootStatus) {
		errorCount = 1
	}

	serviceSet := make(map[string]struct{})
	addTrimmedService(serviceSet, input.RootService)

	if rawSpansValue, hasSpans := payloadMap["spans"]; hasSpans && rawSpansValue != nil {
		rawSpans, ok := rawSpansValue.([]any)
		if !ok {
			return transactionContribution{}, corruptTransactionError(
				input.PartitionDay, input.EventID,
				"payload spans must be an array",
			)
		}
		for index, entry := range rawSpans {
			spanMap, ok := entry.(map[string]any)
			if !ok || spanMap == nil {
				return transactionContribution{}, corruptTransactionError(
					input.PartitionDay, input.EventID,
					"payload spans[%d] must be an object", index,
				)
			}

			if rawStatus, hasStatus := spanMap["status"]; hasStatus && rawStatus != nil {
				spanStatus, ok := rawStatus.(string)
				if !ok {
					return transactionContribution{}, corruptTransactionError(
						input.PartitionDay, input.EventID,
						"payload spans[%d].status must be a string", index,
					)
				}
				if isErrorTransactionStatus(spanStatus) {
					if errorCount == math.MaxInt {
						return transactionContribution{}, corruptTransactionError(
							input.PartitionDay, input.EventID,
							"error count overflow",
						)
					}
					errorCount++
				}
			}

			if spanService := extractChildSpanService(spanMap); spanService != "" {
				addTrimmedService(serviceSet, spanService)
			}
		}
	}

	services := make([]string, 0, len(serviceSet))
	for service := range serviceSet {
		services = append(services, service)
	}
	slices.Sort(services)

	servicesJSON, err := encodeCanonicalServicesJSON(services)
	if err != nil {
		return transactionContribution{}, corruptTransactionError(
			input.PartitionDay, input.EventID,
			"encode services_json: %v", err,
		)
	}

	return transactionContribution{
		version:      transactionSummaryVersionCurrent,
		startNS:      startNS,
		errorCount:   errorCount,
		services:     services,
		servicesJSON: servicesJSON,
	}, nil
}

// parseStoredTransactionContribution validates and materializes an immutable
// contribution from a versioned transaction row without decompressing payload_zstd.
func parseStoredTransactionContribution(
	partitionDay string,
	eventID string,
	summaryVersion int,
	startNS int64,
	errorCount int,
	servicesJSON string,
) (transactionContribution, error) {
	if summaryVersion != transactionSummaryVersionCurrent {
		return transactionContribution{}, fmt.Errorf(
			"%w: partition %q event %q summary_version=%d",
			ErrUnsupportedTransactionSummaryVersion, partitionDay, eventID, summaryVersion,
		)
	}
	if startNS < 0 {
		return transactionContribution{}, corruptTransactionError(
			partitionDay, eventID,
			"negative stored start_ns %d", startNS,
		)
	}
	if errorCount < 0 {
		return transactionContribution{}, corruptTransactionError(
			partitionDay, eventID,
			"negative stored error_count %d", errorCount,
		)
	}

	services, err := decodeCanonicalServicesJSON(servicesJSON)
	if err != nil {
		return transactionContribution{}, corruptTransactionError(
			partitionDay, eventID,
			"malformed services_json: %v", err,
		)
	}

	canonicalJSON, err := encodeCanonicalServicesJSON(services)
	if err != nil {
		return transactionContribution{}, corruptTransactionError(
			partitionDay, eventID,
			"re-encode services_json: %v", err,
		)
	}

	return transactionContribution{
		version:      summaryVersion,
		startNS:      startNS,
		errorCount:   errorCount,
		services:     services,
		servicesJSON: canonicalJSON,
	}, nil
}

// resolveTransactionContribution resolves a stored transaction row's
// whole-trace contribution. Version-1 rows are validated directly from stored
// columns; version-0 legacy rows are derived read-only from payload_zstd under
// the caller's context and work budget; unknown versions fail closed.
func resolveTransactionContribution(
	ctx context.Context,
	row storedTransactionSummaryRow,
	budget *legacyTransactionDerivationBudget,
) (transactionContribution, error) {
	if err := ctx.Err(); err != nil {
		return transactionContribution{}, err
	}

	switch row.SummaryVersion {
	case transactionSummaryVersionCurrent:
		return parseStoredTransactionContribution(
			row.PartitionDay,
			row.EventID,
			row.SummaryVersion,
			row.StartNS,
			row.ErrorCount,
			row.ServicesJSON,
		)
	case transactionSummaryVersionLegacy:
		return deriveLegacyTransactionContribution(ctx, row, budget)
	default:
		return transactionContribution{}, fmt.Errorf(
			"%w: partition %q event %q summary_version=%d",
			ErrUnsupportedTransactionSummaryVersion, row.PartitionDay, row.EventID, row.SummaryVersion,
		)
	}
}

func deriveLegacyTransactionContribution(
	ctx context.Context,
	row storedTransactionSummaryRow,
	budget *legacyTransactionDerivationBudget,
) (transactionContribution, error) {
	if err := ctx.Err(); err != nil {
		return transactionContribution{}, err
	}
	if err := budget.chargeRow(); err != nil {
		return transactionContribution{}, err
	}
	if len(row.PayloadZstd) == 0 {
		return transactionContribution{}, corruptTransactionError(
			row.PartitionDay, row.EventID,
			"missing compressed payload_zstd for legacy derivation",
		)
	}

	remainingBytes, boundedBytes := budget.remainingPayloadBytes()
	rawPayload, err := decompressLegacyPayload(ctx, row.PartitionDay, row.EventID, row.PayloadZstd, remainingBytes, boundedBytes, budget)
	if err != nil {
		return transactionContribution{}, err
	}
	if err := budget.chargePayloadBytes(int64(len(rawPayload))); err != nil {
		return transactionContribution{}, err
	}
	if err := ctx.Err(); err != nil {
		return transactionContribution{}, err
	}

	return deriveTransactionContribution(transactionContributionInput{
		PartitionDay: row.PartitionDay,
		EventID:      row.EventID,
		EndNS:        row.EndNS,
		DurationMs:   row.DurationMs,
		RootStatus:   row.RootStatus,
		RootService:  row.RootService,
		RawPayload:   rawPayload,
	})
}

func decompressLegacyPayload(
	ctx context.Context,
	partitionDay string,
	eventID string,
	compressed []byte,
	remainingBytes int64,
	bounded bool,
	budget *legacyTransactionDerivationBudget,
) ([]byte, error) {
	if !bounded {
		rawPayload, err := decompressPayload(compressed)
		if err != nil {
			return nil, corruptTransactionError(
				partitionDay, eventID,
				"decompress payload_zstd: %v", err,
			)
		}
		return rawPayload, nil
	}

	decoder, err := zstd.NewReader(bytes.NewReader(compressed), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, corruptTransactionError(
			partitionDay, eventID,
			"init zstd decoder: %v", err,
		)
	}
	defer decoder.Close()

	// Cap streaming decompression to remainingBytes+1 so an oversized payload is
	// rejected the moment it crosses the budget without decompressing the rest.
	limit := remainingBytes
	if limit < math.MaxInt64 {
		limit++
	}
	limitedReader := io.LimitReader(decoder, limit)

	var buffer bytes.Buffer
	chunk := make([]byte, 4096)
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		readCount, readErr := limitedReader.Read(chunk)
		if readCount > 0 {
			buffer.Write(chunk[:readCount])
			if int64(buffer.Len()) > remainingBytes {
				return nil, fmt.Errorf(
					"%w: legacy transaction derivation exceeded payload byte budget (%d)",
					ErrQueryBudgetExceeded, budget.maxPayloadBytes,
				)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, corruptTransactionError(
				partitionDay, eventID,
				"decompress payload_zstd: %v", readErr,
			)
		}
	}
	return buffer.Bytes(), nil
}

func transactionSummarySelectSQL(hasSummaryCols bool) string {
	if hasSummaryCols {
		return `SELECT event_id, ts_ns, duration_ms, status, service,
			       summary_version, start_ns, error_count, services_json, payload_zstd
			FROM transactions`
	}
	return `SELECT event_id, ts_ns, duration_ms, status, service,
		       0, 0, 0, '[]', payload_zstd
		FROM transactions`
}

func scanStoredTransactionSummaryRow(rows *sql.Rows, partitionDay string) (storedTransactionSummaryRow, error) {
	row := storedTransactionSummaryRow{
		PartitionDay: partitionDay,
	}
	if err := rows.Scan(
		&row.EventID,
		&row.EndNS,
		&row.DurationMs,
		&row.RootStatus,
		&row.RootService,
		&row.SummaryVersion,
		&row.StartNS,
		&row.ErrorCount,
		&row.ServicesJSON,
		&row.PayloadZstd,
	); err != nil {
		return storedTransactionSummaryRow{}, err
	}
	return row, nil
}

func timeToSafeUnixNano(timestamp time.Time) (int64, error) {
	if timestamp.IsZero() {
		return 0, errors.New("zero timestamp")
	}
	utc := timestamp.UTC()
	seconds := utc.Unix()
	nanoseconds := int64(utc.Nanosecond())
	if seconds < 0 {
		return 0, fmt.Errorf("negative unix timestamp %d", seconds)
	}
	if seconds > maxSafeUnixSeconds {
		if seconds == math.MaxInt64/1_000_000_000 && nanoseconds <= math.MaxInt64%1_000_000_000 {
			return seconds*1_000_000_000 + nanoseconds, nil
		}
		return 0, fmt.Errorf("timestamp overflows int64 nanoseconds: %s", utc.Format(time.RFC3339Nano))
	}
	return seconds*1_000_000_000 + nanoseconds, nil
}

func deriveDurationNS(durationMs float64) (int64, error) {
	if math.IsNaN(durationMs) || math.IsInf(durationMs, 0) {
		return 0, fmt.Errorf("non-finite duration_ms %v", durationMs)
	}
	if durationMs < 0 {
		return 0, fmt.Errorf("negative duration_ms %v", durationMs)
	}
	durationNSFloat := math.Round(durationMs * 1_000_000)
	if math.IsNaN(durationNSFloat) || math.IsInf(durationNSFloat, 0) || durationNSFloat < 0 || durationNSFloat > maxSafeDurationNSFloat {
		return 0, fmt.Errorf("duration_ms overflows int64 nanoseconds: %v", durationMs)
	}
	return int64(durationNSFloat), nil
}

func deriveStartNS(payloadMap map[string]any, endNS int64, durationNS int64) (int64, error) {
	if rawStart, hasStart := payloadMap["start_timestamp"]; hasStart && rawStart != nil {
		startNS, err := parsePayloadTimestampNS(rawStart)
		if err != nil {
			return 0, err
		}
		if startNS < 0 {
			return 0, fmt.Errorf("negative start_timestamp %d", startNS)
		}
		return startNS, nil
	}
	if durationNS > endNS {
		return 0, fmt.Errorf("duration_ns %d exceeds end_ns %d", durationNS, endNS)
	}
	return endNS - durationNS, nil
}

func parsePayloadTimestampNS(raw any) (int64, error) {
	switch typed := raw.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0, errors.New("empty timestamp string")
		}
		layouts := []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02T15:04:05.999999999",
			"2006-01-02T15:04:05",
		}
		for _, layout := range layouts {
			if parsed, err := time.Parse(layout, trimmed); err == nil {
				return timeToSafeUnixNano(parsed)
			}
		}
		if !strings.ContainsAny(trimmed, ".eE") {
			if integerVal, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				return parseUnixIntegerNS(integerVal)
			}
		}
		if floatVal, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return parseUnixFloatNS(floatVal)
		}
		return 0, fmt.Errorf("unparseable timestamp string %q", typed)
	case json.Number:
		text := strings.TrimSpace(typed.String())
		if text == "" {
			return 0, errors.New("empty numeric timestamp")
		}
		if !strings.ContainsAny(text, ".eE") {
			if integerVal, err := strconv.ParseInt(text, 10, 64); err == nil {
				return parseUnixIntegerNS(integerVal)
			}
		}
		floatVal, err := typed.Float64()
		if err != nil {
			return 0, fmt.Errorf("invalid numeric timestamp %q: %w", text, err)
		}
		return parseUnixFloatNS(floatVal)
	case float64:
		return parseUnixFloatNS(typed)
	case int64:
		return parseUnixIntegerNS(typed)
	default:
		return 0, fmt.Errorf("unsupported timestamp type %T", raw)
	}
}

func parseUnixIntegerNS(value int64) (int64, error) {
	if value <= 0 {
		return 0, fmt.Errorf("non-positive unix timestamp %d", value)
	}
	if value > 1_000_000_000_000 {
		if value > maxSafeUnixMillis {
			return 0, fmt.Errorf("millisecond unix timestamp overflows int64 nanoseconds: %d", value)
		}
		return value * 1_000_000, nil
	}
	if value > maxSafeUnixSeconds {
		return 0, fmt.Errorf("unix timestamp overflows int64 nanoseconds: %d", value)
	}
	return value * 1_000_000_000, nil
}

func parseUnixFloatNS(seconds float64) (int64, error) {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0, fmt.Errorf("invalid unix timestamp %v", seconds)
	}
	if seconds > 1e12 {
		seconds /= 1000
	}
	if seconds > float64(maxSafeUnixSeconds) {
		return 0, fmt.Errorf("unix timestamp overflows int64 nanoseconds: %v", seconds)
	}
	wholeSeconds, fractionalSeconds := math.Modf(seconds)
	nanoseconds := int64(math.Round(fractionalSeconds * 1_000_000_000))
	secondsInt := int64(wholeSeconds)
	if nanoseconds == 1_000_000_000 {
		secondsInt++
		nanoseconds = 0
	}
	if secondsInt < 0 || secondsInt > maxSafeUnixSeconds {
		return 0, fmt.Errorf("unix timestamp overflows int64 nanoseconds: %v", seconds)
	}
	return secondsInt*1_000_000_000 + nanoseconds, nil
}

func decodeTransactionPayloadObject(rawPayload []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(rawPayload)) == 0 {
		return nil, errors.New("empty payload")
	}
	decoder := json.NewDecoder(bytes.NewReader(rawPayload))
	decoder.UseNumber()

	var payloadMap map[string]any
	if err := decoder.Decode(&payloadMap); err != nil {
		return nil, err
	}
	if payloadMap == nil {
		return nil, errors.New("payload must be a JSON object")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("unexpected trailing JSON token")
		}
		return nil, err
	}
	return payloadMap, nil
}

func extractPayloadTraceContextStatus(payloadMap map[string]any) (string, error) {
	rawContexts, hasContexts := payloadMap["contexts"]
	if !hasContexts || rawContexts == nil {
		return "", nil
	}
	contextsMap, ok := rawContexts.(map[string]any)
	if !ok {
		return "", nil
	}
	rawTrace, hasTrace := contextsMap["trace"]
	if !hasTrace || rawTrace == nil {
		return "", nil
	}
	traceMap, ok := rawTrace.(map[string]any)
	if !ok {
		return "", nil
	}
	rawStatus, hasStatus := traceMap["status"]
	if !hasStatus || rawStatus == nil {
		return "", nil
	}
	status, ok := rawStatus.(string)
	if !ok {
		return "", fmt.Errorf("contexts.trace.status must be a string")
	}
	return strings.TrimSpace(status), nil
}

func extractChildSpanService(spanMap map[string]any) string {
	// Match ObserveKit's span attribute precedence: attributes overrides data,
	// checking "service" before "service.name", then tags, then top-level field.
	mergedAttributes := make(map[string]any)
	if dataMap, ok := spanMap["data"].(map[string]any); ok {
		maps.Copy(mergedAttributes, dataMap)
	}
	if attrMap, ok := spanMap["attributes"].(map[string]any); ok {
		maps.Copy(mergedAttributes, attrMap)
	}
	if service := trimmedStringValue(mergedAttributes["service"]); service != "" {
		return service
	}
	if service := trimmedStringValue(mergedAttributes["service.name"]); service != "" {
		return service
	}
	if tagsMap, ok := spanMap["tags"].(map[string]any); ok {
		if service := trimmedStringValue(tagsMap["service"]); service != "" {
			return service
		}
		if service := trimmedStringValue(tagsMap["service.name"]); service != "" {
			return service
		}
	}
	return trimmedStringValue(spanMap["service"])
}

func trimmedStringValue(raw any) string {
	text, ok := raw.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(text)
}

func addTrimmedService(serviceSet map[string]struct{}, rawService string) {
	trimmed := strings.TrimSpace(rawService)
	if trimmed != "" {
		serviceSet[trimmed] = struct{}{}
	}
}

func encodeCanonicalServicesJSON(services []string) (string, error) {
	if services == nil {
		services = []string{}
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(services); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buffer.String(), "\n"), nil
}

func decodeCanonicalServicesJSON(servicesJSON string) ([]string, error) {
	trimmed := strings.TrimSpace(servicesJSON)
	if trimmed == "" {
		return nil, errors.New("empty services_json")
	}

	decoder := json.NewDecoder(strings.NewReader(trimmed))
	var rawElements []json.RawMessage
	if err := decoder.Decode(&rawElements); err != nil {
		return nil, err
	}
	if rawElements == nil {
		return nil, errors.New("services_json must be a JSON array")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("unexpected trailing JSON token in services_json")
		}
		return nil, err
	}

	services := make([]string, 0, len(rawElements))
	for index, rawElement := range rawElements {
		elementBytes := bytes.TrimSpace(rawElement)
		if len(elementBytes) == 0 || elementBytes[0] != '"' {
			return nil, fmt.Errorf("services_json[%d] must be a string", index)
		}
		var service string
		if err := json.Unmarshal(elementBytes, &service); err != nil {
			return nil, fmt.Errorf("services_json[%d]: %w", index, err)
		}
		if strings.TrimSpace(service) == "" {
			return nil, fmt.Errorf("services_json[%d] must not be empty", index)
		}
		services = append(services, service)
	}
	return services, nil
}

func corruptTransactionError(partitionDay string, eventID string, format string, args ...any) error {
	detail := fmt.Sprintf(format, args...)
	return fmt.Errorf(
		"%w: partition %q event %q: %s",
		ErrCorruptTransactionData, partitionDay, eventID, detail,
	)
}
