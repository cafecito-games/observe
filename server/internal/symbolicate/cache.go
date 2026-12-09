// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolicate

import (
	"container/list"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"github.com/cafecito-games/observe/server/internal/difstore"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

const (
	// DefaultMaxCachedReaders bounds the number of concurrently cached symcache file handles.
	DefaultMaxCachedReaders = 16

	// DefaultMaxCachedBytes bounds the total symcache byte weight held in the reader LRU.
	DefaultMaxCachedBytes = 128 << 20 // 128 MiB

	maxRecordedFailedOpens = 4096
)

// Store is the subset of difstore.Store required by the symbolicator.
type Store interface {
	Get(ctx context.Context, debugID string) (*model.DebugFile, error)
	Open(ctx context.Context, debugID string) (*difstore.OpenedSymcache, error)
}

var _ Store = (*difstore.Store)(nil)

type symcacheVersionKey struct {
	relPath    string
	version    int
	uploadedAt int64
	sizeBytes  int64
}

func versionKeyFromMeta(meta *model.DebugFile) symcacheVersionKey {
	if meta == nil {
		return symcacheVersionKey{}
	}
	return symcacheVersionKey{
		relPath:    meta.SymcacheRelPath,
		version:    meta.SymcacheVersion,
		uploadedAt: meta.UploadedAt.UTC().UnixNano(),
		sizeBytes:  max(meta.SymcacheBytes, 0),
	}
}

type cachedReader struct {
	debugID    string
	versionKey symcacheVersionKey
	opened     *difstore.OpenedSymcache
	refs       int64
	evicted    bool
	element    *list.Element
}

type failedOpenRecord struct {
	versionKey symcacheVersionKey
	err        error
}

type readerHandle struct {
	cache *readerCache
	entry *cachedReader
}

func (h *readerHandle) Reader() *symcache.Reader {
	if h == nil || h.entry == nil || h.entry.opened == nil {
		return nil
	}
	return h.entry.opened.Reader
}

func (h *readerHandle) Release() {
	if h == nil || h.cache == nil || h.entry == nil {
		return
	}
	entry := h.entry
	h.entry = nil
	h.cache.release(entry)
}

// readerCache is a reference-counted, size- and count-bounded LRU of open symcache readers.
// Evicted entries remain open until all in-flight callers release their handles.
type readerCache struct {
	store      Store
	logger     *slog.Logger
	maxEntries int
	maxBytes   int64

	mu          sync.Mutex
	entries     map[string]*cachedReader
	lru         *list.List
	totalBytes  int64
	failedOpens map[string]failedOpenRecord
}

func newReaderCache(store Store, logger *slog.Logger, maxEntries int, maxBytes int64) *readerCache {
	if logger == nil {
		logger = slog.Default()
	}
	if maxEntries <= 0 {
		maxEntries = DefaultMaxCachedReaders
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCachedBytes
	}
	return &readerCache{
		store:       store,
		logger:      logger,
		maxEntries:  maxEntries,
		maxBytes:    maxBytes,
		entries:     make(map[string]*cachedReader),
		lru:         list.New(),
		failedOpens: make(map[string]failedOpenRecord),
	}
}

func (c *readerCache) Acquire(ctx context.Context, rawDebugID string) (*readerHandle, error) {
	if c == nil || c.store == nil {
		return nil, difstore.ErrNotFound
	}
	debugID := strings.ToLower(strings.TrimSpace(rawDebugID))
	if debugID == "" {
		return nil, difstore.ErrNotFound
	}

	meta, err := c.store.Get(ctx, debugID)
	if err != nil {
		if errors.Is(err, difstore.ErrNotFound) {
			return nil, difstore.ErrNotFound
		}
		c.recordOpenFailure(debugID, symcacheVersionKey{}, err)
		return nil, err
	}

	versionKey := versionKeyFromMeta(meta)

	var toClose []*difstore.OpenedSymcache

	c.mu.Lock()
	if existing, ok := c.entries[debugID]; ok {
		if existing.versionKey == versionKey {
			existing.refs++
			c.lru.MoveToFront(existing.element)
			c.mu.Unlock()
			return &readerHandle{cache: c, entry: existing}, nil
		}
		// A newer upload replaced this debug_id; evict the old entry without
		// closing it if any in-flight enrichment still holds a reference.
		delete(c.entries, debugID)
		if existing.element != nil {
			c.lru.Remove(existing.element)
			existing.element = nil
		}
		c.totalBytes -= existing.versionKey.sizeBytes
		existing.evicted = true
		if existing.refs == 0 {
			toClose = append(toClose, existing.opened)
		}
	}

	if failed, ok := c.failedOpens[debugID]; ok && failed.versionKey == versionKey {
		c.mu.Unlock()
		closeOpenedSymcaches(toClose)
		return nil, failed.err
	}
	c.mu.Unlock()

	closeOpenedSymcaches(toClose)
	toClose = nil

	opened, openErr := c.store.Open(ctx, debugID)
	if openErr != nil {
		if errors.Is(openErr, difstore.ErrNotFound) {
			return nil, difstore.ErrNotFound
		}
		c.recordOpenFailure(debugID, versionKey, openErr)
		return nil, openErr
	}

	// Use the metadata returned by Open in case a replacement raced with Get.
	openedKey := versionKeyFromMeta(&opened.Meta)
	if openedKey.relPath == "" {
		openedKey = versionKey
	}

	c.mu.Lock()
	delete(c.failedOpens, debugID)

	if existing, ok := c.entries[debugID]; ok && existing.versionKey == openedKey {
		existing.refs++
		c.lru.MoveToFront(existing.element)
		c.mu.Unlock()
		_ = opened.Close()
		return &readerHandle{cache: c, entry: existing}, nil
	}

	entry := &cachedReader{
		debugID:    debugID,
		versionKey: openedKey,
		opened:     opened,
		refs:       1,
	}

	if openedKey.sizeBytes > c.maxBytes {
		// Entry is larger than the entire cache budget; serve this caller
		// without caching and close on release.
		entry.evicted = true
		c.mu.Unlock()
		return &readerHandle{cache: c, entry: entry}, nil
	}

	if replaced, ok := c.entries[debugID]; ok {
		delete(c.entries, debugID)
		if replaced.element != nil {
			c.lru.Remove(replaced.element)
			replaced.element = nil
		}
		c.totalBytes -= replaced.versionKey.sizeBytes
		replaced.evicted = true
		if replaced.refs == 0 {
			toClose = append(toClose, replaced.opened)
		}
	}

	entry.element = c.lru.PushFront(entry)
	c.entries[debugID] = entry
	c.totalBytes += openedKey.sizeBytes

	for (len(c.entries) > c.maxEntries || c.totalBytes > c.maxBytes) && c.lru.Len() > 1 {
		tail := c.lru.Back()
		if tail == nil {
			break
		}
		victim, ok := tail.Value.(*cachedReader)
		if !ok || victim == entry {
			break
		}
		c.lru.Remove(tail)
		victim.element = nil
		delete(c.entries, victim.debugID)
		c.totalBytes -= victim.versionKey.sizeBytes
		victim.evicted = true
		if victim.refs == 0 {
			toClose = append(toClose, victim.opened)
		}
	}
	c.mu.Unlock()

	closeOpenedSymcaches(toClose)
	return &readerHandle{cache: c, entry: entry}, nil
}

func (c *readerCache) recordOpenFailure(debugID string, versionKey symcacheVersionKey, err error) {
	c.mu.Lock()
	existing, alreadyRecorded := c.failedOpens[debugID]
	if alreadyRecorded && existing.versionKey == versionKey {
		c.mu.Unlock()
		return
	}
	if len(c.failedOpens) >= maxRecordedFailedOpens {
		clear(c.failedOpens)
	}
	c.failedOpens[debugID] = failedOpenRecord{
		versionKey: versionKey,
		err:        err,
	}
	c.mu.Unlock()

	c.logger.Warn("failed to open symcache for debug_id",
		"debug_id", debugID,
		"error", err,
	)
}

func (c *readerCache) release(entry *cachedReader) {
	var toClose *difstore.OpenedSymcache

	c.mu.Lock()
	if entry.refs > 0 {
		entry.refs--
	}
	if entry.refs == 0 && entry.evicted {
		toClose = entry.opened
		entry.opened = nil
	}
	c.mu.Unlock()

	if toClose != nil {
		_ = toClose.Close()
	}
}

func (c *readerCache) Close() error {
	if c == nil {
		return nil
	}

	var toClose []*difstore.OpenedSymcache

	c.mu.Lock()
	for _, entry := range c.entries {
		entry.evicted = true
		entry.element = nil
		if entry.refs == 0 {
			toClose = append(toClose, entry.opened)
			entry.opened = nil
		}
	}
	clear(c.entries)
	c.lru.Init()
	c.totalBytes = 0
	clear(c.failedOpens)
	c.mu.Unlock()

	var errs []error
	for _, opened := range toClose {
		if opened != nil {
			if err := opened.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func closeOpenedSymcaches(items []*difstore.OpenedSymcache) {
	for _, opened := range items {
		if opened != nil {
			_ = opened.Close()
		}
	}
}
