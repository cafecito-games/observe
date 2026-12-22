// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolicate

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/difstore"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

const (
	// DefaultPerEventTimeout bounds the wall-clock duration spent symbolicating a single event.
	// Aligned with meta.db's 5s SQLite busy_timeout so cold symcache opens and metadata reads
	// under contention do not spuriously fail symbolication and degrade issue fingerprinting.
	DefaultPerEventTimeout = 5 * time.Second

	// DefaultMaxFramesPerEvent bounds the number of native frame lookups performed per event.
	DefaultMaxFramesPerEvent = 512
)

// Option configures a Symbolicator instance.
type Option func(*Symbolicator)

// WithLogger attaches a structured logger to the symbolicator.
func WithLogger(logger *slog.Logger) Option {
	return func(s *Symbolicator) {
		if logger != nil {
			s.logger = logger
		}
	}
}

// WithMaxCachedReaders overrides the maximum number of cached symcache readers.
func WithMaxCachedReaders(limit int) Option {
	return func(s *Symbolicator) {
		if limit > 0 {
			s.maxCachedReaders = limit
		}
	}
}

// WithMaxCachedBytes overrides the total byte cap for cached symcache readers.
func WithMaxCachedBytes(limit int64) Option {
	return func(s *Symbolicator) {
		if limit > 0 {
			s.maxCachedBytes = limit
		}
	}
}

// WithPerEventTimeout overrides the maximum wall-clock budget for symbolicating one event.
func WithPerEventTimeout(timeout time.Duration) Option {
	return func(s *Symbolicator) {
		if timeout > 0 {
			s.perEventTimeout = timeout
		}
	}
}

// WithMaxFramesPerEvent overrides the maximum native frame lookups allowed per event.
func WithMaxFramesPerEvent(limit int) Option {
	return func(s *Symbolicator) {
		if limit > 0 {
			s.maxFramesPerEvent = limit
		}
	}
}

// WithClock overrides the clock used for per-event timeout enforcement.
func WithClock(clock func() time.Time) Option {
	return func(s *Symbolicator) {
		if clock != nil {
			s.nowFunc = clock
		}
	}
}

// EnrichResult summarizes the outcome of enriching one event.
type EnrichResult struct {
	Status              model.SymbolicationStatus
	UnmatchedFrameCount int
	ResolvedFrameCount  int
	BudgetExceeded      bool
}

// Symbolicator performs writer-stage native frame symbolication and event fingerprinting.
// It is safe for concurrent use by multiple ingest workers and repair callers.
type Symbolicator struct {
	cache             *readerCache
	logger            *slog.Logger
	maxCachedReaders  int
	maxCachedBytes    int64
	perEventTimeout   time.Duration
	maxFramesPerEvent int
	nowFunc           func() time.Time
}

// New constructs a Symbolicator backed by store. A nil store is permitted; events
// with native frames will record missing_symbols and still be fingerprinted.
func New(store Store, opts ...Option) *Symbolicator {
	symbolicator := &Symbolicator{
		logger:            slog.Default(),
		maxCachedReaders:  DefaultMaxCachedReaders,
		maxCachedBytes:    DefaultMaxCachedBytes,
		perEventTimeout:   DefaultPerEventTimeout,
		maxFramesPerEvent: DefaultMaxFramesPerEvent,
		nowFunc:           time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(symbolicator)
		}
	}
	symbolicator.cache = newReaderCache(
		store,
		symbolicator.logger,
		symbolicator.maxCachedReaders,
		symbolicator.maxCachedBytes,
	)
	return symbolicator
}

// Close releases all idle cached symcache readers. Any reader held by an
// in-flight enrichment is closed when that enrichment completes.
func (s *Symbolicator) Close() error {
	if s == nil || s.cache == nil {
		return nil
	}
	return s.cache.Close()
}

// EnrichEnvelope symbolicates and fingerprints every event in envelope in place.
// Envelopes without events (metrics, logs, transactions, sessions) return immediately
// without touching the debug-file store.
func (s *Symbolicator) EnrichEnvelope(ctx context.Context, envelope *model.DecodedEnvelope) {
	if envelope == nil || len(envelope.Events) == 0 {
		return
	}
	for index := range envelope.Events {
		s.EnrichEvent(ctx, &envelope.Events[index])
	}
}

// EnrichEvent symbolicates native frames on event, attaches resolved frames to
// event.ResolvedExceptions and event.ResolvedThreads without modifying event.RawPayload,
// records event.SymbolicationStatus, and computes event.GroupID.
//
// Enrichment never drops an event: any symbolication error, timeout, or panic is
// recovered and recorded as SymbolicationStatusFailed while GroupID is still computed.
func (s *Symbolicator) EnrichEvent(ctx context.Context, event *model.EventRecord) EnrichResult {
	if event == nil {
		return EnrichResult{Status: model.SymbolicationStatusNotApplicable}
	}
	if ctx == nil {
		ctx = context.Background()
	}

	if len(event.Exceptions) == 0 && len(event.Threads) == 0 && len(event.DebugImages) == 0 && len(event.RawPayload) > 0 {
		if err := protocol.PopulateEventEnrichmentInputs(event); err != nil {
			s.logger.Warn("failed to parse raw event payload for enrichment",
				"event_id", event.EventID,
				"project_id", event.ProjectID,
				"error", err,
			)
		}
	}

	var result EnrichResult
	if s == nil {
		if hasNativeFrames(event.Exceptions, event.Threads) {
			result = EnrichResult{Status: model.SymbolicationStatusMissingSymbols}
		} else {
			result = EnrichResult{Status: model.SymbolicationStatusNotApplicable}
		}
	} else {
		result = s.symbolicateEventSafe(ctx, event)
	}

	event.SymbolicationStatus = result.Status
	exceptionsForFingerprint := event.Exceptions
	if len(event.ResolvedExceptions) > 0 &&
		result.Status != model.SymbolicationStatusFailed &&
		result.Status != model.SymbolicationStatusMissingSymbols {
		exceptionsForFingerprint = event.ResolvedExceptions
	}
	event.GroupID = protocol.ComputeFingerprint(protocol.FingerprintInput{
		ProjectID:   event.ProjectID,
		Fingerprint: event.Fingerprint,
		Exceptions:  exceptionsForFingerprint,
		Logger:      event.Logger,
		Message:     event.Message,
	})
	return result
}

func (s *Symbolicator) symbolicateEventSafe(ctx context.Context, event *model.EventRecord) (result EnrichResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			s.logger.Error("recovered panic during event symbolication",
				"event_id", event.EventID,
				"project_id", event.ProjectID,
				"panic", recovered,
			)
			event.ResolvedExceptions = nil
			event.ResolvedThreads = nil
			result = EnrichResult{Status: model.SymbolicationStatusFailed}
		}
	}()
	return s.symbolicateEvent(ctx, event)
}

type imageLookupState int

const (
	imageStateMissing imageLookupState = iota
	imageStateResolved
	imageStateFailed
)

type eventImageRecord struct {
	state    imageLookupState
	handle   *readerHandle
	hasInApp bool
}

type eventSymbolicationState struct {
	symbolicator        *Symbolicator
	ctx                 context.Context
	deadline            time.Time
	debugImages         []model.DebugImage
	imagesByIndex       map[int]*eventImageRecord
	handlesByDebugID    map[string]*readerHandle
	failedByDebugID     map[string]bool
	missingByDebugID    map[string]bool
	nativeFrameCount    int
	unmatchedFrameCount int
	unmatchedInAppCount int
	resolvedFrameCount  int
	lookupsPerformed    int
	budgetExceeded      bool
	hadFailure          bool
}

func (st *eventSymbolicationState) releaseAll() {
	for _, handle := range st.handlesByDebugID {
		if handle != nil {
			handle.Release()
		}
	}
}

func (st *eventSymbolicationState) checkDeadline() bool {
	if st.budgetExceeded {
		return false
	}
	if st.ctx.Err() != nil {
		st.budgetExceeded = true
		return false
	}
	if !st.deadline.IsZero() && st.symbolicator.nowFunc().After(st.deadline) {
		st.budgetExceeded = true
		return false
	}
	return true
}

func (st *eventSymbolicationState) checkBudget() bool {
	if !st.checkDeadline() {
		return false
	}
	if st.symbolicator.maxFramesPerEvent > 0 && st.lookupsPerformed >= st.symbolicator.maxFramesPerEvent {
		st.budgetExceeded = true
		return false
	}
	return true
}

func (st *eventSymbolicationState) acquireImage(imageIndex int, inApp bool) *eventImageRecord {
	if record, ok := st.imagesByIndex[imageIndex]; ok {
		if inApp {
			record.hasInApp = true
		}
		return record
	}

	record := &eventImageRecord{
		state:    imageStateMissing,
		hasInApp: inApp,
	}
	st.imagesByIndex[imageIndex] = record

	debugID := strings.ToLower(strings.TrimSpace(st.debugImages[imageIndex].DebugID))
	if debugID == "" {
		return record
	}

	if st.missingByDebugID[debugID] {
		record.state = imageStateMissing
		return record
	}
	if st.failedByDebugID[debugID] {
		record.state = imageStateFailed
		st.hadFailure = true
		return record
	}

	handle, ok := st.handlesByDebugID[debugID]
	if !ok {
		var err error
		handle, err = st.symbolicator.cache.Acquire(st.ctx, debugID)
		if err != nil {
			if errors.Is(err, difstore.ErrNotFound) {
				st.missingByDebugID[debugID] = true
				return record
			}
			st.failedByDebugID[debugID] = true
			st.hadFailure = true
			record.state = imageStateFailed
			return record
		}
		st.handlesByDebugID[debugID] = handle
	}

	// A PE image and cache must agree on their container, even if another
	// image in this event already acquired the same ID. Preserve the legacy
	// UUID-only matching of non-PE clients that omit or vary the type.
	kind, _ := symcache.ParseObjectKind(st.debugImages[imageIndex].Type)
	if reader := handle.Reader(); reader != nil && (reader.ObjectKind() == symcache.ObjectKindPE) != (kind == symcache.ObjectKindPE) {
		return record
	}
	record.state = imageStateResolved
	record.handle = handle
	return record
}

func (s *Symbolicator) symbolicateEvent(ctx context.Context, event *model.EventRecord) EnrichResult {
	if !hasNativeFrames(event.Exceptions, event.Threads) {
		event.ResolvedExceptions = nil
		event.ResolvedThreads = nil
		return EnrichResult{Status: model.SymbolicationStatusNotApplicable}
	}

	var deadline time.Time
	if s.perEventTimeout > 0 {
		deadline = s.nowFunc().Add(s.perEventTimeout)
	}

	state := &eventSymbolicationState{
		symbolicator:     s,
		ctx:              ctx,
		deadline:         deadline,
		debugImages:      event.DebugImages,
		imagesByIndex:    make(map[int]*eventImageRecord),
		handlesByDebugID: make(map[string]*readerHandle),
		failedByDebugID:  make(map[string]bool),
		missingByDebugID: make(map[string]bool),
	}
	defer state.releaseAll()

	var resolvedExceptions []model.ExceptionInfo
	if len(event.Exceptions) > 0 {
		resolvedExceptions = make([]model.ExceptionInfo, len(event.Exceptions))
		for index, exc := range event.Exceptions {
			resolvedExceptions[index] = model.ExceptionInfo{
				Type:   exc.Type,
				Value:  exc.Value,
				Frames: state.resolveFrameSlice(exc.Frames),
			}
		}
	}

	var resolvedThreads []model.ThreadInfo
	if len(event.Threads) > 0 {
		resolvedThreads = make([]model.ThreadInfo, len(event.Threads))
		for index, thread := range event.Threads {
			resolvedThreads[index] = model.ThreadInfo{
				ID:      thread.ID,
				Name:    thread.Name,
				Crashed: thread.Crashed,
				Current: thread.Current,
				Frames:  state.resolveFrameSlice(thread.Frames),
			}
		}
	}

	if state.resolvedFrameCount > 0 {
		event.ResolvedExceptions = resolvedExceptions
		event.ResolvedThreads = resolvedThreads
	} else {
		event.ResolvedExceptions = nil
		event.ResolvedThreads = nil
	}

	return EnrichResult{
		Status:              state.computeStatus(),
		UnmatchedFrameCount: state.unmatchedFrameCount,
		ResolvedFrameCount:  state.resolvedFrameCount,
		BudgetExceeded:      state.budgetExceeded,
	}
}

func (st *eventSymbolicationState) resolveFrameSlice(frames []model.StackFrame) []model.StackFrame {
	if len(frames) == 0 {
		return nil
	}

	resolved := make([]model.StackFrame, 0, len(frames))
	lastIndex := len(frames) - 1

	for index, frame := range frames {
		if !isNativeFrame(frame) {
			resolved = append(resolved, frame)
			continue
		}
		st.nativeFrameCount++

		if !st.checkBudget() {
			resolved = append(resolved, frame)
			continue
		}

		imageIndex, relativeAddr, matched := resolveFrameAddress(frame, st.debugImages)
		if !matched {
			st.unmatchedFrameCount++
			if frame.InApp {
				st.unmatchedInAppCount++
			}
			resolved = append(resolved, frame)
			continue
		}

		imageRecord := st.acquireImage(imageIndex, frame.InApp)
		if !st.checkDeadline() {
			resolved = append(resolved, frame)
			continue
		}
		if imageRecord.state != imageStateResolved || imageRecord.handle == nil {
			resolved = append(resolved, frame)
			continue
		}

		st.lookupsPerformed++
		isInnermost := index == lastIndex
		lookupAddr := adjustLookupAddr(relativeAddr, isInnermost)
		if lookupAddr > math.MaxUint32 {
			resolved = append(resolved, frame)
			continue
		}

		reader := imageRecord.handle.Reader()
		if reader == nil {
			st.hadFailure = true
			resolved = append(resolved, frame)
			continue
		}

		symFrames, found, err := reader.Lookup(uint32(lookupAddr))
		if !st.checkDeadline() {
			resolved = append(resolved, frame)
			continue
		}
		if err != nil {
			st.hadFailure = true
			st.symbolicator.logger.Warn("symcache lookup failed",
				"debug_id", st.debugImages[imageIndex].DebugID,
				"relative_addr", lookupAddr,
				"error", err,
			)
			resolved = append(resolved, frame)
			continue
		}
		if !found || len(symFrames) == 0 {
			resolved = append(resolved, frame)
			continue
		}

		expanded := expandSymcacheFrames(frame, symFrames)
		if len(expanded) == 0 {
			resolved = append(resolved, frame)
			continue
		}
		st.resolvedFrameCount += len(expanded)
		resolved = append(resolved, expanded...)
	}

	return resolved
}

func (st *eventSymbolicationState) computeStatus() model.SymbolicationStatus {
	if st.nativeFrameCount == 0 {
		return model.SymbolicationStatusNotApplicable
	}
	if st.budgetExceeded || st.hadFailure {
		return model.SymbolicationStatusFailed
	}

	var (
		inAppTotal    int
		inAppResolved int
		allTotal      int
		allResolved   int
	)
	for _, record := range st.imagesByIndex {
		allTotal++
		if record.state == imageStateResolved {
			allResolved++
		}
		if record.hasInApp {
			inAppTotal++
			if record.state == imageStateResolved {
				inAppResolved++
			}
		}
	}

	if inAppTotal > 0 || st.unmatchedInAppCount > 0 {
		if inAppTotal > 0 && inAppResolved == inAppTotal && st.unmatchedInAppCount == 0 {
			return model.SymbolicationStatusSymbolicated
		}
		if inAppResolved > 0 || allResolved > 0 {
			return model.SymbolicationStatusPartial
		}
		return model.SymbolicationStatusMissingSymbols
	}

	if allTotal > 0 && allResolved == allTotal && st.unmatchedFrameCount == 0 {
		return model.SymbolicationStatusSymbolicated
	}
	if allResolved > 0 {
		return model.SymbolicationStatusPartial
	}
	return model.SymbolicationStatusMissingSymbols
}

func hasNativeFrames(exceptions []model.ExceptionInfo, threads []model.ThreadInfo) bool {
	for _, exc := range exceptions {
		if slices.ContainsFunc(exc.Frames, isNativeFrame) {
			return true
		}
	}
	for _, thread := range threads {
		if slices.ContainsFunc(thread.Frames, isNativeFrame) {
			return true
		}
	}
	return false
}

func isNativeFrame(frame model.StackFrame) bool {
	if frame.InstructionAddr != 0 {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(frame.AddrMode), "rel:")
}

// resolveFrameAddress maps a native frame's instruction_addr and addr_mode onto
// a debug_meta image index and image-relative address.
func resolveFrameAddress(frame model.StackFrame, debugImages []model.DebugImage) (imageIndex int, relativeAddr uint64, matched bool) {
	if len(debugImages) == 0 {
		return 0, 0, false
	}

	addrMode := strings.TrimSpace(frame.AddrMode)
	if indexStr, ok := strings.CutPrefix(addrMode, "rel:"); ok {
		parsedIndex, err := strconv.Atoi(indexStr)
		if err != nil || parsedIndex < 0 || parsedIndex >= len(debugImages) {
			return 0, 0, false
		}
		return parsedIndex, frame.InstructionAddr, true
	}

	if addrMode != "" && addrMode != "abs" {
		return 0, 0, false
	}

	for idx, image := range debugImages {
		if image.ImageSize == 0 {
			continue
		}
		if frame.InstructionAddr >= image.ImageAddr && frame.InstructionAddr-image.ImageAddr < image.ImageSize {
			return idx, frame.InstructionAddr - image.ImageAddr, true
		}
	}
	return 0, 0, false
}

// adjustLookupAddr subtracts 1 from return addresses on non-leaf frames so
// lookups resolve to the call instruction rather than the instruction after it.
// This is the single source of truth for return-address adjustment.
func adjustLookupAddr(relativeAddr uint64, isInnermost bool) uint64 {
	if isInnermost || relativeAddr == 0 {
		return relativeAddr
	}
	return relativeAddr - 1
}

// expandSymcacheFrames converts an innermost-first symcache.Lookup chain into
// Sentry bottom-to-top StackFrames (outermost first, innermost last), skipping
// any entry with an empty function name.
func expandSymcacheFrames(original model.StackFrame, symFrames []symcache.Frame) []model.StackFrame {
	valid := make([]symcache.Frame, 0, len(symFrames))
	for _, sf := range symFrames {
		if strings.TrimSpace(sf.Function) == "" {
			continue
		}
		valid = append(valid, sf)
	}
	if len(valid) == 0 {
		return nil
	}

	rawFunction := original.RawFunction
	if rawFunction == "" {
		rawFunction = original.Function
	}

	expanded := make([]model.StackFrame, 0, len(valid))
	// symcache.Lookup returns innermost first; Sentry stacktraces store outermost
	// first and innermost last so the top of the stack is at the highest index.
	for index := len(valid) - 1; index >= 0; index-- {
		resolved := valid[index]
		frame := original
		frame.RawFunction = rawFunction
		frame.Function = resolved.Function
		if resolved.File != "" {
			frame.Filename = resolved.File
			frame.AbsPath = resolved.File
		}
		if resolved.Line > 0 {
			frame.LineNumber = int(resolved.Line)
		}
		frame.Resolved = true
		expanded = append(expanded, frame)
	}
	return expanded
}
