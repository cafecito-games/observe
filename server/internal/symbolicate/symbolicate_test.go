// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolicate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/difstore"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/storage"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func buildTestSymcacheBytes(t *testing.T, debugID [16]byte, setup func(w *symcache.Writer)) []byte {
	t.Helper()
	writer := symcache.NewWriter(debugID, symcache.ArchARM64, symcache.ObjectKindMachO)
	setup(writer)
	data, err := writer.Bytes()
	require.NoError(t, err)
	return data
}

func formatUUID(id [16]byte) string {
	h := hex.EncodeToString(id[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func newTestDifstore(t *testing.T) (*storage.Store, *difstore.Store) {
	t.Helper()
	store, err := storage.Open(
		config.StorageConfig{DataDir: t.TempDir()},
		[]config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"key1"}}},
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store, difstore.New(store)
}

func putTestSymcache(t *testing.T, ds *difstore.Store, debugID [16]byte, symBytes []byte) model.DebugFile {
	t.Helper()
	sum := sha256.Sum256(symBytes)
	res, err := ds.Put(context.Background(), difstore.PutRequest{
		ProjectID:      "1",
		DebugID:        formatUUID(debugID),
		ObjectKind:     "macho",
		Arch:           "arm64",
		ObjectName:     "game.dSYM",
		Release:        "1.0.0",
		OriginalSize:   int64(len(symBytes)),
		OriginalSHA256: hex.EncodeToString(sum[:]),
	}, bytes.NewReader(symBytes))
	require.NoError(t, err)
	return res.DebugFile
}

type fakeStore struct {
	mu           sync.Mutex
	getFn        func(ctx context.Context, debugID string) (*model.DebugFile, error)
	openFn       func(ctx context.Context, debugID string) (*difstore.OpenedSymcache, error)
	getCalls     atomic.Int64
	openCalls    atomic.Int64
	openedByID   map[string]int
	openErrors   map[string]error
	metas        map[string]*model.DebugFile
	symBytesByID map[string][]byte
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		openedByID:   make(map[string]int),
		openErrors:   make(map[string]error),
		metas:        make(map[string]*model.DebugFile),
		symBytesByID: make(map[string][]byte),
	}
}

func (f *fakeStore) Get(ctx context.Context, debugID string) (*model.DebugFile, error) {
	f.getCalls.Add(1)
	if f.getFn != nil {
		return f.getFn(ctx, debugID)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	meta, ok := f.metas[debugID]
	if !ok {
		return nil, difstore.ErrNotFound
	}
	cp := *meta
	return &cp, nil
}

func (f *fakeStore) Open(ctx context.Context, debugID string) (*difstore.OpenedSymcache, error) {
	f.openCalls.Add(1)
	if f.openFn != nil {
		return f.openFn(ctx, debugID)
	}
	f.mu.Lock()
	f.openedByID[debugID]++
	if err, ok := f.openErrors[debugID]; ok {
		f.mu.Unlock()
		return nil, err
	}
	raw, ok := f.symBytesByID[debugID]
	meta := f.metas[debugID]
	f.mu.Unlock()
	if !ok || meta == nil {
		return nil, difstore.ErrNotFound
	}
	reader, err := symcache.OpenBytes(raw)
	if err != nil {
		return nil, err
	}
	return &difstore.OpenedSymcache{
		Meta:   *meta,
		Reader: reader,
	}, nil
}

type countingLogHandler struct {
	mu       sync.Mutex
	messages []string
}

func (h *countingLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *countingLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.messages = append(h.messages, r.Message)
	h.mu.Unlock()
	return nil
}
func (h *countingLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *countingLogHandler) WithGroup(string) slog.Handler      { return h }
func (h *countingLogHandler) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.messages)
}

func TestReturnAddressAdjustmentBoundary(t *testing.T) {
	t.Parallel()

	_, ds := newTestDifstore(t)
	debugID := [16]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x01}

	// Range boundary falls right at 0x1010 (the return address immediately after a call at 0x100c..0x100f):
	//   [0x1000, 0x1010) -> caller_at_call_site (combat.cpp:42)
	//   [0x1010, 0x1020) -> next_statement_after_call (combat.cpp:43)
	symBytes := buildTestSymcacheBytes(t, debugID, func(w *symcache.Writer) {
		fileIdx := w.AddFile("src/combat.cpp")
		callFunc := w.AddFunc(symcache.FuncInput{Name: "Combat::apply_damage()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		nextFunc := w.AddFunc(symcache.FuncInput{Name: "Combat::after_call()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		w.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x1010, LeafFunc: callFunc, File: fileIdx, Line: 42})
		w.AddRange(symcache.RangeInput{StartAddr: 0x1010, EndAddr: 0x1020, LeafFunc: nextFunc, File: fileIdx, Line: 43})
	})
	putTestSymcache(t, ds, debugID, symBytes)

	sym := New(ds)
	t.Cleanup(func() { _ = sym.Close() })

	const imageBase uint64 = 0x104000000
	event := &model.EventRecord{
		EventID:   "evt-retaddr",
		ProjectID: "1",
		DebugImages: []model.DebugImage{{
			Type:      "macho",
			DebugID:   formatUUID(debugID),
			ImageAddr: imageBase,
			ImageSize: 0x400000,
		}},
		Exceptions: []model.ExceptionInfo{{
			Type:  "EXC_BAD_ACCESS",
			Value: "SIGSEGV",
			// Sentry bottom-to-top ordering:
			// index 0 is non-leaf (return address 0x1010 -> must adjust to 0x100f -> Combat::apply_damage line 42)
			// index 1 is innermost leaf (pc 0x1010 -> must NOT adjust -> Combat::after_call line 43)
			Frames: []model.StackFrame{
				{InstructionAddr: imageBase + 0x1010, Function: "0x104001010", InApp: true},
				{InstructionAddr: imageBase + 0x1010, Function: "0x104001010", InApp: true},
			},
		}},
	}

	result := sym.EnrichEvent(context.Background(), event)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, result.Status)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, event.SymbolicationStatus)
	require.Len(t, event.ResolvedExceptions, 1)
	require.Len(t, event.ResolvedExceptions[0].Frames, 2)

	// Non-leaf caller resolved to the call site (line 42), NOT the following statement (line 43).
	nonLeaf := event.ResolvedExceptions[0].Frames[0]
	assert.Equal(t, "Combat::apply_damage()", nonLeaf.Function)
	assert.Equal(t, "0x104001010", nonLeaf.RawFunction)
	assert.Equal(t, "src/combat.cpp", nonLeaf.Filename)
	assert.Equal(t, "src/combat.cpp", nonLeaf.AbsPath)
	assert.Equal(t, 42, nonLeaf.LineNumber)
	assert.True(t, nonLeaf.Resolved)

	// Innermost leaf frame was NOT adjusted and resolved to 0x1010 (line 43).
	leaf := event.ResolvedExceptions[0].Frames[1]
	assert.Equal(t, "Combat::after_call()", leaf.Function)
	assert.Equal(t, "0x104001010", leaf.RawFunction)
	assert.Equal(t, "src/combat.cpp", leaf.Filename)
	assert.Equal(t, 43, leaf.LineNumber)
	assert.True(t, leaf.Resolved)
}

func TestAddrModeRelAndAbsoluteEquivalence(t *testing.T) {
	t.Parallel()

	_, ds := newTestDifstore(t)
	debugID := [16]byte{0xaa, 0xbb, 0xcc, 0xdd, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c}
	symBytes := buildTestSymcacheBytes(t, debugID, func(w *symcache.Writer) {
		fileIdx := w.AddFile("scene/player.cpp")
		fnIdx := w.AddFunc(symcache.FuncInput{Name: "Player::tick(float)", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		w.AddRange(symcache.RangeInput{StartAddr: 0x2000, EndAddr: 0x2100, LeafFunc: fnIdx, File: fileIdx, Line: 108})
	})
	putTestSymcache(t, ds, debugID, symBytes)

	sym := New(ds)
	t.Cleanup(func() { _ = sym.Close() })

	images := []model.DebugImage{
		{Type: "macho", DebugID: "00000000-0000-0000-0000-000000000000", ImageAddr: 0x100000000, ImageSize: 0x10000},
		{Type: "macho", DebugID: formatUUID(debugID), ImageAddr: 0x200000000, ImageSize: 0x100000},
	}

	absEvent := &model.EventRecord{
		EventID:     "evt-abs",
		ProjectID:   "1",
		DebugImages: images,
		Exceptions: []model.ExceptionInfo{{
			Type:   "SIGSEGV",
			Frames: []model.StackFrame{{InstructionAddr: 0x200002010, InApp: true}},
		}},
	}
	relEvent := &model.EventRecord{
		EventID:     "evt-rel",
		ProjectID:   "1",
		DebugImages: images,
		Exceptions: []model.ExceptionInfo{{
			Type:   "SIGSEGV",
			Frames: []model.StackFrame{{InstructionAddr: 0x2010, AddrMode: "rel:1", InApp: true}},
		}},
	}

	sym.EnrichEvent(context.Background(), absEvent)
	sym.EnrichEvent(context.Background(), relEvent)

	assert.Equal(t, model.SymbolicationStatusSymbolicated, absEvent.SymbolicationStatus)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, relEvent.SymbolicationStatus)
	require.Len(t, absEvent.ResolvedExceptions[0].Frames, 1)
	require.Len(t, relEvent.ResolvedExceptions[0].Frames, 1)

	absFrame := absEvent.ResolvedExceptions[0].Frames[0]
	relFrame := relEvent.ResolvedExceptions[0].Frames[0]
	assert.Equal(t, "Player::tick(float)", absFrame.Function)
	assert.Equal(t, absFrame.Function, relFrame.Function)
	assert.Equal(t, absFrame.Filename, relFrame.Filename)
	assert.Equal(t, absFrame.AbsPath, relFrame.AbsPath)
	assert.Equal(t, absFrame.LineNumber, relFrame.LineNumber)
}

func TestInlineExpansionAndRawPayloadImmutability(t *testing.T) {
	t.Parallel()

	_, ds := newTestDifstore(t)
	debugID := [16]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10}
	symBytes := buildTestSymcacheBytes(t, debugID, func(w *symcache.Writer) {
		outerFile := w.AddFile("scene/world.cpp")
		midFile := w.AddFile("scene/physics.cpp")
		leafFile := w.AddFile("core/math.h")

		outerFn := w.AddFunc(symcache.FuncInput{Name: "World::step()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		midFn := w.AddFunc(symcache.FuncInput{Name: "Physics::collide()", Parent: outerFn, CallFile: outerFile, CallLine: 90})
		leafFn := w.AddFunc(symcache.FuncInput{Name: "vec3::normalize()", Parent: midFn, CallFile: midFile, CallLine: 215})

		w.AddRange(symcache.RangeInput{StartAddr: 0x3000, EndAddr: 0x3040, LeafFunc: leafFn, File: leafFile, Line: 19})
	})
	putTestSymcache(t, ds, debugID, symBytes)

	sym := New(ds)
	t.Cleanup(func() { _ = sym.Close() })

	rawJSON := json.RawMessage(`{"event_id":"evt-inline","exception":{"values":[{"type":"SIGSEGV","stacktrace":{"frames":[{"instruction_addr":"0x100003010","function":"_raw_sym","in_app":true}]}}]}}`)
	originalCopy := append([]byte(nil), rawJSON...)

	event := &model.EventRecord{
		EventID:    "evt-inline",
		ProjectID:  "1",
		RawPayload: rawJSON,
		DebugImages: []model.DebugImage{{
			Type:      "macho",
			DebugID:   formatUUID(debugID),
			ImageAddr: 0x100000000,
			ImageSize: 0x10000,
		}},
		Exceptions: []model.ExceptionInfo{{
			Type: "SIGSEGV",
			Frames: []model.StackFrame{{
				InstructionAddr: 0x100003010,
				Function:        "_raw_sym",
				InApp:           true,
			}},
		}},
	}

	res := sym.EnrichEvent(context.Background(), event)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, res.Status)
	assert.Equal(t, 3, res.ResolvedFrameCount)

	// Raw payload must remain byte-for-byte untouched.
	assert.Equal(t, originalCopy, []byte(event.RawPayload))

	// Sentry bottom-to-top ordering: outermost first, innermost last.
	require.Len(t, event.ResolvedExceptions, 1)
	frames := event.ResolvedExceptions[0].Frames
	require.Len(t, frames, 3)

	assert.Equal(t, "World::step()", frames[0].Function)
	assert.Equal(t, "scene/world.cpp", frames[0].Filename)
	assert.Equal(t, 90, frames[0].LineNumber)
	assert.Equal(t, "_raw_sym", frames[0].RawFunction)

	assert.Equal(t, "Physics::collide()", frames[1].Function)
	assert.Equal(t, "scene/physics.cpp", frames[1].Filename)
	assert.Equal(t, 215, frames[1].LineNumber)
	assert.Equal(t, "_raw_sym", frames[1].RawFunction)

	assert.Equal(t, "vec3::normalize()", frames[2].Function)
	assert.Equal(t, "core/math.h", frames[2].Filename)
	assert.Equal(t, 19, frames[2].LineNumber)
	assert.Equal(t, "_raw_sym", frames[2].RawFunction)
}

func TestFailClosedMatrix(t *testing.T) {
	t.Parallel()

	goodID := [16]byte{0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01}
	missingID := [16]byte{0x20, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02}
	brokenID := [16]byte{0x30, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x03}
	panicID := [16]byte{0x40, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x04}

	goodBytes := buildTestSymcacheBytes(t, goodID, func(w *symcache.Writer) {
		f := w.AddFile("game/main.cpp")
		fn := w.AddFunc(symcache.FuncInput{Name: "Game::run()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		w.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x1100, LeafFunc: fn, File: f, Line: 55})
	})

	newStoreForCase := func() (*fakeStore, *countingLogHandler) {
		fs := newFakeStore()
		fs.metas[formatUUID(goodID)] = &model.DebugFile{
			DebugID:         formatUUID(goodID),
			SymcacheRelPath: "symcaches/10/good.v1.symc",
			SymcacheBytes:   int64(len(goodBytes)),
			SymcacheVersion: 1,
		}
		fs.symBytesByID[formatUUID(goodID)] = goodBytes

		fs.metas[formatUUID(brokenID)] = &model.DebugFile{
			DebugID:         formatUUID(brokenID),
			SymcacheRelPath: "symcaches/30/broken.v1.symc",
			SymcacheBytes:   128,
			SymcacheVersion: 1,
		}
		fs.openErrors[formatUUID(brokenID)] = errors.New("corrupt symcache header")

		fs.metas[formatUUID(panicID)] = &model.DebugFile{
			DebugID:         formatUUID(panicID),
			SymcacheRelPath: "symcaches/40/panic.v1.symc",
			SymcacheBytes:   128,
			SymcacheVersion: 1,
		}
		return fs, &countingLogHandler{}
	}

	t.Run("no native frames -> not_applicable and zero store lookups", func(t *testing.T) {
		fs, _ := newStoreForCase()
		sym := New(fs)
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-go",
			ProjectID: "1",
			Exceptions: []model.ExceptionInfo{{
				Type:   "*errors.errorString",
				Value:  "boom",
				Frames: []model.StackFrame{{Module: "main", Filename: "main.go", Function: "run", InApp: true}},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusNotApplicable, res.Status)
		assert.Equal(t, model.SymbolicationStatusNotApplicable, ev.SymbolicationStatus)
		assert.Equal(t, int64(0), fs.getCalls.Load())
		assert.Equal(t, int64(0), fs.openCalls.Load())
		assert.Len(t, ev.GroupID, 16)
	})

	t.Run("unmatched debug_meta image leaves frame untouched and counts it", func(t *testing.T) {
		fs, _ := newStoreForCase()
		sym := New(fs)
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-unmatched",
			ProjectID: "1",
			DebugImages: []model.DebugImage{{
				DebugID:   formatUUID(goodID),
				ImageAddr: 0x100000000,
				ImageSize: 0x2000,
			}},
			Exceptions: []model.ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []model.StackFrame{
					{InstructionAddr: 0x999999999, Function: "orig_unmatched", InApp: true},
					{InstructionAddr: 0x100, AddrMode: "rel:99", Function: "orig_bad_rel", InApp: true},
				},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusMissingSymbols, res.Status)
		assert.Equal(t, 2, res.UnmatchedFrameCount)
		assert.Nil(t, ev.ResolvedExceptions)
		assert.Len(t, ev.GroupID, 16)
	})

	t.Run("no debug_files row for matched image -> missing_symbols", func(t *testing.T) {
		fs, _ := newStoreForCase()
		sym := New(fs)
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-missing",
			ProjectID: "1",
			DebugImages: []model.DebugImage{{
				DebugID:   formatUUID(missingID),
				ImageAddr: 0x100000000,
				ImageSize: 0x10000,
			}},
			Exceptions: []model.ExceptionInfo{{
				Type:   "SIGSEGV",
				Frames: []model.StackFrame{{InstructionAddr: 0x100001010, Function: "raw_fn", InApp: true}},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusMissingSymbols, res.Status)
		assert.Nil(t, ev.ResolvedExceptions)
		assert.Len(t, ev.GroupID, 16)
	})

	t.Run("unreadable symcache -> failed, logged once per debug_id, no retry loop", func(t *testing.T) {
		fs, logHandler := newStoreForCase()
		sym := New(fs, WithLogger(slog.New(logHandler)))
		defer func() { _ = sym.Close() }()

		makeEvent := func(id string) *model.EventRecord {
			return &model.EventRecord{
				EventID:   id,
				ProjectID: "1",
				DebugImages: []model.DebugImage{{
					DebugID:   formatUUID(brokenID),
					ImageAddr: 0x100000000,
					ImageSize: 0x10000,
				}},
				Exceptions: []model.ExceptionInfo{{
					Type:   "SIGSEGV",
					Frames: []model.StackFrame{{InstructionAddr: 0x100001010, InApp: true}},
				}},
			}
		}

		for i := range 5 {
			ev := makeEvent("evt-broken-" + string(rune('a'+i)))
			res := sym.EnrichEvent(context.Background(), ev)
			assert.Equal(t, model.SymbolicationStatusFailed, res.Status)
			assert.Len(t, ev.GroupID, 16)
		}

		assert.Equal(t, int64(1), fs.openCalls.Load(), "must not retry opening corrupt symcache in a loop")
		assert.Equal(t, 1, logHandler.Count(), "must log corrupt symcache once per debug_id")

		// Replacing the debug file with a new upload allows the next event to pick it up.
		fs.mu.Lock()
		delete(fs.openErrors, formatUUID(brokenID))
		repairedBytes := buildTestSymcacheBytes(t, brokenID, func(w *symcache.Writer) {
			f := w.AddFile("repaired.cpp")
			fn := w.AddFunc(symcache.FuncInput{Name: "repaired_fn()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
			w.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x1100, LeafFunc: fn, File: f, Line: 12})
		})
		fs.symBytesByID[formatUUID(brokenID)] = repairedBytes
		fs.metas[formatUUID(brokenID)] = &model.DebugFile{
			DebugID:         formatUUID(brokenID),
			SymcacheRelPath: "symcaches/30/broken.v1.symc",
			SymcacheBytes:   int64(len(repairedBytes)),
			SymcacheVersion: 1,
			UploadedAt:      time.Now().UTC().Add(time.Minute),
		}
		fs.mu.Unlock()

		repairedEvent := makeEvent("evt-repaired")
		res := sym.EnrichEvent(context.Background(), repairedEvent)
		assert.Equal(t, model.SymbolicationStatusSymbolicated, res.Status)
		require.Len(t, repairedEvent.ResolvedExceptions, 1)
		assert.Equal(t, "repaired_fn()", repairedEvent.ResolvedExceptions[0].Frames[0].Function)
	})

	t.Run("lookup not-found inside known image leaves frame untouched", func(t *testing.T) {
		fs, _ := newStoreForCase()
		sym := New(fs)
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-gap",
			ProjectID: "1",
			DebugImages: []model.DebugImage{{
				DebugID:   formatUUID(goodID),
				ImageAddr: 0x100000000,
				ImageSize: 0x10000,
			}},
			Exceptions: []model.ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []model.StackFrame{
					// 0x5000 is outside [0x1000, 0x1100)
					{InstructionAddr: 0x100005000, Function: "orig_gap_fn", InApp: true},
				},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusSymbolicated, res.Status)
		assert.Equal(t, 0, res.ResolvedFrameCount)
		assert.Nil(t, ev.ResolvedExceptions)
	})

	t.Run("partial when some in-app images resolve and others are missing", func(t *testing.T) {
		fs, _ := newStoreForCase()
		sym := New(fs)
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-partial",
			ProjectID: "1",
			DebugImages: []model.DebugImage{
				{DebugID: formatUUID(goodID), ImageAddr: 0x100000000, ImageSize: 0x10000},
				{DebugID: formatUUID(missingID), ImageAddr: 0x200000000, ImageSize: 0x10000},
			},
			Exceptions: []model.ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []model.StackFrame{
					{InstructionAddr: 0x200001010, Function: "missing_fn", InApp: true},
					{InstructionAddr: 0x100001010, Function: "good_raw", InApp: true},
				},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusPartial, res.Status)
		require.Len(t, ev.ResolvedExceptions, 1)
		assert.Equal(t, "missing_fn", ev.ResolvedExceptions[0].Frames[0].Function)
		assert.False(t, ev.ResolvedExceptions[0].Frames[0].Resolved)
		assert.Equal(t, "Game::run()", ev.ResolvedExceptions[0].Frames[1].Function)
		assert.True(t, ev.ResolvedExceptions[0].Frames[1].Resolved)
	})

	t.Run("all in-app images resolve -> symbolicated even when system image missing", func(t *testing.T) {
		fs, _ := newStoreForCase()
		sym := New(fs)
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-sys-missing",
			ProjectID: "1",
			DebugImages: []model.DebugImage{
				{DebugID: formatUUID(goodID), ImageAddr: 0x100000000, ImageSize: 0x10000},
				{DebugID: formatUUID(missingID), ImageAddr: 0x7ff000000, ImageSize: 0x10000},
			},
			Exceptions: []model.ExceptionInfo{{
				Type: "SIGABRT",
				Frames: []model.StackFrame{
					{InstructionAddr: 0x100001010, InApp: true},
					{InstructionAddr: 0x7ff001010, Function: "__pthread_kill", InApp: false},
				},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusSymbolicated, res.Status)
		require.Len(t, ev.ResolvedExceptions, 1)
		assert.Equal(t, "Game::run()", ev.ResolvedExceptions[0].Frames[0].Function)
		assert.Equal(t, "__pthread_kill", ev.ResolvedExceptions[0].Frames[1].Function)
	})

	t.Run("per-event frame budget exceeded keeps resolved frames and marks failed", func(t *testing.T) {
		fs, _ := newStoreForCase()
		sym := New(fs, WithMaxFramesPerEvent(1))
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-budget-frames",
			ProjectID: "1",
			DebugImages: []model.DebugImage{
				{DebugID: formatUUID(goodID), ImageAddr: 0x100000000, ImageSize: 0x10000},
			},
			Exceptions: []model.ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []model.StackFrame{
					{InstructionAddr: 0x100001010, Function: "frame0", InApp: true},
					{InstructionAddr: 0x100001020, Function: "frame1", InApp: true},
				},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusFailed, res.Status)
		assert.True(t, res.BudgetExceeded)
		require.Len(t, ev.ResolvedExceptions, 1)
		require.Len(t, ev.ResolvedExceptions[0].Frames, 2)
		assert.Equal(t, "Game::run()", ev.ResolvedExceptions[0].Frames[0].Function)
		assert.True(t, ev.ResolvedExceptions[0].Frames[0].Resolved)
		assert.Equal(t, "frame1", ev.ResolvedExceptions[0].Frames[1].Function)
		assert.False(t, ev.ResolvedExceptions[0].Frames[1].Resolved)
		expectedRawGroupID := protocol.ComputeFingerprint(protocol.FingerprintInput{
			ProjectID:  ev.ProjectID,
			Exceptions: ev.Exceptions,
		})
		assert.Equal(t, expectedRawGroupID, ev.GroupID)
	})

	t.Run("per-event time budget exceeded stops resolving and marks failed", func(t *testing.T) {
		fs, _ := newStoreForCase()
		baseTime := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
		var ticks atomic.Int64
		sym := New(fs,
			WithPerEventTimeout(50*time.Millisecond),
			WithClock(func() time.Time {
				// Calls 1..4 cover deadline setup, pre-frame0, post-acquire0, and post-lookup0.
				// Call 5 (pre-frame1) is past the deadline.
				n := ticks.Add(1)
				if n <= 4 {
					return baseTime
				}
				return baseTime.Add(100 * time.Millisecond)
			}),
		)
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-budget-time",
			ProjectID: "1",
			DebugImages: []model.DebugImage{
				{DebugID: formatUUID(goodID), ImageAddr: 0x100000000, ImageSize: 0x10000},
			},
			Exceptions: []model.ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []model.StackFrame{
					{InstructionAddr: 0x100001010, Function: "frame0", InApp: true},
					{InstructionAddr: 0x100001020, Function: "frame1", InApp: true},
				},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusFailed, res.Status)
		assert.True(t, res.BudgetExceeded)
		require.Len(t, ev.ResolvedExceptions, 1)
		assert.True(t, ev.ResolvedExceptions[0].Frames[0].Resolved)
		assert.False(t, ev.ResolvedExceptions[0].Frames[1].Resolved)
	})

	t.Run("single-frame event exceeding time budget during open or lookup marks failed", func(t *testing.T) {
		for _, sub := range []struct {
			name        string
			exceedAtNth int64
		}{
			{name: "after acquireImage", exceedAtNth: 3},
			{name: "after lookup", exceedAtNth: 4},
		} {
			t.Run(sub.name, func(t *testing.T) {
				fs, _ := newStoreForCase()
				baseTime := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
				var ticks atomic.Int64
				sym := New(fs,
					WithPerEventTimeout(50*time.Millisecond),
					WithClock(func() time.Time {
						if ticks.Add(1) < sub.exceedAtNth {
							return baseTime
						}
						return baseTime.Add(100 * time.Millisecond)
					}),
				)
				defer func() { _ = sym.Close() }()

				ev := &model.EventRecord{
					EventID:   "evt-single-frame-budget",
					ProjectID: "1",
					DebugImages: []model.DebugImage{
						{DebugID: formatUUID(goodID), ImageAddr: 0x100000000, ImageSize: 0x10000},
					},
					Exceptions: []model.ExceptionInfo{{
						Type: "SIGSEGV",
						Frames: []model.StackFrame{
							{InstructionAddr: 0x100001010, Function: "orig_frame", InApp: true},
						},
					}},
				}
				res := sym.EnrichEvent(context.Background(), ev)
				assert.Equal(t, model.SymbolicationStatusFailed, res.Status)
				assert.Equal(t, model.SymbolicationStatusFailed, ev.SymbolicationStatus)
				assert.True(t, res.BudgetExceeded)
				assert.Nil(t, ev.ResolvedExceptions)
				assert.Len(t, ev.GroupID, 16)
			})
		}
	})

	t.Run("panic inside symbolication is recovered and event still fingerprints", func(t *testing.T) {
		fs, _ := newStoreForCase()
		fs.openFn = func(context.Context, string) (*difstore.OpenedSymcache, error) {
			panic("simulated symcache panic")
		}
		sym := New(fs, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
		defer func() { _ = sym.Close() }()

		ev := &model.EventRecord{
			EventID:   "evt-panic",
			ProjectID: "1",
			DebugImages: []model.DebugImage{
				{DebugID: formatUUID(panicID), ImageAddr: 0x100000000, ImageSize: 0x10000},
			},
			Exceptions: []model.ExceptionInfo{{
				Type:   "SIGSEGV",
				Value:  "crash at 0x10",
				Frames: []model.StackFrame{{InstructionAddr: 0x100001010, InApp: true}},
			}},
		}
		res := sym.EnrichEvent(context.Background(), ev)
		assert.Equal(t, model.SymbolicationStatusFailed, res.Status)
		assert.Equal(t, model.SymbolicationStatusFailed, ev.SymbolicationStatus)
		assert.Nil(t, ev.ResolvedExceptions)
		assert.Len(t, ev.GroupID, 16)
	})
}

func TestAddressResolutionOverflowSafe(t *testing.T) {
	t.Parallel()

	images := []model.DebugImage{{
		DebugID:   "11111111-2222-3333-4444-555555555555",
		ImageAddr: math.MaxUint64 - 0x100,
		ImageSize: 0x100,
	}}
	idx, rel, ok := resolveFrameAddress(model.StackFrame{InstructionAddr: math.MaxUint64 - 0x10}, images)
	require.True(t, ok)
	assert.Equal(t, 0, idx)
	assert.Equal(t, uint64(0xf0), rel)

	_, _, ok = resolveFrameAddress(model.StackFrame{InstructionAddr: 0x10}, images)
	assert.False(t, ok)
}

func TestFingerprintStabilityAcrossEnrichment(t *testing.T) {
	t.Parallel()

	_, ds := newTestDifstore(t)
	debugID := [16]byte{0xde, 0xad, 0xbe, 0xef, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c}
	symBytes := buildTestSymcacheBytes(t, debugID, func(w *symcache.Writer) {
		f := w.AddFile("src/renderer.cpp")
		fn := w.AddFunc(symcache.FuncInput{Name: "Renderer::draw_frame()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		w.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x2000, LeafFunc: fn, File: f, Line: 200})
	})
	putTestSymcache(t, ds, debugID, symBytes)

	sym := New(ds)
	t.Cleanup(func() { _ = sym.Close() })

	project := config.ProjectConfig{ID: "1", Slug: "game", PublicKeys: []string{"key1"}}

	fixtures := []struct {
		name    string
		payload map[string]any
		input   protocol.FingerprintInput
	}{
		{
			name: "explicit fingerprint",
			payload: map[string]any{
				"event_id":    "11111111111111111111111111111111",
				"fingerprint": []string{"db", "pool-exhausted"},
				"message":     "database error",
			},
			input: protocol.FingerprintInput{
				ProjectID:   "1",
				Fingerprint: []string{"db", "pool-exhausted"},
				Message:     "database error",
			},
		},
		{
			name: "default plus custom fingerprint",
			payload: map[string]any{
				"event_id":    "22222222222222222222222222222222",
				"fingerprint": []string{"{{ default }}", "shard-3"},
				"logger":      "gameserver",
				"message":     "tick overrun 42ms",
			},
			input: protocol.FingerprintInput{
				ProjectID:   "1",
				Fingerprint: []string{"{{ default }}", "shard-3"},
				Logger:      "gameserver",
				Message:     "tick overrun 42ms",
			},
		},
		{
			name: "go exception frame",
			payload: map[string]any{
				"event_id": "33333333333333333333333333333333",
				"exception": map[string]any{
					"values": []any{map[string]any{
						"type":  "RuntimeError",
						"value": "nil pointer dereference",
						"stacktrace": map[string]any{
							"frames": []any{
								map[string]any{"module": "game/net", "filename": "conn.go", "function": "Read", "in_app": true},
							},
						},
					}},
				},
			},
			input: protocol.FingerprintInput{
				ProjectID: "1",
				Exceptions: []model.ExceptionInfo{{
					Type:  "RuntimeError",
					Value: "nil pointer dereference",
					Frames: []model.StackFrame{{
						Module:   "game/net",
						Filename: "conn.go",
						Function: "Read",
						InApp:    true,
					}},
				}},
			},
		},
		{
			name: "native stripped crash with matching symcache fingerprints on resolved frame",
			payload: map[string]any{
				"event_id": "44444444444444444444444444444444",
				"exception": map[string]any{
					"values": []any{map[string]any{
						"type":  "EXC_BAD_ACCESS",
						"value": "Invalid read at 0x00000018",
						"stacktrace": map[string]any{
							"frames": []any{
								map[string]any{"instruction_addr": "0x104001050", "in_app": true},
							},
						},
					}},
				},
				"debug_meta": map[string]any{
					"images": []any{map[string]any{
						"type":       "macho",
						"debug_id":   formatUUID(debugID),
						"image_addr": "0x104000000",
						"image_size": "0x10000",
					}},
				},
			},
			input: protocol.FingerprintInput{
				ProjectID: "1",
				Exceptions: []model.ExceptionInfo{{
					Type:  "EXC_BAD_ACCESS",
					Value: "Invalid read at 0x00000018",
					Frames: []model.StackFrame{{
						InstructionAddr: 0x104001050,
						Function:        "Renderer::draw_frame()",
						Filename:        "src/renderer.cpp",
						AbsPath:         "src/renderer.cpp",
						LineNumber:      200,
						InApp:           true,
						Resolved:        true,
					}},
				}},
			},
		},
		{
			name: "unsymbolicated native crash falls back to tier 3",
			payload: map[string]any{
				"event_id": "55555555555555555555555555555555",
				"exception": map[string]any{
					"values": []any{map[string]any{
						"type":  "EXC_BAD_ACCESS",
						"value": "Invalid read at 0x00000018",
						"stacktrace": map[string]any{
							"frames": []any{
								map[string]any{"instruction_addr": "0x104001050", "in_app": true},
							},
						},
					}},
				},
				"debug_meta": map[string]any{
					"images": []any{map[string]any{
						"type":       "macho",
						"debug_id":   "99999999-8888-7777-6666-555555555555",
						"image_addr": "0x104000000",
						"image_size": "0x10000",
					}},
				},
			},
			input: protocol.FingerprintInput{
				ProjectID: "1",
				Exceptions: []model.ExceptionInfo{{
					Type:  "EXC_BAD_ACCESS",
					Value: "Invalid read at 0x00000018",
					Frames: []model.StackFrame{{
						InstructionAddr: 0x104001050,
						InApp:           true,
					}},
				}},
			},
		},
	}

	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			expectedGroupID := protocol.ComputeFingerprint(tc.input)

			body, err := json.Marshal(tc.payload)
			require.NoError(t, err)

			var env bytes.Buffer
			env.WriteString(`{"event_id":"` + tc.payload["event_id"].(string) + `"}` + "\n")
			env.WriteString(`{"type":"event"}` + "\n")
			env.Write(body)
			env.WriteByte('\n')

			decoded, err := protocol.DecodeEnvelope(
				project,
				env.Bytes(),
				"",
				config.DefaultMaxEnvelopeBytes,
				config.DefaultMaxAttachmentBytes,
				protocol.DefaultEnvelopeLimits(),
			)
			require.NoError(t, err)
			require.Len(t, decoded.Events, 1)

			// DecodeEnvelope must NOT compute GroupID anymore.
			assert.Empty(t, decoded.Events[0].GroupID)

			sym.EnrichEnvelope(context.Background(), decoded)
			assert.Equal(t, expectedGroupID, decoded.Events[0].GroupID)

			// Verify idempotency when re-enriching a stored event (with transient fields cleared).
			reloaded := model.EventRecord{
				EventID:    decoded.Events[0].EventID,
				ProjectID:  decoded.Events[0].ProjectID,
				RawPayload: decoded.Events[0].RawPayload,
			}
			sym.EnrichEvent(context.Background(), &reloaded)
			assert.Equal(t, expectedGroupID, reloaded.GroupID)
			assert.Equal(t, decoded.Events[0].SymbolicationStatus, reloaded.SymbolicationStatus)
			assert.Equal(t, decoded.Events[0].ResolvedExceptions, reloaded.ResolvedExceptions)
		})
	}
}

func TestReaderCacheLRUEvictionAndConcurrency(t *testing.T) {
	t.Parallel()

	_, ds := newTestDifstore(t)

	id1 := [16]byte{0x01}
	id2 := [16]byte{0x02}
	id3 := [16]byte{0x03}

	for idx, id := range [][16]byte{id1, id2, id3} {
		symBytes := buildTestSymcacheBytes(t, id, func(w *symcache.Writer) {
			f := w.AddFile("file.cpp")
			fn := w.AddFunc(symcache.FuncInput{Name: "fn_" + string(rune('A'+idx)), Parent: symcache.NoParent, CallFile: symcache.NoFile})
			w.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x2000, LeafFunc: fn, File: f, Line: uint32(10 + idx)})
		})
		putTestSymcache(t, ds, id, symBytes)
	}

	// Cap at 2 cached readers so acquiring id3 evicts id1 while id1 is still held.
	sym := New(ds, WithMaxCachedReaders(2))
	defer func() { _ = sym.Close() }()

	h1, err := sym.cache.Acquire(context.Background(), formatUUID(id1))
	require.NoError(t, err)
	h2, err := sym.cache.Acquire(context.Background(), formatUUID(id2))
	require.NoError(t, err)
	h3, err := sym.cache.Acquire(context.Background(), formatUUID(id3))
	require.NoError(t, err)

	// Even though h1 was evicted from the LRU, it must NOT be closed while still held!
	frames, found, err := h1.Reader().Lookup(0x1010)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "fn_A", frames[0].Function)

	h1.Release()
	h2.Release()
	h3.Release()

	// Now drive many concurrent events through the shared reader under -race.
	var wg sync.WaitGroup
	const workers = 16
	const perWorker = 25
	for worker := range workers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			ids := [][16]byte{id1, id2, id3}
			for iter := range perWorker {
				chosen := ids[(workerID+iter)%len(ids)]
				ev := &model.EventRecord{
					EventID:   "evt-race",
					ProjectID: "1",
					DebugImages: []model.DebugImage{{
						DebugID:   formatUUID(chosen),
						ImageAddr: 0x100000000,
						ImageSize: 0x10000,
					}},
					Exceptions: []model.ExceptionInfo{{
						Type:   "SIGSEGV",
						Frames: []model.StackFrame{{InstructionAddr: 0x100001050, InApp: true}},
					}},
				}
				res := sym.EnrichEvent(context.Background(), ev)
				assert.Equal(t, model.SymbolicationStatusSymbolicated, res.Status)
				assert.Len(t, ev.ResolvedExceptions, 1)
				assert.Len(t, ev.GroupID, 16)
			}
		}(worker)
	}
	wg.Wait()
}

func TestCorruptSymcacheOnDiskFailsClosed(t *testing.T) {
	t.Parallel()

	store, ds := newTestDifstore(t)
	debugID := [16]byte{0xfe, 0xed, 0xfa, 0xce}
	symBytes := buildTestSymcacheBytes(t, debugID, func(w *symcache.Writer) {
		f := w.AddFile("a.cpp")
		fn := w.AddFunc(symcache.FuncInput{Name: "a()", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		w.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x2000, LeafFunc: fn, File: f, Line: 1})
	})
	meta := putTestSymcache(t, ds, debugID, symBytes)

	// Corrupt the on-disk symcache after upload to simulate disk corruption.
	fullPath := filepath.Join(store.DataDir(), filepath.FromSlash(meta.SymcacheRelPath))
	require.NoError(t, os.WriteFile(fullPath, []byte("corrupted-bytes"), 0o600))

	sym := New(ds, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer func() { _ = sym.Close() }()

	ev := &model.EventRecord{
		EventID:   "evt-corrupt-disk",
		ProjectID: "1",
		DebugImages: []model.DebugImage{{
			DebugID:   formatUUID(debugID),
			ImageAddr: 0x100000000,
			ImageSize: 0x10000,
		}},
		Exceptions: []model.ExceptionInfo{{
			Type:   "SIGSEGV",
			Frames: []model.StackFrame{{InstructionAddr: 0x100001010, InApp: true}},
		}},
	}
	res := sym.EnrichEvent(context.Background(), ev)
	assert.Equal(t, model.SymbolicationStatusFailed, res.Status)
	assert.Nil(t, ev.ResolvedExceptions)
	assert.Len(t, ev.GroupID, 16)
}

func TestPEImageCannotReuseNonPEReader(t *testing.T) {
	_, ds := newTestDifstore(t)
	id := [16]byte{1}
	cache := buildTestSymcacheBytes(t, id, func(w *symcache.Writer) {
		fn := w.AddFunc(symcache.FuncInput{Name: "appleOnly", Parent: symcache.NoParent, CallFile: symcache.NoFile})
		w.AddRange(symcache.RangeInput{StartAddr: 0x1000, EndAddr: 0x1100, LeafFunc: fn, File: symcache.NoFile})
	})
	putTestSymcache(t, ds, id, cache)
	sym := New(ds)
	t.Cleanup(func() { _ = sym.Close() })
	event := &model.EventRecord{
		DebugImages: []model.DebugImage{
			{Type: "macho", DebugID: formatUUID(id)},
			{Type: "pe", DebugID: formatUUID(id)},
		},
		Exceptions: []model.ExceptionInfo{{Frames: []model.StackFrame{
			{AddrMode: "rel:0", InstructionAddr: 0x1001, InApp: true},
			{AddrMode: "rel:1", InstructionAddr: 0x1001, InApp: true},
		}}},
	}
	result := sym.EnrichEvent(t.Context(), event)
	require.Equal(t, model.SymbolicationStatusPartial, result.Status)
	require.Len(t, event.ResolvedExceptions, 1)
	require.Len(t, event.ResolvedExceptions[0].Frames, 2)
	assert.True(t, event.ResolvedExceptions[0].Frames[0].Resolved)
	assert.False(t, event.ResolvedExceptions[0].Frames[1].Resolved)
}
